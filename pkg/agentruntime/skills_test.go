package agentruntime

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// skillTestBed is one agent whose sandbox is the real daemon in this process,
// with the skill roots moved to a temporary directory: roots[0] is where
// library skills are written, roots[1] stands for a directory pi also loads.
type skillTestBed struct {
	t     *testing.T
	bx    *SandboxClient
	cfg   model.AgentConfig
	roots []string
}

func newSkillTestBed(t *testing.T) *skillTestBed {
	t.Helper()
	return newSkillTestBedInOrg(t, uuid.New())
}

// newSkillTestBedInOrg adds an agent to an org. The skill roots are global, so
// each bed sets its own again before it reconciles.
func newSkillTestBedInOrg(t *testing.T, orgID uuid.UUID) *skillTestBed {
	t.Helper()
	base := t.TempDir()
	roots := []string{filepath.Join(base, "library"), filepath.Join(base, "own")}
	prev := sandboxSkillRoots
	sandboxSkillRoots = roots
	t.Cleanup(func() { sandboxSkillRoots = prev })

	sandbox := "skills-" + uuid.NewString()[:8]
	cfg := model.AgentConfig{
		Name:     "Skill agent " + sandbox,
		OrgId:    orgID,
		UserId:   uuid.New(),
		Settings: model.AgentSettings{SandboxName: sandbox},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	return &skillTestBed{t: t, bx: newClientWithSandboxd(t, sandbox), cfg: cfg, roots: roots}
}

func (b *skillTestBed) reconcile() SkillReconcileResult {
	b.t.Helper()
	sandboxSkillRoots = b.roots
	// Read again: LoadedSkillSlugs changes between calls.
	cfg := model.AgentConfig{}
	require.NoError(b.t, database.DB.Where("id = ?", b.cfg.ID).First(&cfg).Error)
	res, err := reconcileAgentSkills(context.Background(), b.bx, cfg)
	require.NoError(b.t, err)
	return res
}

// install writes a skill the way an agent would: straight into the sandbox.
func (b *skillTestBed) install(root, name, content string) string {
	b.t.Helper()
	dir := filepath.Join(root, name)
	require.NoError(b.t, os.MkdirAll(dir, 0o755))
	require.NoError(b.t, os.WriteFile(filepath.Join(dir, skillFileName), []byte(content), 0o644))
	return dir
}

// library returns the org's live skill entries.
func (b *skillTestBed) library() []model.AgentContext {
	b.t.Helper()
	var rows []model.AgentContext
	require.NoError(b.t, database.DB.Where("org_id = ?", b.cfg.OrgId).Order("slug ASC").Find(&rows).Error)
	return rows
}

func (b *skillTestBed) attachedIDs() []uuid.UUID {
	b.t.Helper()
	var ids []uuid.UUID
	require.NoError(b.t, database.DB.
		Model(&model.AgentContextToAgentConfig{}).
		Where("agent_config_id = ?", b.cfg.ID).
		Pluck("agent_context_id", &ids).Error)
	return ids
}

// addLibrarySkill creates a skill an admin wrote and attaches it to the agent.
func (b *skillTestBed) addLibrarySkill(name, content string) model.AgentContext {
	b.t.Helper()
	actx := model.AgentContext{OrgId: b.cfg.OrgId, Name: name, Content: content, Type: model.AgentContextTypeSkill}
	require.NoError(b.t, database.DB.Create(&actx).Error)
	require.NoError(b.t, database.DB.Create(&model.AgentContextToAgentConfig{AgentContextId: actx.ID, AgentConfigId: b.cfg.ID}).Error)
	return actx
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(raw)
}

func TestReconcileAgentSkills_AddsAnAgentInstalledSkillToTheLibrary(t *testing.T) {
	b := newSkillTestBed(t)
	content := "---\nname: Invoice Reader\ndescription: Reads invoices.\n---\nRead the invoice.\n"
	dir := b.install(b.roots[1], "invoice-reader", content)
	// Neither of these is an agent's own skill: one ships in the image, the
	// other is a folder without a SKILL.md.
	b.install(b.roots[0], "playwright-cli", "---\nname: playwright-cli\n---\n")
	require.NoError(t, os.MkdirAll(filepath.Join(b.roots[1], "notes"), 0o755))

	assert.Equal(t, SkillReconcileResult{Detected: 1}, b.reconcile())

	rows := b.library()
	require.Len(t, rows, 1)
	got := rows[0]
	assert.Equal(t, "Invoice Reader", got.Name)
	assert.Equal(t, "invoice-reader", got.Slug)
	assert.Equal(t, content, got.Content)
	assert.Equal(t, model.AgentContextTypeSkill, got.Type)
	assert.True(t, got.IsAgentOwned)
	assert.True(t, got.IsAdminManageableOnly)
	assert.Equal(t, dir, got.SourcePath)
	require.NotNil(t, got.SourceAgentConfigId)
	assert.Equal(t, b.cfg.ID, *got.SourceAgentConfigId)
	assert.Equal(t, b.cfg.UserId, got.OwnerId)
	assert.Equal(t, []uuid.UUID{got.ID}, b.attachedIDs())

	// A second pass finds nothing new and leaves the skill alone.
	assert.Equal(t, SkillReconcileResult{}, b.reconcile())
	assert.Len(t, b.library(), 1)
	assert.Equal(t, content, readFile(t, filepath.Join(dir, skillFileName)))
}

// An agent that checks out a plugin gets a tree like
// <root>/pstack/skills/<skill>/SKILL.md, with more files next to each SKILL.md.
func TestReconcileAgentSkills_FindsTheSkillsOfANestedPlugin(t *testing.T) {
	b := newSkillTestBed(t)
	plugin := filepath.Join(b.roots[1], "pstack")
	mode := b.install(filepath.Join(plugin, "skills"), "poteto-mode", "---\nname: poteto-mode\n---\n")
	how := b.install(filepath.Join(plugin, "skills"), "how", "---\nname: how\n---\n")
	deep := b.install(filepath.Join(plugin, "automations", "benny", "skills"), "triage", "---\nname: triage\n---\n")
	// Not skills: a file tree inside a skill, a hidden directory, dependencies.
	b.install(filepath.Join(mode, "playbooks"), "nested", "inside a skill")
	b.install(filepath.Join(plugin, ".git"), "hidden", "x")
	b.install(filepath.Join(plugin, "node_modules"), "dep", "x")
	require.NoError(t, os.WriteFile(filepath.Join(plugin, "README.md"), []byte("readme"), 0o644))

	assert.Equal(t, SkillReconcileResult{Detected: 3}, b.reconcile())
	var paths []string
	for _, row := range b.library() {
		paths = append(paths, row.SourcePath)
	}
	assert.ElementsMatch(t, []string{mode, how, deep}, paths)

	// Deleting one entry removes that skill's folder and leaves the plugin.
	rows := b.library()
	for i := range rows {
		if rows[i].SourcePath == how {
			require.NoError(t, database.DB.Delete(&rows[i]).Error)
		}
	}
	assert.Equal(t, SkillReconcileResult{}, b.reconcile())
	assert.NoDirExists(t, how)
	assert.DirExists(t, mode)
	assert.FileExists(t, filepath.Join(plugin, "README.md"))
	assert.Len(t, b.library(), 2)
}

func TestReconcileAgentSkills_AgentOwnedEntryFollowsTheSandbox(t *testing.T) {
	b := newSkillTestBed(t)
	dir := b.install(b.roots[1], "summarize", "first version")
	b.reconcile()

	// The agent edits its skill: the entry follows.
	b.install(b.roots[1], "summarize", "second version")
	assert.Equal(t, SkillReconcileResult{Updated: 1}, b.reconcile())
	rows := b.library()
	require.Len(t, rows, 1)
	assert.Equal(t, "second version", rows[0].Content)

	// The agent removes its skill: the entry goes, and so does its slug, so
	// that installing the skill again works.
	require.NoError(t, os.RemoveAll(dir))
	assert.Equal(t, SkillReconcileResult{Removed: 1}, b.reconcile())
	assert.Empty(t, b.library())
	assert.Empty(t, b.attachedIDs())

	b.install(b.roots[1], "summarize", "third version")
	assert.Equal(t, SkillReconcileResult{Detected: 1}, b.reconcile())
	rows = b.library()
	require.Len(t, rows, 1)
	assert.Equal(t, "summarize", rows[0].Slug)
}

func TestReconcileAgentSkills_LibrarySkillIsWrittenAndWinsOverTheSandbox(t *testing.T) {
	b := newSkillTestBed(t)
	actx := b.addLibrarySkill("Outreach", "library text")
	file := filepath.Join(b.roots[0], "outreach", skillFileName)

	assert.Equal(t, SkillReconcileResult{Written: 1}, b.reconcile())
	assert.Equal(t, "library text", readFile(t, file))

	// An agent cannot change a library skill: other agents get it too.
	require.NoError(t, os.WriteFile(file, []byte("changed by the agent"), 0o644))
	assert.Equal(t, SkillReconcileResult{Written: 1}, b.reconcile())
	assert.Equal(t, "library text", readFile(t, file))
	rows := b.library()
	require.Len(t, rows, 1)
	assert.Equal(t, "library text", rows[0].Content)
	assert.False(t, rows[0].IsAgentOwned)

	// Detached: the skill leaves the sandbox and is not taken for the agent's own.
	require.NoError(t, database.DB.
		Where("agent_context_id = ?", actx.ID).
		Delete(&model.AgentContextToAgentConfig{}).Error)
	assert.Equal(t, SkillReconcileResult{}, b.reconcile())
	assert.NoDirExists(t, filepath.Dir(file))
	assert.Len(t, b.library(), 1)
}

func TestReconcileAgentSkills_DeletingAnAgentOwnedEntryRemovesTheSkill(t *testing.T) {
	b := newSkillTestBed(t)
	dir := b.install(b.roots[1], "scraper", "scrape things")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "run.sh"), []byte("#!/bin/sh\n"), 0o755))
	b.reconcile()
	rows := b.library()
	require.Len(t, rows, 1)

	// What DeleteAgentContext does.
	require.NoError(t, database.DB.Delete(&rows[0]).Error)

	assert.Equal(t, SkillReconcileResult{}, b.reconcile())
	assert.NoDirExists(t, dir, "the whole skill goes, not only its SKILL.md")
	assert.Empty(t, b.library())
	var left int64
	require.NoError(t, database.DB.Unscoped().Model(&model.AgentContext{}).Where("org_id = ?", b.cfg.OrgId).Count(&left).Error)
	assert.Zero(t, left, "the deleted row is dropped, so its slug is free again")
	assert.Empty(t, b.attachedIDs())
}

func TestReconcileAgentSkills_AddedToTheLibraryTheEntryWins(t *testing.T) {
	b := newSkillTestBed(t)
	dir := b.install(b.roots[1], "triage", "by the agent")
	b.reconcile()
	rows := b.library()
	require.Len(t, rows, 1)

	// What PatchAgentContext does for {"is_agent_owned": false}, followed by an edit.
	require.NoError(t, database.DB.Model(&model.AgentContext{}).
		Where("id = ?", rows[0].ID).
		UpdateColumns(map[string]any{"is_agent_owned": false, "content": "by the admin"}).Error)

	// The skill stays in the directory the agent chose, with the library's text.
	assert.Equal(t, SkillReconcileResult{Written: 1}, b.reconcile())
	assert.Equal(t, "by the admin", readFile(t, filepath.Join(dir, skillFileName)))
	assert.NoDirExists(t, filepath.Join(b.roots[0], "triage"))

	// And it no longer goes away with the file.
	require.NoError(t, os.RemoveAll(dir))
	assert.Equal(t, SkillReconcileResult{Written: 1}, b.reconcile())
	assert.Equal(t, "by the admin", readFile(t, filepath.Join(dir, skillFileName)))
	assert.Len(t, b.library(), 1)
}

func TestReconcileAgentSkills_TakenSlugGetsTheAgentSuffix(t *testing.T) {
	b := newSkillTestBed(t)
	// A library skill of the same name that this agent does not have.
	other := model.AgentContext{OrgId: b.cfg.OrgId, Name: "Report", Content: "library report", Type: model.AgentContextTypeSkill}
	require.NoError(t, database.DB.Create(&other).Error)
	b.install(b.roots[1], "report", "agent report")

	assert.Equal(t, SkillReconcileResult{Detected: 1}, b.reconcile())
	rows := b.library()
	require.Len(t, rows, 2)
	assert.Equal(t, "report", rows[0].Slug)
	assert.Equal(t, "library report", rows[0].Content)
	assert.Equal(t, "report-"+b.cfg.ID.String()[:8], rows[1].Slug)
	assert.Equal(t, "agent report", rows[1].Content)
	assert.Equal(t, SkillReconcileResult{}, b.reconcile())
}

func TestReconcileAgentSkills_OnlyTheAgentsOwnOrg(t *testing.T) {
	b := newSkillTestBed(t)
	b.install(b.roots[1], "shared-name", "mine")
	// Another org has a skill with the slug; it must neither block nor change.
	foreign := model.AgentContext{OrgId: uuid.New(), Name: "shared-name", Content: "theirs", Type: model.AgentContextTypeSkill}
	require.NoError(t, database.DB.Create(&foreign).Error)

	b.reconcile()
	rows := b.library()
	require.Len(t, rows, 1)
	assert.Equal(t, "shared-name", rows[0].Slug)
	got := model.AgentContext{}
	require.NoError(t, database.DB.Where("id = ?", foreign.ID).First(&got).Error)
	assert.Equal(t, "theirs", got.Content)
}

// files returns the stored files of an entry, by path.
func (b *skillTestBed) files(actx model.AgentContext) map[string]model.AgentContextFile {
	b.t.Helper()
	var rows []model.AgentContextFile
	require.NoError(b.t, database.DB.Where("agent_context_id = ?", actx.ID).Find(&rows).Error)
	out := map[string]model.AgentContextFile{}
	for _, r := range rows {
		out[r.Path] = r
	}
	return out
}

func writeTestFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte(content), mode))
	require.NoError(t, os.Chmod(path, mode))
}

// A skill's folder holds more than SKILL.md. The library keeps all of it
// while the skill is the agent's, and writes all of it to another agent.
func TestReconcileAgentSkills_KeepsAndSharesTheWholeFolder(t *testing.T) {
	b := newSkillTestBed(t)
	dir := b.install(b.roots[1], "poteto-mode", "---\nname: poteto-mode\n---\nSee playbooks/.\n")
	writeTestFile(t, filepath.Join(dir, "worker.md"), "worker", 0o644)
	writeTestFile(t, filepath.Join(dir, "playbooks", "bug-fix.md"), "fix the bug", 0o644)
	writeTestFile(t, filepath.Join(dir, "scripts", "watch-pr", "watch-pr"), "#!/bin/sh\necho hi\n", 0o755)
	writeTestFile(t, filepath.Join(dir, "scripts", "empty.txt"), "", 0o644)
	// Left out: tool state and installed dependencies.
	writeTestFile(t, filepath.Join(dir, ".git", "HEAD"), "ref", 0o644)
	writeTestFile(t, filepath.Join(dir, "scripts", "node_modules", "dep", "index.js"), "x", 0o644)

	assert.Equal(t, SkillReconcileResult{Detected: 1}, b.reconcile())
	rows := b.library()
	require.Len(t, rows, 1)
	assert.Equal(t, 4, rows[0].FileCount)
	assert.False(t, rows[0].FilesTruncated)
	got := b.files(rows[0])
	require.Len(t, got, 4)
	assert.Equal(t, "fix the bug", string(got["playbooks/bug-fix.md"].Content))
	assert.Equal(t, "0755", got["scripts/watch-pr/watch-pr"].Mode)
	assert.Equal(t, "0644", got["worker.md"].Mode)
	assert.EqualValues(t, 0, got["scripts/empty.txt"].Size)
	assert.Equal(t, b.cfg.OrgId, got["worker.md"].OrgId)

	// Unchanged folder: nothing is read or stored again.
	assert.Equal(t, SkillReconcileResult{}, b.reconcile())

	// The agent changes one file, adds one, removes one: the entry follows.
	writeTestFile(t, filepath.Join(dir, "playbooks", "bug-fix.md"), "fix the bug properly", 0o644)
	writeTestFile(t, filepath.Join(dir, "playbooks", "feature.md"), "build it", 0o644)
	require.NoError(t, os.Remove(filepath.Join(dir, "worker.md")))
	assert.Equal(t, SkillReconcileResult{Updated: 1}, b.reconcile())
	rows = b.library()
	got = b.files(rows[0])
	require.Len(t, got, 4)
	assert.Equal(t, 4, rows[0].FileCount)
	assert.Equal(t, "fix the bug properly", string(got["playbooks/bug-fix.md"].Content))
	assert.Contains(t, got, "playbooks/feature.md")
	assert.NotContains(t, got, "worker.md")

	// An admin adds it to the library and attaches it to a second agent.
	require.NoError(t, database.DB.Model(&model.AgentContext{}).
		Where("id = ?", rows[0].ID).
		UpdateColumn("is_agent_owned", false).Error)
	second := newSkillTestBedInOrg(t, b.cfg.OrgId)
	require.NoError(t, database.DB.Create(&model.AgentContextToAgentConfig{AgentContextId: rows[0].ID, AgentConfigId: second.cfg.ID}).Error)

	assert.Equal(t, SkillReconcileResult{Written: 1}, second.reconcile())
	target := filepath.Join(second.roots[0], "poteto-mode")
	assert.Equal(t, "---\nname: poteto-mode\n---\nSee playbooks/.\n", readFile(t, filepath.Join(target, skillFileName)))
	assert.Equal(t, "fix the bug properly", readFile(t, filepath.Join(target, "playbooks", "bug-fix.md")))
	assert.Equal(t, "build it", readFile(t, filepath.Join(target, "playbooks", "feature.md")))
	assert.Equal(t, "", readFile(t, filepath.Join(target, "scripts", "empty.txt")))
	script := filepath.Join(target, "scripts", "watch-pr", "watch-pr")
	assert.Equal(t, "#!/bin/sh\necho hi\n", readFile(t, script))
	st, err := os.Stat(script)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o755), st.Mode().Perm(), "a script stays executable")
	assert.NoDirExists(t, filepath.Join(target, ".git"))
	assert.NoDirExists(t, filepath.Join(target, "scripts", "node_modules"))
	assert.Equal(t, SkillReconcileResult{}, second.reconcile())

	// A file that went missing there comes back; one the agent added stays.
	require.NoError(t, os.Remove(script))
	writeTestFile(t, filepath.Join(target, "notes.md"), "the agent's own", 0o644)
	assert.Equal(t, SkillReconcileResult{Written: 1}, second.reconcile())
	assert.FileExists(t, script)
	assert.FileExists(t, filepath.Join(target, "notes.md"))

	// The first agent no longer changes the library by changing its folder.
	writeTestFile(t, filepath.Join(dir, "playbooks", "bug-fix.md"), "tampered", 0o644)
	b.reconcile()
	assert.Equal(t, "fix the bug properly", string(b.files(rows[0])["playbooks/bug-fix.md"].Content))

	// Deleting the entry removes its files with it, in both sandboxes.
	// (DeleteAgentContext drops the file rows itself.)
	require.NoError(t, database.DB.Delete(&rows[0]).Error)
	second.reconcile()
	b.reconcile()
	assert.NoDirExists(t, target)
	assert.NoDirExists(t, dir)
}

func TestReconcileAgentSkills_AFolderBeyondTheLimitsIsMarked(t *testing.T) {
	b := newSkillTestBed(t)
	dir := b.install(b.roots[1], "heavy", "big skill")
	writeTestFile(t, filepath.Join(dir, "small.txt"), "ok", 0o644)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "model.bin"), make([]byte, maxSkillBundleFileBytes+1), 0o644))

	b.reconcile()
	rows := b.library()
	require.Len(t, rows, 1)
	assert.True(t, rows[0].FilesTruncated)
	assert.Equal(t, 1, rows[0].FileCount)
	assert.Contains(t, b.files(rows[0]), "small.txt")
}

// When the agent removes its skill, the stored files go with the entry.
func TestReconcileAgentSkills_RemovedSkillLeavesNoFiles(t *testing.T) {
	b := newSkillTestBed(t)
	dir := b.install(b.roots[1], "gone", "x")
	writeTestFile(t, filepath.Join(dir, "a.md"), "a", 0o644)
	b.reconcile()
	require.NoError(t, os.RemoveAll(dir))
	assert.Equal(t, SkillReconcileResult{Removed: 1}, b.reconcile())
	var left int64
	require.NoError(t, database.DB.Model(&model.AgentContextFile{}).Where("org_id = ?", b.cfg.OrgId).Count(&left).Error)
	assert.Zero(t, left)
}

func TestReconcileAgentSkills_SessionNotRunning(t *testing.T) {
	cfg := model.AgentConfig{Name: "Reconcile Skills - Session Not Running"}
	require.NoError(t, database.DB.Create(&cfg).Error)

	_, err := ReconcileAgentSkills(context.Background(), cfg.ID)
	assert.ErrorIs(t, err, ErrSessionNotRunning)

	_, err = ReconcileAgentSkills(context.Background(), uuid.New())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "load config")
}

func TestInSkillRoots(t *testing.T) {
	for dir, want := range map[string]bool{
		"/root/.claude/skills/outreach":      true,
		"/home/workspace/.pi/skills/x":       true,
		"/root/.claude/skills":               false,
		"/root/.claude/skills/a/b":           true,
		"/root/.claude/skillsx/a":            false,
		"/root/.claude/skills/../../etc":     false,
		"/root/.claude/skills/outreach/":     false,
		"/home/workspace":                    false,
		"":                                   false,
		"/root/.claude/skills/./../skills/x": false,
	} {
		assert.Equal(t, want, inSkillRoots(dir), dir)
	}
}

// The image's own skills must be in imageSkillNames, or every agent would
// report them as installed by itself.
func TestImageSkillNames_MatchTheImage(t *testing.T) {
	raw, err := os.ReadFile("../../infra/agent-base.Dockerfile")
	require.NoError(t, err)
	found := regexp.MustCompile(regexp.QuoteMeta(sandboxSkillsDir)+`/([A-Za-z0-9_-]+)`).FindAllSubmatch(raw, -1)
	require.NotEmpty(t, found)
	for _, m := range found {
		assert.True(t, imageSkillNames[string(m[1])], "skill %q of the image is missing from imageSkillNames", m[1])
	}
}
