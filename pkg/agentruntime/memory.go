package agentruntime

import (
	"context"
	"errors"
	"fmt"
	"path"
	"strings"

	"tiga-bot/pkg/model"
)

// MemoryRoot is the sandbox directory where the memory tool stores agent memory files.
// The path names opencode for history only: it was the first runner, and
// every existing sandbox keeps its memory there, so the directory did not move.
// It matches MEMORY_ROOT in assets/memory.ts.
const MemoryRoot = "/root/.config/opencode/memory"

const (
	maxMemoryNameLen   = 512
	maxMemoryFiles     = 500     // This value limits files in a sync scan.
	maxMemoryFileBytes = 1 << 20 // The sync skips files larger than this value.
	maxMemoryDepth     = 10      // This value limits recursion in a sync scan.
)

// MemoryFile is one .md file under MemoryRoot.
// Name is relative to MemoryRoot, for example, "outreach/messages.md".
type MemoryFile struct {
	Name string
	Data string
}

// ValidateMemoryData rejects data larger than maxMemoryFileBytes, which is the list-sync scan limit.
// The next sync skips a larger file and permanently disables its row.
func ValidateMemoryData(data string) error {
	if len(data) > maxMemoryFileBytes {
		return fmt.Errorf("data must be at most %d bytes", maxMemoryFileBytes)
	}
	return nil
}

// ValidateMemoryName rejects a name that can escape MemoryRoot or that the sandbox memory tool does not list.
// The tool does not list hidden segments, node_modules, or files without a .md suffix.
// The list-sync permanently disables a row for such a name.
func ValidateMemoryName(name string) error {
	if strings.TrimSpace(name) != name {
		return fmt.Errorf("name must not have leading or trailing whitespace")
	}
	if name == "" {
		return fmt.Errorf("name is required")
	}
	if len(name) > maxMemoryNameLen {
		return fmt.Errorf("name must be at most %d characters", maxMemoryNameLen)
	}
	for _, r := range name {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("name must not contain control characters")
		}
	}
	if strings.Contains(name, "\\") {
		return fmt.Errorf("name must use forward slashes")
	}
	if strings.HasPrefix(name, "/") {
		return fmt.Errorf("name must be a relative path")
	}
	if path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") {
		return fmt.Errorf("name must be a canonical relative path without traversal")
	}
	for _, seg := range strings.Split(name, "/") {
		if strings.HasPrefix(seg, ".") {
			return fmt.Errorf("name must not contain hidden path segments")
		}
		if seg == "node_modules" {
			return fmt.Errorf("name must not contain node_modules")
		}
	}
	if !strings.HasSuffix(name, ".md") {
		return fmt.Errorf("name must end in .md")
	}
	// Make sure that the joined container path stays under MemoryRoot.
	if !strings.HasPrefix(path.Clean(MemoryRoot+"/"+name), MemoryRoot+"/") {
		return fmt.Errorf("name resolves outside the memory directory")
	}
	return nil
}

// memorySandbox returns the agent sandbox name.
// It returns ErrSessionNotRunning when the agent has no sandbox.
func memorySandbox(cfg *model.AgentConfig) (string, error) {
	if cfg.Settings.SandboxName == "" {
		return "", ErrSessionNotRunning
	}
	return cfg.Settings.SandboxName, nil
}

// WriteMemoryFile writes a memory file to MemoryRoot/name in the agent sandbox.
// FsWrite creates parent directories, so nested names do not require mkdir.
func WriteMemoryFile(ctx context.Context, cfg *model.AgentConfig, name, data string) error {
	if err := ValidateMemoryName(name); err != nil {
		return err
	}
	sandbox, err := memorySandbox(cfg)
	if err != nil {
		return err
	}
	bx, err := sandboxClient()
	if err != nil {
		return err
	}
	return bx.FsWrite(ctx, sandbox, MemoryRoot+"/"+name, []byte(data))
}

// DeleteMemoryFile removes MemoryRoot/name from the agent sandbox.
// It is idempotent, like FsDelete.
func DeleteMemoryFile(ctx context.Context, cfg *model.AgentConfig, name string) error {
	if err := ValidateMemoryName(name); err != nil {
		return err
	}
	sandbox, err := memorySandbox(cfg)
	if err != nil {
		return err
	}
	bx, err := sandboxClient()
	if err != nil {
		return err
	}
	return bx.FsDelete(ctx, sandbox, MemoryRoot+"/"+name)
}

// ListMemoryFiles recursively scans MemoryRoot in the agent sandbox.
// It returns each visible .md file and its contents.
// A missing MemoryRoot is a normal empty state because the memory tool creates it only when necessary.
// In this state, the function returns (nil, nil).
// A file that disappears during the scan does not cause an error.
// All other read errors stop the listing because a partial scan can disable valid rows.
func ListMemoryFiles(ctx context.Context, cfg *model.AgentConfig) ([]MemoryFile, error) {
	sandbox, err := memorySandbox(cfg)
	if err != nil {
		return nil, err
	}
	bx, err := sandboxClient()
	if err != nil {
		return nil, err
	}

	type dir struct {
		abs   string
		rel   string
		depth int
	}
	queue := []dir{{abs: MemoryRoot, rel: "", depth: 0}}
	files := []MemoryFile{}

	for len(queue) > 0 {
		d := queue[0]
		queue = queue[1:]

		entries, err := bx.FsListDir(ctx, sandbox, d.abs)
		if err != nil {
			if d.rel == "" && errors.Is(err, ErrFileNotFound) {
				return nil, nil
			}
			return nil, err
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name, ".") || e.Name == "node_modules" {
				continue
			}
			rel := e.Name
			if d.rel != "" {
				rel = d.rel + "/" + e.Name
			}
			if e.IsDir {
				if d.depth+1 < maxMemoryDepth {
					queue = append(queue, dir{abs: e.Path, rel: rel, depth: d.depth + 1})
				}
				continue
			}
			if !strings.HasSuffix(e.Name, ".md") || e.Size > maxMemoryFileBytes {
				continue
			}
			// Do not return a truncated scan to the caller.
			// Sync disables each unseen row, so a partial list can disable many valid rows.
			if len(files) >= maxMemoryFiles {
				return nil, fmt.Errorf("memory list %s: more than %d memory files, refusing partial scan", cfg.ID, maxMemoryFiles)
			}
			data, err := bx.FsRead(ctx, sandbox, e.Path)
			if err != nil {
				if errors.Is(err, ErrFileNotFound) {
					continue // The file disappeared between the list and read. The next sync corrects the state.
				}
				return nil, err
			}
			files = append(files, MemoryFile{Name: rel, Data: string(data)})
		}
	}
	return files, nil
}
