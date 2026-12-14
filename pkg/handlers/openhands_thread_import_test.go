package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestImportOpenHandsThreads covers who may import into an agent and how a
// request is answered. What an import writes is tested in pkg/model.
func TestImportOpenHandsThreads(t *testing.T) {
	orgID, userID := uuid.New(), uuid.New()
	cfg := seedOpenHandsAgentWithKey(t, orgID, userID)

	// The body as the page sends it.
	body := func(source, role string) string {
		return `{"source":"` + source + `","conversations":[{
			"external_id":"conv-1","title":"Tapir facts",
			"created_at":"2025-07-28T21:38:55.610947Z","updated_at":"2025-07-28T21:40:00Z",
			"messages":[
				{"role":"` + role + `","content":"What is a tapir?","created_at":"2025-07-28T21:38:55.610947Z"},
				{"role":"assistant","content":"A browsing mammal.","created_at":"2025-07-28T21:39:10Z"}
			]}]}`
	}
	post := func(app *fiber.App, agentID, payload string) (int, model.ThreadImportResult) {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/agents/"+agentID+"/threads/import", bytes.NewReader([]byte(payload)))
		req.Header.Set("Content-Type", "application/json")
		resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
		require.NoError(t, err)
		var result model.ThreadImportResult
		if resp.StatusCode == http.StatusOK {
			require.NoError(t, json.NewDecoder(resp.Body).Decode(&result))
		}
		return resp.StatusCode, result
	}
	threadCount := func() int64 {
		var n int64
		require.NoError(t, database.DB.Model(&model.AgentConvoThread{}).Where("agent_config_id = ?", cfg.ID).Count(&n).Error)
		return n
	}
	owner := newOpenHandsTestApp(userID, orgID)
	good := body("claude", "user")

	status, _ := post(newOpenHandsTestApp(uuid.New(), orgID), cfg.ID.String(), good)
	assert.Equal(t, http.StatusNotFound, status, "another user's agent is hidden")
	status, _ = post(newOpenHandsScopedTestApp(uuid.New(), uuid.New(), true), cfg.ID.String(), good)
	assert.Equal(t, http.StatusNotFound, status, "so is another org's, even to its admin")
	status, _ = post(owner, "not-a-uuid", good)
	assert.Equal(t, http.StatusBadRequest, status)
	for name, bad := range map[string]string{
		"not JSON":       `{"source":`,
		"unknown source": body("chatgpt", "user"),
		"unknown role":   body("claude", "system"),
		"bad date":       `{"source":"claude","conversations":[{"external_id":"c","created_at":"yesterday","messages":[]}]}`,
	} {
		status, _ = post(owner, cfg.ID.String(), bad)
		assert.Equal(t, http.StatusBadRequest, status, name)
	}
	require.Zero(t, threadCount(), "nothing was imported by a refused request")

	status, result := post(owner, cfg.ID.String(), good)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, model.ThreadImportResult{Imported: 1}, result)

	var thread model.AgentConvoThread
	require.NoError(t, database.DB.Where("agent_config_id = ?", cfg.ID).First(&thread).Error)
	assert.Equal(t, "Tapir facts", thread.Title)
	var rows []model.AgentMessageLog
	require.NoError(t, database.DB.Where("agent_convo_thread_id = ?", thread.ID).Order("created_at").Find(&rows).Error)
	require.Len(t, rows, 2)
	assert.Equal(t, orgID, rows[0].OrgId)
	assert.Equal(t, userID, rows[0].UserId, "the importer")
	assert.Equal(t, "A browsing mammal.", rows[1].Content)

	// The thread list tells the page the thread is imported, and not its key.
	listed, err := json.Marshal(thread)
	require.NoError(t, err)
	assert.Contains(t, string(listed), `"import_source":"claude"`)
	assert.Contains(t, string(listed), `"import_context_pending":true`)
	assert.NotContains(t, string(listed), "conv-1")

	// An agent admin may import too; the conversation is already there.
	status, result = post(newOpenHandsScopedTestApp(uuid.New(), orgID, true), cfg.ID.String(), good)
	require.Equal(t, http.StatusOK, status)
	assert.Equal(t, model.ThreadImportResult{Skipped: 1}, result)
	assert.EqualValues(t, 1, threadCount())
}
