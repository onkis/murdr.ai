package agentscheduler_test

import (
	"context"
	"encoding/binary"
	"os"
	"strconv"
	"testing"
	"time"

	"tiga-bot/pkg/agentscheduler"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"
	"tiga-bot/pkg/testhelper"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm/clause"
)

func TestMain(m *testing.M) {
	testhelper.InitializeTestDatabase()
	os.Exit(m.Run())
}

func scheduledTaskTestSchedule() model.AgentTaskSchedule {
	return model.AgentTaskSchedule{
		Frequency: model.AgentScheduleFrequencyDaily,
		Interval:  1,
		Timezone:  "UTC",
		StartsAt:  time.Date(2025, 1, 1, 9, 0, 0, 0, time.UTC),
		EndType:   model.AgentScheduleEndNever,
	}
}

func seedSchedulerAgent(t *testing.T, orgID, userID uuid.UUID, status int, sandboxName string) model.AgentConfig {
	t.Helper()
	cfg := model.AgentConfig{
		OrgId:  orgID,
		UserId: userID,
		Name:   "scheduler-agent",
		Status: status,
		Settings: model.AgentSettings{
			Runner:      "opencode",
			Model:       "openai/gpt-5.5",
			SandboxName: sandboxName,
		},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	return cfg
}

func seedSchedulerTask(t *testing.T, cfg model.AgentConfig, enabled bool, nextRunAt time.Time) model.AgentScheduledTask {
	t.Helper()
	task := model.AgentScheduledTask{
		OrgId:         cfg.OrgId,
		UserId:        cfg.UserId,
		AgentConfigId: cfg.ID,
		Name:          "Daily scan",
		Prompt:        "Research today's accounts.",
		Enabled:       enabled,
		Schedule:      scheduledTaskTestSchedule(),
		NextRunAt:     nextRunAt,
		CreatedAt:     time.Date(2025, 1, 1, 14, 0, 0, 0, time.UTC),
	}
	require.NoError(t, database.DB.Create(&task).Error)
	return task
}

func TestEnqueueDueRunsClaimsOnceAndAdvancesNextRun(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	user := setup.Users[0]
	now := time.Date(2025, 1, 10, 17, 0, 0, 0, time.UTC)
	cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox")
	task := seedSchedulerTask(t, cfg, true, now.Add(-1*time.Hour))

	count, err := agentscheduler.EnqueueDueRuns(ctx, database.DB, now)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	var run model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("agent_scheduled_task_id = ?", task.ID).First(&run).Error)
	require.Equal(t, model.AgentScheduledTaskRunTriggerScheduled, run.Trigger)
	require.Equal(t, model.AgentScheduledTaskRunStatusQueued, run.Status)
	require.True(t, run.ScheduledFor.Equal(task.NextRunAt))
	require.NotNil(t, run.JobId)

	var job model.Job
	require.NoError(t, database.DB.Where("id = ?", *run.JobId).First(&job).Error)
	require.Equal(t, queue.AGENT_SCHEDULED_TASK_RUN, job.Channel)

	var updated model.AgentScheduledTask
	require.NoError(t, database.DB.Where("id = ?", task.ID).First(&updated).Error)
	require.True(t, updated.NextRunAt.After(now))

	count, err = agentscheduler.EnqueueDueRuns(ctx, database.DB, now)
	require.NoError(t, err)
	require.Equal(t, 0, count, "an active queued run should block duplicate enqueue")
}

func TestEnqueueDueRunsLeavesFinalOccurrenceEnabledUntilWorkerAcceptsIt(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	now := time.Date(2025, 1, 10, 17, 0, 0, 0, time.UTC)
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-once")

	once := seedSchedulerTask(t, cfg, true, now.Add(-time.Minute))
	once.Schedule = model.AgentTaskSchedule{
		Frequency: model.AgentScheduleFrequencyOnce,
		Interval:  1,
		Timezone:  "UTC",
		StartsAt:  once.NextRunAt,
		EndType:   model.AgentScheduleEndNever,
	}
	require.NoError(t, database.DB.Save(&once).Error)

	count, err := agentscheduler.EnqueueDueRuns(ctx, database.DB, now)
	require.NoError(t, err)
	require.Equal(t, 1, count)

	var updated model.AgentScheduledTask
	require.NoError(t, database.DB.Where("id = ?", once.ID).First(&updated).Error)
	require.True(t, updated.Enabled)
	require.True(t, updated.NextRunAt.IsZero())
	require.Equal(t, 1, updated.OccurrenceCount)

	var run model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("agent_scheduled_task_id = ?", once.ID).First(&run).Error)
	cfg.Status = model.OH_AGENT_STATUS_DEACTIVATED
	require.NoError(t, database.DB.Save(&cfg).Error)

	require.NoError(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil))

	require.NoError(t, database.DB.Where("id = ?", once.ID).First(&updated).Error)
	require.True(t, updated.Enabled, "a run rejected before launch must not consume the final occurrence")
	var updatedRun model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updatedRun).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusFailed, updatedRun.Status)
	require.NotContains(t, updatedRun.ErrorDetail, "disabled")
}

func TestEnqueueDueRunsSkipsFutureDisabledDeletedAndDeletedAgentTasks(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	user := setup.Users[0]
	now := time.Date(2025, 1, 10, 17, 0, 0, 0, time.UTC)

	cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox")
	seedSchedulerTask(t, cfg, true, now.Add(time.Hour))
	seedSchedulerTask(t, cfg, false, now.Add(-time.Hour))
	deletedTask := seedSchedulerTask(t, cfg, true, now.Add(-time.Hour))
	require.NoError(t, database.DB.Delete(&deletedTask).Error)

	deletedCfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-deleted")
	seedSchedulerTask(t, deletedCfg, true, now.Add(-time.Hour))
	require.NoError(t, database.DB.Delete(&deletedCfg).Error)

	count, err := agentscheduler.EnqueueDueRuns(ctx, database.DB, now)
	require.NoError(t, err)
	require.Equal(t, 0, count)
}

func TestEnqueueDueRunsCommitsEarlierTaskWhenLaterTaskFails(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	user := setup.Users[0]
	now := time.Date(2025, 1, 10, 17, 0, 0, 0, time.UTC)
	// Two agents, not two tasks on one agent: EnqueueDueRuns skips a task whose
	// agent already has an active run, so a second task on the same agent would
	// never be reached once the first task's run exists.
	firstCfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-first")
	secondCfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-second")
	first := seedSchedulerTask(t, firstCfg, true, now.Add(-2*time.Hour))
	second := seedSchedulerTask(t, secondCfg, true, now.Add(-time.Hour))
	invalidSchedule := scheduledTaskTestSchedule()
	invalidSchedule.Frequency = "invalid"
	require.NoError(t, database.DB.Model(&second).UpdateColumn("schedule", invalidSchedule).Error)
	// These tests share one database and this task stays due forever, so every
	// later EnqueueDueRuns call would fail on its invalid schedule.
	t.Cleanup(func() {
		require.NoError(t, database.DB.Model(&second).UpdateColumn("enabled", false).Error)
	})

	count, err := agentscheduler.EnqueueDueRuns(ctx, database.DB, now)
	require.Error(t, err)
	require.Contains(t, err.Error(), "compute next run")
	require.Equal(t, 1, count)

	var firstRun model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("agent_scheduled_task_id = ?", first.ID).First(&firstRun).Error)
	require.NotNil(t, firstRun.JobId)
	var firstJob model.Job
	require.NoError(t, database.DB.Where("id = ?", *firstRun.JobId).First(&firstJob).Error)

	var secondRunCount int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("agent_scheduled_task_id = ?", second.ID).
		Count(&secondRunCount).Error)
	require.Equal(t, int64(0), secondRunCount)

	var updatedFirst model.AgentScheduledTask
	require.NoError(t, database.DB.Where("id = ?", first.ID).First(&updatedFirst).Error)
	require.True(t, updatedFirst.NextRunAt.After(now))
}

func TestRunTaskRunFailsWhenAgentIsNotRunning(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	user := setup.Users[0]
	cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_NOTFOUND, "")
	task := seedSchedulerTask(t, cfg, true, time.Now().UTC())
	run := model.AgentScheduledTaskRun{
		AgentScheduledTaskId: task.ID,
		OrgId:                org.ID,
		UserId:               user.ID,
		AgentConfigId:        cfg.ID,
		Trigger:              model.AgentScheduledTaskRunTriggerScheduled,
		Status:               model.AgentScheduledTaskRunStatusQueued,
		ScheduledFor:         time.Now().UTC(),
	}
	require.NoError(t, database.DB.Create(&run).Error)

	require.NoError(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil))

	var updatedRun model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updatedRun).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusFailed, updatedRun.Status)
	require.Contains(t, updatedRun.ErrorDetail, "agent container is not running")
}

func TestRunTaskRunAddsExactlyOneCompletedOutcomeMessage(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	user := setup.Users[0]
	cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox")
	task := seedSchedulerTask(t, cfg, true, time.Now().UTC())
	thread := model.AgentConvoThread{AgentConfigId: cfg.ID, Title: "Scheduled: " + task.Name}
	require.NoError(t, database.DB.Create(&thread).Error)
	parent := model.AgentMessageLog{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_USER,
		Kind: model.OH_MSG_KIND_USER_PROMPT, Content: task.Prompt,
		Status: model.OH_MSG_STATUS_COMPLETED,
	}
	require.NoError(t, database.DB.Create(&parent).Error)
	answer := model.AgentMessageLog{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_ASSISTANT,
		Kind: model.OH_MSG_KIND_ASSISTANT_TEXT, ParentUserMessageID: &parent.ID,
		Content: "Completed: Researched three accounts.", Status: model.OH_MSG_STATUS_COMPLETED,
	}
	require.NoError(t, database.DB.Create(&answer).Error)
	run := model.AgentScheduledTaskRun{
		AgentScheduledTaskId: task.ID, OrgId: org.ID, UserId: user.ID,
		AgentConfigId: cfg.ID, Trigger: model.AgentScheduledTaskRunTriggerManual,
		Status: model.AgentScheduledTaskRunStatusRunning, ScheduledFor: time.Now().UTC(),
		ThreadId: &thread.ID, MessageId: &parent.ID,
	}
	require.NoError(t, database.DB.Create(&run).Error)

	require.NoError(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil))
	require.NoError(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil))

	var updated model.AgentScheduledTaskRun
	require.NoError(t, database.DB.
		Where("id = ?", run.ID).
		Where("org_id = ?", org.ID).
		First(&updated).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusCompleted, updated.Status)

	var outcomes []model.AgentMessageLog
	require.NoError(t, database.DB.
		Where("agent_scheduled_task_run_id = ?", run.ID).
		Where("org_id = ?", org.ID).
		Find(&outcomes).Error)
	require.Len(t, outcomes, 1)
	outcome := outcomes[0]
	require.Equal(t, model.OH_MSG_KIND_SCHEDULED_TASK_OUTCOME, outcome.Kind)
	require.Equal(t, model.OH_MSG_ROLE_ASSISTANT, outcome.Role)
	require.Equal(t, model.OH_MSG_STATUS_COMPLETED, outcome.Status)
	require.Equal(t, "Scheduled task finished successfully.", outcome.Content)
	require.NotNil(t, outcome.ParentUserMessageID)
	require.Equal(t, parent.ID, *outcome.ParentUserMessageID)
	require.NotNil(t, outcome.AgentScheduledTaskRunId)
	require.Equal(t, run.ID, *outcome.AgentScheduledTaskRunId)
	require.JSONEq(t, `{"status":"completed"}`, string(outcome.Payload))
}

func TestRunTaskRunRequiresACompletedOutcomeInsteadOfACleanExit(t *testing.T) {
	tests := []struct {
		name       string
		answer     string
		wantDetail string
	}{
		{
			name:       "explicit needs input outcome",
			answer:     "Needs input: Please approve this bulk list creation and membership update.",
			wantDetail: "agent requires user input",
		},
		{
			name:       "confirmation request without outcome contract",
			answer:     "This will create `New List` and add every person in your workspace to it. Please confirm that you approve this bulk update.",
			wantDetail: "agent did not report a verifiable completed outcome",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			setup, err := testhelper.SetupOrgAndUsersForTesting()
			require.NoError(t, err)
			org := setup.Org
			user := setup.Users[0]
			cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox")
			task := seedSchedulerTask(t, cfg, true, time.Now().UTC())
			thread := model.AgentConvoThread{AgentConfigId: cfg.ID, Title: "Scheduled: " + task.Name}
			require.NoError(t, database.DB.Create(&thread).Error)
			parent := model.AgentMessageLog{
				OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
				AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_USER,
				Kind: model.OH_MSG_KIND_USER_PROMPT, Content: task.Prompt,
				Status: model.OH_MSG_STATUS_COMPLETED,
			}
			require.NoError(t, database.DB.Create(&parent).Error)
			answer := model.AgentMessageLog{
				OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
				AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_ASSISTANT,
				Kind: model.OH_MSG_KIND_ASSISTANT_TEXT, ParentUserMessageID: &parent.ID,
				Content: tt.answer, Status: model.OH_MSG_STATUS_COMPLETED,
			}
			require.NoError(t, database.DB.Create(&answer).Error)
			run := model.AgentScheduledTaskRun{
				AgentScheduledTaskId: task.ID, OrgId: org.ID, UserId: user.ID,
				AgentConfigId: cfg.ID, Trigger: model.AgentScheduledTaskRunTriggerScheduled,
				Status: model.AgentScheduledTaskRunStatusRunning, ScheduledFor: time.Now().UTC(),
				ThreadId: &thread.ID, MessageId: &parent.ID,
			}
			require.NoError(t, database.DB.Create(&run).Error)

			require.NoError(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil))

			var updated model.AgentScheduledTaskRun
			require.NoError(t, database.DB.
				Where("id = ?", run.ID).
				Where("org_id = ?", org.ID).
				First(&updated).Error)
			require.Equal(t, model.AgentScheduledTaskRunStatusNeedsInput, updated.Status)
			require.Equal(t, tt.wantDetail, updated.ErrorDetail)

			var outcome model.AgentMessageLog
			require.NoError(t, database.DB.
				Where("agent_scheduled_task_run_id = ?", run.ID).
				Where("org_id = ?", org.ID).
				First(&outcome).Error)
			require.Equal(t, "Scheduled task needs your input.", outcome.Content)
			require.JSONEq(t, `{"status":"needs_input"}`, string(outcome.Payload))
		})
	}
}

func TestRunTaskRunUsesChildMessageErrorDetail(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	user := setup.Users[0]
	cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox")
	task := seedSchedulerTask(t, cfg, true, time.Now().UTC())
	thread := model.AgentConvoThread{AgentConfigId: cfg.ID, Title: "Scheduled: " + task.Name}
	require.NoError(t, database.DB.Create(&thread).Error)
	parent := model.AgentMessageLog{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_USER,
		Kind: model.OH_MSG_KIND_USER_PROMPT, Content: task.Prompt,
		Status: model.OH_MSG_STATUS_ERRORED,
	}
	require.NoError(t, database.DB.Create(&parent).Error)
	childDetail := "run failed: exit_code=1 stream_err=<nil>"
	child := model.AgentMessageLog{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_ERROR,
		Kind: model.OH_MSG_KIND_ERROR, ParentUserMessageID: &parent.ID,
		Content: childDetail, ErrorDetail: childDetail, Status: model.OH_MSG_STATUS_ERRORED,
	}
	require.NoError(t, database.DB.Create(&child).Error)
	run := model.AgentScheduledTaskRun{
		AgentScheduledTaskId: task.ID, OrgId: org.ID, UserId: user.ID,
		AgentConfigId: cfg.ID, Trigger: model.AgentScheduledTaskRunTriggerManual,
		Status: model.AgentScheduledTaskRunStatusRunning, ScheduledFor: time.Now().UTC(),
		ThreadId: &thread.ID, MessageId: &parent.ID,
	}
	require.NoError(t, database.DB.Create(&run).Error)

	require.NoError(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil))

	var updated model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updated).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusFailed, updated.Status)
	require.Equal(t, childDetail, updated.ErrorDetail)
	require.NotEqual(t, task.Prompt, updated.ErrorDetail)

	var outcome model.AgentMessageLog
	require.NoError(t, database.DB.
		Where("agent_scheduled_task_run_id = ?", run.ID).
		Where("org_id = ?", org.ID).
		First(&outcome).Error)
	require.Equal(t, model.OH_MSG_KIND_SCHEDULED_TASK_OUTCOME, outcome.Kind)
	require.Equal(t, "Scheduled task finished with an error.", outcome.Content)
	require.JSONEq(t, `{"status":"failed"}`, string(outcome.Payload))
}

func TestRunTaskRunDoesNotUsePromptAsErrorDetail(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	user := setup.Users[0]
	cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox")
	task := seedSchedulerTask(t, cfg, true, time.Now().UTC())
	thread := model.AgentConvoThread{AgentConfigId: cfg.ID, Title: "Scheduled: " + task.Name}
	require.NoError(t, database.DB.Create(&thread).Error)
	parent := model.AgentMessageLog{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_USER,
		Kind: model.OH_MSG_KIND_USER_PROMPT, Content: task.Prompt,
		Status: model.OH_MSG_STATUS_ERRORED,
	}
	require.NoError(t, database.DB.Create(&parent).Error)
	run := model.AgentScheduledTaskRun{
		AgentScheduledTaskId: task.ID, OrgId: org.ID, UserId: user.ID,
		AgentConfigId: cfg.ID, Trigger: model.AgentScheduledTaskRunTriggerManual,
		Status: model.AgentScheduledTaskRunStatusRunning, ScheduledFor: time.Now().UTC(),
		ThreadId: &thread.ID, MessageId: &parent.ID,
	}
	require.NoError(t, database.DB.Create(&run).Error)

	require.NoError(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil))

	var updated model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updated).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusFailed, updated.Status)
	require.Equal(t, "agent run failed", updated.ErrorDetail)
}

func TestRunTaskRunSkipsDisabledScheduledRun(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	user := setup.Users[0]
	cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox")
	task := seedSchedulerTask(t, cfg, false, time.Now().UTC())
	run := model.AgentScheduledTaskRun{
		AgentScheduledTaskId: task.ID,
		OrgId:                org.ID,
		UserId:               user.ID,
		AgentConfigId:        cfg.ID,
		Trigger:              model.AgentScheduledTaskRunTriggerScheduled,
		Status:               model.AgentScheduledTaskRunStatusQueued,
		ScheduledFor:         time.Now().UTC(),
	}
	require.NoError(t, database.DB.Create(&run).Error)

	require.NoError(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil))

	var updatedRun model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updatedRun).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusSkipped, updatedRun.Status)
	require.Contains(t, updatedRun.ErrorDetail, "disabled")
}

func TestRunTaskRunReturnsTryLaterWhenAgentAlreadyHasRunningScheduledRun(t *testing.T) {
	// Pin the limit out of the way. These tests share a database and leave
	// running rows behind, so the ambient cap could reject this run at admission
	// and the assertion below would pass without ever reaching the per-agent
	// guard it is about.
	t.Setenv(agentscheduler.ScheduledRunLimitEnv, "1000")
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	user := setup.Users[0]
	cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox")
	firstTask := seedSchedulerTask(t, cfg, true, time.Now().UTC())
	secondTask := seedSchedulerTask(t, cfg, true, time.Now().UTC())

	alreadyRunning := model.AgentScheduledTaskRun{
		AgentScheduledTaskId: firstTask.ID,
		OrgId:                org.ID,
		UserId:               user.ID,
		AgentConfigId:        cfg.ID,
		Trigger:              model.AgentScheduledTaskRunTriggerScheduled,
		Status:               model.AgentScheduledTaskRunStatusRunning,
		ScheduledFor:         time.Now().UTC(),
	}
	require.NoError(t, database.DB.Create(&alreadyRunning).Error)

	contender := model.AgentScheduledTaskRun{
		AgentScheduledTaskId: secondTask.ID,
		OrgId:                org.ID,
		UserId:               user.ID,
		AgentConfigId:        cfg.ID,
		Trigger:              model.AgentScheduledTaskRunTriggerScheduled,
		Status:               model.AgentScheduledTaskRunStatusQueued,
		ScheduledFor:         time.Now().UTC(),
	}
	require.NoError(t, database.DB.Create(&contender).Error)

	err = agentscheduler.RunTaskRun(ctx, database.DB, contender.ID, nil)
	require.ErrorIs(t, err, queue.ErrTryLater)

	var updated model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", contender.ID).First(&updated).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusQueued, updated.Status)
	require.Nil(t, updated.ThreadId)
	require.Nil(t, updated.MessageId)

	var threadCount int64
	require.NoError(t, database.DB.Model(&model.AgentConvoThread{}).
		Where("agent_config_id = ?", cfg.ID).
		Count(&threadCount).Error)
	require.Equal(t, int64(0), threadCount)
}

// seedSchedulerRun creates one run row directly, bypassing the producer.
func seedSchedulerRun(t *testing.T, task model.AgentScheduledTask, status string) model.AgentScheduledTaskRun {
	t.Helper()
	run := model.AgentScheduledTaskRun{
		AgentScheduledTaskId: task.ID,
		OrgId:                task.OrgId,
		UserId:               task.UserId,
		AgentConfigId:        task.AgentConfigId,
		Trigger:              model.AgentScheduledTaskRunTriggerScheduled,
		Status:               status,
		ScheduledFor:         time.Now().UTC(),
	}
	require.NoError(t, database.DB.Create(&run).Error)
	return run
}

// seedSchedulerThreadAndMessage creates the thread and parent user_prompt row
// that createThreadAndPrompt would have created, and points the run at them.
// runnerProcName stays empty so StopRun reports ErrNoActiveRun instead of
// reaching for a Blaxel client that tests do not have.
func seedSchedulerThreadAndMessage(t *testing.T, cfg model.AgentConfig, run *model.AgentScheduledTaskRun, msgStatus string) model.AgentMessageLog {
	t.Helper()
	thread := model.AgentConvoThread{AgentConfigId: cfg.ID, Title: "Scheduled: streaming"}
	require.NoError(t, database.DB.Create(&thread).Error)
	msg := model.AgentMessageLog{
		OrgId:              cfg.OrgId,
		UserId:             cfg.UserId,
		AgentConfigId:      cfg.ID,
		AgentConvoThreadId: thread.ID,
		Role:               model.OH_MSG_ROLE_USER,
		Kind:               model.OH_MSG_KIND_USER_PROMPT,
		Content:            "Research today's accounts.",
		Status:             msgStatus,
	}
	require.NoError(t, database.DB.Create(&msg).Error)
	require.NoError(t, database.DB.Model(run).Updates(map[string]any{
		"agent_convo_thread_id": thread.ID,
		"agent_message_log_id":  msg.ID,
	}).Error)
	run.ThreadId = &thread.ID
	run.MessageId = &msg.ID
	return msg
}

// Only one scheduled run executes per agent, so the producer must not enqueue a
// second task while the first is active. Holding it here rather than letting the
// worker claim it and return queue.ErrTryLater is what keeps a multi-hour run
// from spinning the job every two seconds for its whole duration.
func TestEnqueueDueRunsSkipsTaskWhoseAgentHasAnActiveRun(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	now := time.Date(2025, 1, 10, 17, 0, 0, 0, time.UTC)
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-busy")

	// busyTask's next_run_at already sits in the future because the producer
	// advances it in the same transaction that creates the run.
	busyTask := seedSchedulerTask(t, cfg, true, now.Add(time.Hour))
	waitingTask := seedSchedulerTask(t, cfg, true, now.Add(-time.Hour))
	active := seedSchedulerRun(t, busyTask, model.AgentScheduledTaskRunStatusRunning)

	_, err = agentscheduler.EnqueueDueRuns(ctx, database.DB, now)
	require.NoError(t, err)

	var waitingRuns int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("agent_scheduled_task_id = ?", waitingTask.ID).
		Count(&waitingRuns).Error)
	require.Zero(t, waitingRuns)

	// next_run_at stays in the past, so a later tick picks the task up.
	var held model.AgentScheduledTask
	require.NoError(t, database.DB.Where("id = ?", waitingTask.ID).First(&held).Error)
	require.True(t, held.NextRunAt.Before(now))
	require.Zero(t, held.OccurrenceCount)

	require.NoError(t, database.DB.Model(&active).
		Update("status", model.AgentScheduledTaskRunStatusCompleted).Error)

	_, err = agentscheduler.EnqueueDueRuns(ctx, database.DB, now)
	require.NoError(t, err)
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("agent_scheduled_task_id = ?", waitingTask.ID).
		Count(&waitingRuns).Error)
	require.Equal(t, int64(1), waitingRuns)
}

// RunTaskRun launches the agent and returns, so a redelivered job for a run
// that is still streaming must release the job instead of returning
// queue.ErrTryLater, which would reset it to pending and re-claim it every two
// seconds for the rest of the run.
func TestRunTaskRunReleasesTheJobWhileTheRunIsStillStreaming(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-streaming")
	task := seedSchedulerTask(t, cfg, true, time.Now().UTC())
	run := seedSchedulerRun(t, task, model.AgentScheduledTaskRunStatusRunning)
	seedSchedulerThreadAndMessage(t, cfg, &run, model.OH_MSG_STATUS_RUNNING)

	require.NoError(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil))

	var updated model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updated).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusRunning, updated.Status)
	require.Nil(t, updated.CompletedAt)
}

// A run with no process timeout needs an outside bound, or it holds its agent
// forever. With the process already gone the run ends on the first sweep, well
// inside the kill grace, and the duration message must survive the next
// reconcile pass.
func TestFailOverdueRunsEndsTheRunAndKeepsItsDetail(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	base := time.Now().UTC().Add(-24 * time.Hour)
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-overdue")
	task := seedSchedulerTask(t, cfg, true, base)
	run := seedSchedulerRun(t, task, model.AgentScheduledTaskRunStatusRunning)
	// A message that is no longer RUNNING leaves StopRun nothing to stop, which
	// is the confirmation FailOverdueRuns needs before freeing the agent.
	seedSchedulerThreadAndMessage(t, cfg, &run, model.OH_MSG_STATUS_COMPLETED)
	require.NoError(t, database.DB.Model(&run).UpdateColumn("started_at", base).Error)

	require.NoError(t, agentscheduler.FailOverdueRuns(ctx, database.DB, base.Add(12*time.Hour+30*time.Minute)))

	var updated model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updated).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusFailed, updated.Status)
	require.Contains(t, updated.ErrorDetail, "exceeded the maximum run duration")
	require.NotContains(t, updated.ErrorDetail, "could not be confirmed stopped")
	require.NotNil(t, updated.CompletedAt)

	// The run is terminal, so reconcile skips it and cannot relabel the reason.
	require.NoError(t, agentscheduler.ReconcileRunningRuns(ctx, database.DB))
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updated).Error)
	require.Contains(t, updated.ErrorDetail, "exceeded the maximum run duration")
}

// An empty runner_proc_name is not proof the process is gone for legacy rows
// created before launches refused to start without a persisted name. StopRun
// reports ErrRunProcessUnknown for one, which wraps ErrNoActiveRun, so treating
// that error as confirmation would free the agent at 12 hours while a process
// it cannot identify may still be executing.
func TestFailOverdueRunsHoldsTheAgentWhenTheProcessNameIsMissing(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	base := time.Now().UTC().Add(-24 * time.Hour)
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-nameless")
	task := seedSchedulerTask(t, cfg, true, base)
	run := seedSchedulerRun(t, task, model.AgentScheduledTaskRunStatusRunning)
	// RUNNING parent, no proc name: the run is live and unidentifiable.
	seedSchedulerThreadAndMessage(t, cfg, &run, model.OH_MSG_STATUS_RUNNING)
	require.NoError(t, database.DB.Model(&run).UpdateColumn("started_at", base).Error)

	require.NoError(t, agentscheduler.FailOverdueRuns(ctx, database.DB, base.Add(12*time.Hour+30*time.Minute)))

	var held model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&held).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusRunning, held.Status)
	require.Empty(t, held.ErrorDetail)
}

// A run that is still inside the limit must be left alone.
func TestFailOverdueRunsLeavesARecentRunRunning(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	now := time.Now().UTC()
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-recent")
	task := seedSchedulerTask(t, cfg, true, now)
	run := seedSchedulerRun(t, task, model.AgentScheduledTaskRunStatusRunning)
	require.NoError(t, database.DB.Model(&run).UpdateColumn("started_at", now.Add(-2*time.Hour)).Error)

	require.NoError(t, agentscheduler.FailOverdueRuns(ctx, database.DB, now))

	var updated model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updated).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusRunning, updated.Status)
}

// A queued run whose job died never launches, and a queued run blocks its agent
// in EnqueueDueRuns exactly as a running one does.
func TestFailAbandonedQueuedRunsEndsRunWhoseJobIsNoLongerPending(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	now := time.Now().UTC()
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-abandoned")

	deadTask := seedSchedulerTask(t, cfg, true, now)
	dead := seedSchedulerRun(t, deadTask, model.AgentScheduledTaskRunStatusQueued)
	deadJob := model.Job{
		Channel: queue.AGENT_SCHEDULED_TASK_RUN, Data: []byte(`{}`),
		Status: queue.FAILED, UserId: dead.UserId, OrgId: dead.OrgId,
	}
	require.NoError(t, database.DB.Create(&deadJob).Error)

	liveCfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-live")
	liveTask := seedSchedulerTask(t, liveCfg, true, now)
	live := seedSchedulerRun(t, liveTask, model.AgentScheduledTaskRunStatusQueued)
	liveJob := model.Job{
		Channel: queue.AGENT_SCHEDULED_TASK_RUN, Data: []byte(`{}`),
		Status: queue.PENDING, UserId: live.UserId, OrgId: live.OrgId,
	}
	require.NoError(t, database.DB.Create(&liveJob).Error)

	stale := now.Add(-20 * time.Minute)
	for runID, jobID := range map[uuid.UUID]uuid.UUID{dead.ID: deadJob.ID, live.ID: liveJob.ID} {
		require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
			Where("id = ?", runID).
			UpdateColumns(map[string]any{"job_id": jobID, "created_at": stale}).Error)
	}

	require.NoError(t, agentscheduler.FailAbandonedQueuedRuns(ctx, database.DB, now))

	var updatedDead model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", dead.ID).First(&updatedDead).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusFailed, updatedDead.Status)
	require.Contains(t, updatedDead.ErrorDetail, "never started")

	var updatedLive model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", live.ID).First(&updatedLive).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusQueued, updatedLive.Status)
}

// A stopped run used to report the generic "agent run failed", which told a
// user nothing and was also what a 30-minute timeout kill looked like.
func TestRunTaskRunReportsACancelledRunAsStopped(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-cancelled")
	task := seedSchedulerTask(t, cfg, true, time.Now().UTC())
	run := seedSchedulerRun(t, task, model.AgentScheduledTaskRunStatusRunning)
	seedSchedulerThreadAndMessage(t, cfg, &run, model.OH_MSG_STATUS_CANCELLED)

	require.NoError(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil))

	var updated model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updated).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusFailed, updated.Status)
	require.Equal(t, "run was stopped", updated.ErrorDetail)
}

// A manual run on a busy agent must be refused rather than queued: the queued
// job would claim a worker and spin until the active run ends, which no longer
// has a duration limit.
func TestEnqueueManualRunRejectsABusyAgent(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	now := time.Now().UTC()
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-manual")
	busyTask := seedSchedulerTask(t, cfg, true, now)
	otherTask := seedSchedulerTask(t, cfg, true, now)
	seedSchedulerRun(t, busyTask, model.AgentScheduledTaskRunStatusRunning)

	run, err := agentscheduler.EnqueueManualRun(ctx, database.DB, otherTask, now)
	require.ErrorIs(t, err, agentscheduler.ErrAgentBusy)
	require.Nil(t, run)

	var created int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("agent_scheduled_task_id = ?", otherTask.ID).
		Count(&created).Error)
	require.Zero(t, created)
}

// Manual and scheduled enqueueing use the agent row as their shared lock. A
// scheduled producer must skip an agent already being considered by a manual
// request instead of locking a different task row and inserting concurrently.
func TestScheduledAndManualEnqueueSerializeOnAgent(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	now := time.Date(2000, 1, 2, 12, 0, 0, 0, time.UTC)
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-enqueue-race")
	scheduledTask := seedSchedulerTask(t, cfg, true, now.Add(-time.Hour))
	manualTask := seedSchedulerTask(t, cfg, true, now.Add(time.Hour))

	// Hold the serialization lock long enough for both public enqueue paths to
	// reach it. The scheduled producer uses SKIP LOCKED and therefore returns;
	// the manual request waits and becomes the sole enqueue after release.
	blocker := database.DB.Begin()
	require.NoError(t, blocker.Error)
	t.Cleanup(func() { _ = blocker.Rollback().Error })
	lockedAgent := model.AgentConfig{}
	require.NoError(t, blocker.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ?", cfg.ID).
		First(&lockedAgent).Error)

	type manualResult struct {
		run *model.AgentScheduledTaskRun
		err error
	}
	type dueResult struct {
		count int
		err   error
	}
	manualDone := make(chan manualResult, 1)
	dueDone := make(chan dueResult, 1)
	go func() {
		run, err := agentscheduler.EnqueueManualRun(ctx, database.DB, manualTask, now)
		manualDone <- manualResult{run: run, err: err}
	}()
	go func() {
		count, err := agentscheduler.EnqueueDueRuns(ctx, database.DB, now)
		dueDone <- dueResult{count: count, err: err}
	}()

	select {
	case got := <-dueDone:
		require.NoError(t, got.err)
		require.Zero(t, got.count)
	case <-time.After(2 * time.Second):
		t.Fatal("scheduled enqueue blocked behind the agent lock instead of skipping it")
	}
	select {
	case got := <-manualDone:
		t.Fatalf("manual enqueue returned before its agent lock was released: run=%v err=%v", got.run, got.err)
	default:
	}

	require.NoError(t, blocker.Commit().Error)
	select {
	case got := <-manualDone:
		require.NoError(t, got.err)
		require.NotNil(t, got.run)
		require.Equal(t, manualTask.ID, got.run.AgentScheduledTaskId)
	case <-time.After(2 * time.Second):
		t.Fatal("manual enqueue did not finish after the agent lock was released")
	}

	var scheduledRuns int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("agent_scheduled_task_id = ?", scheduledTask.ID).
		Count(&scheduledRuns).Error)
	require.Zero(t, scheduledRuns)
	var allRuns int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("agent_config_id = ?", cfg.ID).
		Count(&allRuns).Error)
	require.Equal(t, int64(1), allRuns)
}

// An overdue run whose process cannot be confirmed stopped must keep its agent,
// or EnqueueDueRuns would start a second run in the same sandbox beside an
// opencode process that is still executing. Soft-deleting the AgentConfig makes
// StopRun fail deterministically without needing a Blaxel sandbox.
func TestFailOverdueRunsKeepsTheAgentUntilTheKillIsConfirmed(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	base := time.Now().UTC().Add(-24 * time.Hour)
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-unkillable")
	task := seedSchedulerTask(t, cfg, true, base)
	run := seedSchedulerRun(t, task, model.AgentScheduledTaskRunStatusRunning)
	msg := seedSchedulerThreadAndMessage(t, cfg, &run, model.OH_MSG_STATUS_RUNNING)
	// A proc name is what makes StopRun try to kill rather than report
	// ErrNoActiveRun, which would count as confirmed.
	require.NoError(t, database.DB.Model(&msg).UpdateColumn("runner_proc_name", "scratch-opencode-deadbeef").Error)
	require.NoError(t, database.DB.Model(&run).UpdateColumn("started_at", base).Error)
	require.NoError(t, database.DB.Delete(&cfg).Error)

	// Overdue, but still inside the kill grace: hold the agent and retry later.
	require.NoError(t, agentscheduler.FailOverdueRuns(ctx, database.DB, base.Add(12*time.Hour+30*time.Minute)))

	var held model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&held).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusRunning, held.Status)
	require.Empty(t, held.ErrorDetail)

	// Past the grace window an unreachable sandbox must not block the agent
	// forever, so the run is freed and says so.
	require.NoError(t, agentscheduler.FailOverdueRuns(ctx, database.DB, base.Add(13*time.Hour+30*time.Minute)))

	var freed model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&freed).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusFailed, freed.Status)
	require.Contains(t, freed.ErrorDetail, "exceeded the maximum run duration")
	require.Contains(t, freed.ErrorDetail, "could not be confirmed stopped")
}

// The sweeps must clear every eligible run, not just the first page. A bare
// LIMIT would stop at reconcileBatchSize and leave the rest of these agents
// blocked until some later sweep happened to return them.
func TestFailAbandonedQueuedRunsClearsMoreThanOnePage(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	now := time.Now().UTC()
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-paging")
	task := seedSchedulerTask(t, cfg, true, now)

	const total = 101 // one more than reconcileBatchSize
	ids := make([]uuid.UUID, 0, total)
	for range total {
		// JobId stays nil, so these runs have no claimable job and are abandoned.
		run := seedSchedulerRun(t, task, model.AgentScheduledTaskRunStatusQueued)
		ids = append(ids, run.ID)
	}
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("id IN ?", ids).
		UpdateColumn("created_at", now.Add(-time.Hour)).Error)

	require.NoError(t, agentscheduler.FailAbandonedQueuedRuns(ctx, database.DB, now))

	var stillQueued int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("id IN ? AND status = ?", ids, model.AgentScheduledTaskRunStatusQueued).
		Count(&stillQueued).Error)
	require.Zero(t, stillQueued)
}

// Admission counts RUNNING run rows, not runs this process started, so a run
// recovered after a restart still occupies the cap it was admitted under.
// Without that, each restart could stack a fresh cap's worth of streams on top
// of the processes the previous one left running.
func TestRunTaskRunDefersWhenTheScheduledRunLimitIsReached(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	now := time.Now().UTC()

	// A run on an unrelated agent, standing in for one this process reattached
	// to rather than admitted.
	otherCfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-elsewhere")
	active := seedSchedulerRun(t, seedSchedulerTask(t, otherCfg, true, now), model.AgentScheduledTaskRunStatusRunning)
	var runningAtLimit int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("status = ?", model.AgentScheduledTaskRunStatusRunning).
		Count(&runningAtLimit).Error)
	require.Positive(t, runningAtLimit)
	t.Setenv(agentscheduler.ScheduledRunLimitEnv, strconv.FormatInt(runningAtLimit, 10))

	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-at-limit")
	task := seedSchedulerTask(t, cfg, true, now.Add(-time.Minute))
	task.Schedule = model.AgentTaskSchedule{
		Frequency: model.AgentScheduleFrequencyOnce,
		Interval:  1,
		Timezone:  "UTC",
		StartsAt:  task.NextRunAt,
		EndType:   model.AgentScheduleEndNever,
	}
	require.NoError(t, database.DB.Save(&task).Error)
	_, err = agentscheduler.EnqueueDueRuns(ctx, database.DB, now)
	require.NoError(t, err)
	require.NoError(t, database.DB.Where("id = ?", task.ID).First(&task).Error)
	require.True(t, task.NextRunAt.IsZero())
	var run model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("agent_scheduled_task_id = ?", task.ID).First(&run).Error)

	require.ErrorIs(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil), queue.ErrTryLater)

	// Deferred, not failed, and no half-built thread left behind.
	var updated model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updated).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusQueued, updated.Status)
	require.Nil(t, updated.ThreadId)
	var threads int64
	require.NoError(t, database.DB.Model(&model.AgentConvoThread{}).
		Where("agent_config_id = ?", cfg.ID).Count(&threads).Error)
	require.Zero(t, threads)
	var updatedTask model.AgentScheduledTask
	require.NoError(t, database.DB.Where("id = ?", task.ID).First(&updatedTask).Error)
	require.True(t, updatedTask.Enabled, "capacity rejection must not disable the final occurrence")

	require.NoError(t, database.DB.Model(&active).
		Update("status", model.AgentScheduledTaskRunStatusCompleted).Error)
	require.NoError(t, agentscheduler.RunTaskRun(ctx, database.DB, run.ID, nil))

	require.NoError(t, database.DB.Where("id = ?", task.ID).First(&updatedTask).Error)
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&updated).Error)
	require.False(t, updatedTask.Enabled, "the final occurrence should be disabled once its retry launches")
	require.NotNil(t, updated.ThreadId)
	require.NotNil(t, updated.MessageId)
}

// A failure to attach to the log stream returns from RunOpencodeMessage with
// opencode already started and still running, and its deferred finalizeParent
// has marked the parent message ERRORED on the way out. Reconciling that
// message is what frees the agent, so it must wait for a confirmed kill: the
// next occurrence would otherwise launch into the same sandbox beside a process
// that has no timeout, and the run itself would go terminal and out of
// FailOverdueRuns' reach.
func TestReconcileRunningRunsHoldsTheAgentWhenTheKillFails(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]
	now := time.Now().UTC()
	cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-attach-failed")
	// next_run_at already sits in the future because the producer advanced it
	// when it created this run. waitingTask is the next thing that would launch
	// on this agent once the run goes terminal.
	task := seedSchedulerTask(t, cfg, true, now.Add(time.Hour))
	waitingTask := seedSchedulerTask(t, cfg, true, now.Add(-time.Hour))
	run := seedSchedulerRun(t, task, model.AgentScheduledTaskRunStatusRunning)
	msg := seedSchedulerThreadAndMessage(t, cfg, &run, model.OH_MSG_STATUS_ERRORED)
	require.NoError(t, database.DB.Model(&run).UpdateColumn("started_at", now).Error)

	// A stored proc name means opencode started, so the kill has to be
	// confirmed rather than assumed. Pointing the message at a deleted agent
	// row makes KillRunProcess fail at its config lookup, which stands in for
	// an unreachable sandbox without needing a Blaxel client. The run keeps the
	// live agent in agent_config_id, so the producer's per-agent guard is what
	// the assertions below measure.
	unreachable := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-unreachable")
	require.NoError(t, database.DB.Delete(&unreachable).Error)
	require.NoError(t, database.DB.Model(&msg).UpdateColumns(map[string]any{
		"runner_proc_name": "scratch-opencode-deadbeef",
		"agent_config_id":  unreachable.ID,
	}).Error)

	require.NoError(t, agentscheduler.ReconcileRunningRuns(ctx, database.DB))

	var held model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&held).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusRunning, held.Status)
	require.Empty(t, held.ErrorDetail)
	require.Nil(t, held.CompletedAt)

	// No outcome row either: nothing may tell the thread this run ended.
	var outcomes int64
	require.NoError(t, database.DB.Model(&model.AgentMessageLog{}).
		Where("agent_scheduled_task_run_id = ?", run.ID).
		Count(&outcomes).Error)
	require.Zero(t, outcomes)

	// The agent is still held, so no second run can start in that sandbox.
	_, err = agentscheduler.EnqueueDueRuns(ctx, database.DB, now)
	require.NoError(t, err)
	var waitingRuns int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("agent_scheduled_task_id = ?", waitingTask.ID).
		Count(&waitingRuns).Error)
	require.Zero(t, waitingRuns)

	queued, err := agentscheduler.EnqueueManualRun(ctx, database.DB, waitingTask, now)
	require.ErrorIs(t, err, agentscheduler.ErrAgentBusy)
	require.Nil(t, queued)
}

// StopRun selects the newest message still marked RUNNING, so an overdue run
// whose message finalized while its process kept going leaves it nothing to
// select. Reading that ErrNoActiveRun as "already stopped" freed the agent at
// twelve hours without ever attempting a kill, which is the same leak the
// reconcile gate exists to prevent -- the overdue sweep is its backstop.
func TestFailOverdueRunsConfirmsTheProcessWhenTheMessageIsAlreadyErrored(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]
	base := time.Now().UTC().Add(-24 * time.Hour)
	cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-errored-overdue")
	task := seedSchedulerTask(t, cfg, true, base)
	run := seedSchedulerRun(t, task, model.AgentScheduledTaskRunStatusRunning)
	msg := seedSchedulerThreadAndMessage(t, cfg, &run, model.OH_MSG_STATUS_ERRORED)
	require.NoError(t, database.DB.Model(&run).UpdateColumn("started_at", base).Error)

	unreachable := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-errored-unreachable")
	require.NoError(t, database.DB.Delete(&unreachable).Error)
	require.NoError(t, database.DB.Model(&msg).UpdateColumns(map[string]any{
		"runner_proc_name": "scratch-opencode-c0ffee",
		"agent_config_id":  unreachable.ID,
	}).Error)

	// Overdue, but the kill failed and the grace window is still open.
	require.NoError(t, agentscheduler.FailOverdueRuns(ctx, database.DB, base.Add(12*time.Hour+30*time.Minute)))

	var held model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&held).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusRunning, held.Status)
	require.Empty(t, held.ErrorDetail)

	// Past the grace window a sandbox that stays unreachable must not block the
	// agent forever, and the run has to say the kill was never confirmed.
	require.NoError(t, agentscheduler.FailOverdueRuns(ctx, database.DB, base.Add(13*time.Hour+30*time.Minute)))

	var freed model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&freed).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusFailed, freed.Status)
	require.Contains(t, freed.ErrorDetail, "could not be confirmed stopped")
}

// A CANCELLED message is not proof the process stopped either: StopRun writes
// that status on ErrProcessNotFound, which is also the answer a stop gets when
// it lands before Process.New has created the process. honorStopDuringLaunch
// kills what the launch started in that case, and this sweep is the backstop
// for a launch-side kill that failed -- it must not free the agent on the
// cancelled message alone.
func TestReconcileRunningRunsHoldsTheAgentWhenACancelledRunCannotBeKilled(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]
	now := time.Now().UTC()
	cfg := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-stopped-racing")
	task := seedSchedulerTask(t, cfg, true, now.Add(time.Hour))
	run := seedSchedulerRun(t, task, model.AgentScheduledTaskRunStatusRunning)
	msg := seedSchedulerThreadAndMessage(t, cfg, &run, model.OH_MSG_STATUS_CANCELLED)
	require.NoError(t, database.DB.Model(&run).UpdateColumn("started_at", now).Error)

	// As in the errored case, a deleted agent row makes the kill fail at its
	// config lookup, standing in for an unreachable sandbox.
	unreachable := seedSchedulerAgent(t, org.ID, user.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-stopped-unreachable")
	require.NoError(t, database.DB.Delete(&unreachable).Error)
	require.NoError(t, database.DB.Model(&msg).UpdateColumns(map[string]any{
		"runner_proc_name": "scratch-opencode-racing",
		"agent_config_id":  unreachable.ID,
	}).Error)

	require.NoError(t, agentscheduler.ReconcileRunningRuns(ctx, database.DB))

	var held model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&held).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusRunning, held.Status)
	require.Empty(t, held.ErrorDetail)
	require.Nil(t, held.CompletedAt)
}

// Reconciliation must not finalize a cancelled run while its process name is
// still owned by Process.New. ProcessNotFound during this interval only means
// "not created yet"; once the launch lock is released it becomes conclusive.
func TestReconcileRunningRunsWaitsForPendingLaunch(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	now := time.Now().UTC()
	// An empty sandbox makes confirmation deterministic after the simulated
	// launch completes: there is nowhere for a process to remain.
	cfg := seedSchedulerAgent(t, setup.Org.ID, setup.Users[0].ID, model.OH_AGENT_STATUS_RUNNING, "")
	task := seedSchedulerTask(t, cfg, true, now.Add(time.Hour))
	run := seedSchedulerRun(t, task, model.AgentScheduledTaskRunStatusRunning)
	msg := seedSchedulerThreadAndMessage(t, cfg, &run, model.OH_MSG_STATUS_CANCELLED)
	require.NoError(t, database.DB.Model(&msg).
		UpdateColumn("runner_proc_name", "scratch-opencode-pending").Error)

	lockKey := int64(binary.BigEndian.Uint64(msg.ID[:8]))
	launchTx := database.DB.WithContext(ctx).Begin()
	require.NoError(t, launchTx.Error)
	require.NoError(t, launchTx.Exec("SELECT pg_advisory_xact_lock(?)", lockKey).Error)
	locked := true
	releaseLaunch := func() {
		if !locked {
			return
		}
		require.NoError(t, launchTx.Rollback().Error)
		locked = false
	}
	t.Cleanup(releaseLaunch)

	require.NoError(t, agentscheduler.ReconcileRunningRuns(ctx, database.DB))
	var held model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&held).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusRunning, held.Status)
	require.Nil(t, held.CompletedAt)

	releaseLaunch()
	require.NoError(t, agentscheduler.ReconcileRunningRuns(ctx, database.DB))
	var finished model.AgentScheduledTaskRun
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&finished).Error)
	require.Equal(t, model.AgentScheduledTaskRunStatusFailed, finished.Status)
	require.Equal(t, "run was stopped", finished.ErrorDetail)
	require.NotNil(t, finished.CompletedAt)
}

// A disabled user's agents stop running their scheduled tasks: the task is
// not enqueued while the owner has no live role in the agent's org.
func TestEnqueueDueRunsSkipsAgentWhoseOwnerIsDisabled(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	now := time.Date(2025, 1, 10, 17, 0, 0, 0, time.UTC)
	owner := setup.Users[1]
	cfg := seedSchedulerAgent(t, setup.Org.ID, owner.ID, model.OH_AGENT_STATUS_RUNNING, "sandbox-disabled-owner")
	task := seedSchedulerTask(t, cfg, true, now.Add(-time.Minute))
	require.NoError(t, database.DB.Delete(&model.Role{}, "user_id = ? AND org_id = ?", owner.ID, setup.Org.ID).Error)

	_, err = agentscheduler.EnqueueDueRuns(ctx, database.DB, now)
	require.NoError(t, err)

	var runs int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("agent_scheduled_task_id = ?", task.ID).Count(&runs).Error)
	require.Zero(t, runs, "a disabled owner's due task must not be enqueued")
}
