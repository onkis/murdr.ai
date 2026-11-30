package handlers_test

import (
	"encoding/json"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// The schedule list shows each task's newest run, and the thread of its newest
// run that has one. Both come from one "latest row per task" query each.
func TestListScheduledTasksReportsLatestRunPerTask(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]
	cfg := seedOpenHandsAgentWithKey(t, org.ID, user.ID)

	newTask := func(name string) model.AgentScheduledTask {
		task := model.AgentScheduledTask{
			ID:    uuid.New(), // hooks are skipped below: they would reject the empty schedule
			OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
			Name: name, Prompt: "p", Enabled: true,
			NextRunAt: time.Now().Add(time.Hour),
		}
		require.NoError(t, database.DB.Session(&gorm.Session{SkipHooks: true}).Create(&task).Error)
		return task
	}
	newRun := func(task model.AgentScheduledTask, status string, createdAt time.Time, threadID *uuid.UUID) model.AgentScheduledTaskRun {
		run := model.AgentScheduledTaskRun{
			AgentScheduledTaskId: task.ID, OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
			Trigger: model.AgentScheduledTaskRunTriggerManual, Status: status,
			ScheduledFor: createdAt, ThreadId: threadID, CreatedAt: createdAt,
		}
		require.NoError(t, database.DB.Create(&run).Error)
		return run
	}

	base := time.Now().UTC().Add(-time.Hour)
	withRuns := newTask("with runs")
	thread := uuid.New()
	newRun(withRuns, model.AgentScheduledTaskRunStatusCompleted, base, nil)
	newRun(withRuns, model.AgentScheduledTaskRunStatusCompleted, base.Add(time.Minute), &thread)
	newest := newRun(withRuns, model.AgentScheduledTaskRunStatusFailed, base.Add(2*time.Minute), nil)
	noRuns := newTask("no runs")

	app := fiber.New()
	app.Get("/agents/:id/scheduled-tasks", func(c fiber.Ctx) error {
		c.Locals("user_id", user.ID.String())
		c.Locals("org_id", org.ID.String())
		c.Locals("is_agent_admin", true)
		return handlers.ListOpenHandsScheduledTasks(c)
	})
	_, code, body := doJSON(t, app, "GET", "/agents/"+cfg.ID.String()+"/scheduled-tasks", nil)
	require.Equal(t, fiber.StatusOK, code, string(body))

	var got []struct {
		ID           uuid.UUID  `json:"id"`
		LastRunId    *uuid.UUID `json:"last_run_id"`
		LastThreadId *uuid.UUID `json:"last_thread_id"`
		LastStatus   string     `json:"last_status"`
	}
	require.NoError(t, json.Unmarshal(body, &got))
	require.Len(t, got, 2)
	byID := map[uuid.UUID]int{got[0].ID: 0, got[1].ID: 1}

	a := got[byID[withRuns.ID]]
	require.NotNil(t, a.LastRunId)
	assert.Equal(t, newest.ID, *a.LastRunId, "the newest run, not the first or an arbitrary one")
	assert.Equal(t, model.AgentScheduledTaskRunStatusFailed, a.LastStatus)
	require.NotNil(t, a.LastThreadId)
	assert.Equal(t, thread, *a.LastThreadId, "the newest run that has a thread")

	b := got[byID[noRuns.ID]]
	assert.Nil(t, b.LastRunId)
	assert.Nil(t, b.LastThreadId)
}
