package agentscheduler

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"
	"tiga-bot/pkg/testhelper"

	"github.com/stretchr/testify/require"
)

// Finishing a run queues its notification job once. If the job is already
// queued (the notification row exists and is still pending), finishing must
// not queue a second one, or the owner is emailed twice.
func TestFinishRunDoesNotQueueASecondNotificationJob(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]

	cfg := model.AgentConfig{OrgId: org.ID, UserId: user.ID, Name: "notify-agent", Status: model.OH_AGENT_STATUS_RUNNING}
	require.NoError(t, database.DB.Create(&cfg).Error)
	task := model.AgentScheduledTask{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		Name: "notify task", Prompt: "go", NextRunAt: time.Now().UTC(), Schedule: validTestSchedule(),
	}
	require.NoError(t, database.DB.Create(&task).Error)
	run := seedRunningRun(t, org.ID, user.ID, cfg.ID, task.ID)
	require.NoError(t, database.DB.Model(&run).Update("notification", model.AgentScheduledTaskNotificationConfig{
		Enabled: true, Channel: model.AgentScheduledTaskNotificationChannelEmail, EmailAddress: "owner@example.com",
	}).Error)
	require.NoError(t, database.DB.Where("id = ?", run.ID).First(&run).Error)

	// The notification and its job already exist.
	n := model.AgentScheduledTaskRunNotification{
		RunId: run.ID, OrgId: org.ID, UserId: user.ID,
		Channel: run.Notification.Channel, Status: model.AgentScheduledTaskNotificationStatusPending,
	}
	require.NoError(t, database.DB.Create(&n).Error)
	payload, err := json.Marshal(model.AgentScheduledTaskNotificationJob{NotificationId: n.ID, RunId: run.ID})
	require.NoError(t, err)
	require.NoError(t, database.DB.Create(&model.Job{
		Channel: queue.AGENT_SCHEDULED_TASK_NOTIFY, Data: payload, Status: queue.PENDING, UserId: user.ID, OrgId: org.ID,
	}).Error)

	require.NoError(t, finishRun(ctx, database.DB, &run, model.AgentScheduledTaskRunStatusCompleted, ""))

	var jobs int64
	require.NoError(t, database.DB.Model(&model.Job{}).
		Where("channel = ? AND org_id = ?", queue.AGENT_SCHEDULED_TASK_NOTIFY, org.ID).Count(&jobs).Error)
	require.Equal(t, int64(1), jobs)
}
