package agentruntime

import (
	"context"
	"errors"
	"fmt"
	"log"
	"path"
	"strings"
	"time"
	"unicode/utf8"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/keylock"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// shellSingleQuote puts single quotes around s and escapes each single quote in s. The result is one safe argument for bash -c.
func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// pluginInstallTimeout limits one short maintenance process in the sandbox.
const pluginInstallTimeout = 2 * time.Minute

// snippet removes surrounding spaces from s and limits its length. This keeps an error readable in a UI toast or 500 response body.
func snippet(s string) string {
	s = strings.TrimSpace(s)
	const max = 500
	if len(s) > max {
		return s[:max] + "…(truncated)"
	}
	return s
}

// logSandboxProcessOutput gets and logs the saved stdout and stderr of a failed sandbox process. This records the actual cause in server logs.
// It returns stderr, or stdout if stderr is empty. The caller adds this output to the returned error.
// If the log request fails, the function logs the error but does not return it.
func logSandboxProcessOutput(ctx context.Context, bx *SandboxClient, sandbox, procName string) string {
	stdout, stderr, err := bx.GetProcessLogs(ctx, sandbox, procName)
	if err != nil {
		log.Printf("skills: could not fetch logs for %s in sandbox %q: %v", procName, sandbox, err)
		return ""
	}
	log.Printf("skills: %s output\n--- stdout ---\n%s\n--- stderr ---\n%s", procName, stdout, stderr)
	if strings.TrimSpace(stderr) == "" {
		return stdout
	}
	return stderr
}

// runSandboxProcess runs a bash command in the agent sandbox and waits for completion. It returns an error for a nonzero exit code.
// After a failure, it logs the command and saved stdout and stderr. It adds a short stderr excerpt to the returned error.
func runSandboxProcess(ctx context.Context, sandbox, procName, cmd string) error {
	bx, err := sandboxClient()
	if err != nil {
		return err
	}
	log.Printf("skills: running %s in sandbox %q: %s", procName, sandbox, cmd)
	if err := bx.ExecProcess(ctx, sandbox, procName,
		"bash -c "+shellSingleQuote(cmd), nil, pluginInstallTimeout, ""); err != nil {
		return fmt.Errorf("start %s: %w", procName, err)
	}
	status, err := bx.WaitProcess(ctx, sandbox, procName, pluginInstallTimeout)
	if err != nil {
		logSandboxProcessOutput(ctx, bx, sandbox, procName)
		return fmt.Errorf("wait %s: %w", procName, err)
	}
	if status.ExitCode != 0 {
		stderr := logSandboxProcessOutput(ctx, bx, sandbox, procName)
		if snip := snippet(stderr); snip != "" {
			return fmt.Errorf("%s exited %d: %s", procName, status.ExitCode, snip)
		}
		return fmt.Errorf("%s exited %d", procName, status.ExitCode)
	}
	return nil
}

// --- Skills ---
//
// A skill is a directory with a SKILL.md in it, at any depth below one of the
// directories pi loads skills from (sandboxSkillRoots). The Contexts library (model.AgentContext,
// type "skill") is where skills are managed, and ReconcileAgentSkills makes one
// agent's sandbox and the library agree:
//
//   - a library skill attached to the agent is written to the sandbox, with
//     the other files of its folder (skillfiles.go), and written again when
//     the SKILL.md there differs: the library is the truth;
//   - a skill that was detached or deleted is removed from the sandbox;
//   - a skill the agent installed by itself is added to the library as an
//     agent-owned entry (AgentContext.IsAgentOwned) attached to that agent.
//     For those the sandbox is the truth: the entry follows the folder, and
//     goes away when the agent removes the skill.
//
// An agent-owned entry never reaches another agent. An agent admin first adds
// it to the library, which makes it an ordinary library skill.

// skillFileName is the file that makes a directory a skill.
const skillFileName = "SKILL.md"

// maxDetectedSkillBytes is the largest SKILL.md the server takes from a
// sandbox. pi puts the whole file in the model's context, so a real one is small.
const maxDetectedSkillBytes = 256 << 10

// sandboxSkillRoots are the directories pi loads skills from in a sandbox:
// the one the run command names with --skill, where library skills are
// written, and the user and project directories pi and the Agent Skills
// convention define. A variable so that a test can point it at a temporary directory.
var sandboxSkillRoots = []string{
	sandboxSkillsDir,
	piAgentDir + "/skills",
	"/root/.agents/skills",
	sandboxWorkDir + "/.pi/skills",
	sandboxWorkDir + "/.agents/skills",
}

// imageSkillNames are the skills infra/agent-base.Dockerfile puts in
// sandboxSkillsDir. Every sandbox has them, so they are not an agent's own.
var imageSkillNames = map[string]bool{"playwright-cli": true}

// skillSandboxPath returns the SKILL.md path of a library skill in a sandbox:
// one folder per skill, named after its slug.
func skillSandboxPath(slug string) string {
	return sandboxSkillRoots[0] + "/" + slug + "/" + skillFileName
}

// skillDirFor returns the directory of actx in agentConfigID's sandbox. A
// skill that was found in that sandbox stays where it was found; everywhere
// else a skill has the folder named after its slug.
func skillDirFor(actx model.AgentContext, agentConfigID uuid.UUID) string {
	if actx.SourcePath != "" && actx.SourceAgentConfigId != nil && *actx.SourceAgentConfigId == agentConfigID {
		return actx.SourcePath
	}
	return path.Dir(skillSandboxPath(actx.Slug))
}

// inSkillRoots reports whether dir lies below one of sandboxSkillRoots.
// Nothing else is ever deleted, and never a root itself.
func inSkillRoots(dir string) bool {
	if dir != path.Clean(dir) {
		return false
	}
	for _, root := range sandboxSkillRoots {
		if strings.HasPrefix(dir, root+"/") {
			return true
		}
	}
	return false
}

// sandboxSkill is one skill found in a sandbox.
type sandboxSkill struct {
	Dir     string // the skill's directory
	Content string // its SKILL.md
}

// maxSkillScanDirs bounds how many directories one scan lists, so that a
// large tree an agent checked out below a skill root cannot stall it.
const maxSkillScanDirs = 500

// errSkillScanTooLarge is returned when a scan hits maxSkillScanDirs. It is
// an error, not a short list: a skill that was not reached would otherwise
// count as one the agent removed.
var errSkillScanTooLarge = fmt.Errorf("more than %d directories below the skill directories", maxSkillScanDirs)

// scanSandboxSkills returns the skills in sandboxSkillRoots, by directory. It
// walks the roots the way pi does: a directory with a SKILL.md is a skill and
// is not searched further, and hidden directories and node_modules are
// skipped. So a plugin checked out below a root, with its skills some levels
// down, is found. A root that does not exist has no skills. Any other failure
// is returned, so that a caller never takes half a list for the whole one.
func scanSandboxSkills(ctx context.Context, bx *SandboxClient, sandbox string) (map[string]sandboxSkill, error) {
	found := map[string]sandboxSkill{}
	listed := 0
	queue := append([]string{}, sandboxSkillRoots...)
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		if listed++; listed > maxSkillScanDirs {
			return nil, errSkillScanTooLarge
		}
		entries, err := bx.FsListDir(ctx, sandbox, dir)
		if errors.Is(err, ErrFileNotFound) || errors.Is(err, ErrNotADirectory) {
			continue
		}
		if err != nil {
			return nil, err
		}

		var skillFile *FsDirEntry
		var subdirs []string
		for i, e := range entries {
			switch {
			case !e.IsDir && e.Name == skillFileName:
				skillFile = &entries[i]
			case e.IsDir && !strings.HasPrefix(e.Name, ".") && e.Name != "node_modules":
				subdirs = append(subdirs, e.Path)
			}
		}
		// A SKILL.md directly in a root is not a skill folder; pi does not
		// take it for one either.
		if skillFile == nil || !inSkillRoots(dir) {
			queue = append(queue, subdirs...)
			continue
		}
		if skillFile.Size > maxDetectedSkillBytes {
			continue
		}
		raw, err := bx.FsRead(ctx, sandbox, skillFile.Path)
		if errors.Is(err, ErrFileNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(raw) {
			continue
		}
		found[dir] = sandboxSkill{Dir: dir, Content: string(raw)}
	}
	return found, nil
}

// SkillReconcileResult says what one ReconcileAgentSkills call changed.
type SkillReconcileResult struct {
	Detected int // agent-installed skills added to the library
	Updated  int // agent-owned entries whose content followed the sandbox
	Removed  int // agent-owned entries whose skill the agent removed
	Written  int // library skills written to the sandbox
}

// ReconcileAgentSkills makes the sandbox of agentConfigID and the Contexts
// library agree; see the comment at the top of this section. It returns
// ErrSessionNotRunning when the agent has no sandbox, which callers treat as
// "nothing to do now": the next call catches up.
//
// One call runs at a time for an agent, so two of them cannot add the same
// skill twice.
func ReconcileAgentSkills(ctx context.Context, agentConfigID uuid.UUID) (SkillReconcileResult, error) {
	defer keylock.Lock("agent-skills:" + agentConfigID.String())()
	res := SkillReconcileResult{}

	cfg := model.AgentConfig{}
	if err := database.DB.Where("id = ?", agentConfigID).First(&cfg).Error; err != nil {
		return res, fmt.Errorf("load config: %w", err)
	}
	if cfg.Settings.SandboxName == "" {
		return res, ErrSessionNotRunning
	}
	bx, err := sandboxClient()
	if err != nil {
		return res, err
	}
	return reconcileAgentSkills(ctx, bx, cfg)
}

func reconcileAgentSkills(ctx context.Context, bx *SandboxClient, cfg model.AgentConfig) (SkillReconcileResult, error) {
	res := SkillReconcileResult{}
	sandbox := cfg.Settings.SandboxName

	// Removals come first: a skill that was detached or deleted must be gone
	// before the scan, or the scan would take it for one the agent installed.
	if err := cleanupOrphanedSkills(ctx, bx, cfg); err != nil {
		return res, err
	}

	onDisk, err := scanSandboxSkills(ctx, bx, sandbox)
	if err != nil {
		return res, fmt.Errorf("scan skills: %w", err)
	}

	var attached []model.AgentContext
	if err := database.DB.
		Joins("JOIN agent_context_to_agent_configs ON agent_context_to_agent_configs.agent_context_id = agent_contexts.id").
		Where("agent_context_to_agent_configs.agent_config_id = ?", cfg.ID).
		Where("agent_contexts.org_id = ?", cfg.OrgId).
		Where("agent_contexts.type = ?", model.AgentContextTypeSkill).
		Find(&attached).Error; err != nil {
		return res, fmt.Errorf("load attached skills: %w", err)
	}

	known := map[string]bool{}
	for _, actx := range attached {
		dir := skillDirFor(actx, cfg.ID)
		known[dir] = true
		disk, exists := onDisk[dir]

		if actx.IsAgentOwned {
			if !exists {
				if err := forgetAgentOwnedSkill(actx, cfg.ID); err != nil {
					return res, err
				}
				res.Removed++
				continue
			}
			changed := disk.Content != actx.Content
			if changed {
				// On the table, not the model: the model's save hook validates
				// a whole row and this statement carries two columns.
				if err := database.DB.Table("agent_contexts").
					Where("id = ?", actx.ID).
					Where("org_id = ?", cfg.OrgId).
					Updates(map[string]any{"content": disk.Content, "updated_at": time.Now()}).Error; err != nil {
					return res, fmt.Errorf("update skill %q from sandbox: %w", actx.Slug, err)
				}
			}
			filesChanged, err := snapshotSkillFiles(ctx, bx, sandbox, dir, actx)
			if err != nil {
				return res, err
			}
			if changed || filesChanged {
				res.Updated++
			}
			continue
		}

		wrote := false
		if !exists || disk.Content != actx.Content {
			if err := bx.FsWrite(ctx, sandbox, dir+"/"+skillFileName, []byte(actx.Content)); err != nil {
				return res, err
			}
			if err := model.AddLoadedSkillSlug(database.DB, cfg.ID, actx.Slug); err != nil {
				return res, fmt.Errorf("record loaded skill slug: %w", err)
			}
			wrote = true
		}
		wroteFiles, err := writeSkillFiles(ctx, bx, sandbox, dir, actx)
		if err != nil {
			return res, err
		}
		if wrote || wroteFiles {
			res.Written++
		}
	}

	for dir, sk := range onDisk {
		if known[dir] {
			continue
		}
		if path.Dir(dir) == sandboxSkillRoots[0] && imageSkillNames[path.Base(dir)] {
			continue
		}
		actx, err := adoptSandboxSkill(cfg, sk)
		if err != nil {
			return res, err
		}
		if actx == nil {
			continue
		}
		res.Detected++
		// The entry is in the library from here on. Should reading the files
		// fail, the next pass reads them: the entry has no signature yet.
		if _, err := snapshotSkillFiles(ctx, bx, sandbox, sk.Dir, *actx); err != nil {
			return res, err
		}
	}
	if res != (SkillReconcileResult{}) {
		log.Printf("skills: agent=%s detected=%d updated=%d removed=%d written=%d",
			cfg.ID, res.Detected, res.Updated, res.Removed, res.Written)
	}
	return res, nil
}

// adoptSandboxSkill adds a skill the agent installed by itself to the library,
// as an agent-owned entry attached to that agent, and returns the entry. It
// returns nil when no free slug was found; the skill keeps working in the
// sandbox either way.
func adoptSandboxSkill(cfg model.AgentConfig, sk sandboxSkill) (*model.AgentContext, error) {
	dirName := path.Base(sk.Dir)
	name, _ := parseFrontmatter([]byte(sk.Content))
	if strings.TrimSpace(name) == "" {
		name = dirName
	}

	// The slug only names the entry here: in this sandbox the skill stays in
	// its own directory (skillDirFor). Deleted entries count as taken, because
	// the unique index on (org_id, slug) covers them too.
	base := model.SlugifyAgentContextName(dirName)
	if base == "" {
		base = "skill"
	}
	if len(base) > 50 {
		base = strings.Trim(base[:50], "-")
	}
	slug := ""
	for _, candidate := range []string{base, base + "-" + cfg.ID.String()[:8]} {
		var count int64
		if err := database.DB.Unscoped().
			Model(&model.AgentContext{}).
			Where("org_id = ?", cfg.OrgId).
			Where("slug = ?", candidate).
			Count(&count).Error; err != nil {
			return nil, fmt.Errorf("check skill slug: %w", err)
		}
		if count == 0 {
			slug = candidate
			break
		}
	}
	if slug == "" {
		log.Printf("skills: agent=%s skill %q not added to the library: slug %q is taken", cfg.ID, sk.Dir, base)
		return nil, nil
	}

	agentID := cfg.ID
	actx := model.AgentContext{
		OrgId:                 cfg.OrgId,
		OwnerId:               cfg.UserId,
		Name:                  name,
		Slug:                  slug,
		Content:               sk.Content,
		Type:                  model.AgentContextTypeSkill,
		IsAdminManageableOnly: true,
		SourceAgentConfigId:   &agentID,
		SourcePath:            sk.Dir,
		IsAgentOwned:          true,
	}
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&actx).Error; err != nil {
			return err
		}
		if err := tx.Create(&model.AgentContextToAgentConfig{AgentContextId: actx.ID, AgentConfigId: cfg.ID}).Error; err != nil {
			return err
		}
		// Recorded so that deleting the entry removes the skill from the sandbox.
		return model.AddLoadedSkillSlug(tx, cfg.ID, slug)
	})
	if err != nil {
		return nil, fmt.Errorf("add skill %q to the library: %w", sk.Dir, err)
	}
	return &actx, nil
}

// forgetAgentOwnedSkill removes the library entry of a skill its agent
// removed from the sandbox. The row is deleted for good, not soft-deleted:
// nothing is left in the sandbox to clean up, and the slug is free again if
// the agent installs the skill once more.
func forgetAgentOwnedSkill(actx model.AgentContext, agentConfigID uuid.UUID) error {
	err := database.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.
			Where("agent_context_id = ?", actx.ID).
			Delete(&model.AgentContextToAgentConfig{}).Error; err != nil {
			return err
		}
		if err := deleteSkillFiles(tx, actx); err != nil {
			return err
		}
		if err := tx.Unscoped().
			Where("id = ?", actx.ID).
			Where("org_id = ?", actx.OrgId).
			Where("is_agent_owned = ?", true).
			Delete(&model.AgentContext{}).Error; err != nil {
			return err
		}
		return model.RemoveLoadedSkillSlug(tx, agentConfigID, actx.Slug)
	})
	if err != nil {
		return fmt.Errorf("forget skill %q: %w", actx.Slug, err)
	}
	return nil
}

// cleanupOrphanedSkills removes the skills of cfg's sandbox that are no longer
// attached (model.AgentConfig.OrphanedSkillSlugs) and clears their
// LoadedSkillSlugs entries.
func cleanupOrphanedSkills(ctx context.Context, bx *SandboxClient, cfg model.AgentConfig) error {
	orphaned, err := cfg.OrphanedSkillSlugs(database.DB)
	if err != nil {
		return fmt.Errorf("compute orphaned skill slugs: %w", err)
	}
	for _, slug := range orphaned {
		// The row may be soft-deleted, or gone; it is needed only to find a
		// skill that lives outside the slug's own folder.
		actx := model.AgentContext{Slug: slug}
		var rows []model.AgentContext
		if err := database.DB.Unscoped().
			Where("org_id = ?", cfg.OrgId).
			Where("slug = ?", slug).
			Limit(1).
			Find(&rows).Error; err != nil {
			return fmt.Errorf("load skill %q: %w", slug, err)
		}
		if len(rows) == 1 {
			actx = rows[0]
		}
		dir := skillDirFor(actx, cfg.ID)
		// dir becomes a recursive delete in the sandbox: it must be a skill
		// folder and nothing else.
		if !inSkillRoots(dir) {
			return fmt.Errorf("skip skill %q: %q is not a skill directory", slug, dir)
		}
		if err := bx.FsDeleteAll(ctx, cfg.Settings.SandboxName, dir); err != nil {
			return fmt.Errorf("remove skill %q from sandbox: %w", slug, err)
		}
		if err := model.RemoveLoadedSkillSlug(database.DB, cfg.ID, slug); err != nil {
			return fmt.Errorf("clear loaded skill slug %q: %w", slug, err)
		}
		// A deleted agent-owned entry has no further use, and its slug should
		// be free if the agent installs the skill again.
		if len(rows) == 1 && actx.IsAgentOwned && actx.DeletedAt.Valid {
			if err := deleteSkillFiles(database.DB, actx); err != nil {
				return fmt.Errorf("drop files of deleted skill %q: %w", slug, err)
			}
			if err := database.DB.Unscoped().
				Where("id = ?", actx.ID).
				Where("org_id = ?", cfg.OrgId).
				Delete(&model.AgentContext{}).Error; err != nil {
				return fmt.Errorf("drop deleted skill %q: %w", slug, err)
			}
			if err := database.DB.
				Where("agent_context_id = ?", actx.ID).
				Delete(&model.AgentContextToAgentConfig{}).Error; err != nil {
				return fmt.Errorf("drop links of deleted skill %q: %w", slug, err)
			}
		}
	}
	return nil
}

// parseFrontmatter pulls name/description out of a leading YAML frontmatter
// block. It is intentionally minimal (single-line scalar values) rather than a
// full YAML parse — skill frontmatter is flat.
func parseFrontmatter(md []byte) (name, description string) {
	lines := strings.Split(string(md), "\n")
	start := -1
	for i, ln := range lines {
		t := strings.TrimSpace(ln)
		if t == "" {
			continue
		}
		if t == "---" {
			start = i
		}
		break
	}
	if start == -1 {
		return "", ""
	}
	for i := start + 1; i < len(lines); i++ {
		t := strings.TrimSpace(lines[i])
		if t == "---" {
			break
		}
		if v, ok := frontmatterValue(t, "name"); ok {
			name = v
		} else if v, ok := frontmatterValue(t, "description"); ok {
			description = v
		}
	}
	return name, description
}

func frontmatterValue(line, key string) (string, bool) {
	prefix := key + ":"
	if !strings.HasPrefix(line, prefix) {
		return "", false
	}
	return strings.Trim(strings.TrimSpace(strings.TrimPrefix(line, prefix)), `"'`), true
}
