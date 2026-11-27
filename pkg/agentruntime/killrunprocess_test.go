package agentruntime

import (
	"context"
	"errors"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// KillRunProcess is what lets a caller establish that no sandbox process is
// still running before it frees an agent. Its contract is the whole point: the
// scheduler leaves a run in place when this cannot confirm a kill, so the
// difference between "gone" and "unknown" decides whether an orphaned process
// is ever cleaned up.

func TestKillRunProcessKillsRegardlessOfMessageStatus(t *testing.T) {
	// The scheduler calls this after RunOpencodeMessage has already finalized
	// the message as errored. StopRun cannot help there — it only looks for a
	// message still marked running — but the process is still alive.
	fixture := newStopFixture(t, "scratch-opencode-abc123")
	require.NoError(t, database.DB.Model(&model.AgentMessageLog{}).
		Where("id = ?", fixture.parentID).
		Update("status", model.OH_MSG_STATUS_ERRORED).Error)

	calls := stubStopKill(t, nil)

	require.NoError(t, KillRunProcess(context.Background(), database.DB, fixture.parentID))
	require.Equal(t, 1, *calls, "an errored message must still have its process killed")
}

func TestKillRunProcessTreatsAMissingProcessAsStopped(t *testing.T) {
	fixture := newStopFixture(t, "scratch-opencode-def456")
	stubStopKill(t, ErrProcessNotFound)

	// The caller asked whether anything is still running. Nothing is.
	require.NoError(t, KillRunProcess(context.Background(), database.DB, fixture.parentID))
}

func TestKillRunProcessReportsAnUnknownProcess(t *testing.T) {
	// No name recorded. Because the name is now written before the process
	// starts, this means opencode never started — but the caller is told so
	// explicitly rather than being handed a nil error it would read as
	// "confirmed stopped".
	fixture := newStopFixture(t, "")
	calls := stubStopKill(t, nil)

	err := KillRunProcess(context.Background(), database.DB, fixture.parentID)
	require.ErrorIs(t, err, ErrRunProcessUnknown)
	require.Zero(t, *calls, "nothing to kill without a process name")
}

func TestKillRunProcessPropagatesAFailedKill(t *testing.T) {
	// The case the scheduler must not mistake for success: the sandbox is
	// unreachable, so the process may well still be running.
	fixture := newStopFixture(t, "scratch-opencode-ghi789")
	boom := errors.New("sandbox unreachable")
	stubStopKill(t, boom)

	err := KillRunProcess(context.Background(), database.DB, fixture.parentID)
	require.ErrorIs(t, err, boom)
}

func TestKillRunProcessWithoutASandboxHasNothingToKill(t *testing.T) {
	cfg := model.AgentConfig{
		OrgId: uuid.New(), UserId: uuid.New(), Name: "no-sandbox",
		Status: model.OH_AGENT_STATUS_RUNNING,
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	parent := model.AgentMessageLog{
		OrgId: cfg.OrgId, UserId: cfg.UserId, AgentConfigId: cfg.ID,
		AgentConvoThreadId: uuid.New(),
		Role:               model.OH_MSG_ROLE_USER,
		Kind:               model.OH_MSG_KIND_USER_PROMPT,
		Content:            "work",
		Status:             model.OH_MSG_STATUS_ERRORED,
		RunnerProcName:     "scratch-opencode-jkl012",
	}
	require.NoError(t, database.DB.Create(&parent).Error)

	calls := stubStopKill(t, errors.New("should not be called"))

	// No sandbox means no process can be running in it.
	require.NoError(t, KillRunProcess(context.Background(), database.DB, parent.ID))
	require.Zero(t, *calls)
}
