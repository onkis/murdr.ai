package agentruntime

import (
	"context"
	"sync"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// recordKicks replaces ThreadRunnerKicker for one test and returns the kicked thread ids.
func recordKicks(t *testing.T) func() []uuid.UUID {
	t.Helper()
	var mu sync.Mutex
	var kicked []uuid.UUID
	original := ThreadRunnerKicker
	ThreadRunnerKicker = func(id uuid.UUID) {
		mu.Lock()
		defer mu.Unlock()
		kicked = append(kicked, id)
	}
	t.Cleanup(func() { ThreadRunnerKicker = original })
	return func() []uuid.UUID {
		mu.Lock()
		defer mu.Unlock()
		return append([]uuid.UUID(nil), kicked...)
	}
}

type runCall struct {
	agentID, threadID, parentID uuid.UUID
	prompt                      string
}

// stubRunOpencode records calls instead of running opencode.
func stubRunOpencode(t *testing.T) *[]runCall {
	t.Helper()
	calls := &[]runCall{}
	original := runOpencode
	runOpencode = func(_ context.Context, _ *gorm.DB, agentID, threadID, parentID uuid.UUID, prompt string, _ ...RunOption) error {
		*calls = append(*calls, runCall{agentID, threadID, parentID, prompt})
		return nil
	}
	t.Cleanup(func() { runOpencode = original })
	return calls
}

func seedRunnerAgent(t *testing.T, status int) model.AgentConfig {
	t.Helper()
	cfg := model.AgentConfig{
		OrgId: uuid.New(), UserId: uuid.New(), Name: "runner-" + uuid.NewString()[:6], Status: status,
		Settings: model.AgentSettings{SandboxName: "sb-" + uuid.NewString()[:8]},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	return cfg
}

func seedClaimedPrompt(t *testing.T, cfg model.AgentConfig, threadID uuid.UUID, meta string) model.AgentMessageLog {
	t.Helper()
	row := model.AgentMessageLog{
		OrgId: cfg.OrgId, UserId: cfg.UserId, AgentConfigId: cfg.ID, AgentConvoThreadId: threadID,
		Role: model.OH_MSG_ROLE_USER, Kind: model.OH_MSG_KIND_USER_PROMPT, Content: "hello",
		Status: model.OH_MSG_STATUS_RUNNING, SourceMetadata: datatypes.JSON(meta),
	}
	require.NoError(t, database.DB.Create(&row).Error)
	return row
}

func TestPromptSource(t *testing.T) {
	id := uuid.New()
	m := promptSource(datatypes.JSON(`{"source":"delegation_task","delegation_task_id":"` + id.String() + `"}`))
	assert.Equal(t, "delegation_task", m.Source)
	require.NotNil(t, m.TaskId)
	assert.Equal(t, id, *m.TaskId)
	assert.Equal(t, "", promptSource(datatypes.JSON(`{}`)).Source)
	assert.Equal(t, "", promptSource(nil).Source)
}

func TestRunOnePendingPrompt_PlainRunsOpencode(t *testing.T) {
	calls := stubRunOpencode(t)
	cfg := seedRunnerAgent(t, model.OH_AGENT_STATUS_RUNNING)
	thread := uuid.New()
	row := seedClaimedPrompt(t, cfg, thread, `{}`)

	runOnePendingPrompt(context.Background(), database.DB, thread, row.ID)
	require.Len(t, *calls, 1)
	assert.Equal(t, runCall{cfg.ID, thread, row.ID, "hello"}, (*calls)[0])
}

func TestRunOnePendingPrompt_NotRunningFailsRow(t *testing.T) {
	calls := stubRunOpencode(t)
	kicks := recordKicks(t)
	cfg := seedRunnerAgent(t, model.OH_AGENT_STATUS_TERMINATED)
	thread := uuid.New()
	row := seedClaimedPrompt(t, cfg, thread, `{}`)

	runOnePendingPrompt(context.Background(), database.DB, thread, row.ID)
	assert.Empty(t, *calls)
	var got model.AgentMessageLog
	require.NoError(t, database.DB.First(&got, "id = ?", row.ID).Error)
	assert.Equal(t, model.OH_MSG_STATUS_ERRORED, got.Status)
	assert.Contains(t, got.ErrorDetail, "isn't running")
	assert.Contains(t, kicks(), thread, "the thread's queue moves on")
}

func TestKickPendingThreads(t *testing.T) {
	kicks := recordKicks(t)
	cfg := seedRunnerAgent(t, model.OH_AGENT_STATUS_RUNNING)
	pendingThread, doneThread := uuid.New(), uuid.New()
	for _, r := range []struct {
		thread uuid.UUID
		status string
	}{{pendingThread, model.OH_MSG_STATUS_PENDING}, {doneThread, model.OH_MSG_STATUS_COMPLETED}} {
		row := model.AgentMessageLog{
			OrgId: cfg.OrgId, UserId: cfg.UserId, AgentConfigId: cfg.ID, AgentConvoThreadId: r.thread,
			Role: model.OH_MSG_ROLE_USER, Kind: model.OH_MSG_KIND_USER_PROMPT, Content: "q",
			Status: r.status,
		}
		require.NoError(t, database.DB.Create(&row).Error)
	}
	KickPendingThreads(database.DB)
	got := kicks()
	assert.Contains(t, got, pendingThread)
	assert.NotContains(t, got, doneThread)
}

// insertPromptRow inserts one user_prompt row for claim query tests.
func insertPromptRow(t *testing.T, threadID uuid.UUID, status string, createdAt time.Time) uuid.UUID {
	t.Helper()
	row := model.AgentMessageLog{
		OrgId:              uuid.New(),
		UserId:             uuid.New(),
		AgentConfigId:      uuid.New(),
		AgentConvoThreadId: threadID,
		Role:               model.OH_MSG_ROLE_USER,
		Kind:               model.OH_MSG_KIND_USER_PROMPT,
		Content:            "msg",
		Status:             status,
	}
	require.NoError(t, database.DB.Create(&row).Error)
	// CreatedAt uses autoCreateTime. Set the order explicitly so that the "oldest first" assertions do not depend on insertion time.
	require.NoError(t, database.DB.Model(&model.AgentMessageLog{}).
		Where("id = ?", row.ID).Update("created_at", createdAt).Error)
	return row.ID
}

// TestClaimNextPendingPrompt_OrderAndExclusivity checks the claim query.
// The query first claims the oldest PENDING row. It returns nothing while another row is RUNNING.
// Completion of the running row permits the next claim.
func TestClaimNextPendingPrompt_OrderAndExclusivity(t *testing.T) {
	threadID := uuid.New()
	base := time.Now().Add(-time.Hour)

	first := insertPromptRow(t, threadID, model.OH_MSG_STATUS_PENDING, base)
	second := insertPromptRow(t, threadID, model.OH_MSG_STATUS_PENDING, base.Add(time.Minute))

	got, ok := claimNextPendingPrompt(database.DB, threadID)
	require.True(t, ok)
	require.Equal(t, first, got)

	// No other row can be claimed while `first` is RUNNING.
	_, ok = claimNextPendingPrompt(database.DB, threadID)
	require.False(t, ok, "claim must refuse while a row is running")

	// Completion of the running row permits the next claim to get the second row.
	require.NoError(t, database.DB.Model(&model.AgentMessageLog{}).
		Where("id = ?", first).Update("status", model.OH_MSG_STATUS_COMPLETED).Error)
	got, ok = claimNextPendingPrompt(database.DB, threadID)
	require.True(t, ok)
	require.Equal(t, second, got)

	// The queue is empty.
	require.NoError(t, database.DB.Model(&model.AgentMessageLog{}).
		Where("id = ?", second).Update("status", model.OH_MSG_STATUS_COMPLETED).Error)
	_, ok = claimNextPendingPrompt(database.DB, threadID)
	require.False(t, ok)
}

// TestClaimNextPendingPrompt_ScopedToThread checks that a running row in one thread does not block claims in another thread.
func TestClaimNextPendingPrompt_ScopedToThread(t *testing.T) {
	threadA := uuid.New()
	threadB := uuid.New()
	base := time.Now().Add(-time.Hour)

	insertPromptRow(t, threadA, model.OH_MSG_STATUS_RUNNING, base)
	pendingB := insertPromptRow(t, threadB, model.OH_MSG_STATUS_PENDING, base)

	got, ok := claimNextPendingPrompt(database.DB, threadB)
	require.True(t, ok, "thread A's running row must not block thread B")
	require.Equal(t, pendingB, got)
}

// TestRecoverStuckRuns checks RUNNING user_prompt rows after a restart.
// A row without a stored process name cannot complete. RecoverStuckRuns immediately changes its status to ERRORED.
// A row with a process name uses the asynchronous recovery path.
// Here, the recovery goroutine fails because the agent configuration does not exist.
// The row changes to ERRORED with recovery details. Other statuses do not change.
func TestRecoverStuckRuns(t *testing.T) {
	threadID := uuid.New()
	base := time.Now().Add(-time.Hour)

	stuck := insertPromptRow(t, threadID, model.OH_MSG_STATUS_RUNNING, base)
	pending := insertPromptRow(t, threadID, model.OH_MSG_STATUS_PENDING, base.Add(time.Minute))
	done := insertPromptRow(t, threadID, model.OH_MSG_STATUS_COMPLETED, base.Add(2*time.Minute))

	recoverableThread := uuid.New()
	recoverable := insertPromptRow(t, recoverableThread, model.OH_MSG_STATUS_RUNNING, base)
	require.NoError(t, database.DB.Model(&model.AgentMessageLog{}).
		Where("id = ?", recoverable).Update("runner_proc_name", "scratch-opencode-deadbeef").Error)

	RecoverStuckRuns(database.DB)

	// Use a new destination for each query. GORM uses a populated primary key in the destination as an additional condition.
	var gotStuck model.AgentMessageLog
	require.NoError(t, database.DB.Where("id = ?", stuck).First(&gotStuck).Error)
	require.Equal(t, model.OH_MSG_STATUS_ERRORED, gotStuck.Status)
	require.Contains(t, gotStuck.ErrorDetail, "interrupted by server restart")
	require.NotNil(t, gotStuck.CompletedAt)

	var gotPending model.AgentMessageLog
	require.NoError(t, database.DB.Where("id = ?", pending).First(&gotPending).Error)
	require.Equal(t, model.OH_MSG_STATUS_PENDING, gotPending.Status, "pending rows untouched")

	var gotDone model.AgentMessageLog
	require.NoError(t, database.DB.Where("id = ?", done).First(&gotDone).Error)
	require.Equal(t, model.OH_MSG_STATUS_COMPLETED, gotDone.Status, "completed rows untouched")

	// The previously blocked queue accepts claims again.
	claimed, ok := claimNextPendingPrompt(database.DB, threadID)
	require.True(t, ok)
	require.Equal(t, pending, claimed)

	// The recoverable row does not get the "interrupted by server restart" detail.
	// Its goroutine fails because the agent configuration is missing. Then the goroutine completes with the recovery-specific detail.
	require.Eventually(t, func() bool {
		var got model.AgentMessageLog
		if database.DB.Where("id = ?", recoverable).First(&got).Error != nil {
			return false
		}
		return got.Status == model.OH_MSG_STATUS_ERRORED
	}, 5*time.Second, 50*time.Millisecond, "recovery goroutine should finalize the row")
	var gotRecoverable model.AgentMessageLog
	require.NoError(t, database.DB.Where("id = ?", recoverable).First(&gotRecoverable).Error)
	require.Contains(t, gotRecoverable.ErrorDetail, "recovery after restart failed")
	require.NotContains(t, gotRecoverable.ErrorDetail, "interrupted by server restart")
	require.NotNil(t, gotRecoverable.CompletedAt)
}

// TestRecoverOpencodeMessage_MissingConfigErrors checks the synchronous recovery path.
// A stuck row with a missing agent configuration must complete as ERRORED with recovery-specific details.
// Its thread must accept claims again after recovery.
func TestRecoverOpencodeMessage_MissingConfigErrors(t *testing.T) {
	threadID := uuid.New()
	base := time.Now().Add(-time.Hour)

	stuck := insertPromptRow(t, threadID, model.OH_MSG_STATUS_RUNNING, base)
	queued := insertPromptRow(t, threadID, model.OH_MSG_STATUS_PENDING, base.Add(time.Minute))
	require.NoError(t, database.DB.Model(&model.AgentMessageLog{}).
		Where("id = ?", stuck).Update("runner_proc_name", "scratch-opencode-deadbeef").Error)

	var parent model.AgentMessageLog
	require.NoError(t, database.DB.Where("id = ?", stuck).First(&parent).Error)

	err := recoverOpencodeMessage(t.Context(), database.DB, parent)
	require.Error(t, err, "missing agent config must surface as an error")

	var got model.AgentMessageLog
	require.NoError(t, database.DB.Where("id = ?", stuck).First(&got).Error)
	require.Equal(t, model.OH_MSG_STATUS_ERRORED, got.Status)
	require.Contains(t, got.ErrorDetail, "recovery after restart failed")
	require.NotNil(t, got.CompletedAt)

	// The thread queue accepts claims again.
	claimed, ok := claimNextPendingPrompt(database.DB, threadID)
	require.True(t, ok)
	require.Equal(t, queued, claimed)
}
