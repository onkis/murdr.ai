package handlers_test

import (
	"bytes"
	"encoding/json"
	"io"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestApiAgentScheduledTasks(t *testing.T) {
	setup, err := setupApiTest()
	require.NoError(t, err)
	require.NoError(t, database.DB.Model(&setup.Users[0]).Update("timezone", "America/Chicago").Error)

	cfg := model.AgentConfig{
		OrgId: setup.Org.ID, UserId: setup.Users[0].ID, Name: "Scheduler API agent",
		Status:   model.OH_AGENT_STATUS_RUNNING,
		Settings: model.AgentSettings{Runner: "opencode", Model: "openai/gpt-5.5", SandboxName: "scheduler-api"},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	boundKey := model.ApiKey{OrgId: setup.Org.ID, UserId: setup.Users[0].ID, AgentId: cfg.ID}
	require.NoError(t, database.DB.Create(&boundKey).Error)

	base := "/api/v1/agent/scheduled-tasks"
	testhelper.AssertRequiresApiKey(t, setup.App, "GET", base)

	resp, err := testhelper.MakeApiRequest(setup.App, "GET", base, setup.ApiKey.Key, nil)
	require.NoError(t, err)
	require.Equal(t, 401, resp.StatusCode, "RequireApiKey rejects a key not bound to an agent")
	resp.Body.Close()

	start := time.Now().Add(24 * time.Hour).Format("2006-01-02T15:04")
	createBody, err := json.Marshal(map[string]any{
		"name": "Weekday pipeline review", "prompt": "Review the pipeline and summarize risks.",
		"schedule": map[string]any{
			"frequency": "weekly", "interval": 1, "starts_at": start,
			"days_of_week": []int{1, 2, 3, 4, 5}, "end_type": "never",
		},
		"notification": map[string]any{"enabled": true, "channel": "email", "email_address": "owner@example.com"},
	})
	require.NoError(t, err)
	post := func(key string) (*model.AgentScheduledTask, int) {
		req, reqErr := testhelper.MakeApiRequestWithHeaders(
			setup.App, "POST", base, boundKey.Key, bytes.NewReader(createBody),
			map[string]string{"Idempotency-Key": key},
		)
		require.NoError(t, reqErr)
		defer req.Body.Close()
		if req.StatusCode != 200 {
			detail, _ := io.ReadAll(req.Body)
			t.Fatalf("create returned %d: %s", req.StatusCode, detail)
		}
		task := &model.AgentScheduledTask{}
		require.NoError(t, json.NewDecoder(req.Body).Decode(task))
		return task, req.StatusCode
	}

	created, _ := post("create-request-1")
	require.True(t, created.Enabled)
	require.Equal(t, cfg.ID, created.AgentConfigId)
	require.Equal(t, "America/Chicago", created.Schedule.Timezone)
	require.True(t, created.Notification.Enabled)
	require.Equal(t, "email", created.Notification.Channel)

	retried, _ := post("create-request-1")
	require.Equal(t, created.ID, retried.ID)
	var taskCount int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTask{}).Where("agent_config_id = ?", cfg.ID).Count(&taskCount).Error)
	require.Equal(t, int64(1), taskCount)

	resp, err = testhelper.MakeApiRequest(setup.App, "GET", base, boundKey.Key, nil)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var listed []model.AgentScheduledTask
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&listed))
	resp.Body.Close()
	require.Len(t, listed, 1)
	require.Equal(t, created.ID, listed[0].ID)

	updateBody := bytes.NewBufferString(`{"enabled":false}`)
	resp, err = testhelper.MakeApiRequest(setup.App, "PUT", base+"/"+created.ID.String(), boundKey.Key, updateBody)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	resp.Body.Close()

	resp, err = testhelper.MakeApiRequest(setup.App, "POST", base+"/"+created.ID.String()+"/run-now", boundKey.Key, nil)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	resp.Body.Close()

	resp, err = testhelper.MakeApiRequest(setup.App, "GET", base+"/"+created.ID.String()+"/runs", boundKey.Key, nil)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	var runs []model.AgentScheduledTaskRun
	require.NoError(t, json.NewDecoder(resp.Body).Decode(&runs))
	resp.Body.Close()
	require.Len(t, runs, 1)

	otherTask := model.AgentScheduledTask{
		OrgId: setup.Org.ID, UserId: setup.Users[1].ID, AgentConfigId: uuid.New(),
		Name: "Other", Prompt: "Other", Enabled: true, Schedule: created.Schedule, NextRunAt: time.Now().Add(time.Hour),
	}
	require.NoError(t, database.DB.Create(&otherTask).Error)
	resp, err = testhelper.MakeApiRequest(setup.App, "DELETE", base+"/"+otherTask.ID.String(), boundKey.Key, nil)
	require.NoError(t, err)
	require.Equal(t, 404, resp.StatusCode)
	resp.Body.Close()

	resp, err = testhelper.MakeApiRequest(setup.App, "DELETE", base+"/"+created.ID.String(), boundKey.Key, nil)
	require.NoError(t, err)
	require.Equal(t, 200, resp.StatusCode)
	resp.Body.Close()
}
