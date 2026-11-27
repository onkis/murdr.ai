package agentruntime

import (
	"context"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSystemPluginsShipsEmpty locks the open-source default: no built-in plugin is
// installed on, or offered to, every agent.
func TestSystemPluginsShipsEmpty(t *testing.T) {
	assert.Empty(t, SystemPlugins())
	assert.Empty(t, MergedSkills(&model.AgentConfig{}))
}

func TestCleanupOrphanedSkills_RejectsNilCtx(t *testing.T) {
	err := CleanupOrphanedSkills(nil, uuid.New()) //nolint:staticcheck // deliberately testing the nil-ctx guard
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ctx is required")
}

func TestCleanupOrphanedSkills_RejectsNilAgentConfigID(t *testing.T) {
	err := CleanupOrphanedSkills(context.Background(), uuid.Nil)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "agentConfigID is required")
}

func TestCleanupOrphanedSkills_UnknownAgentConfigID(t *testing.T) {
	err := CleanupOrphanedSkills(context.Background(), uuid.New())
	require.Error(t, err)
	assert.Contains(t, err.Error(), "load config")
}

func TestCleanupOrphanedSkills_NoOrphans(t *testing.T) {
	cfg := model.AgentConfig{Name: "Cleanup Orphaned Skills - No Orphans"}
	require.NoError(t, database.DB.Create(&cfg).Error)

	// No LoadedSkillSlugs at all, so nothing to clean up — must return before
	// ever needing a sandbox.
	err := CleanupOrphanedSkills(context.Background(), cfg.ID)
	assert.NoError(t, err)
}

func TestCleanupOrphanedSkills_SessionNotRunning(t *testing.T) {
	cfg := model.AgentConfig{
		Name:             "Cleanup Orphaned Skills - Session Not Running",
		LoadedSkillSlugs: model.AgentSkillSlugSet{"never-attached-skill"},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)

	// "never-attached-skill" is orphaned (no bridge row), but Settings.SandboxName
	// is empty, so cleanup must stop there instead of calling the sandbox.
	err := CleanupOrphanedSkills(context.Background(), cfg.ID)
	assert.ErrorIs(t, err, ErrSessionNotRunning)
}
