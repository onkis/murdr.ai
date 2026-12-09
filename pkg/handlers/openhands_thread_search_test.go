package handlers_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSearchOpenHandsThreads covers who may search an agent's conversations
// and what the response holds. The matching itself is tested in pkg/model.
func TestSearchOpenHandsThreads(t *testing.T) {
	orgID, userID := uuid.New(), uuid.New()
	cfg := seedOpenHandsAgentWithKey(t, orgID, userID)
	thread := model.AgentConvoThread{AgentConfigId: cfg.ID, Title: "Launch plan"}
	require.NoError(t, database.DB.Create(&thread).Error)
	say := func(agent model.AgentConfig, threadID uuid.UUID, content string) {
		t.Helper()
		require.NoError(t, database.DB.Create(&model.AgentMessageLog{
			OrgId: agent.OrgId, UserId: agent.UserId, AgentConfigId: agent.ID, AgentConvoThreadId: threadID,
			Kind: model.OH_MSG_KIND_USER_PROMPT, Role: model.OH_MSG_ROLE_USER, Content: content,
			Status: model.OH_MSG_STATUS_COMPLETED,
		}).Error)
	}
	say(cfg, thread.ID, "Draft the pelican launch checklist")
	say(cfg, thread.ID, "Add the pelican budget")

	// The same user's other agent: its conversations are not this agent's.
	otherCfg := seedOpenHandsAgentWithKey(t, orgID, userID)
	otherThread := model.AgentConvoThread{AgentConfigId: otherCfg.ID, Title: "Elsewhere"}
	require.NoError(t, database.DB.Create(&otherThread).Error)
	say(otherCfg, otherThread.ID, "A pelican in another agent")

	search := func(app *fiber.App, agentID uuid.UUID, query string) (int, model.AgentThreadSearchResults) {
		t.Helper()
		target := "/agents/" + agentID.String() + "/threads/search?q=" + url.QueryEscape(query)
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, target, nil), fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
		require.NoError(t, err)
		var results model.AgentThreadSearchResults
		if resp.StatusCode == http.StatusOK {
			require.NoError(t, json.NewDecoder(resp.Body).Decode(&results))
		}
		return resp.StatusCode, results
	}

	owner := newOpenHandsTestApp(userID, orgID)
	status, results := search(owner, cfg.ID, "pelican")
	require.Equal(t, http.StatusOK, status)
	require.Len(t, results.Results, 1, "only this agent's threads")
	got := results.Results[0]
	assert.Equal(t, thread.ID, got.ThreadID)
	assert.Equal(t, "Launch plan", got.Title)
	assert.Equal(t, 2, got.MatchCount)
	require.Len(t, got.Matches, 2)
	assert.Equal(t, "Add the pelican budget", got.Matches[0].Snippet)
	assert.False(t, results.Truncated)

	status, results = search(owner, cfg.ID, "  ")
	require.Equal(t, http.StatusOK, status)
	assert.NotNil(t, results.Results, "a blank query answers with an empty list, not null")
	assert.Empty(t, results.Results)

	status, _ = search(newOpenHandsTestApp(uuid.New(), orgID), cfg.ID, "pelican")
	assert.Equal(t, http.StatusNotFound, status, "another user's agent is hidden")

	status, results = search(newOpenHandsScopedTestApp(uuid.New(), orgID, true), cfg.ID, "pelican")
	require.Equal(t, http.StatusOK, status, "an agent admin may search any agent in the org")
	assert.Len(t, results.Results, 1)

	status, _ = search(newOpenHandsScopedTestApp(uuid.New(), uuid.New(), true), cfg.ID, "pelican")
	assert.Equal(t, http.StatusNotFound, status, "another org's admin cannot")

	resp, err := owner.Test(httptest.NewRequest(http.MethodGet, "/agents/not-a-uuid/threads/search?q=pelican", nil), fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	assert.Equal(t, http.StatusBadRequest, resp.StatusCode)

	// A deleted agent keeps its message rows; they must not be searchable.
	require.NoError(t, database.DB.Delete(&cfg).Error)
	status, _ = search(owner, cfg.ID, "pelican")
	assert.Equal(t, http.StatusNotFound, status, "a deleted agent is gone")
}
