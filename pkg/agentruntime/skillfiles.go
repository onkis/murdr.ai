package agentruntime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"gorm.io/gorm"
)

// A skill is a folder, and most of a real one is not in SKILL.md: playbooks
// and references the instructions point at, scripts they run. This file keeps
// those other files with the skill's library entry (model.AgentContextFile):
//
//   - snapshotSkillFiles reads them from the sandbox of the agent that
//     installed the skill, for as long as the entry is agent-owned;
//   - writeSkillFiles puts them next to SKILL.md in a sandbox the skill is
//     attached to, once the skill is in the library.
//
// Files are added and replaced in a sandbox, never deleted there: the set of a
// library skill does not change after it was taken, and a file an agent keeps
// in a skill's folder is its own business.

// Limits of what the server keeps of one skill's folder. A folder beyond them
// is kept in part and its entry says so (AgentContext.FilesTruncated).
const (
	maxSkillBundleFiles     = 300
	maxSkillBundleFileBytes = 1 << 20
	maxSkillBundleBytes     = 8 << 20
	maxSkillBundleDirs      = 100
)

// skillFileModeRe is the shape of a permission string sandboxd reports and takes.
var skillFileModeRe = regexp.MustCompile(`^0[0-7]{3}$`)

// skillTreeFile is one file of a skill's folder in a sandbox.
type skillTreeFile struct {
	Rel  string // path below the skill's folder
	Path string // path in the sandbox
	Size int64
	Mode string
	sig  string
}

// skippedSkillDir reports whether a directory inside a skill is left out:
// version-control and tool state, and installed dependencies, which a skill's
// own setup step brings back.
func skippedSkillDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules"
}

// listSkillTree returns the files of the skill in dir, without its SKILL.md,
// sorted by path. truncated says that the limits cut the list short. A folder
// that does not exist has no files.
func listSkillTree(ctx context.Context, bx *SandboxClient, sandbox, dir string) (files []skillTreeFile, truncated bool, err error) {
	var total int64
	queue := []string{dir}
	for listed := 0; len(queue) > 0; listed++ {
		if listed >= maxSkillBundleDirs {
			truncated = true
			break
		}
		cur := queue[0]
		queue = queue[1:]
		entries, err := bx.FsListDir(ctx, sandbox, cur)
		if errors.Is(err, ErrFileNotFound) || errors.Is(err, ErrNotADirectory) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		for _, e := range entries {
			if e.IsDir {
				if !skippedSkillDir(e.Name) {
					queue = append(queue, e.Path)
				}
				continue
			}
			rel := strings.TrimPrefix(e.Path, dir+"/")
			if rel == skillFileName {
				continue
			}
			if e.Size > maxSkillBundleFileBytes || len(files) >= maxSkillBundleFiles || total+e.Size > maxSkillBundleBytes {
				truncated = true
				continue
			}
			total += e.Size
			files = append(files, skillTreeFile{
				Rel: rel, Path: e.Path, Size: e.Size, Mode: e.Mode,
				sig: fmt.Sprintf("%s\x00%d\x00%s\x00%d\n", rel, e.Size, e.Mode, e.ModTime.UnixNano()),
			})
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Rel < files[j].Rel })
	return files, truncated, nil
}

// skillTreeSignature identifies a folder listing: it changes when a file is
// added, removed, or written.
func skillTreeSignature(files []skillTreeFile, truncated bool) string {
	h := sha256.New()
	for _, f := range files {
		h.Write([]byte(f.sig))
	}
	if truncated {
		h.Write([]byte("truncated"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// snapshotSkillFiles makes the file rows of the agent-owned entry actx match
// the skill's folder dir in the sandbox. It reads the files only when the
// folder's listing changed since the last time, and reports whether it did.
func snapshotSkillFiles(ctx context.Context, bx *SandboxClient, sandbox, dir string, actx model.AgentContext) (bool, error) {
	files, truncated, err := listSkillTree(ctx, bx, sandbox, dir)
	if err != nil {
		return false, fmt.Errorf("list files of skill %q: %w", actx.Slug, err)
	}
	signature := skillTreeSignature(files, truncated)
	if signature == actx.FilesSignature {
		return false, nil
	}

	rows := make([]model.AgentContextFile, 0, len(files))
	for _, f := range files {
		raw, err := bx.FsRead(ctx, sandbox, f.Path)
		if errors.Is(err, ErrFileNotFound) {
			// Removed since the listing. The next pass sees a new listing.
			continue
		}
		if err != nil {
			return false, fmt.Errorf("read %q of skill %q: %w", f.Rel, actx.Slug, err)
		}
		rows = append(rows, model.AgentContextFile{
			AgentContextId: actx.ID, Path: f.Rel, OrgId: actx.OrgId,
			Content: raw, Size: int64(len(raw)), Mode: f.Mode,
		})
	}

	// The sandbox was read above: nothing but the database is touched in here.
	err = database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.
			Where("agent_context_id = ?", actx.ID).
			Where("org_id = ?", actx.OrgId).
			Delete(&model.AgentContextFile{}).Error; err != nil {
			return err
		}
		if len(rows) > 0 {
			if err := tx.CreateInBatches(&rows, 20).Error; err != nil {
				return err
			}
		}
		// On the table, not the model: see the content update in reconcileAgentSkills.
		return tx.Table("agent_contexts").
			Where("id = ?", actx.ID).
			Where("org_id = ?", actx.OrgId).
			Updates(map[string]any{
				"file_count":      len(rows),
				"files_truncated": truncated,
				"files_signature": signature,
			}).Error
	})
	if err != nil {
		return false, fmt.Errorf("store files of skill %q: %w", actx.Slug, err)
	}
	return true, nil
}

// writeSkillFiles puts the files of the library skill actx into its folder
// dir in a sandbox: every file that is missing there or has another size or
// mode. It reports whether it wrote any.
//
// The comparison is by size and mode, not by content, so that an unchanged
// folder costs a listing and no reads. An agent that edits a file without
// changing its size keeps its edit; that only affects the agent's own copy.
func writeSkillFiles(ctx context.Context, bx *SandboxClient, sandbox, dir string, actx model.AgentContext) (bool, error) {
	if actx.FileCount == 0 {
		return false, nil
	}
	var want []model.AgentContextFile
	if err := database.DB.
		Select("agent_context_id", "path", "size", "mode").
		Where("agent_context_id = ?", actx.ID).
		Where("org_id = ?", actx.OrgId).
		Find(&want).Error; err != nil {
		return false, fmt.Errorf("load files of skill %q: %w", actx.Slug, err)
	}
	onDisk, _, err := listSkillTree(ctx, bx, sandbox, dir)
	if err != nil {
		return false, fmt.Errorf("list files of skill %q: %w", actx.Slug, err)
	}
	have := make(map[string]skillTreeFile, len(onDisk))
	for _, f := range onDisk {
		have[f.Rel] = f
	}

	wrote := false
	for _, w := range want {
		// The rows come from this server's own listing; the check is for a
		// row that did not.
		if w.Path == "" || w.Path != path.Clean(w.Path) || path.IsAbs(w.Path) || strings.HasPrefix(w.Path, "..") {
			return wrote, fmt.Errorf("skill %q has a file with the unusable path %q", actx.Slug, w.Path)
		}
		mode := w.Mode
		if !skillFileModeRe.MatchString(mode) {
			mode = "0644"
		}
		if f, ok := have[w.Path]; ok && f.Size == w.Size && f.Mode == mode {
			continue
		}
		row := model.AgentContextFile{}
		if err := database.DB.
			Where("agent_context_id = ?", actx.ID).
			Where("org_id = ?", actx.OrgId).
			Where("path = ?", w.Path).
			First(&row).Error; err != nil {
			return wrote, fmt.Errorf("load %q of skill %q: %w", w.Path, actx.Slug, err)
		}
		if err := bx.FsWriteMode(ctx, sandbox, dir+"/"+w.Path, row.Content, mode); err != nil {
			return wrote, err
		}
		wrote = true
	}
	return wrote, nil
}

// deleteSkillFiles removes the file rows of a context that is itself being removed.
func deleteSkillFiles(tx *gorm.DB, actx model.AgentContext) error {
	return tx.
		Where("agent_context_id = ?", actx.ID).
		Where("org_id = ?", actx.OrgId).
		Delete(&model.AgentContextFile{}).Error
}
