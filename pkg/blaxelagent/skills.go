package blaxelagent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"regexp"
	"strings"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/s3"

	"github.com/google/uuid"
)

// shellSingleQuote puts single quotes around s and escapes each single quote in s. The result is one safe argument for bash -c.
func shellSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// pluginInstallTimeout limits one plugin installation or removal process in the sandbox.
const pluginInstallTimeout = 2 * time.Minute

// slugRe permits only plugin slug characters that are safe in a shell path.
// System slugs have fixed values. User-upload slugs are uuids.
var slugRe = regexp.MustCompile(`^[a-zA-Z0-9_-]+$`)

func validSlug(slug string) bool {
	return slug != "" && slugRe.MatchString(slug)
}

// installGenericPluginCmd installs a plugin and makes each contained skill available.
// Claude Code finds skills only one directory below /root/.claude/skills (skills/<name>/SKILL.md).
// Therefore, the command copies each SKILL.md parent directory to /root/.claude/skills/<name>.
//
// The command stages each plugin at /opt/plugins/<slug>. Removal uses this copy to list the skill directories that the plugin installed.
// Installation and removal use the same directory list. Before a reinstall, the command deletes skills from the previous staged copy.
// The previous and new copies can contain different skills. The command then replaces the staged copy.
//
// The command supports these zip structures. SKILL.md locations determine the structure, and the command does not require a fixed depth.
//   - skills/<name>/SKILL.md
//   - <wrapper>/skills/<name>/SKILL.md   (GitHub archive, arbitrary nesting)
//   - <name>/SKILL.md
//   - SKILL.md at the zip root           (bare single skill -> installed as <slug>)
//   - multiple SKILL.md (each in its own dir) -> each installed
//   - no SKILL.md anywhere               -> whole tree installed under <slug>
//
// If two plugins contain the same skill directory <name>, they share /root/.claude/skills/<name>. The last installation replaces the earlier installation.
// Removal of either plugin deletes the shared directory. The flat Claude discovery layout causes this conflict.
func installGenericPluginCmd(slug, zipPath, unpackDir string) string {
	stage := "/opt/plugins/" + slug
	dst := "/root/.claude/skills/" + slug
	return `set -e` +
		` && if [ -d ` + stage + ` ]; then` +
		` find ` + stage + ` -name SKILL.md -print0 | while IFS= read -r -d '' f; do` +
		` p="$(dirname "$f")";` +
		` if [ "$p" = ` + stage + ` ]; then rm -rf /root/.claude/skills/` + slug + `;` +
		` else rm -rf "/root/.claude/skills/$(basename "$p")"; fi;` +
		` done; fi` +
		` && rm -rf ` + unpackDir + ` && mkdir -p ` + unpackDir +
		` && unzip -q ` + zipPath + ` -d ` + unpackDir +
		` && rm -rf ` + stage + ` && mkdir -p /opt/plugins && mv ` + unpackDir + ` ` + stage +
		` && mkdir -p /root/.claude/skills` +
		` && FOUND=0` +
		` && while IFS= read -r -d '' f; do` +
		` FOUND=1; p="$(dirname "$f")";` +
		` if [ "$p" = ` + stage + ` ]; then` +
		` rm -rf ` + dst + ` && mkdir -p ` + dst + ` && cp -a "$p"/. ` + dst + `/;` +
		` else d="/root/.claude/skills/$(basename "$p")";` +
		` rm -rf "$d" && mkdir -p "$d" && cp -a "$p"/. "$d"/; fi;` +
		` done < <(find ` + stage + ` -name SKILL.md -print0)` +
		` && if [ "$FOUND" = 0 ]; then` +
		` rm -rf ` + dst + ` && mkdir -p ` + dst + ` && cp -a ` + stage + `/. ` + dst + `/; fi` +
		` && rm -f ` + zipPath
}

// removeGenericPluginCmd deletes the skill directories that the staged plugin at /opt/plugins/<slug> installed.
// Each SKILL.md parent directory identifies one skill directory. The command then deletes the staged directory.
// It lists directories in the same way as installGenericPluginCmd. Thus, it does not delete adjacent directories from other plugins.
func removeGenericPluginCmd(slug string) string {
	stage := "/opt/plugins/" + slug
	return `set -e` +
		` && if [ -d ` + stage + ` ]; then` +
		` find ` + stage + ` -name SKILL.md -print0 | while IFS= read -r -d '' f; do` +
		` p="$(dirname "$f")";` +
		` if [ "$p" = ` + stage + ` ]; then rm -rf /root/.claude/skills/` + slug + `;` +
		` else rm -rf "/root/.claude/skills/$(basename "$p")"; fi;` +
		` done; fi` +
		` && rm -rf /root/.claude/skills/` + slug +
		` && rm -rf ` + stage
}

// readS3Object loads a complete S3 object into memory.
func readS3Object(ctx context.Context, key string) ([]byte, error) {
	out, err := s3.GetObject(ctx, key)
	if err != nil {
		return nil, fmt.Errorf("get s3 object %q: %w", key, err)
	}
	defer out.Body.Close()
	return io.ReadAll(out.Body)
}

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
		"bash -c "+shellSingleQuote(cmd), nil, false, pluginInstallTimeout, ""); err != nil {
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

// InstallPlugin installs or reinstalls one plugin in the active agent sandbox.
// Each system or user-uploaded plugin is an S3 zip. SourceUrl contains its object key.
// The server gets the bytes, sends them to the sandbox, and extracts them.
// InstallPlugin returns ErrSessionNotRunning if the agent does not run.
func InstallPlugin(ctx context.Context, agentID uuid.UUID, plugin model.AgentSkill) error {
	if !validSlug(plugin.Slug) {
		return fmt.Errorf("invalid plugin slug %q", plugin.Slug)
	}
	if plugin.SourceUrl == "" {
		return fmt.Errorf("plugin %q has no source", plugin.Slug)
	}

	cfg := model.AgentConfig{}
	if err := database.DB.Where("id = ?", agentID).First(&cfg).Error; err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if cfg.Settings.SandboxName == "" {
		return ErrSessionNotRunning
	}
	sandbox := cfg.Settings.SandboxName
	procName := "skill-install-" + agentID.String()[:8]

	log.Printf("skills: install agent=%s slug=%q sandbox=%q key=%q",
		agentID, plugin.Slug, sandbox, plugin.SourceUrl)

	// Get the zip from S3 through the server, and send it to the sandbox.
	raw, err := readS3Object(ctx, plugin.SourceUrl)
	if err != nil {
		return err
	}
	return installPluginZip(ctx, sandbox, procName, plugin.Slug, raw)
}

// installPluginZip sends raw to the sandbox and runs the install command for slug.
func installPluginZip(ctx context.Context, sandbox, procName, slug string, raw []byte) error {
	bx, err := sandboxClient()
	if err != nil {
		return err
	}
	zipPath := "/tmp/" + slug + ".zip"
	unpackDir := "/tmp/" + slug + "-unpack"
	if err := bx.FsWriteBinary(ctx, sandbox, zipPath, raw); err != nil {
		return fmt.Errorf("upload skill zip: %w", err)
	}
	return runSandboxProcess(ctx, sandbox, procName, installGenericPluginCmd(slug, zipPath, unpackDir))
}

// RemovePlugin deletes one plugin's skills from the active agent sandbox.
// RemovePlugin returns ErrSessionNotRunning if the agent does not run.
func RemovePlugin(ctx context.Context, agentID uuid.UUID, slug string) error {
	if !validSlug(slug) {
		return fmt.Errorf("invalid plugin slug %q", slug)
	}

	cfg := model.AgentConfig{}
	if err := database.DB.Where("id = ?", agentID).First(&cfg).Error; err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if cfg.Settings.SandboxName == "" {
		return ErrSessionNotRunning
	}
	procName := "skill-remove-" + agentID.String()[:8]
	log.Printf("skills: remove agent=%s slug=%q sandbox=%q", agentID, slug, cfg.Settings.SandboxName)

	return runSandboxProcess(ctx, cfg.Settings.SandboxName, procName, removeGenericPluginCmd(slug))
}

// --- AgentContext (admin-authored) skill sync ---
//
// InstallPlugin/RemovePlugin above handle zip-archive plugins unpacked into
// the sandbox by a shell command. An AgentContext skill is simpler: one
// Content string, written directly as a SKILL.md file — no zip, no unpack,
// no shell command. See AgentContextSyncWorker (agentcontextsyncworker.go)
// for the queued, multi-agent path that calls SyncAgentContext below.

// ErrNotASkill means the AgentContext passed in isn't Type "skill". Only
// skills are synced into a sandbox's filesystem this way — a system_prompt
// AgentContext is applied to an agent some other way (see
// model.AgentConfig.GetAdditionalCoreInstructions), so it's not a bug to
// reject one here.
var ErrNotASkill = errors.New("agent context sync only supports type=skill")

// skillSandboxPath returns the SKILL.md path inside an agent's sandbox for the
// given skill slug — the layout Claude Code's skill loader expects (one
// folder per skill, named after its slug).
func skillSandboxPath(slug string) string {
	return "/root/.claude/skills/" + slug + "/SKILL.md"
}

// agentContextSandboxPath returns the SKILL.md path inside an agent's
// sandbox where an AgentContext's Content belongs.
func agentContextSandboxPath(actx model.AgentContext) string {
	return skillSandboxPath(actx.Slug)
}

// writeAgentContextSkillToSandbox writes actx.Content into agentConfigID's
// sandbox at agentContextSandboxPath. It's the one place that actually
// talks to Blaxel for this mechanism — everything above it is just "which
// agent context, which agent".
//
// It returns ErrSessionNotRunning when the agent has no sandbox running
// right now (e.g. it's stopped). That's an expected, non-fatal case: callers
// log it and move on rather than treating it as a real failure.
func writeAgentContextSkillToSandbox(ctx context.Context, actx model.AgentContext, agentConfigID uuid.UUID) error {
	cfg := model.AgentConfig{}
	if err := database.DB.Where("id = ?", agentConfigID).First(&cfg).Error; err != nil {
		return fmt.Errorf("load config: %w", err)
	}
	if cfg.Settings.SandboxName == "" {
		return ErrSessionNotRunning
	}

	bx, err := sandboxClient()
	if err != nil {
		return err
	}
	if err := bx.FsWrite(ctx, cfg.Settings.SandboxName, agentContextSandboxPath(actx), []byte(actx.Content)); err != nil {
		return err
	}
	if err := model.AddLoadedSkillSlug(database.DB, agentConfigID, actx.Slug); err != nil {
		return fmt.Errorf("record loaded skill slug: %w", err)
	}
	return nil
}

// SyncAgentContext writes one AgentContext into one agent's sandbox.
// Exported (unlike writeAgentContextSkillToSandbox) so a future single-agent
// "resync" action — e.g. a button in the admin UI — can call it directly
// without going through the queue.
func SyncAgentContext(ctx context.Context, agentContextID, agentConfigID uuid.UUID) error {
	actx := model.AgentContext{}
	if err := database.DB.Where("id = ?", agentContextID).First(&actx).Error; err != nil {
		return fmt.Errorf("load agent context: %w", err)
	}
	if actx.Type != model.AgentContextTypeSkill {
		return ErrNotASkill
	}
	return writeAgentContextSkillToSandbox(ctx, actx, agentConfigID)
}

// CleanupOrphanedSkills removes agentConfigID's sandbox skill files that are no
// longer attached (see model.AgentConfig.OrphanedSkillSlugs) and clears their
// LoadedSkillSlugs entries. Returns ErrSessionNotRunning if the sandbox isn't
// running — expected and non-fatal, like writeAgentContextSkillToSandbox.
func CleanupOrphanedSkills(ctx context.Context, agentConfigID uuid.UUID) error {
	/* 💂 Validation(s) */
	if ctx == nil {
		return errors.New("ctx is required | skills.go#CleanupOrphanedSkills")
	}
	if agentConfigID == uuid.Nil {
		return errors.New("agentConfigID is required | skills.go#CleanupOrphanedSkills")
	}

	cfg := model.AgentConfig{}
	if err := database.DB.Where("id = ?", agentConfigID).First(&cfg).Error; err != nil {
		return fmt.Errorf("load config | skills.go#CleanupOrphanedSkills: %w", err)
	}

	uniqOrphanedSlugs, err := cfg.OrphanedSkillSlugs(database.DB)
	if err != nil {
		return fmt.Errorf("compute orphaned skill slugs | skills.go#CleanupOrphanedSkills: %w", err)
	}
	if len(uniqOrphanedSlugs) == 0 {
		return nil
	}

	if cfg.Settings.SandboxName == "" {
		return ErrSessionNotRunning
	}

	bx, err := sandboxClient()
	if err != nil {
		return err
	}

	for _, slug := range uniqOrphanedSlugs {
		// slug goes straight into a sandbox path below — reject anything
		// empty or path-traversal-shaped before it gets there.
		if slug == "" || strings.Contains(slug, "/") || strings.Contains(slug, "..") {
			return fmt.Errorf("skip skill %q: invalid slug | skills.go#CleanupOrphanedSkills", slug)
		}
		if err := bx.FsDelete(ctx, cfg.Settings.SandboxName, skillSandboxPath(slug)); err != nil {
			return fmt.Errorf("remove skill %q from sandbox | skills.go#CleanupOrphanedSkills: %w", slug, err)
		}
		// Also remove the now-empty skills/<slug>/ dir. Idempotent, so a
		// no-op if it's already gone.
		skillDir := strings.TrimSuffix(skillSandboxPath(slug), "/SKILL.md")
		if err := bx.FsDelete(ctx, cfg.Settings.SandboxName, skillDir); err != nil {
			return fmt.Errorf("remove skill %q directory from sandbox | skills.go#CleanupOrphanedSkills: %w", slug, err)
		}
		if err := model.RemoveLoadedSkillSlug(database.DB, agentConfigID, slug); err != nil {
			return fmt.Errorf("clear loaded skill slug %q | skills.go#CleanupOrphanedSkills: %w", slug, err)
		}
	}
	return nil
}
