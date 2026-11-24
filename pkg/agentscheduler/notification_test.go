package agentscheduler

import (
	"context"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestDeliverRunNotificationSendsOneCompletionEmail(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]
	cfg := seedNotificationAgent(t, org.ID, user.ID)
	nextRun := time.Now().Add(time.Hour)
	task := model.AgentScheduledTask{OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID, Name: "Daily scan", Prompt: "Research accounts", Enabled: true, Schedule: model.AgentTaskSchedule{Frequency: model.AgentScheduleFrequencyDaily, Interval: 1, Timezone: "UTC", StartsAt: nextRun, EndType: model.AgentScheduleEndNever}, NextRunAt: nextRun}
	require.NoError(t, database.DB.Create(&task).Error)
	completed := time.Now().UTC()
	thread := model.AgentConvoThread{AgentConfigId: cfg.ID, Title: "Scheduled: Daily scan"}
	require.NoError(t, database.DB.Create(&thread).Error)
	message := model.AgentMessageLog{OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID, AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_USER, Kind: model.OH_MSG_KIND_USER_PROMPT, Content: task.Prompt, Status: model.OH_MSG_STATUS_COMPLETED}
	require.NoError(t, database.DB.Create(&message).Error)
	run := model.AgentScheduledTaskRun{AgentScheduledTaskId: task.ID, OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID, Trigger: model.AgentScheduledTaskRunTriggerScheduled, Status: model.AgentScheduledTaskRunStatusCompleted, ScheduledFor: completed, CompletedAt: &completed, ThreadId: &thread.ID, MessageId: &message.ID, Notification: model.AgentScheduledTaskNotificationConfig{Enabled: true, Channel: model.AgentScheduledTaskNotificationChannelEmail, EmailAddress: "owner@example.com"}}
	require.NoError(t, database.DB.Create(&run).Error)
	n := model.AgentScheduledTaskRunNotification{RunId: run.ID, OrgId: org.ID, UserId: user.ID, Channel: model.AgentScheduledTaskNotificationChannelEmail, Status: model.AgentScheduledTaskNotificationStatusPending}
	require.NoError(t, database.DB.Create(&n).Error)

	oldSummary, oldEmail := summarizeScheduledRun, sendScheduledEmail
	t.Cleanup(func() { summarizeScheduledRun, sendScheduledEmail = oldSummary, oldEmail })
	summarizeScheduledRun = func(context.Context, model.AgentScheduledTaskRun, model.AgentScheduledTask, string) (completionSummary, error) {
		return completionSummary{Outcome: "success", Summary: "Three accounts were researched."}, nil
	}
	sends := 0
	sendScheduledEmail = func(_ context.Context, to, subject, html string) error {
		sends++
		require.Equal(t, "owner@example.com", to)
		require.Equal(t, "Scheduled task completed: Daily scan", subject)
		require.Contains(t, html, "Three accounts")
		return nil
	}

	require.NoError(t, DeliverRunNotification(ctx, database.DB, n.ID))
	require.NoError(t, DeliverRunNotification(ctx, database.DB, n.ID))
	require.Equal(t, 1, sends, "delivered notifications must be idempotent")
	require.NoError(t, database.DB.First(&n, "id = ?", n.ID).Error)
	require.Equal(t, model.AgentScheduledTaskNotificationStatusDelivered, n.Status)
	require.Equal(t, "Scheduled task completed: Daily scan", n.Subject)
}

func TestLoadRunTranscriptOmitsApplicationOwnedOutcome(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]
	cfg := seedNotificationAgent(t, org.ID, user.ID)
	thread := model.AgentConvoThread{AgentConfigId: cfg.ID, Title: "Scheduled: Daily scan"}
	require.NoError(t, database.DB.Create(&thread).Error)
	parent := model.AgentMessageLog{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_USER,
		Kind: model.OH_MSG_KIND_USER_PROMPT, Content: "Research accounts",
		Status: model.OH_MSG_STATUS_COMPLETED,
	}
	require.NoError(t, database.DB.Create(&parent).Error)
	answer := model.AgentMessageLog{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_ASSISTANT,
		Kind: model.OH_MSG_KIND_ASSISTANT_TEXT, ParentUserMessageID: &parent.ID,
		Content: "Three accounts were researched.", Status: model.OH_MSG_STATUS_COMPLETED,
	}
	require.NoError(t, database.DB.Create(&answer).Error)
	outcome := model.AgentMessageLog{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_ASSISTANT,
		Kind: model.OH_MSG_KIND_SCHEDULED_TASK_OUTCOME, ParentUserMessageID: &parent.ID,
		Content: "Scheduled task finished successfully.", Status: model.OH_MSG_STATUS_COMPLETED,
	}
	require.NoError(t, database.DB.Create(&outcome).Error)
	run := model.AgentScheduledTaskRun{OrgId: org.ID, MessageId: &parent.ID}

	transcript, err := loadRunTranscript(ctx, database.DB, run)
	require.NoError(t, err)
	require.Contains(t, transcript, "Three accounts were researched.")
	require.NotContains(t, transcript, "Scheduled task finished successfully.")
}

func TestFallbackCompletionSummaryExplainsNeedsInput(t *testing.T) {
	task := model.AgentScheduledTask{Name: "Daily scan"}
	run := model.AgentScheduledTaskRun{
		Status:      model.AgentScheduledTaskRunStatusNeedsInput,
		ErrorDetail: "agent requires user input",
	}

	summary := fallbackCompletionSummary(task, run)

	require.Equal(t, "needs input", summary.Outcome)
	require.Equal(t, "The scheduled task needs your input before it can complete.", summary.Summary)
	require.Equal(t, []string{"agent requires user input"}, summary.Issues)
}

func TestGeneratedNotificationCannotTurnNeedsInputIntoSuccess(t *testing.T) {
	fallback := fallbackCompletionSummary(model.AgentScheduledTask{Name: "Bulk list update"}, model.AgentScheduledTaskRun{
		Status: model.AgentScheduledTaskRunStatusNeedsInput,
	})
	generated := completionSummary{
		Outcome: "success",
		Summary: "Everyone was added to New List.",
	}

	generated = authoritativeCompletionSummary(model.AgentScheduledTaskRun{
		Status: model.AgentScheduledTaskRunStatusNeedsInput,
	}, fallback, generated)

	require.Equal(t, "needs input", generated.Outcome)
	require.Equal(t, "The scheduled task needs your input before it can complete.", generated.Summary)
}

func seedNotificationAgent(t *testing.T, orgID, userID uuid.UUID) model.AgentConfig {
	t.Helper()
	cfg := model.AgentConfig{OrgId: orgID, UserId: userID, Name: "agent", Status: model.OH_AGENT_STATUS_RUNNING, Settings: model.AgentSettings{Runner: "opencode", SandboxName: "sandbox"}}
	require.NoError(t, database.DB.Create(&cfg).Error)
	return cfg
}
