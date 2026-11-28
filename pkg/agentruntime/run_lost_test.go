package agentruntime

import (
	"context"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
)

func runErrorRows(t *testing.T, parentID uuid.UUID) []model.AgentMessageLog {
	t.Helper()
	var rows []model.AgentMessageLog
	require.NoError(t, database.DB.
		Where("parent_user_message_id = ? AND role = ?", parentID, model.OH_MSG_ROLE_ERROR).
		Find(&rows).Error)
	return rows
}

// A sandbox that hits its memory limit under gVisor is killed and restarted as
// a whole. The log stream then simply ends, and sandboxd has forgotten the
// process. That must be recorded as a failed run, not a clean finish.
func TestFinalizeExit_ProcessLostAfterSandboxRestart(t *testing.T) {
	cfg := seedRunnerAgent(t, model.OH_AGENT_STATUS_RUNNING)
	thread := uuid.New()
	parent := seedClaimedPrompt(t, cfg, thread, `{}`)
	bx := newClientWithSandboxd(t, cfg.Settings.SandboxName)

	run := &agentRun{db: database.DB, cfg: &cfg, threadID: thread, parentID: parent.ID, procName: "scratch-pi-lost"}
	ok := run.finalizeExit(context.Background(), bx, nil)

	assert.False(t, ok, "a lost process is a failed run even with a clean stream end")
	rows := runErrorRows(t, parent.ID)
	require.Len(t, rows, 1)
	assert.Contains(t, rows[0].Content, "sandbox restarted")
}

func TestFinalizeExit_CompletedProcessIsSuccess(t *testing.T) {
	cfg := seedRunnerAgent(t, model.OH_AGENT_STATUS_RUNNING)
	thread := uuid.New()
	parent := seedClaimedPrompt(t, cfg, thread, `{}`)
	bx := newClientWithSandboxd(t, cfg.Settings.SandboxName)
	require.NoError(t, bx.ExecProcess(context.Background(), cfg.Settings.SandboxName, "scratch-pi-done", "exit 0", nil, 0, ""))
	waitDone(t, bx, cfg.Settings.SandboxName, "scratch-pi-done")

	run := &agentRun{db: database.DB, cfg: &cfg, threadID: thread, parentID: parent.ID, procName: "scratch-pi-done"}
	ok := run.finalizeExit(context.Background(), bx, nil)

	assert.True(t, ok)
	assert.Empty(t, runErrorRows(t, parent.ID))
}

// A run that an earlier version started with opencode can still be RUNNING
// when the server restarts on this version. Its output is not pi's, so the
// recovery ends it as failed instead of parsing it.
func TestRecoverAgentMessage_RunOfARemovedRunnerFails(t *testing.T) {
	cfg := seedRunnerAgent(t, model.OH_AGENT_STATUS_RUNNING)
	thread := uuid.New()
	parent := seedClaimedPrompt(t, cfg, thread, `{}`)
	require.NoError(t, database.DB.Model(&model.AgentMessageLog{}).
		Where("id = ?", parent.ID).Update("runner_proc_name", "scratch-opencode-deadbeef").Error)
	require.NoError(t, database.DB.Where("id = ?", parent.ID).First(&parent).Error)

	err := recoverAgentMessage(context.Background(), database.DB, parent)
	require.ErrorContains(t, err, "no longer exists")

	var got model.AgentMessageLog
	require.NoError(t, database.DB.Where("id = ?", parent.ID).First(&got).Error)
	assert.Equal(t, model.OH_MSG_STATUS_ERRORED, got.Status)
	assert.Contains(t, got.ErrorDetail, "send the message again")
	assert.Empty(t, runRows(t, parent.ID), "nothing from the old process is stored as a message")
}
