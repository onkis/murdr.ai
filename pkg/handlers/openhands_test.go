package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const openHandsLeakSecret = "sk-test-secret-DO-NOT-LEAK"

// newOpenHandsTestApp builds a Fiber app whose routes inject the given user
// and org into fiber.Ctx.Locals before delegating to the real handler — this
// stands in for the full session middleware stack so the handlers can be
// driven directly from a test.
func newOpenHandsTestApp(userID, orgID uuid.UUID) *fiber.App {
	app := fiber.New()
	inject := func(h fiber.Handler) fiber.Handler {
		return func(c fiber.Ctx) error {
			c.Locals("user_id", userID.String())
			c.Locals("org_id", orgID.String())
			return h(c)
		}
	}
	app.Post("/agents", inject(handlers.CreateOpenHandsAgent))
	app.Get("/agents", inject(handlers.ListOpenHandsAgents))
	app.Get("/agents/:id", inject(handlers.GetOpenHandsAgent))
	app.Put("/agents/:id", inject(handlers.UpdateOpenHandsAgent))
	app.Delete("/agents/:id", inject(handlers.DeleteOpenHandsAgent))
	app.Get("/agents/:id/scheduled-tasks", inject(handlers.ListOpenHandsScheduledTasks))
	app.Post("/agents/:id/scheduled-tasks", inject(handlers.CreateOpenHandsScheduledTask))
	app.Put("/agents/:id/scheduled-tasks/:task_id", inject(handlers.UpdateOpenHandsScheduledTask))
	app.Delete("/agents/:id/scheduled-tasks/:task_id", inject(handlers.DeleteOpenHandsScheduledTask))
	app.Post("/agents/:id/scheduled-tasks/:task_id/run-now", inject(handlers.RunOpenHandsScheduledTaskNow))
	app.Get("/agents/:id/scheduled-tasks/:task_id/runs", inject(handlers.ListOpenHandsScheduledTaskRuns))
	app.Post("/agents/:id/messages", inject(handlers.SubmitOpenHandsMessage))
	app.Get("/agents/:id/usage-metrics", inject(handlers.GetOpenHandsAgentUsageMetrics))
	app.Get("/thread/:id/messages/history", inject(handlers.ListOpenHandsMessageHistory))
	return app
}

// newOpenHandsScopedTestApp is like newOpenHandsTestApp but also injects the
// is_agent_admin local, letting a test drive the handlers as either an agent
// admin or an ordinary user.
func newOpenHandsScopedTestApp(userID, orgID uuid.UUID, isAgentAdmin bool) *fiber.App {
	app := fiber.New()
	inject := func(h fiber.Handler) fiber.Handler {
		return func(c fiber.Ctx) error {
			c.Locals("user_id", userID.String())
			c.Locals("org_id", orgID.String())
			c.Locals("is_agent_admin", isAgentAdmin)
			return h(c)
		}
	}
	app.Post("/agents", inject(handlers.CreateOpenHandsAgent))
	app.Get("/agents", inject(handlers.ListOpenHandsAgents))
	app.Delete("/agents/bulk-delete", inject(handlers.BulkDestroyAgents))
	app.Put("/agents/bulk-set-model", inject(handlers.BulkSetAgentsModel))
	app.Put("/agents/bulk-set-credit-limits", inject(handlers.BulkSetAgentsCreditLimits))
	app.Get("/agents/:id", inject(handlers.GetOpenHandsAgent))
	app.Put("/agents/:id", inject(handlers.UpdateOpenHandsAgent))
	app.Get("/agents/:id/subagents", inject(handlers.ListOpenHandsAgentSubagents))
	app.Put("/agents/:id/subagents/:name", inject(handlers.SetOpenHandsAgentSubagentEnabled))
	return app
}

// subagentStates returns the enabled state of each subagent from a list response.
func subagentStates(t *testing.T, body io.Reader) map[string]bool {
	t.Helper()
	var listed []agentruntime.SubagentView
	require.NoError(t, json.NewDecoder(body).Decode(&listed))
	out := map[string]bool{}
	for _, view := range listed {
		require.NotEmpty(t, view.Label, "subagent %q has no label for the Customize tab", view.Name)
		out[view.Name] = view.IsEnabled
	}
	return out
}

func listOpenHandsAgentIDs(t *testing.T, app *fiber.App, target string) map[uuid.UUID]bool {
	t.Helper()
	req := httptest.NewRequest("GET", target, nil)
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	var listed []struct {
		model.AgentConfig
		OwnerName string `json:"owner_name"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&listed))
	ids := map[uuid.UUID]bool{}
	for _, item := range listed {
		ids[item.ID] = true
	}
	return ids
}

// TestOpenHandsAgents_OwnerScoping verifies the agent-admin boundary: ordinary
// users see and can fetch only their own agents (the ?user_id= param is ignored
// for them), while agent admins see every agent in the org and can narrow to a
// single owner with ?user_id=.
func TestOpenHandsAgents_OwnerScoping(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	alice := setup.Users[0]
	bob := setup.Users[1]

	aliceAgent := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
	bobAgent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)

	t.Run("non-admin sees only own agents", func(t *testing.T) {
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		ids := listOpenHandsAgentIDs(t, app, "/agents")
		assert.True(t, ids[aliceAgent.ID], "alice must see her own agent")
		assert.False(t, ids[bobAgent.ID], "alice must not see bob's agent")

		// The owner filter param must be ignored for a non-admin.
		ids = listOpenHandsAgentIDs(t, app, "/agents?user_id="+bob.ID.String())
		assert.True(t, ids[aliceAgent.ID], "non-admin user_id param must be ignored")
		assert.False(t, ids[bobAgent.ID], "non-admin must never see another owner via user_id")
	})

	t.Run("non-admin cannot fetch another user's agent", func(t *testing.T) {
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)
		req := httptest.NewRequest("GET", "/agents/"+bobAgent.ID.String(), nil)
		res, err := app.Test(req)
		require.NoError(t, err)
		defer res.Body.Close()
		assert.Equal(t, fiber.StatusNotFound, res.StatusCode)
	})

	t.Run("agent admin sees all agents and can filter by owner", func(t *testing.T) {
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, true)

		ids := listOpenHandsAgentIDs(t, app, "/agents")
		assert.True(t, ids[aliceAgent.ID], "admin must see alice's agent")
		assert.True(t, ids[bobAgent.ID], "admin must see bob's agent")

		ids = listOpenHandsAgentIDs(t, app, "/agents?user_id="+bob.ID.String())
		assert.False(t, ids[aliceAgent.ID], "owner filter must exclude other owners")
		assert.True(t, ids[bobAgent.ID], "owner filter must include the selected owner")
	})

	t.Run("agent admin can fetch another user's agent", func(t *testing.T) {
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, true)
		req := httptest.NewRequest("GET", "/agents/"+bobAgent.ID.String(), nil)
		res, err := app.Test(req)
		require.NoError(t, err)
		defer res.Body.Close()
		assert.Equal(t, fiber.StatusOK, res.StatusCode)
	})
}

func seedOpenHandsAgentWithKey(t *testing.T, orgID, userID uuid.UUID) model.AgentConfig {
	t.Helper()
	cfg := model.AgentConfig{
		OrgId:  orgID,
		UserId: userID,
		Name:   "leak-test-agent",
		Status: model.OH_AGENT_STATUS_NOTFOUND,
		Settings: model.AgentSettings{
			Model:    "anthropic/claude-sonnet-4-5-20250929",
			APIKey:   openHandsLeakSecret,
			BaseURL:  "https://api.example.com",
			MaxIters: 50,
			Runner:   "claude",
		},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	return cfg
}

// TestOpenHandsAgentSubagents covers the Sub-Agents card of the Customize tab.
// A subagent is configuration rather than an installed file, so the owner may
// change it while the agent has no sandbox.
func TestOpenHandsAgentSubagents(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	owner := setup.Users[0]
	seeded := seedOpenHandsAgentWithKey(t, org.ID, owner.ID)
	require.Empty(t, seeded.Settings.SandboxName, "this test covers an agent that is not running")

	app := newOpenHandsScopedTestApp(owner.ID, org.ID, false)
	url := "/agents/" + seeded.ID.String() + "/subagents"

	put := func(t *testing.T, name string, enabled bool) *http.Response {
		t.Helper()
		body, err := json.Marshal(map[string]bool{"is_enabled": enabled})
		require.NoError(t, err)
		req := httptest.NewRequest("PUT", url+"/"+name, bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		require.NoError(t, err)
		return res
	}

	// The subagent registry ships empty, so the list is empty and every name,
	// including the removed product-specific ones, is unknown.
	t.Run("list is empty", func(t *testing.T) {
		res, err := app.Test(httptest.NewRequest("GET", url, nil))
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Empty(t, subagentStates(t, res.Body))
	})

	t.Run("an unknown name is not found", func(t *testing.T) {
		for _, name := range []string{"no-such-agent", "tiga-list-builder", "tiga-email-writer"} {
			res := put(t, name, true)
			res.Body.Close()
			assert.Equal(t, fiber.StatusNotFound, res.StatusCode, name)
		}
	})

	// The Edit Agent modal saves the whole settings object. Subagent choices
	// belong to the dedicated endpoint, so a general save must not drop them.
	t.Run("a general settings save keeps the choices", func(t *testing.T) {
		choices := map[string]bool{"custom-subagent": true}
		var stored model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", seeded.ID).First(&stored).Error)
		stored.Settings.Subagents = choices
		require.NoError(t, database.DB.Save(&stored).Error)

		body, err := json.Marshal(handlers.UpdateOpenHandsAgentRequest{
			Settings: &model.AgentSettings{Model: "anthropic/claude-opus-4-1"},
		})
		require.NoError(t, err)
		req := httptest.NewRequest("PUT", "/agents/"+seeded.ID.String(), bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		require.NoError(t, err)
		res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", seeded.ID).First(&persisted).Error)
		assert.Equal(t, "anthropic/claude-opus-4-1", persisted.Settings.Model)
		assert.Equal(t, choices, persisted.Settings.Subagents)
	})
}

// TestOpenHandsAgentResponses_RedactAPIKey is the regression guard for the
// API-key leak fix. It seeds a config with a known secret, exercises every
// JSON-returning handler, and asserts the secret is blanked in the response
// while non-secret fields round-trip and the underlying DB row is unchanged.
//
// Create provisions a sandbox via agentruntime.ProvisionSandbox, which is a
// no-op without a sandbox engine, so it funnels through the same redactAgent helper
// as the covered handlers.
func TestOpenHandsAgentResponses_RedactAPIKey(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	org := setup.Org
	app := newOpenHandsTestApp(user.ID, org.ID)

	seeded := seedOpenHandsAgentWithKey(t, org.ID, user.ID)

	// 1. List — seeded config must appear with api_key blanked.
	t.Run("ListOpenHandsAgents", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/agents", nil)
		res, err := app.Test(req)
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		// Decode into a struct that carries the owner_name the list
		// endpoint joins on, in addition to the embedded config fields.
		var listed []struct {
			model.AgentConfig
			OwnerName string `json:"owner_name"`
		}
		require.NoError(t, json.NewDecoder(res.Body).Decode(&listed))
		require.NotEmpty(t, listed)
		found := false
		for _, item := range listed {
			assert.Empty(t, item.Settings.APIKey, "list leaked api_key for %s", item.ID)
			if item.ID == seeded.ID {
				found = true
				assert.Equal(t, "https://api.example.com", item.Settings.BaseURL,
					"BaseURL must pass through unredacted")
				assert.Equal(t, "anthropic/claude-sonnet-4-5-20250929", item.Settings.Model,
					"Model must pass through unredacted")
				assert.Equal(t, user.Name, item.OwnerName,
					"list must surface the owning user's name")
				assert.True(t, item.HasApiKey,
					"has_api_key must stand in for the redacted api_key so SetModelModal can tell a BYOK agent apart")
			}
		}
		assert.True(t, found, "seeded agent missing from list response")
	})

	// 2. Get — single fetch must redact.
	t.Run("GetOpenHandsAgent", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/agents/"+seeded.ID.String(), nil)
		res, err := app.Test(req)
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		got := decodeOpenHandsAgent(t, res.Body)
		assert.Empty(t, got.Settings.APIKey)
		assert.Equal(t, "https://api.example.com", got.Settings.BaseURL)
		assert.True(t, got.HasApiKey, "has_api_key must be true for a BYOK agent even though api_key is redacted")
	})

	// 3. Update — body sends empty APIKey so the handler preserves the
	// stored key (no provider validation hop); response must still redact.
	t.Run("UpdateOpenHandsAgent", func(t *testing.T) {
		body, err := json.Marshal(handlers.UpdateOpenHandsAgentRequest{
			Name: "leak-test-agent-renamed",
			Settings: &model.AgentSettings{
				Model:   "anthropic/claude-sonnet-4-5-20250929",
				BaseURL: "https://api.example.com",
				// APIKey intentionally blank → handler restores prevKey.
			},
		})
		require.NoError(t, err)
		req := httptest.NewRequest("PUT", "/agents/"+seeded.ID.String(), bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		got := decodeOpenHandsAgent(t, res.Body)
		assert.Empty(t, got.Settings.APIKey)
		assert.Equal(t, "https://api.example.com", got.Settings.BaseURL)
		assert.Equal(t, "leak-test-agent-renamed", got.Name)
		assert.True(t, got.HasApiKey, "has_api_key must stay true when the update preserves the existing key")
	})

	// 4. Create — exercises the redaction wiring on the create path. The
	// request must omit APIKey so agentruntime.ValidateProviderKey is skipped
	// (no network in tests); the response should still come back redacted.
	t.Run("CreateOpenHandsAgent", func(t *testing.T) {
		body, err := json.Marshal(handlers.CreateOpenHandsAgentRequest{
			Name: "newly-created-no-key",
			Settings: model.AgentSettings{
				Model:   "anthropic/claude-sonnet-4-5-20250929",
				BaseURL: "https://api.example.com",
			},
		})
		require.NoError(t, err)
		req := httptest.NewRequest("POST", "/agents", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		require.NoError(t, err)
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		got := decodeOpenHandsAgent(t, res.Body)
		assert.Empty(t, got.Settings.APIKey)
		assert.Equal(t, "https://api.example.com", got.Settings.BaseURL)
		assert.False(t, got.HasApiKey, "has_api_key must be false for an agent created without a key")
	})

	// 5. The seeded DB row must still hold the real key — redaction is a
	// response-only transform; it must not clobber persistence.
	persisted := model.AgentConfig{}
	require.NoError(t, database.DB.Where("id = ?", seeded.ID).First(&persisted).Error)
	assert.Equal(t, openHandsLeakSecret, persisted.Settings.APIKey,
		"DB row should still hold the original API key after redacted responses")
}

// TestUpdateOpenHandsAgent_CreditLimits verifies PUT /agents/:id persists
// agent_credit_limits — the field UpdateOpenHandsAgent previously ignored
// entirely (it only read Name and Settings off the request body).
func TestUpdateOpenHandsAgent_CreditLimits(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	org := setup.Org
	app := newOpenHandsTestApp(user.ID, org.ID)

	seeded := seedOpenHandsAgentWithKey(t, org.ID, user.ID)

	body, err := json.Marshal(handlers.UpdateOpenHandsAgentRequest{
		CreditLimits: &model.AgentCreditLimitSettings{
			DailyLimit:  500,
			WeeklyLimit: 2000,
		},
	})
	require.NoError(t, err)
	req := httptest.NewRequest("PUT", "/agents/"+seeded.ID.String(), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	got := decodeOpenHandsAgent(t, res.Body)
	assert.Equal(t, 500, got.CreditLimits.DailyLimit)
	assert.Equal(t, 2000, got.CreditLimits.WeeklyLimit)

	persisted := model.AgentConfig{}
	require.NoError(t, database.DB.Where("id = ?", seeded.ID).First(&persisted).Error)
	assert.Equal(t, 500, persisted.CreditLimits.DailyLimit)
	assert.Equal(t, 2000, persisted.CreditLimits.WeeklyLimit)
}

// putOpenHandsAgentCreditLimits issues a PUT /agents/:id whose body is just
// { "agent_credit_limits": limits }, mirroring what EditAgentModal.vue /
// OpenHandsAgentPage.vue's Customize tab actually send.
func putOpenHandsAgentCreditLimits(t *testing.T, app *fiber.App, agentID uuid.UUID, limits model.AgentCreditLimitSettings) *http.Response {
	t.Helper()
	body, err := json.Marshal(handlers.UpdateOpenHandsAgentRequest{CreditLimits: &limits})
	require.NoError(t, err)
	req := httptest.NewRequest("PUT", "/agents/"+agentID.String(), bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	return res
}

// TestUpdateOpenHandsAgent_CreditLimitsLockedByAdmin covers the
// is_credit_limit_locked_by_admin enforcement in UpdateOpenHandsAgent: only
// an agent admin may ever set the flag (on or off), and once an agent is
// locked, a non-admin owner's credit-limit update is rejected outright
// rather than silently dropping just the lock field.
func TestUpdateOpenHandsAgent_CreditLimitsLockedByAdmin(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	owner := setup.Users[0]
	admin := setup.Users[1]

	seedLocked := func(t *testing.T) model.AgentConfig {
		t.Helper()
		agent := seedOpenHandsAgentWithKey(t, org.ID, owner.ID)
		agent.CreditLimits = model.AgentCreditLimitSettings{DailyLimit: 1000, IsCreditLimitLockedByAdmin: true}
		require.NoError(t, database.DB.Save(&agent).Error)
		return agent
	}

	t.Run("non-admin owner cannot lock their own unlocked agent", func(t *testing.T) {
		agent := seedOpenHandsAgentWithKey(t, org.ID, owner.ID)
		app := newOpenHandsScopedTestApp(owner.ID, org.ID, false)

		res := putOpenHandsAgentCreditLimits(t, app, agent.ID, model.AgentCreditLimitSettings{
			DailyLimit:                 500,
			IsCreditLimitLockedByAdmin: true,
		})
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode, "an unlocked agent's own credit-limit edit must still succeed")

		got := decodeOpenHandsAgent(t, res.Body)
		assert.Equal(t, 500, got.CreditLimits.DailyLimit, "the numeric field the owner sent must still apply")
		assert.False(t, got.CreditLimits.IsCreditLimitLockedByAdmin, "a non-admin's attempt to set the lock must be silently dropped, not honored")

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.False(t, persisted.CreditLimits.IsCreditLimitLockedByAdmin)
	})

	t.Run("agent admin can lock an agent", func(t *testing.T) {
		agent := seedOpenHandsAgentWithKey(t, org.ID, owner.ID)
		app := newOpenHandsScopedTestApp(admin.ID, org.ID, true)

		res := putOpenHandsAgentCreditLimits(t, app, agent.ID, model.AgentCreditLimitSettings{
			DailyLimit:                 500,
			IsCreditLimitLockedByAdmin: true,
		})
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		got := decodeOpenHandsAgent(t, res.Body)
		assert.True(t, got.CreditLimits.IsCreditLimitLockedByAdmin)

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.True(t, persisted.CreditLimits.IsCreditLimitLockedByAdmin)
	})

	t.Run("non-admin owner is rejected outright once locked", func(t *testing.T) {
		agent := seedLocked(t)
		app := newOpenHandsScopedTestApp(owner.ID, org.ID, false)

		res := putOpenHandsAgentCreditLimits(t, app, agent.ID, model.AgentCreditLimitSettings{DailyLimit: 9999})
		defer res.Body.Close()
		assert.Equal(t, fiber.StatusForbidden, res.StatusCode)

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.Equal(t, 1000, persisted.CreditLimits.DailyLimit, "the rejected update must not have changed anything")
		assert.True(t, persisted.CreditLimits.IsCreditLimitLockedByAdmin)
	})

	t.Run("non-admin owner cannot unlock their own agent by omitting the field", func(t *testing.T) {
		agent := seedLocked(t)
		app := newOpenHandsScopedTestApp(owner.ID, org.ID, false)

		// IsCreditLimitLockedByAdmin defaults to false (zero value) in this
		// payload — a non-admin sending an object without it must not sneak
		// an unlock through; the whole update is rejected while locked.
		res := putOpenHandsAgentCreditLimits(t, app, agent.ID, model.AgentCreditLimitSettings{DailyLimit: 1000})
		defer res.Body.Close()
		assert.Equal(t, fiber.StatusForbidden, res.StatusCode)

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.True(t, persisted.CreditLimits.IsCreditLimitLockedByAdmin, "must still be locked")
	})

	t.Run("agent admin can unlock a locked agent, restoring owner access", func(t *testing.T) {
		agent := seedLocked(t)
		adminApp := newOpenHandsScopedTestApp(admin.ID, org.ID, true)

		res := putOpenHandsAgentCreditLimits(t, adminApp, agent.ID, model.AgentCreditLimitSettings{
			DailyLimit:                 1000,
			IsCreditLimitLockedByAdmin: false,
		})
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.False(t, persisted.CreditLimits.IsCreditLimitLockedByAdmin)

		ownerApp := newOpenHandsScopedTestApp(owner.ID, org.ID, false)
		res2 := putOpenHandsAgentCreditLimits(t, ownerApp, agent.ID, model.AgentCreditLimitSettings{DailyLimit: 2000})
		defer res2.Body.Close()
		assert.Equal(t, fiber.StatusOK, res2.StatusCode, "owner should be able to edit again once unlocked")

		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.Equal(t, 2000, persisted.CreditLimits.DailyLimit)
	})
}

// TestCreateOpenHandsAgent_CreditLimitsLockedByAdmin covers the
// is_credit_limit_locked_by_admin gate on POST /agents: it defaults to
// unlocked when omitted, only an agent admin may set it, and a non-admin
// including it in the request at all is rejected outright — with no agent
// config left behind by the rejected request.
func TestCreateOpenHandsAgent_CreditLimitsLockedByAdmin(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	owner := setup.Users[0]
	admin := setup.Users[1]

	createAgent := func(t *testing.T, app *fiber.App, name string, locked *bool) *http.Response {
		t.Helper()
		body, err := json.Marshal(handlers.CreateOpenHandsAgentRequest{
			Name:                       name,
			IsCreditLimitLockedByAdmin: locked,
		})
		require.NoError(t, err)
		req := httptest.NewRequest("POST", "/agents", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		require.NoError(t, err)
		return res
	}

	t.Run("omitted defaults to unlocked", func(t *testing.T) {
		app := newOpenHandsScopedTestApp(owner.ID, org.ID, false)
		res := createAgent(t, app, "unlocked-agent", nil)
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		got := decodeOpenHandsAgent(t, res.Body)
		assert.False(t, got.CreditLimits.IsCreditLimitLockedByAdmin)
	})

	t.Run("non-admin including the field at all is forbidden and creates nothing", func(t *testing.T) {
		app := newOpenHandsScopedTestApp(owner.ID, org.ID, false)

		var before int64
		require.NoError(t, database.DB.Model(&model.AgentConfig{}).Where("org_id = ?", org.ID).Count(&before).Error)

		res := createAgent(t, app, "should-not-exist", boolPtr(false))
		defer res.Body.Close()
		assert.Equal(t, fiber.StatusForbidden, res.StatusCode)

		var after int64
		require.NoError(t, database.DB.Model(&model.AgentConfig{}).Where("org_id = ?", org.ID).Count(&after).Error)
		assert.Equal(t, before, after, "a rejected create must not leave a dangling agent config")
	})

	t.Run("agent admin can create an already-locked agent", func(t *testing.T) {
		app := newOpenHandsScopedTestApp(admin.ID, org.ID, true)
		res := createAgent(t, app, "locked-at-creation", boolPtr(true))
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		got := decodeOpenHandsAgent(t, res.Body)
		assert.True(t, got.CreditLimits.IsCreditLimitLockedByAdmin)

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", got.ID).First(&persisted).Error)
		assert.True(t, persisted.CreditLimits.IsCreditLimitLockedByAdmin)
	})
}

func insertOpenHandsApiUse(t *testing.T, orgId, agentId uuid.UUID, feature string, creditsUsed int) {
	t.Helper()
	use := model.ApiUse{
		OrgId:       orgId,
		AgentId:     uuid.NullUUID{UUID: agentId, Valid: true},
		Feature:     feature,
		CreditsUsed: creditsUsed,
	}
	require.NoError(t, database.DB.Table("api_uses").Create(&use).Error)
	require.NoError(t, database.DB.Table("api_uses").Where("id = ?", use.ID).Update("created_at", time.Now()).Error)
}

// TestGetOpenHandsAgentUsageMetrics_ByFeature verifies the usage-metrics
// route surfaces the per-feature credit breakdown as three separate
// daily/weekly/absolute arrays (model.AgentFeatureCredit) alongside the
// existing daily/weekly totals, and that it's scoped to the requesting agent.
func TestGetOpenHandsAgentUsageMetrics_ByFeature(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	org := setup.Org
	app := newOpenHandsTestApp(user.ID, org.ID)

	seeded := seedOpenHandsAgentWithKey(t, org.ID, user.ID)
	insertOpenHandsApiUse(t, org.ID, seeded.ID, "web_search", 100)
	insertOpenHandsApiUse(t, org.ID, seeded.ID, "openhands_agent", 400)

	req := httptest.NewRequest("GET", "/agents/"+seeded.ID.String()+"/usage-metrics", nil)
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	var got handlers.OpenHandsAgentUsageMetrics
	require.NoError(t, json.NewDecoder(res.Body).Decode(&got))

	assert.Equal(t, int64(500), got.AgentDailyCreditsSpent)
	for _, byFeature := range [][]model.AgentFeatureCredit{
		got.AgentCreditsByFeatureDaily,
		got.AgentCreditsByFeatureWeekly,
		got.AgentCreditsByFeatureAbsolute,
	} {
		require.Len(t, byFeature, 2)
		assert.Equal(t, "openhands_agent", byFeature[0].Feature)
		assert.Equal(t, int64(400), byFeature[0].Credits)
		assert.Equal(t, "web_search", byFeature[1].Feature)
		assert.Equal(t, int64(100), byFeature[1].Credits)
	}
}

// TestGetOpenHandsAgentUsageMetrics_ByFeatureEmptyIsArray guards against the
// by-feature fields regressing to JSON `null` (e.g. via a nil slice) when an
// agent has no usage yet — the frontend iterates them with v-for, which
// tolerates an empty array but a `null` would be a behavior change on the wire.
func TestGetOpenHandsAgentUsageMetrics_ByFeatureEmptyIsArray(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	org := setup.Org
	app := newOpenHandsTestApp(user.ID, org.ID)

	seeded := seedOpenHandsAgentWithKey(t, org.ID, user.ID)

	req := httptest.NewRequest("GET", "/agents/"+seeded.ID.String()+"/usage-metrics", nil)
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	body, err := io.ReadAll(res.Body)
	require.NoError(t, err)

	var raw map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(body, &raw))
	for _, field := range []string{
		"agent_credits_by_feature_daily",
		"agent_credits_by_feature_weekly",
		"agent_credits_by_feature_absolute",
	} {
		assert.Equal(t, "[]", string(raw[field]), "%s should serialize as an empty array, not null", field)
	}
}

// TestGetOpenHandsAgentUsageMetrics_ByFeatureScopedToAgent verifies that
// another agent's usage in the same org doesn't leak into this agent's
// per-feature breakdown, matching the daily/weekly totals' existing scoping.
func TestGetOpenHandsAgentUsageMetrics_ByFeatureScopedToAgent(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	org := setup.Org
	app := newOpenHandsTestApp(user.ID, org.ID)

	seeded := seedOpenHandsAgentWithKey(t, org.ID, user.ID)
	otherAgent := seedOpenHandsAgentWithKey(t, org.ID, user.ID)
	insertOpenHandsApiUse(t, org.ID, otherAgent.ID, "web_search", 9999)

	req := httptest.NewRequest("GET", "/agents/"+seeded.ID.String()+"/usage-metrics", nil)
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	var got handlers.OpenHandsAgentUsageMetrics
	require.NoError(t, json.NewDecoder(res.Body).Decode(&got))

	assert.Equal(t, int64(0), got.AgentDailyCreditsSpent)
	assert.Empty(t, got.AgentCreditsByFeatureDaily)
	assert.Empty(t, got.AgentCreditsByFeatureWeekly)
	assert.Empty(t, got.AgentCreditsByFeatureAbsolute)
}

func TestOpenHandsScheduledTasks_CRUDRunNowAndScoping(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	alice := setup.Users[0]
	bob := setup.Users[1]
	require.NoError(t, database.DB.Model(&alice).Update("timezone", "America/Chicago").Error)
	app := newOpenHandsTestApp(alice.ID, org.ID)
	bobApp := newOpenHandsTestApp(bob.ID, org.ID)

	aliceAgent := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
	bobAgent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
	startAt := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Minute)

	body, err := json.Marshal(fiber.Map{
		"name":    "Monday account scan",
		"prompt":  "Find three warm target accounts.",
		"enabled": true,
		"schedule": fiber.Map{
			"frequency":    model.AgentScheduleFrequencyWeekly,
			"interval":     2,
			"timezone":     "UTC",
			"starts_at":    startAt.Format("2006-01-02T15:04"),
			"days_of_week": []int{1},
			"end_type":     model.AgentScheduleEndNever,
		},
		"notification": model.AgentScheduledTaskNotificationConfig{
			Enabled:      true,
			Channel:      " Email ",
			EmailAddress: " owner@example.com ",
		},
	})
	require.NoError(t, err)
	req := httptest.NewRequest("POST", "/agents/"+aliceAgent.ID.String()+"/scheduled-tasks", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	if res.StatusCode != fiber.StatusOK {
		detail, _ := io.ReadAll(res.Body)
		t.Fatalf("create scheduled task returned %d: %s", res.StatusCode, detail)
	}
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	var created model.AgentScheduledTask
	require.NoError(t, json.NewDecoder(res.Body).Decode(&created))
	assert.Equal(t, aliceAgent.ID, created.AgentConfigId)
	assert.Equal(t, org.ID, created.OrgId)
	assert.Equal(t, alice.ID, created.UserId)
	assert.Equal(t, 2, created.Schedule.Interval)
	assert.Equal(t, "America/Chicago", created.Schedule.Timezone)
	assert.True(t, created.Notification.Enabled)
	assert.Equal(t, model.AgentScheduledTaskNotificationChannelEmail, created.Notification.Channel)
	assert.Equal(t, "owner@example.com", created.Notification.EmailAddress)
	assert.False(t, created.NextRunAt.IsZero())
	scheduleJSON, err := json.Marshal(created.Schedule)
	require.NoError(t, err)
	assert.Contains(t, string(scheduleJSON), "timezone")
	assert.Contains(t, string(scheduleJSON), "starts_at")

	req = httptest.NewRequest("GET", "/agents/"+aliceAgent.ID.String()+"/scheduled-tasks", nil)
	res, err = app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	var listed []model.AgentScheduledTask
	require.NoError(t, json.NewDecoder(res.Body).Decode(&listed))
	require.Len(t, listed, 1)
	assert.Equal(t, created.ID, listed[0].ID)

	req = httptest.NewRequest("GET", "/agents/"+aliceAgent.ID.String()+"/scheduled-tasks", nil)
	res, err = bobApp.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	assert.Equal(t, fiber.StatusNotFound, res.StatusCode)

	updateBody, err := json.Marshal(fiber.Map{
		"enabled": false,
		"schedule": fiber.Map{
			"frequency":    model.AgentScheduleFrequencyDaily,
			"interval":     1,
			"timezone":     "UTC",
			"starts_at":    startAt.Add(time.Hour).Format("2006-01-02T15:04"),
			"days_of_week": []int{1},
			"end_type":     model.AgentScheduleEndNever,
		},
		"notification": model.AgentScheduledTaskNotificationConfig{
			Enabled: false,
		},
	})
	require.NoError(t, err)
	req = httptest.NewRequest("PUT", "/agents/"+aliceAgent.ID.String()+"/scheduled-tasks/"+created.ID.String(), bytes.NewReader(updateBody))
	req.Header.Set("Content-Type", "application/json")
	res, err = app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	var updated model.AgentScheduledTask
	require.NoError(t, json.NewDecoder(res.Body).Decode(&updated))
	assert.False(t, updated.Enabled)
	assert.Equal(t, "America/Chicago", updated.Schedule.Timezone)
	chicago, err := time.LoadLocation("America/Chicago")
	require.NoError(t, err)
	expectedUpdatedStart, err := time.ParseInLocation("2006-01-02T15:04", startAt.Add(time.Hour).Format("2006-01-02T15:04"), chicago)
	require.NoError(t, err)
	assert.True(t, expectedUpdatedStart.Equal(updated.Schedule.StartsAt))
	assert.False(t, updated.Notification.Enabled)
	assert.Empty(t, updated.Notification.EmailAddress)
	nextBeforeManual := updated.NextRunAt

	req = httptest.NewRequest("POST", "/agents/"+aliceAgent.ID.String()+"/scheduled-tasks/"+created.ID.String()+"/run-now", nil)
	res, err = app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	var run model.AgentScheduledTaskRun
	require.NoError(t, json.NewDecoder(res.Body).Decode(&run))
	assert.Equal(t, created.ID, run.AgentScheduledTaskId)
	assert.Equal(t, model.AgentScheduledTaskRunTriggerManual, run.Trigger)
	assert.Equal(t, model.AgentScheduledTaskRunStatusQueued, run.Status)
	require.NotNil(t, run.JobId)

	var job model.Job
	require.NoError(t, database.DB.Where("id = ?", *run.JobId).First(&job).Error)
	assert.Equal(t, "agent-scheduled-task-run", job.Channel)

	var persisted model.AgentScheduledTask
	require.NoError(t, database.DB.Where("id = ?", created.ID).First(&persisted).Error)
	assert.True(t, persisted.NextRunAt.Equal(nextBeforeManual), "manual run must not change next_run_at")

	runThread := model.AgentConvoThread{AgentConfigId: aliceAgent.ID, Title: "Scheduled run"}
	require.NoError(t, database.DB.Create(&runThread).Error)
	require.NoError(t, database.DB.Model(&run).Update("agent_convo_thread_id", runThread.ID).Error)

	req = httptest.NewRequest("GET", "/agents/"+aliceAgent.ID.String()+"/scheduled-tasks", nil)
	res, err = app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	var summaries []struct {
		ID           uuid.UUID  `json:"id"`
		LastRunID    *uuid.UUID `json:"last_run_id"`
		LastThreadID *uuid.UUID `json:"last_thread_id"`
		LastStatus   string     `json:"last_status"`
		LastError    string     `json:"last_error"`
	}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&summaries))
	require.Len(t, summaries, 1)
	require.Equal(t, created.ID, summaries[0].ID)
	require.Equal(t, run.ID, *summaries[0].LastRunID)
	require.Equal(t, runThread.ID, *summaries[0].LastThreadID)
	require.Equal(t, model.AgentScheduledTaskRunStatusQueued, summaries[0].LastStatus)
	require.Empty(t, summaries[0].LastError)

	req = httptest.NewRequest("POST", "/agents/"+aliceAgent.ID.String()+"/scheduled-tasks/"+created.ID.String()+"/run-now", nil)
	res, err = app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	var duplicateRun model.AgentScheduledTaskRun
	require.NoError(t, json.NewDecoder(res.Body).Decode(&duplicateRun))
	assert.Equal(t, run.ID, duplicateRun.ID, "run-now should return the existing active run instead of queueing a duplicate")

	var runCount int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("agent_scheduled_task_id = ?", created.ID).
		Count(&runCount).Error)
	assert.Equal(t, int64(1), runCount)

	req = httptest.NewRequest("GET", "/agents/"+aliceAgent.ID.String()+"/scheduled-tasks/"+created.ID.String()+"/runs", nil)
	res, err = app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	var runs []model.AgentScheduledTaskRun
	require.NoError(t, json.NewDecoder(res.Body).Decode(&runs))
	require.Len(t, runs, 1)
	assert.Equal(t, run.ID, runs[0].ID)

	req = httptest.NewRequest("GET", "/agents/"+aliceAgent.ID.String()+"/scheduled-tasks/"+created.ID.String()+"/runs", nil)
	res, err = bobApp.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	assert.Equal(t, fiber.StatusNotFound, res.StatusCode)

	req = httptest.NewRequest("GET", "/agents/"+bobAgent.ID.String()+"/scheduled-tasks", nil)
	res, err = app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	assert.Equal(t, fiber.StatusNotFound, res.StatusCode)

	req = httptest.NewRequest("DELETE", "/agents/"+aliceAgent.ID.String()+"/scheduled-tasks/"+created.ID.String(), nil)
	res, err = app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	req = httptest.NewRequest("GET", "/agents/"+aliceAgent.ID.String()+"/scheduled-tasks", nil)
	res, err = app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	require.NoError(t, json.NewDecoder(res.Body).Decode(&listed))
	assert.Empty(t, listed)
}

func TestDeleteOpenHandsAgentSoftDeletesScheduledTasks(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	org := setup.Org
	app := newOpenHandsTestApp(user.ID, org.ID)
	agent := seedOpenHandsAgentWithKey(t, org.ID, user.ID)

	task := model.AgentScheduledTask{
		OrgId:         org.ID,
		UserId:        user.ID,
		AgentConfigId: agent.ID,
		Name:          "Daily scan",
		Prompt:        "Find accounts.",
		Enabled:       true,
		Schedule: model.AgentTaskSchedule{
			Frequency: model.AgentScheduleFrequencyDaily,
			Interval:  1,
		},
		CreatedAt: time.Date(2025, 1, 1, 14, 0, 0, 0, time.UTC),
	}
	task.Schedule.Timezone = "America/New_York"
	task.Schedule.StartsAt = time.Now().UTC().Add(time.Hour)
	task.Schedule.EndType = model.AgentScheduleEndNever
	require.NoError(t, task.PrepareSchedule(time.Now().UTC()))
	require.NoError(t, database.DB.Create(&task).Error)

	req := httptest.NewRequest("DELETE", "/agents/"+agent.ID.String(), nil)
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	var deletedTask model.AgentScheduledTask
	require.NoError(t, database.DB.Unscoped().Where("id = ?", task.ID).First(&deletedTask).Error)
	assert.True(t, deletedTask.DeletedAt.Valid)
}

// bulkDeleteAgents issues a DELETE /agents/bulk-delete with the given request
// body and decodes the {"deleted": N} response.
func bulkDeleteAgents(t *testing.T, app *fiber.App, body handlers.BulkDestroyAgentsRequest) (*http.Response, map[string]int) {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest("DELETE", "/agents/bulk-delete", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	var decoded map[string]int
	require.NoError(t, json.NewDecoder(res.Body).Decode(&decoded))
	return res, decoded
}

// TestBulkDestroyAgents covers DELETE /agents/bulk-delete: explicit ids are
// re-scoped to the caller's own agents unless they're an agent admin, and
// select_all resolves to "every agent the caller's list view would show,
// minus excluded_agent_ids" — mirroring BulkDestroyPeople's ids/excluded_ids/
// select_all shape, without needing the caller to already know every id.
func TestBulkDestroyAgents(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	alice := setup.Users[0]
	bob := setup.Users[1]

	t.Run("explicit ids only ever delete the caller's own agents", func(t *testing.T) {
		aliceAgent := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		bobAgent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkDeleteAgents(t, app, handlers.BulkDestroyAgentsRequest{
			AgentIds: []uuid.UUID{aliceAgent.ID, bobAgent.ID},
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, 1, decoded["deleted"], "only alice's own agent should be deleted")

		var alicePersisted, bobPersisted model.AgentConfig
		assert.Error(t, database.DB.Where("id = ?", aliceAgent.ID).First(&alicePersisted).Error, "alice's agent should be gone")
		assert.NoError(t, database.DB.Where("id = ?", bobAgent.ID).First(&bobPersisted).Error, "bob's agent must be untouched")
	})

	t.Run("agent admin can bulk delete another user's agent via explicit id", func(t *testing.T) {
		bobAgent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, true)

		res, decoded := bulkDeleteAgents(t, app, handlers.BulkDestroyAgentsRequest{
			AgentIds: []uuid.UUID{bobAgent.ID},
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, 1, decoded["deleted"])

		var persisted model.AgentConfig
		assert.Error(t, database.DB.Where("id = ?", bobAgent.ID).First(&persisted).Error)
	})

	t.Run("select_all deletes every matching agent except excluded_agent_ids", func(t *testing.T) {
		keep := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		toDelete1 := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		toDelete2 := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		bobAgent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkDeleteAgents(t, app, handlers.BulkDestroyAgentsRequest{
			SelectAll:        true,
			ExcludedAgentIds: []uuid.UUID{keep.ID},
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, 2, decoded["deleted"])

		var kept model.AgentConfig
		assert.NoError(t, database.DB.Where("id = ?", keep.ID).First(&kept).Error, "excluded agent must survive")

		for _, id := range []uuid.UUID{toDelete1.ID, toDelete2.ID} {
			var persisted model.AgentConfig
			assert.Error(t, database.DB.Where("id = ?", id).First(&persisted).Error, "non-excluded agent should be deleted")
		}

		var bobPersisted model.AgentConfig
		assert.NoError(t, database.DB.Where("id = ?", bobAgent.ID).First(&bobPersisted).Error,
			"select_all must stay scoped to the caller's own agents for a non-admin")
	})

	t.Run("select_all respects search_term scoping", func(t *testing.T) {
		match := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		match.Name = "renamed-to-match"
		require.NoError(t, database.DB.Save(&match).Error)
		noMatch := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkDeleteAgents(t, app, handlers.BulkDestroyAgentsRequest{
			SelectAll:  true,
			SearchTerm: "renamed-to-match",
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, 1, decoded["deleted"])

		var deleted, kept model.AgentConfig
		assert.Error(t, database.DB.Where("id = ?", match.ID).First(&deleted).Error)
		assert.NoError(t, database.DB.Where("id = ?", noMatch.ID).First(&kept).Error,
			"agent not matching search_term must survive")
	})

	t.Run("select_all respects the owner (user_id) filter, org-wide admin", func(t *testing.T) {
		// Fresh org so this owner-scoped select_all isn't polluted by other
		// subtests' agents (they only ever narrow by search_term/ids, not
		// owner, so they'd otherwise leak into an unfiltered-by-search select_all).
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]
		bob := setup.Users[1]

		aliceAgent := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		bobAgent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, true)

		res, decoded := bulkDeleteAgents(t, app, handlers.BulkDestroyAgentsRequest{
			SelectAll: true,
			UserId:    bob.ID,
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, 1, decoded["deleted"], "select_all with a user_id filter must only delete that owner's agents")

		var alicePersisted, bobPersisted model.AgentConfig
		assert.NoError(t, database.DB.Where("id = ?", aliceAgent.ID).First(&alicePersisted).Error,
			"agent outside the owner filter must survive")
		assert.Error(t, database.DB.Where("id = ?", bobAgent.ID).First(&bobPersisted).Error,
			"agent matching the owner filter should be deleted")
	})

	t.Run("select_all respects the status filter", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]

		running := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		running.Status = model.OH_AGENT_STATUS_RUNNING
		require.NoError(t, database.DB.Save(&running).Error)
		errored := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		errored.Status = model.OH_AGENT_STATUS_ERRORED
		require.NoError(t, database.DB.Save(&errored).Error)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkDeleteAgents(t, app, handlers.BulkDestroyAgentsRequest{
			SelectAll: true,
			Status:    intPtr(model.OH_AGENT_STATUS_RUNNING),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, 1, decoded["deleted"])

		var runningPersisted, erroredPersisted model.AgentConfig
		assert.Error(t, database.DB.Where("id = ?", running.ID).First(&runningPersisted).Error,
			"matching-status agent should be deleted")
		assert.NoError(t, database.DB.Where("id = ?", errored.ID).First(&erroredPersisted).Error,
			"non-matching-status agent must survive")
	})

	t.Run("no ids and no select_all is a no-op", func(t *testing.T) {
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)
		res, decoded := bulkDeleteAgents(t, app, handlers.BulkDestroyAgentsRequest{})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, 0, decoded["deleted"])
	})
}

// bulkSetAgentsModel issues a PUT /agents/bulk-set-model with the given
// request body and decodes the {"updated": N} response.
func bulkSetAgentsModel(t *testing.T, app *fiber.App, body handlers.BulkSetAgentsModelRequest) (*http.Response, map[string]int64) {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest("PUT", "/agents/bulk-set-model", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	rawBody, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 400 {
		t.Logf("bulk-set-model error body: %s", rawBody)
	}
	var decoded map[string]int64
	json.Unmarshal(rawBody, &decoded) //nolint:errcheck // best-effort; error responses have no such body
	return res, decoded
}

// TestBulkSetAgentsModel covers PUT /agents/bulk-set-model: same
// ids/excluded_ids/select_all/search_term scoping as TestBulkDestroyAgents
// (explicit ids and select_all both stay within the caller's own agents
// unless they're an agent admin), plus model-specific validation and the
// fact that only the "model" key inside settings changes.
func TestBulkSetAgentsModel(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	alice := setup.Users[0]
	bob := setup.Users[1]

	t.Run("explicit ids only ever update the caller's own agents", func(t *testing.T) {
		aliceAgent := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		bobAgent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkSetAgentsModel(t, app, handlers.BulkSetAgentsModelRequest{
			AgentIds: []uuid.UUID{aliceAgent.ID, bobAgent.ID},
			Model:    "anthropic/claude-opus-4-8",
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"], "only alice's own agent should be updated")

		var alicePersisted, bobPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", aliceAgent.ID).First(&alicePersisted).Error)
		assert.Equal(t, "anthropic/claude-opus-4-8", alicePersisted.Settings.Model)
		require.NoError(t, database.DB.Where("id = ?", bobAgent.ID).First(&bobPersisted).Error)
		assert.Equal(t, bobAgent.Settings.Model, bobPersisted.Settings.Model, "bob's agent must be untouched")
	})

	t.Run("agent admin can bulk set model on another user's agent via explicit id", func(t *testing.T) {
		bobAgent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, true)

		res, decoded := bulkSetAgentsModel(t, app, handlers.BulkSetAgentsModelRequest{
			AgentIds: []uuid.UUID{bobAgent.ID},
			Model:    "anthropic/claude-opus-4-8",
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", bobAgent.ID).First(&persisted).Error)
		assert.Equal(t, "anthropic/claude-opus-4-8", persisted.Settings.Model)
	})

	t.Run("select_all updates every matching agent except excluded_agent_ids", func(t *testing.T) {
		// Fresh org — unlike TestBulkDestroyAgents, updated agents aren't
		// removed, so reusing the outer org/alice would let earlier subtests'
		// agents leak into this plain (no search_term) select_all.
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]
		bob := setup.Users[1]

		keep := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		toUpdate1 := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		toUpdate2 := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		bobAgent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkSetAgentsModel(t, app, handlers.BulkSetAgentsModelRequest{
			SelectAll:        true,
			ExcludedAgentIds: []uuid.UUID{keep.ID},
			Model:            "anthropic/claude-opus-4-8",
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(2), decoded["updated"])

		var kept model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", keep.ID).First(&kept).Error)
		assert.Equal(t, keep.Settings.Model, kept.Settings.Model, "excluded agent's model must be unchanged")

		for _, id := range []uuid.UUID{toUpdate1.ID, toUpdate2.ID} {
			var persisted model.AgentConfig
			require.NoError(t, database.DB.Where("id = ?", id).First(&persisted).Error)
			assert.Equal(t, "anthropic/claude-opus-4-8", persisted.Settings.Model)
		}

		var bobPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", bobAgent.ID).First(&bobPersisted).Error)
		assert.Equal(t, bobAgent.Settings.Model, bobPersisted.Settings.Model,
			"select_all must stay scoped to the caller's own agents for a non-admin")
	})

	t.Run("select_all respects search_term scoping", func(t *testing.T) {
		match := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		match.Name = "renamed-to-match-model"
		require.NoError(t, database.DB.Save(&match).Error)
		noMatch := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkSetAgentsModel(t, app, handlers.BulkSetAgentsModelRequest{
			SelectAll:  true,
			SearchTerm: "renamed-to-match-model",
			Model:      "anthropic/claude-opus-4-8",
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])

		var updated, kept model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", match.ID).First(&updated).Error)
		assert.Equal(t, "anthropic/claude-opus-4-8", updated.Settings.Model)
		require.NoError(t, database.DB.Where("id = ?", noMatch.ID).First(&kept).Error)
		assert.Equal(t, noMatch.Settings.Model, kept.Settings.Model, "agent not matching search_term must survive")
	})

	t.Run("select_all respects the owner (user_id) filter, org-wide admin", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]
		bob := setup.Users[1]

		aliceAgent := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		bobAgent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, true)

		res, decoded := bulkSetAgentsModel(t, app, handlers.BulkSetAgentsModelRequest{
			SelectAll: true,
			UserId:    bob.ID,
			Model:     "anthropic/claude-opus-4-8",
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"], "select_all with a user_id filter must only update that owner's agents")

		var alicePersisted, bobPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", aliceAgent.ID).First(&alicePersisted).Error)
		assert.Equal(t, aliceAgent.Settings.Model, alicePersisted.Settings.Model, "agent outside the owner filter must be unchanged")
		require.NoError(t, database.DB.Where("id = ?", bobAgent.ID).First(&bobPersisted).Error)
		assert.Equal(t, "anthropic/claude-opus-4-8", bobPersisted.Settings.Model, "agent matching the owner filter should be updated")
	})

	t.Run("select_all respects the status filter", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]

		running := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		running.Status = model.OH_AGENT_STATUS_RUNNING
		require.NoError(t, database.DB.Save(&running).Error)
		errored := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		errored.Status = model.OH_AGENT_STATUS_ERRORED
		require.NoError(t, database.DB.Save(&errored).Error)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkSetAgentsModel(t, app, handlers.BulkSetAgentsModelRequest{
			SelectAll: true,
			Status:    intPtr(model.OH_AGENT_STATUS_RUNNING),
			Model:     "anthropic/claude-opus-4-8",
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])

		var runningPersisted, erroredPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", running.ID).First(&runningPersisted).Error)
		assert.Equal(t, "anthropic/claude-opus-4-8", runningPersisted.Settings.Model)
		require.NoError(t, database.DB.Where("id = ?", errored.ID).First(&erroredPersisted).Error)
		assert.Equal(t, errored.Settings.Model, erroredPersisted.Settings.Model, "non-matching-status agent must be unchanged")
	})

	t.Run("blank model is rejected", func(t *testing.T) {
		agent := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, _ := bulkSetAgentsModel(t, app, handlers.BulkSetAgentsModelRequest{
			AgentIds: []uuid.UUID{agent.ID},
			Model:    "   ",
		})
		assert.Equal(t, fiber.StatusBadRequest, res.StatusCode)

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.Equal(t, agent.Settings.Model, persisted.Settings.Model)
	})

	t.Run("no ids and no select_all is a no-op", func(t *testing.T) {
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)
		res, decoded := bulkSetAgentsModel(t, app, handlers.BulkSetAgentsModelRequest{
			Model: "anthropic/claude-opus-4-8",
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(0), decoded["updated"])
	})

	t.Run("other settings fields survive a model change", func(t *testing.T) {
		agent := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkSetAgentsModel(t, app, handlers.BulkSetAgentsModelRequest{
			AgentIds: []uuid.UUID{agent.ID},
			Model:    "anthropic/claude-opus-4-8",
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.Equal(t, "anthropic/claude-opus-4-8", persisted.Settings.Model)
		assert.Equal(t, agent.Settings.APIKey, persisted.Settings.APIKey)
		assert.Equal(t, agent.Settings.BaseURL, persisted.Settings.BaseURL)
		assert.Equal(t, agent.Settings.MaxIters, persisted.Settings.MaxIters)
	})
}

func intPtr(n int) *int    { return &n }
func boolPtr(b bool) *bool { return &b }

// bulkSetAgentsCreditLimits issues a PUT /agents/bulk-set-credit-limits with
// the given request body and decodes the {"updated": N} response.
func bulkSetAgentsCreditLimits(t *testing.T, app *fiber.App, body handlers.BulkSetAgentsCreditLimitsRequest) (*http.Response, map[string]int64) {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest("PUT", "/agents/bulk-set-credit-limits", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	rawBody, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 400 {
		t.Logf("bulk-set-credit-limits error body: %s", rawBody)
	}
	var decoded map[string]int64
	json.Unmarshal(rawBody, &decoded) //nolint:errcheck // best-effort; error responses have no such body
	return res, decoded
}

// TestBulkSetAgentsCreditLimits covers PUT /agents/bulk-set-credit-limits:
// same ids/excluded_ids/select_all/search_term scoping as
// TestBulkSetAgentsModel, plus that only the provided limit(s) change and
// session_limit is never touched.
func TestBulkSetAgentsCreditLimits(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	alice := setup.Users[0]
	bob := setup.Users[1]

	seedAgentWithLimits := func(t *testing.T, orgID, userID uuid.UUID) model.AgentConfig {
		t.Helper()
		agent := seedOpenHandsAgentWithKey(t, orgID, userID)
		agent.CreditLimits = model.AgentCreditLimitSettings{
			SessionLimit:         1000,
			DailyLimit:           10000,
			DailyLimitEnabled:    true,
			WeeklyLimit:          50000,
			WeeklyLimitEnabled:   true,
			AbsoluteLimit:        200000,
			AbsoluteLimitEnabled: true,
		}
		require.NoError(t, database.DB.Save(&agent).Error)
		return agent
	}

	t.Run("explicit ids only ever update the caller's own agents", func(t *testing.T) {
		aliceAgent := seedAgentWithLimits(t, org.ID, alice.ID)
		bobAgent := seedAgentWithLimits(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			AgentIds:          []uuid.UUID{aliceAgent.ID, bobAgent.ID},
			DailyLimit:        intPtr(20000),
			DailyLimitEnabled: boolPtr(true),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"], "only alice's own agent should be updated")

		var alicePersisted, bobPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", aliceAgent.ID).First(&alicePersisted).Error)
		assert.Equal(t, 20000, alicePersisted.CreditLimits.DailyLimit)
		require.NoError(t, database.DB.Where("id = ?", bobAgent.ID).First(&bobPersisted).Error)
		assert.Equal(t, bobAgent.CreditLimits.DailyLimit, bobPersisted.CreditLimits.DailyLimit, "bob's agent must be untouched")
	})

	t.Run("agent admin can bulk set limits on another user's agent via explicit id", func(t *testing.T) {
		bobAgent := seedAgentWithLimits(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, true)

		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			AgentIds:          []uuid.UUID{bobAgent.ID},
			DailyLimit:        intPtr(20000),
			DailyLimitEnabled: boolPtr(true),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", bobAgent.ID).First(&persisted).Error)
		assert.Equal(t, 20000, persisted.CreditLimits.DailyLimit)
		assert.True(t, persisted.CreditLimits.DailyLimitEnabled)
	})

	t.Run("daily_limit without daily_limit_enabled is a bad request", func(t *testing.T) {
		agent := seedAgentWithLimits(t, org.ID, alice.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, _ := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			AgentIds:   []uuid.UUID{agent.ID},
			DailyLimit: intPtr(20000),
		})
		assert.Equal(t, fiber.StatusBadRequest, res.StatusCode)

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.Equal(t, agent.CreditLimits.DailyLimit, persisted.CreditLimits.DailyLimit)
	})

	t.Run("select_all updates every matching agent except excluded_agent_ids", func(t *testing.T) {
		// Fresh org — updated agents aren't removed, so reusing the outer
		// org/alice would let earlier subtests' agents leak into this plain
		// (no search_term) select_all.
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]
		bob := setup.Users[1]

		keep := seedAgentWithLimits(t, org.ID, alice.ID)
		toUpdate1 := seedAgentWithLimits(t, org.ID, alice.ID)
		toUpdate2 := seedAgentWithLimits(t, org.ID, alice.ID)
		bobAgent := seedAgentWithLimits(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			SelectAll:          true,
			ExcludedAgentIds:   []uuid.UUID{keep.ID},
			WeeklyLimit:        intPtr(75000),
			WeeklyLimitEnabled: boolPtr(true),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(2), decoded["updated"])

		var kept model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", keep.ID).First(&kept).Error)
		assert.Equal(t, keep.CreditLimits.WeeklyLimit, kept.CreditLimits.WeeklyLimit, "excluded agent's limit must be unchanged")

		for _, id := range []uuid.UUID{toUpdate1.ID, toUpdate2.ID} {
			var persisted model.AgentConfig
			require.NoError(t, database.DB.Where("id = ?", id).First(&persisted).Error)
			assert.Equal(t, 75000, persisted.CreditLimits.WeeklyLimit)
		}

		var bobPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", bobAgent.ID).First(&bobPersisted).Error)
		assert.Equal(t, bobAgent.CreditLimits.WeeklyLimit, bobPersisted.CreditLimits.WeeklyLimit,
			"select_all must stay scoped to the caller's own agents for a non-admin")
	})

	t.Run("select_all respects search_term scoping", func(t *testing.T) {
		match := seedAgentWithLimits(t, org.ID, alice.ID)
		match.Name = "renamed-to-match-limits"
		require.NoError(t, database.DB.Save(&match).Error)
		noMatch := seedAgentWithLimits(t, org.ID, alice.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			SelectAll:            true,
			SearchTerm:           "renamed-to-match-limits",
			AbsoluteLimit:        intPtr(300000),
			AbsoluteLimitEnabled: boolPtr(true),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])

		var updated, kept model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", match.ID).First(&updated).Error)
		assert.Equal(t, 300000, updated.CreditLimits.AbsoluteLimit)
		require.NoError(t, database.DB.Where("id = ?", noMatch.ID).First(&kept).Error)
		assert.Equal(t, noMatch.CreditLimits.AbsoluteLimit, kept.CreditLimits.AbsoluteLimit, "agent not matching search_term must survive")
	})

	t.Run("select_all respects the owner (user_id) filter, org-wide admin", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]
		bob := setup.Users[1]

		aliceAgent := seedAgentWithLimits(t, org.ID, alice.ID)
		bobAgent := seedAgentWithLimits(t, org.ID, bob.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, true)

		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			SelectAll:         true,
			UserId:            bob.ID,
			DailyLimit:        intPtr(20000),
			DailyLimitEnabled: boolPtr(true),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"], "select_all with a user_id filter must only update that owner's agents")

		var alicePersisted, bobPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", aliceAgent.ID).First(&alicePersisted).Error)
		assert.Equal(t, aliceAgent.CreditLimits.DailyLimit, alicePersisted.CreditLimits.DailyLimit, "agent outside the owner filter must be unchanged")
		require.NoError(t, database.DB.Where("id = ?", bobAgent.ID).First(&bobPersisted).Error)
		assert.Equal(t, 20000, bobPersisted.CreditLimits.DailyLimit, "agent matching the owner filter should be updated")
	})

	t.Run("select_all respects the status filter", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]

		running := seedAgentWithLimits(t, org.ID, alice.ID)
		running.Status = model.OH_AGENT_STATUS_RUNNING
		require.NoError(t, database.DB.Save(&running).Error)
		errored := seedAgentWithLimits(t, org.ID, alice.ID)
		errored.Status = model.OH_AGENT_STATUS_ERRORED
		require.NoError(t, database.DB.Save(&errored).Error)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			SelectAll:         true,
			Status:            intPtr(model.OH_AGENT_STATUS_RUNNING),
			DailyLimit:        intPtr(20000),
			DailyLimitEnabled: boolPtr(true),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])

		var runningPersisted, erroredPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", running.ID).First(&runningPersisted).Error)
		assert.Equal(t, 20000, runningPersisted.CreditLimits.DailyLimit)
		require.NoError(t, database.DB.Where("id = ?", errored.ID).First(&erroredPersisted).Error)
		assert.Equal(t, errored.CreditLimits.DailyLimit, erroredPersisted.CreditLimits.DailyLimit, "non-matching-status agent must be unchanged")
	})

	t.Run("no limit fields provided is a bad request", func(t *testing.T) {
		agent := seedAgentWithLimits(t, org.ID, alice.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, _ := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			AgentIds: []uuid.UUID{agent.ID},
		})
		assert.Equal(t, fiber.StatusBadRequest, res.StatusCode)
	})

	t.Run("a negative limit is rejected", func(t *testing.T) {
		agent := seedAgentWithLimits(t, org.ID, alice.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, _ := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			AgentIds:   []uuid.UUID{agent.ID},
			DailyLimit: intPtr(-1),
		})
		assert.Equal(t, fiber.StatusBadRequest, res.StatusCode)

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.Equal(t, agent.CreditLimits.DailyLimit, persisted.CreditLimits.DailyLimit)
	})

	t.Run("no ids and no select_all is a no-op", func(t *testing.T) {
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)
		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			DailyLimit:        intPtr(20000),
			DailyLimitEnabled: boolPtr(true),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(0), decoded["updated"])
	})

	t.Run("session_limit and other fields survive a partial update", func(t *testing.T) {
		agent := seedAgentWithLimits(t, org.ID, alice.ID)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		// Disabling here (not just changing the number) exercises the case
		// this whole *Enabled split exists for: the number is still sent and
		// persisted, but enforcement should now treat it as off.
		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			AgentIds:          []uuid.UUID{agent.ID},
			DailyLimit:        intPtr(20000),
			DailyLimitEnabled: boolPtr(false),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.Equal(t, 20000, persisted.CreditLimits.DailyLimit)
		assert.False(t, persisted.CreditLimits.DailyLimitEnabled)
		assert.Equal(t, agent.CreditLimits.SessionLimit, persisted.CreditLimits.SessionLimit)
		assert.Equal(t, agent.CreditLimits.WeeklyLimit, persisted.CreditLimits.WeeklyLimit)
		assert.Equal(t, agent.CreditLimits.WeeklyLimitEnabled, persisted.CreditLimits.WeeklyLimitEnabled)
		assert.Equal(t, agent.CreditLimits.AbsoluteLimit, persisted.CreditLimits.AbsoluteLimit)
		assert.Equal(t, agent.CreditLimits.AbsoluteLimitEnabled, persisted.CreditLimits.AbsoluteLimitEnabled)
	})
}

// TestBulkSetAgentsCreditLimits_LockedByAdmin covers the
// is_credit_limit_locked_by_admin behavior of PUT
// /agents/bulk-set-credit-limits: only an agent admin may set it (a
// lock-only request with no numeric fields is accepted from an admin), a
// non-admin including the field at all is rejected outright, and a locked
// agent is excluded from a non-admin's other bulk edits but not an admin's.
func TestBulkSetAgentsCreditLimits_LockedByAdmin(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	alice := setup.Users[0]
	admin := setup.Users[1]

	seedAgent := func(t *testing.T, locked bool) model.AgentConfig {
		t.Helper()
		agent := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		agent.CreditLimits = model.AgentCreditLimitSettings{
			DailyLimit:                 10000,
			DailyLimitEnabled:          true,
			IsCreditLimitLockedByAdmin: locked,
		}
		require.NoError(t, database.DB.Save(&agent).Error)
		return agent
	}

	t.Run("non-admin including the field at all is forbidden, even false", func(t *testing.T) {
		agent := seedAgent(t, false)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, _ := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			AgentIds:                   []uuid.UUID{agent.ID},
			IsCreditLimitLockedByAdmin: boolPtr(false),
		})
		assert.Equal(t, fiber.StatusForbidden, res.StatusCode)
	})

	t.Run("agent admin can bulk-lock with no numeric fields", func(t *testing.T) {
		a := seedAgent(t, false)
		b := seedAgent(t, false)
		app := newOpenHandsScopedTestApp(admin.ID, org.ID, true)

		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			AgentIds:                   []uuid.UUID{a.ID, b.ID},
			IsCreditLimitLockedByAdmin: boolPtr(true),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(2), decoded["updated"])

		for _, id := range []uuid.UUID{a.ID, b.ID} {
			var persisted model.AgentConfig
			require.NoError(t, database.DB.Where("id = ?", id).First(&persisted).Error)
			assert.True(t, persisted.CreditLimits.IsCreditLimitLockedByAdmin)
			assert.Equal(t, 10000, persisted.CreditLimits.DailyLimit, "untouched numeric fields must survive a lock-only update")
		}
	})

	t.Run("agent admin can bulk-unlock", func(t *testing.T) {
		agent := seedAgent(t, true)
		app := newOpenHandsScopedTestApp(admin.ID, org.ID, true)

		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			AgentIds:                   []uuid.UUID{agent.ID},
			IsCreditLimitLockedByAdmin: boolPtr(false),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.False(t, persisted.CreditLimits.IsCreditLimitLockedByAdmin)
	})

	t.Run("a locked agent is excluded from a non-admin's other bulk edits", func(t *testing.T) {
		locked := seedAgent(t, true)
		unlocked := seedAgent(t, false)
		app := newOpenHandsScopedTestApp(alice.ID, org.ID, false)

		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			AgentIds:          []uuid.UUID{locked.ID, unlocked.ID},
			DailyLimit:        intPtr(20000),
			DailyLimitEnabled: boolPtr(true),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"], "only the unlocked agent should be updated")

		var lockedPersisted, unlockedPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", locked.ID).First(&lockedPersisted).Error)
		assert.Equal(t, 10000, lockedPersisted.CreditLimits.DailyLimit, "locked agent must be untouched")
		require.NoError(t, database.DB.Where("id = ?", unlocked.ID).First(&unlockedPersisted).Error)
		assert.Equal(t, 20000, unlockedPersisted.CreditLimits.DailyLimit)
	})

	t.Run("an agent admin can still bulk-edit an already-locked agent's numeric limits", func(t *testing.T) {
		agent := seedAgent(t, true)
		app := newOpenHandsScopedTestApp(admin.ID, org.ID, true)

		res, decoded := bulkSetAgentsCreditLimits(t, app, handlers.BulkSetAgentsCreditLimitsRequest{
			AgentIds:          []uuid.UUID{agent.ID},
			DailyLimit:        intPtr(20000),
			DailyLimitEnabled: boolPtr(true),
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.Equal(t, 20000, persisted.CreditLimits.DailyLimit)
		assert.True(t, persisted.CreditLimits.IsCreditLimitLockedByAdmin, "editing limits must not incidentally unlock the agent")
	})
}

// newOpenHandsAdminTestApp is like newOpenHandsScopedTestApp but lets a test
// set is_admin and is_agent_admin independently — BulkAssignAgentsOwner is
// gated on is_agent_admin alone; is_admin is passed through so tests can
// confirm a plain org admin (without the agent-admin flag) is still forbidden.
func newOpenHandsAdminTestApp(userID, orgID uuid.UUID, isAdmin, isAgentAdmin bool) *fiber.App {
	app := fiber.New()
	app.Put("/agents/bulk-assign-owner", func(c fiber.Ctx) error {
		c.Locals("user_id", userID.String())
		c.Locals("org_id", orgID.String())
		c.Locals("is_admin", isAdmin)
		c.Locals("is_agent_admin", isAgentAdmin)
		return handlers.BulkAssignAgentsOwner(c)
	})
	return app
}

func bulkAssignAgentsOwner(t *testing.T, app *fiber.App, body handlers.BulkAssignAgentsOwnerRequest) (*http.Response, map[string]int64) {
	t.Helper()
	raw, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest("PUT", "/agents/bulk-assign-owner", bytes.NewReader(raw))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	rawBody, _ := io.ReadAll(res.Body)
	if res.StatusCode >= 400 {
		t.Logf("bulk-assign-owner error body: %s", rawBody)
	}
	var decoded map[string]int64
	json.Unmarshal(rawBody, &decoded) //nolint:errcheck // best-effort; some responses (403/400) have no such body
	return res, decoded
}

// TestBulkAssignAgentsOwner covers PUT /agents/bulk-assign-owner: it's gated
// on is_agent_admin alone — a plain org admin (is_admin without
// is_agent_admin) is forbidden, same as an ordinary owner, who can never
// reassign their own agents to someone else — and it validates the new
// owner belongs to the org.
func TestBulkAssignAgentsOwner(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	alice := setup.Users[0]
	bob := setup.Users[1]
	carol := setup.Users[2]

	t.Run("neither admin flag is forbidden", func(t *testing.T) {
		agent := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		app := newOpenHandsAdminTestApp(alice.ID, org.ID, false, false)

		res, _ := bulkAssignAgentsOwner(t, app, handlers.BulkAssignAgentsOwnerRequest{
			AgentIds:   []uuid.UUID{agent.ID},
			NewOwnerId: bob.ID,
		})
		assert.Equal(t, fiber.StatusForbidden, res.StatusCode)
	})

	t.Run("org admin (is_admin) without agent-admin flag is forbidden", func(t *testing.T) {
		agent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsAdminTestApp(alice.ID, org.ID, true, false)

		res, _ := bulkAssignAgentsOwner(t, app, handlers.BulkAssignAgentsOwnerRequest{
			AgentIds:   []uuid.UUID{agent.ID},
			NewOwnerId: carol.ID,
		})
		assert.Equal(t, fiber.StatusForbidden, res.StatusCode)

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.Equal(t, bob.ID, persisted.UserId, "owner must be unchanged when caller lacks agent-admin")
	})

	t.Run("agent admin (is_agent_admin) can reassign", func(t *testing.T) {
		agent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsAdminTestApp(alice.ID, org.ID, false, true)

		res, decoded := bulkAssignAgentsOwner(t, app, handlers.BulkAssignAgentsOwnerRequest{
			AgentIds:   []uuid.UUID{agent.ID},
			NewOwnerId: carol.ID,
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])
	})

	t.Run("moves the agent's API key to the new owner and drops its cached identity", func(t *testing.T) {
		agent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		key := model.ApiKey{UserId: bob.ID, OrgId: org.ID, AgentId: agent.ID}
		require.NoError(t, database.DB.Create(&key).Error)
		otherKey := model.ApiKey{UserId: bob.ID, OrgId: org.ID} // human key, not an agent's
		require.NoError(t, database.DB.Create(&otherKey).Error)

		cacheKey := "apikey:" + key.Key
		require.NoError(t, database.REDIS.Set(context.Background(), cacheKey, "stale", time.Minute).Err())

		app := newOpenHandsAdminTestApp(alice.ID, org.ID, false, true)
		res, _ := bulkAssignAgentsOwner(t, app, handlers.BulkAssignAgentsOwnerRequest{
			AgentIds:   []uuid.UUID{agent.ID},
			NewOwnerId: carol.ID,
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		var persistedKey model.ApiKey
		require.NoError(t, database.DB.Where("id = ?", key.ID).First(&persistedKey).Error)
		assert.Equal(t, carol.ID, persistedKey.UserId, "agent key must follow the new owner")

		var persistedOther model.ApiKey
		require.NoError(t, database.DB.Where("id = ?", otherKey.ID).First(&persistedOther).Error)
		assert.Equal(t, bob.ID, persistedOther.UserId, "non-agent keys must be untouched")

		exists, err := database.REDIS.Exists(context.Background(), cacheKey).Result()
		require.NoError(t, err)
		assert.Zero(t, exists, "cached key identity must be cleared")
	})

	t.Run("RequireApiKey resolves the agent's key to the new owner after reassignment", func(t *testing.T) {
		agent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		key := model.ApiKey{UserId: bob.ID, OrgId: org.ID, AgentId: agent.ID}
		require.NoError(t, database.DB.Create(&key).Error)

		whoami := fiber.New()
		whoami.Get("/api/v1/agent/whoami", middleware.RequireApiKey, func(c fiber.Ctx) error {
			return c.SendString(c.Locals("user_id").(string))
		})
		whoAmI := func() string {
			res, err := testhelper.MakeApiRequest(whoami, "GET", "/api/v1/agent/whoami", key.Key, nil)
			require.NoError(t, err)
			defer res.Body.Close()
			raw, _ := io.ReadAll(res.Body)
			require.Equal(t, fiber.StatusOK, res.StatusCode, string(raw))
			return string(raw)
		}
		require.Equal(t, bob.ID.String(), whoAmI(), "primes the cache with the old owner")

		app := newOpenHandsAdminTestApp(alice.ID, org.ID, false, true)
		res, _ := bulkAssignAgentsOwner(t, app, handlers.BulkAssignAgentsOwnerRequest{
			AgentIds:   []uuid.UUID{agent.ID},
			NewOwnerId: carol.ID,
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		assert.Equal(t, carol.ID.String(), whoAmI(), "agent must now act as the new owner")
	})

	t.Run("missing new_owner_id is a bad request", func(t *testing.T) {
		app := newOpenHandsAdminTestApp(alice.ID, org.ID, false, true)
		res, _ := bulkAssignAgentsOwner(t, app, handlers.BulkAssignAgentsOwnerRequest{
			SelectAll: true,
		})
		assert.Equal(t, fiber.StatusBadRequest, res.StatusCode)
	})

	t.Run("new_owner_id outside the org is a bad request", func(t *testing.T) {
		outsider := uuid.New()
		agent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsAdminTestApp(alice.ID, org.ID, false, true)

		res, _ := bulkAssignAgentsOwner(t, app, handlers.BulkAssignAgentsOwnerRequest{
			AgentIds:   []uuid.UUID{agent.ID},
			NewOwnerId: outsider,
		})
		assert.Equal(t, fiber.StatusBadRequest, res.StatusCode)

		var persisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", agent.ID).First(&persisted).Error)
		assert.Equal(t, bob.ID, persisted.UserId, "owner must be unchanged when new_owner_id is invalid")
	})

	t.Run("select_all reassigns every matching agent except excluded_agent_ids, org-wide", func(t *testing.T) {
		keep := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		reassign1 := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		reassign2 := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsAdminTestApp(alice.ID, org.ID, false, true)

		res, decoded := bulkAssignAgentsOwner(t, app, handlers.BulkAssignAgentsOwnerRequest{
			SelectAll:        true,
			ExcludedAgentIds: []uuid.UUID{keep.ID},
			NewOwnerId:       carol.ID,
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.GreaterOrEqual(t, decoded["updated"], int64(2))

		var keptPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", keep.ID).First(&keptPersisted).Error)
		assert.Equal(t, alice.ID, keptPersisted.UserId, "excluded agent's owner must be unchanged")

		for _, id := range []uuid.UUID{reassign1.ID, reassign2.ID} {
			var persisted model.AgentConfig
			require.NoError(t, database.DB.Where("id = ?", id).First(&persisted).Error)
			assert.Equal(t, carol.ID, persisted.UserId, "non-excluded agent must be reassigned to carol")
		}
	})

	t.Run("select_all respects the owner (user_id) filter via filter_user_id", func(t *testing.T) {
		// Fresh org — reassignments aren't removed, so reusing the outer
		// org/alice would let earlier subtests' agents leak into this
		// unfiltered-by-search select_all.
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]
		bob := setup.Users[1]
		carol := setup.Users[2]

		aliceAgent := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		bobAgent := seedOpenHandsAgentWithKey(t, org.ID, bob.ID)
		app := newOpenHandsAdminTestApp(alice.ID, org.ID, false, true)

		res, decoded := bulkAssignAgentsOwner(t, app, handlers.BulkAssignAgentsOwnerRequest{
			SelectAll:    true,
			FilterUserId: bob.ID,
			NewOwnerId:   carol.ID,
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"], "select_all with a user_id filter must only reassign that owner's agents")

		var alicePersisted, bobPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", aliceAgent.ID).First(&alicePersisted).Error)
		assert.Equal(t, alice.ID, alicePersisted.UserId, "agent outside the owner filter must be unchanged")
		require.NoError(t, database.DB.Where("id = ?", bobAgent.ID).First(&bobPersisted).Error)
		assert.Equal(t, carol.ID, bobPersisted.UserId, "agent matching the owner filter should be reassigned")
	})

	t.Run("select_all respects the status filter", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]
		carol := setup.Users[2]

		running := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		running.Status = model.OH_AGENT_STATUS_RUNNING
		require.NoError(t, database.DB.Save(&running).Error)
		errored := seedOpenHandsAgentWithKey(t, org.ID, alice.ID)
		errored.Status = model.OH_AGENT_STATUS_ERRORED
		require.NoError(t, database.DB.Save(&errored).Error)
		app := newOpenHandsAdminTestApp(alice.ID, org.ID, false, true)

		res, decoded := bulkAssignAgentsOwner(t, app, handlers.BulkAssignAgentsOwnerRequest{
			SelectAll:  true,
			Status:     intPtr(model.OH_AGENT_STATUS_RUNNING),
			NewOwnerId: carol.ID,
		})
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		assert.Equal(t, int64(1), decoded["updated"])

		var runningPersisted, erroredPersisted model.AgentConfig
		require.NoError(t, database.DB.Where("id = ?", running.ID).First(&runningPersisted).Error)
		assert.Equal(t, carol.ID, runningPersisted.UserId, "matching-status agent should be reassigned")
		require.NoError(t, database.DB.Where("id = ?", errored.ID).First(&erroredPersisted).Error)
		assert.Equal(t, alice.ID, erroredPersisted.UserId, "non-matching-status agent must be unchanged")
	})
}

// TestSubmitOpenHandsMessage_MultipartPreservesThreadID is the regression
// guard for the bug where sending a message with a file attached (which the
// frontend posts as multipart/form-data instead of JSON) silently dropped
// thread_id and always started a new thread. Fiber's BodyParser binds
// multipart fields via the `form` struct tag rather than `json`, so
// submitOpenHandsMessageRequest.ThreadId needs an explicit `form:"thread_id"`
// tag or it always parses as "".
func TestSubmitOpenHandsMessage_MultipartPreservesThreadID(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	org := setup.Org
	app := newOpenHandsTestApp(user.ID, org.ID)

	seeded := seedOpenHandsAgentWithKey(t, org.ID, user.ID)
	require.NoError(t, database.DB.Model(&seeded).Update("status", model.OH_AGENT_STATUS_RUNNING).Error)

	thread := model.AgentConvoThread{AgentConfigId: seeded.ID, Title: "existing thread"}
	require.NoError(t, database.DB.Create(&thread).Error)

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	require.NoError(t, w.WriteField("content", "hello with attachment"))
	require.NoError(t, w.WriteField("thread_id", thread.ID.String()))
	fw, err := w.CreateFormFile("files", "note.txt")
	require.NoError(t, err)
	_, err = fw.Write([]byte("file contents"))
	require.NoError(t, err)
	require.NoError(t, w.Close())

	req := httptest.NewRequest("POST", "/agents/"+seeded.ID.String()+"/messages", &buf)
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	var msg model.AgentMessageLog
	require.NoError(t, json.NewDecoder(res.Body).Decode(&msg))
	assert.Equal(t, thread.ID, msg.AgentConvoThreadId,
		"multipart thread_id must bind to the existing thread, not create a new one")

	var threadCount int64
	require.NoError(t, database.DB.Model(&model.AgentConvoThread{}).
		Where("agent_config_id = ?", seeded.ID).
		Count(&threadCount).Error)
	assert.Equal(t, int64(1), threadCount, "no extra thread should be created when thread_id is supplied")
}

func TestSubmitOpenHandsMessageRejectsActiveThread(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	org := setup.Org
	app := newOpenHandsTestApp(user.ID, org.ID)

	agent := seedOpenHandsAgentWithKey(t, org.ID, user.ID)
	require.NoError(t, database.DB.Model(&agent).Update("status", model.OH_AGENT_STATUS_RUNNING).Error)
	thread := model.AgentConvoThread{AgentConfigId: agent.ID, Title: "busy"}
	require.NoError(t, database.DB.Create(&thread).Error)
	running := model.AgentMessageLog{
		OrgId:              org.ID,
		UserId:             user.ID,
		AgentConfigId:      agent.ID,
		AgentConvoThreadId: thread.ID,
		Role:               model.OH_MSG_ROLE_USER,
		Kind:               model.OH_MSG_KIND_USER_PROMPT,
		Content:            "first",
		Status:             model.OH_MSG_STATUS_RUNNING,
	}
	require.NoError(t, database.DB.Create(&running).Error)

	body := bytes.NewBufferString(`{"content":"second","thread_id":"` + thread.ID.String() + `"}`)
	req := httptest.NewRequest("POST", "/agents/"+agent.ID.String()+"/messages", body)
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusConflict, res.StatusCode)

	var count int64
	require.NoError(t, database.DB.Model(&model.AgentMessageLog{}).
		Where("agent_convo_thread_id = ? AND kind = ?", thread.ID, model.OH_MSG_KIND_USER_PROMPT).
		Count(&count).Error)
	require.Equal(t, int64(1), count)
}

func decodeOpenHandsAgent(t *testing.T, body io.Reader) model.AgentConfig {
	t.Helper()
	out := model.AgentConfig{}
	require.NoError(t, json.NewDecoder(body).Decode(&out))
	return out
}

func TestListOpenHandsMessageHistory(t *testing.T) {
	orgID, userID := uuid.New(), uuid.New()
	cfg := seedOpenHandsAgentWithKey(t, orgID, userID)
	thread := model.AgentConvoThread{ID: uuid.New(), AgentConfigId: cfg.ID}
	require.NoError(t, database.DB.Create(&thread).Error)
	base := time.Now().Add(-time.Hour)
	for i := 0; i < 55; i++ {
		require.NoError(t, database.DB.Create(&model.AgentMessageLog{
			AgentConvoThreadId: thread.ID, Kind: model.OH_MSG_KIND_USER_PROMPT, Role: model.OH_MSG_ROLE_USER,
			Status: model.OH_MSG_STATUS_COMPLETED, CreatedAt: base.Add(time.Duration(i) * time.Second),
		}).Error)
	}

	type page struct {
		Messages []model.AgentMessageLog `json:"messages"`
		HasMore  bool                    `json:"has_more"`
	}
	get := func(app *fiber.App, query string) (int, page) {
		t.Helper()
		resp, err := app.Test(httptest.NewRequest(http.MethodGet, "/thread/"+thread.ID.String()+"/messages/history"+query, nil), fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
		require.NoError(t, err)
		var p page
		if resp.StatusCode == http.StatusOK {
			require.NoError(t, json.NewDecoder(resp.Body).Decode(&p))
		}
		return resp.StatusCode, p
	}

	app := newOpenHandsTestApp(userID, orgID)

	status, p := get(app, "")
	require.Equal(t, http.StatusOK, status)
	assert.Len(t, p.Messages, 20, "defaults to 20 turns")
	assert.True(t, p.HasMore)

	status, p = get(app, "?turns=0")
	require.Equal(t, http.StatusOK, status)
	assert.Len(t, p.Messages, 1, "turns clamps up to 1")

	status, p = get(app, "?turns=500")
	require.Equal(t, http.StatusOK, status)
	assert.Len(t, p.Messages, 50, "turns clamps down to 50")
	assert.True(t, p.HasMore)

	status, p = get(app, "?turns=50&before="+p.Messages[0].ID.String())
	require.Equal(t, http.StatusOK, status)
	assert.Len(t, p.Messages, 5)
	assert.False(t, p.HasMore)

	status, _ = get(app, "?before=not-a-uuid")
	assert.Equal(t, http.StatusBadRequest, status)
	status, _ = get(app, "?before="+uuid.NewString())
	assert.Equal(t, http.StatusBadRequest, status, "cursor must belong to the thread")

	status, _ = get(newOpenHandsTestApp(uuid.New(), orgID), "")
	assert.Equal(t, http.StatusNotFound, status, "another user's thread is hidden")
}

// TestFinishSandboxSetup covers the row update that ends a background sandbox
// create: STARTING becomes RUNNING, or ERRORED with the sandbox name cleared,
// and a row that already left STARTING is not touched.
func TestFinishSandboxSetup(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]

	seed := func(t *testing.T, status int) model.AgentConfig {
		t.Helper()
		cfg := seedOpenHandsAgentWithKey(t, org.ID, user.ID)
		cfg.Status = status
		cfg.Settings.SandboxName = "oh-finish-test"
		require.NoError(t, database.DB.Save(&cfg).Error)
		return cfg
	}
	load := func(t *testing.T, id uuid.UUID) model.AgentConfig {
		t.Helper()
		out := model.AgentConfig{}
		require.NoError(t, database.DB.First(&out, "id = ?", id).Error)
		return out
	}

	t.Run("success marks a starting agent running", func(t *testing.T) {
		cfg := seed(t, model.OH_AGENT_STATUS_STARTING)
		handlers.FinishSandboxSetup(database.DB, cfg.ID, nil)
		got := load(t, cfg.ID)
		assert.Equal(t, model.OH_AGENT_STATUS_RUNNING, got.Status)
		assert.Equal(t, "oh-finish-test", got.Settings.SandboxName)
		assert.Equal(t, cfg.Name, got.Name)
	})

	t.Run("failure marks it errored and clears the sandbox name", func(t *testing.T) {
		cfg := seed(t, model.OH_AGENT_STATUS_STARTING)
		handlers.FinishSandboxSetup(database.DB, cfg.ID, errors.New("image is the wrong architecture"))
		got := load(t, cfg.ID)
		assert.Equal(t, model.OH_AGENT_STATUS_ERRORED, got.Status)
		assert.Empty(t, got.Settings.SandboxName)
		assert.Equal(t, cfg.Settings.Model, got.Settings.Model, "other settings must survive")
	})

	t.Run("an agent that left starting is not touched", func(t *testing.T) {
		cfg := seed(t, model.OH_AGENT_STATUS_DEACTIVATED)
		handlers.FinishSandboxSetup(database.DB, cfg.ID, errors.New("late failure"))
		got := load(t, cfg.ID)
		assert.Equal(t, model.OH_AGENT_STATUS_DEACTIVATED, got.Status)
		assert.Equal(t, "oh-finish-test", got.Settings.SandboxName)
	})
}

// putOpenHandsAgentSettings issues a PUT /agents/:id with the given raw
// settings JSON, as the model and edit dialogs do.
func putOpenHandsAgentSettings(t *testing.T, app *fiber.App, agentID uuid.UUID, settingsJSON string) model.AgentConfig {
	t.Helper()
	req := httptest.NewRequest("PUT", "/agents/"+agentID.String(), bytes.NewReader([]byte(`{"settings":`+settingsJSON+`}`)))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	require.Equal(t, fiber.StatusOK, res.StatusCode)
	persisted := model.AgentConfig{}
	require.NoError(t, database.DB.Where("id = ?", agentID).First(&persisted).Error)
	return persisted
}

// TestUpdateOpenHandsAgent_Runner covers the runner a settings save stores.
func TestUpdateOpenHandsAgent_Runner(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	app := newOpenHandsTestApp(user.ID, setup.Org.ID)
	// The seeded agent carries "claude", a runner that no longer exists.
	seeded := seedOpenHandsAgentWithKey(t, setup.Org.ID, user.ID)

	// The model dialog chooses pi.
	got := putOpenHandsAgentSettings(t, app, seeded.ID, `{"model":"openai/gpt-5.5","runner":"pi"}`)
	assert.Equal(t, "pi", got.Settings.Runner)

	// A save that sends no runner (the edit dialog) keeps the agent's runner.
	got = putOpenHandsAgentSettings(t, app, seeded.ID, `{"model":"openai/gpt-5.4"}`)
	assert.Equal(t, "pi", got.Settings.Runner)
	assert.Equal(t, "openai/gpt-5.4", got.Settings.Model)

	// Back to opencode.
	got = putOpenHandsAgentSettings(t, app, seeded.ID, `{"model":"openai/gpt-5.4","runner":"opencode"}`)
	assert.Equal(t, "opencode", got.Settings.Runner)

	// A runner name from an earlier version is stored as opencode, not rejected:
	// the dialogs send back the settings they loaded.
	got = putOpenHandsAgentSettings(t, app, seeded.ID, `{"model":"openai/gpt-5.4","runner":"claude"}`)
	assert.Equal(t, "opencode", got.Settings.Runner)
}
