package agentruntime

import (
	"context"
	"encoding/json"
	"strings"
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

type delegationFixture struct {
	orgId      uuid.UUID
	group      *model.AgentWorkingGroup
	lead       model.AgentConfig
	spec       model.AgentConfig
	leadThread model.AgentConvoThread
}

func newDelegationFixture(t *testing.T) delegationFixture {
	t.Helper()
	orgId := uuid.New()
	mk := func(name string) model.AgentConfig {
		cfg := model.AgentConfig{OrgId: orgId, UserId: uuid.New(), Name: name, Status: model.OH_AGENT_STATUS_RUNNING,
			Settings: model.AgentSettings{SandboxName: "sb-" + uuid.NewString()[:8]}}
		require.NoError(t, database.DB.Create(&cfg).Error)
		return cfg
	}
	lead, spec := mk("Lead Agent"), mk("Scout Agent")
	require.NoError(t, model.SetAgentRole(database.DB, orgId, spec.ID, "Researcher", ""))
	g, err := model.CreateWorkingGroup(database.DB, orgId, uuid.New(), "Deleg Group "+uuid.NewString()[:6], "")
	require.NoError(t, err)
	on := true
	for _, x := range []struct {
		id   uuid.UUID
		role string
	}{{lead.ID, model.WorkingGroupRoleLead}, {spec.ID, model.WorkingGroupRoleSpecialist}} {
		m, err := model.AddWorkingGroupMember(database.DB, orgId, g.ID, x.id, x.role)
		require.NoError(t, err)
		_, err = model.UpdateWorkingGroupMember(database.DB, orgId, g.ID, m.ID, nil, &on)
		require.NoError(t, err)
	}
	thread := model.AgentConvoThread{AgentConfigId: lead.ID, Title: "lead convo"}
	require.NoError(t, database.DB.Create(&thread).Error)
	return delegationFixture{orgId, g, lead, spec, thread}
}

func (f delegationFixture) req(agent, task string) DelegationRequest {
	return DelegationRequest{LeadAgentId: f.lead.ID, ThreadId: f.leadThread.ID, Agent: agent, Task: task}
}

func delegationStatus(t *testing.T, err error) int {
	t.Helper()
	var de *DelegationError
	require.ErrorAs(t, err, &de)
	return de.Status
}

func TestCreateDelegation_SuccessAndPairReuse(t *testing.T) {
	kicks := recordKicks(t)
	f := newDelegationFixture(t)

	got, err := CreateDelegation(context.Background(), database.DB, f.req("scout agent", "Compare three vector databases"))
	require.NoError(t, err)
	assert.Equal(t, "queued", got.Status)
	assert.Equal(t, "Scout Agent", got.Specialist.Name)
	assert.Equal(t, "Researcher", got.Specialist.RoleName)

	var thread model.AgentConvoThread
	require.NoError(t, database.DB.First(&thread, "id = ?", got.SpecialistThreadId).Error)
	assert.Equal(t, f.spec.ID, thread.AgentConfigId)
	assert.True(t, strings.HasPrefix(thread.Title, "Task from Lead Agent: Compare three"))

	var task model.AgentDelegationTask
	require.NoError(t, database.DB.First(&task, "id = ?", got.TaskId).Error)
	require.NotNil(t, task.SpecialistMessageId)
	var prompt model.AgentMessageLog
	require.NoError(t, database.DB.First(&prompt, "id = ?", *task.SpecialistMessageId).Error)
	assert.Equal(t, model.OH_MSG_STATUS_PENDING, prompt.Status)
	assert.Equal(t, thread.ID, prompt.AgentConvoThreadId)
	assert.Contains(t, prompt.Content, "<task>\nCompare three vector databases\n</task>")
	assert.Contains(t, prompt.Content, "delegated by Lead Agent")
	meta := map[string]any{}
	require.NoError(t, json.Unmarshal(prompt.SourceMetadata, &meta))
	assert.Equal(t, "delegation_task", meta["source"])
	assert.Equal(t, "Lead Agent", meta["lead_agent_name"])
	assert.Contains(t, kicks(), thread.ID)

	// By role name, and the pair thread is reused.
	again, err := CreateDelegation(context.Background(), database.DB, f.req("Researcher", "Add 50 more"))
	require.NoError(t, err)
	assert.Equal(t, got.SpecialistThreadId, again.SpecialistThreadId)
}

func TestCreateDelegation_Rejections(t *testing.T) {
	f := newDelegationFixture(t)
	ctx := context.Background()

	_, err := CreateDelegation(ctx, database.DB, DelegationRequest{LeadAgentId: f.spec.ID, ThreadId: f.leadThread.ID, Agent: "Lead Agent", Task: "x"})
	assert.Equal(t, 403, delegationStatus(t, err), "a specialist can't delegate")

	other := model.AgentConvoThread{AgentConfigId: f.spec.ID, Title: "not yours"}
	require.NoError(t, database.DB.Create(&other).Error)
	_, err = CreateDelegation(ctx, database.DB, DelegationRequest{LeadAgentId: f.lead.ID, ThreadId: other.ID, Agent: "Scout Agent", Task: "x"})
	assert.Equal(t, 400, delegationStatus(t, err), "foreign thread")

	_, err = CreateDelegation(ctx, database.DB, f.req("Nobody", "x"))
	assert.Equal(t, 404, delegationStatus(t, err))
	assert.Contains(t, err.Error(), "Scout Agent (Researcher)", "lists who is available")

	_, err = CreateDelegation(ctx, database.DB, f.req("Lead Agent", "x"))
	assert.Equal(t, 404, delegationStatus(t, err), "the lead isn't a delegation target")

	_, err = CreateDelegation(ctx, database.DB, f.req("Scout Agent", "   "))
	assert.Equal(t, 400, delegationStatus(t, err))
	_, err = CreateDelegation(ctx, database.DB, f.req("Scout Agent", strings.Repeat("a", model.DelegationTaskMaxLen+1)))
	assert.Equal(t, 400, delegationStatus(t, err))

	require.NoError(t, database.DB.Table("agent_configs").Where("id = ?", f.spec.ID).Update("status", model.OH_AGENT_STATUS_TERMINATED).Error)
	_, err = CreateDelegation(ctx, database.DB, f.req("Scout Agent", "x"))
	assert.Equal(t, 409, delegationStatus(t, err))
	assert.Contains(t, err.Error(), "isn't running")

	var n int64
	database.DB.Model(&model.AgentDelegationTask{}).Where("lead_thread_id IN ?", []uuid.UUID{f.leadThread.ID, other.ID}).Count(&n)
	assert.Zero(t, n, "no rejected call created a task")
}

func TestCreateDelegation_InactiveLeadAndCaps(t *testing.T) {
	f := newDelegationFixture(t)
	ctx := context.Background()
	for i := 0; i < model.DelegationInFlightCap; i++ {
		_, err := CreateDelegation(ctx, database.DB, f.req("Scout Agent", "task"))
		require.NoError(t, err)
	}
	_, err := CreateDelegation(ctx, database.DB, f.req("Scout Agent", "one too many"))
	assert.Equal(t, 429, delegationStatus(t, err))

	ms, err := model.GetWorkingGroupForAgent(database.DB, f.lead.ID)
	require.NoError(t, err)
	off := false
	_, err = model.UpdateWorkingGroupMember(database.DB, f.orgId, f.group.ID, ms.Member.ID, nil, &off)
	require.NoError(t, err)
	_, err = CreateDelegation(ctx, database.DB, f.req("Scout Agent", "x"))
	assert.Equal(t, 403, delegationStatus(t, err))
}

// runSpecialist simulates the specialist run for a created task: the prompt
// row reaches finalStatus and gets the given child rows.
func runSpecialist(t *testing.T, taskId uuid.UUID, finalStatus string, errorDetail string, children ...model.AgentMessageLog) (model.AgentDelegationTask, model.AgentMessageLog) {
	t.Helper()
	var task model.AgentDelegationTask
	require.NoError(t, database.DB.First(&task, "id = ?", taskId).Error)
	var prompt model.AgentMessageLog
	require.NoError(t, database.DB.First(&prompt, "id = ?", *task.SpecialistMessageId).Error)
	for _, c := range children {
		c.OrgId, c.UserId, c.AgentConfigId, c.AgentConvoThreadId = prompt.OrgId, prompt.UserId, prompt.AgentConfigId, prompt.AgentConvoThreadId
		c.ParentUserMessageID = &prompt.ID
		require.NoError(t, database.DB.Create(&c).Error)
	}
	require.NoError(t, database.DB.Model(&model.AgentMessageLog{}).Where("id = ?", prompt.ID).
		Updates(map[string]any{"status": finalStatus, "error_detail": errorDetail}).Error)
	return task, prompt
}

func leadResultRows(t *testing.T, leadThread uuid.UUID) []model.AgentMessageLog {
	t.Helper()
	var rows []model.AgentMessageLog
	require.NoError(t, database.DB.Where("agent_convo_thread_id = ? AND source_metadata->>'source' = ?", leadThread, "delegation_result").
		Order("created_at ASC").Find(&rows).Error)
	return rows
}

func TestCompleteDelegation_Completed(t *testing.T) {
	kicks := recordKicks(t)
	f := newDelegationFixture(t)
	created, err := CreateDelegation(context.Background(), database.DB, f.req("Scout Agent", "Build the list"))
	require.NoError(t, err)
	_, prompt := runSpecialist(t, created.TaskId, model.OH_MSG_STATUS_COMPLETED, "",
		model.AgentMessageLog{Role: model.OH_MSG_ROLE_ASSISTANT, Kind: model.OH_MSG_KIND_ASSISTANT_TEXT, Content: "working…"},
		model.AgentMessageLog{Role: model.OH_MSG_ROLE_ASSISTANT, Kind: model.OH_MSG_KIND_ASSISTANT_TEXT, Content: "Done: comparison table has 12 sources.", Payload: datatypes.JSON(`{}`)},
		model.AgentMessageLog{Role: model.OH_MSG_ROLE_ASSISTANT, Kind: model.OH_MSG_KIND_ASSISTANT_TEXT, Content: "subagent chatter", Payload: datatypes.JSON(`{"subagent":true}`)},
	)
	onRunFinished(context.Background(), database.DB, prompt.AgentConvoThreadId, prompt.ID)

	var task model.AgentDelegationTask
	require.NoError(t, database.DB.First(&task, "id = ?", created.TaskId).Error)
	assert.Equal(t, model.DelegationStatusCompleted, task.Status)
	assert.Equal(t, "Done: comparison table has 12 sources.", task.Result)

	rows := leadResultRows(t, f.leadThread.ID)
	require.Len(t, rows, 1)
	assert.Equal(t, model.OH_MSG_STATUS_PENDING, rows[0].Status)
	assert.Equal(t, f.lead.ID, rows[0].AgentConfigId)
	assert.Contains(t, rows[0].Content, "[Delegation result] Scout Agent (Researcher) finished task")
	assert.Contains(t, rows[0].Content, "12 sources")
	assert.Contains(t, rows[0].Content, "?thread="+prompt.AgentConvoThreadId.String())
	require.NotNil(t, task.ResultMessageId)
	assert.Equal(t, rows[0].ID, *task.ResultMessageId)
	assert.Contains(t, kicks(), f.leadThread.ID)
	assert.Contains(t, kicks(), prompt.AgentConvoThreadId, "the finished thread's queue is kicked too")

	onRunFinished(context.Background(), database.DB, prompt.AgentConvoThreadId, prompt.ID)
	assert.Len(t, leadResultRows(t, f.leadThread.ID), 1, "a second hook call posts nothing")
}

func TestCompleteDelegation_ErrorChildMeansFailed(t *testing.T) {
	f := newDelegationFixture(t)
	created, err := CreateDelegation(context.Background(), database.DB, f.req("Scout Agent", "x"))
	require.NoError(t, err)
	_, prompt := runSpecialist(t, created.TaskId, model.OH_MSG_STATUS_COMPLETED, "",
		model.AgentMessageLog{Role: model.OH_MSG_ROLE_ERROR, Kind: model.OH_MSG_KIND_ERROR, Status: model.OH_MSG_STATUS_ERRORED,
			Content: "Agent error: credit limit exceeded (APIError, HTTP 402)"})
	onRunFinished(context.Background(), database.DB, prompt.AgentConvoThreadId, prompt.ID)

	var task model.AgentDelegationTask
	require.NoError(t, database.DB.First(&task, "id = ?", created.TaskId).Error)
	assert.Equal(t, model.DelegationStatusFailed, task.Status)
	assert.Contains(t, task.Error, "credit limit exceeded")
	rows := leadResultRows(t, f.leadThread.ID)
	require.Len(t, rows, 1)
	assert.Contains(t, rows[0].Content, "failed task")
	assert.Contains(t, rows[0].Content, "Error: Agent error: credit limit exceeded")
}

func TestCompleteDelegation_ErroredCancelledAndCap(t *testing.T) {
	f := newDelegationFixture(t)
	ctx := context.Background()

	a, _ := CreateDelegation(ctx, database.DB, f.req("Scout Agent", "a"))
	_, pa := runSpecialist(t, a.TaskId, model.OH_MSG_STATUS_ERRORED, "process exited 1")
	onRunFinished(ctx, database.DB, pa.AgentConvoThreadId, pa.ID)
	var ta model.AgentDelegationTask
	require.NoError(t, database.DB.First(&ta, "id = ?", a.TaskId).Error)
	assert.Equal(t, model.DelegationStatusFailed, ta.Status)
	assert.Equal(t, "process exited 1", ta.Error)

	b, _ := CreateDelegation(ctx, database.DB, f.req("Scout Agent", "b"))
	_, pb := runSpecialist(t, b.TaskId, model.OH_MSG_STATUS_CANCELLED, "")
	onRunFinished(ctx, database.DB, pb.AgentConvoThreadId, pb.ID)
	var tb model.AgentDelegationTask
	require.NoError(t, database.DB.First(&tb, "id = ?", b.TaskId).Error)
	assert.Equal(t, model.DelegationStatusCancelled, tb.Status)

	c, _ := CreateDelegation(ctx, database.DB, f.req("Scout Agent", "c"))
	_, pc := runSpecialist(t, c.TaskId, model.OH_MSG_STATUS_COMPLETED, "",
		model.AgentMessageLog{Role: model.OH_MSG_ROLE_ASSISTANT, Kind: model.OH_MSG_KIND_ASSISTANT_TEXT, Content: strings.Repeat("é", model.DelegationResultMaxLen+100)})
	onRunFinished(ctx, database.DB, pc.AgentConvoThreadId, pc.ID)
	var tc model.AgentDelegationTask
	require.NoError(t, database.DB.First(&tc, "id = ?", c.TaskId).Error)
	assert.LessOrEqual(t, len([]rune(tc.Result)), model.DelegationResultMaxLen)

	// A plain (non-delegation) prompt finishing does nothing but kick.
	plain := seedClaimedPrompt(t, f.lead, f.leadThread.ID, `{}`)
	before := len(leadResultRows(t, f.leadThread.ID))
	onRunFinished(ctx, database.DB, f.leadThread.ID, plain.ID)
	assert.Len(t, leadResultRows(t, f.leadThread.ID), before)
}

func TestRunOnePendingPrompt_DelegationMarksRunning(t *testing.T) {
	calls := stubRunOpencode(t)
	f := newDelegationFixture(t)
	created, err := CreateDelegation(context.Background(), database.DB, f.req("Scout Agent", "x"))
	require.NoError(t, err)
	claimed, ok := claimNextPendingPrompt(database.DB, created.SpecialistThreadId)
	require.True(t, ok)

	runOnePendingPrompt(context.Background(), database.DB, created.SpecialistThreadId, claimed)
	require.Len(t, *calls, 1)
	assert.Equal(t, f.spec.ID, (*calls)[0].agentID)
	var task model.AgentDelegationTask
	require.NoError(t, database.DB.First(&task, "id = ?", created.TaskId).Error)
	assert.Equal(t, model.DelegationStatusRunning, task.Status)
}

func TestRunOnePendingPrompt_DelegationSpecialistNotRunnable(t *testing.T) {
	calls := stubRunOpencode(t)
	f := newDelegationFixture(t)
	created, err := CreateDelegation(context.Background(), database.DB, f.req("Scout Agent", "x"))
	require.NoError(t, err)
	require.NoError(t, database.DB.Table("agent_configs").Where("id = ?", f.spec.ID).Update("status", model.OH_AGENT_STATUS_TERMINATED).Error)
	claimed, ok := claimNextPendingPrompt(database.DB, created.SpecialistThreadId)
	require.True(t, ok)

	runOnePendingPrompt(context.Background(), database.DB, created.SpecialistThreadId, claimed)
	assert.Empty(t, *calls)
	var task model.AgentDelegationTask
	require.NoError(t, database.DB.First(&task, "id = ?", created.TaskId).Error)
	assert.Equal(t, model.DelegationStatusFailed, task.Status)
	assert.Contains(t, task.Error, "isn't running")
	assert.Len(t, leadResultRows(t, f.leadThread.ID), 1)
}

func TestSweepTimedOutDelegations(t *testing.T) {
	f := newDelegationFixture(t)
	ctx := context.Background()
	var stopped []uuid.UUID
	original := stopDelegatedRun
	stopDelegatedRun = func(_ context.Context, _ *gorm.DB, threadID, _ uuid.UUID) error {
		stopped = append(stopped, threadID)
		return nil
	}
	t.Cleanup(func() { stopDelegatedRun = original })

	queued, err := CreateDelegation(ctx, database.DB, f.req("Scout Agent", "queued one"))
	require.NoError(t, err)
	old := time.Now().Add(-50 * time.Minute)
	require.NoError(t, database.DB.Model(&model.AgentDelegationTask{}).Where("id = ?", queued.TaskId).Update("created_at", old).Error)

	SweepTimedOutDelegations(ctx, database.DB, time.Now())

	var task model.AgentDelegationTask
	require.NoError(t, database.DB.First(&task, "id = ?", queued.TaskId).Error)
	assert.Equal(t, model.DelegationStatusTimedOut, task.Status)
	var prompt model.AgentMessageLog
	require.NoError(t, database.DB.First(&prompt, "id = ?", *task.SpecialistMessageId).Error)
	assert.Equal(t, model.OH_MSG_STATUS_CANCELLED, prompt.Status, "the never-started prompt won't run later")
	assert.Empty(t, stopped, "nothing was running")
	rows := leadResultRows(t, f.leadThread.ID)
	require.Len(t, rows, 1)
	assert.Contains(t, rows[0].Content, "timed out on task")

	// A running one is stopped; a second sweep changes nothing.
	running, err := CreateDelegation(ctx, database.DB, f.req("Scout Agent", "running one"))
	require.NoError(t, err)
	claimed, ok := claimNextPendingPrompt(database.DB, running.SpecialistThreadId)
	require.True(t, ok)
	require.NoError(t, model.MarkDelegationRunning(database.DB, running.TaskId))
	require.NoError(t, database.DB.Model(&model.AgentDelegationTask{}).Where("id = ?", running.TaskId).Update("created_at", old).Error)
	SweepTimedOutDelegations(ctx, database.DB, time.Now())
	assert.Equal(t, []uuid.UUID{running.SpecialistThreadId}, stopped)
	_ = claimed

	SweepTimedOutDelegations(ctx, database.DB, time.Now())
	assert.Len(t, leadResultRows(t, f.leadThread.ID), 2)
}
