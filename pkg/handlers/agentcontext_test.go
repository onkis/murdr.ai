package handlers_test

import (
	"encoding/json"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newAgentContextTestApp registers the agent_context handlers behind an
// injected session, standing in for the middleware stack the way
// newAgentMemoryTestApp does. Each handler checks is_agent_admin itself
// (not via router-level middleware — see pkg/router/router.go), so the
// caller here is always injected as an agent admin; use
// newAgentContextTestAppAs to exercise the non-agent-admin 403 path.
func newAgentContextTestApp(userID, orgID uuid.UUID) *fiber.App {
	return newAgentContextTestAppAs(userID, orgID, true)
}

func newAgentContextTestAppAs(userID, orgID uuid.UUID, isAgentAdmin bool) *fiber.App {
	app := fiber.New()
	inject := func(h fiber.Handler) fiber.Handler {
		return func(c fiber.Ctx) error {
			c.Locals("user_id", userID.String())
			c.Locals("org_id", orgID.String())
			c.Locals("is_agent_admin", isAgentAdmin)
			return h(c)
		}
	}
	app.Get("/agent-context", inject(handlers.ListAgentContexts))
	app.Post("/agent-context", inject(handlers.CreateAgentContext))
	app.Get("/agent-context/:id", inject(handlers.GetAgentContext))
	app.Put("/agent-context/:id", inject(handlers.UpdateAgentContext))
	app.Patch("/agent-context/:id", inject(handlers.PatchAgentContext))
	app.Delete("/agent-context/:id", inject(handlers.DeleteAgentContext))
	app.Post("/agent-context/bulk-add-to-agents", inject(handlers.BulkAddAgentContextToAgentConfigs))
	app.Post("/agent-context/bulk-remove-from-agents", inject(handlers.BulkRemoveAgentContextFromAgentConfigs))
	return app
}

func seedAgentContext(t *testing.T, orgID, ownerID uuid.UUID, name, content, ctxType string) model.AgentContext {
	t.Helper()
	ctx := model.AgentContext{
		OrgId:   orgID,
		OwnerId: ownerID,
		Name:    name,
		Content: content,
		Type:    ctxType,
	}
	require.NoError(t, database.DB.Create(&ctx).Error)
	return ctx
}

func TestCreateAgentContext(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	app := newAgentContextTestApp(owner.ID, setup.Org.ID)

	t.Run("creates a skill row with session owner id", func(t *testing.T) {
		_, code, body := doJSON(t, app, "POST", "/agent-context", fiber.Map{
			"name": "outreach", "content": "do outreach things", "type": "skill",
		})
		require.Equal(t, fiber.StatusOK, code, string(body))
		var got model.AgentContext
		require.NoError(t, json.Unmarshal(body, &got))
		assert.Equal(t, "outreach", got.Name)
		assert.Equal(t, "outreach", got.Slug)
		assert.Equal(t, "skill", got.Type)
		assert.Equal(t, owner.ID, got.OwnerId)
		assert.True(t, got.IsAdminManageableOnly, "an agent admin creating a context must default it to admin-only")
	})

	t.Run("name that slugifies the same as an existing one is 409", func(t *testing.T) {
		_, code, body := doJSON(t, app, "POST", "/agent-context", fiber.Map{
			"name": "outreach!!", "content": "d", "type": "skill",
		})
		require.Equal(t, fiber.StatusConflict, code, string(body))
	})

	t.Run("creates a system_prompt row", func(t *testing.T) {
		_, code, body := doJSON(t, app, "POST", "/agent-context", fiber.Map{
			"name": "base-prompt", "content": "you are an agent", "type": "system_prompt",
		})
		require.Equal(t, fiber.StatusOK, code, string(body))
	})

	t.Run("missing name is 400", func(t *testing.T) {
		_, code, _ := doJSON(t, app, "POST", "/agent-context", fiber.Map{"content": "x", "type": "skill"})
		assert.Equal(t, fiber.StatusBadRequest, code)
	})

	t.Run("invalid type is 400", func(t *testing.T) {
		_, code, _ := doJSON(t, app, "POST", "/agent-context", fiber.Map{"name": "bad", "type": "not-a-type"})
		assert.Equal(t, fiber.StatusBadRequest, code)
	})
}

func TestGetAgentContext(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	app := newAgentContextTestApp(owner.ID, setup.Org.ID)
	ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "get-me", "payload", model.AgentContextTypeSkill)

	t.Run("round-trips the row", func(t *testing.T) {
		_, code, body := doJSON(t, app, "GET", "/agent-context/"+ctx.ID.String(), nil)
		require.Equal(t, fiber.StatusOK, code)
		var got model.AgentContext
		require.NoError(t, json.Unmarshal(body, &got))
		assert.Equal(t, ctx.ID, got.ID)
		assert.Equal(t, "payload", got.Content)
	})

	t.Run("bad uuid is 400", func(t *testing.T) {
		_, code, _ := doJSON(t, app, "GET", "/agent-context/not-a-uuid", nil)
		assert.Equal(t, fiber.StatusBadRequest, code)
	})

	t.Run("unknown id is 404", func(t *testing.T) {
		_, code, _ := doJSON(t, app, "GET", "/agent-context/"+uuid.NewString(), nil)
		assert.Equal(t, fiber.StatusNotFound, code)
	})
}

func TestUpdateAgentContext(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	app := newAgentContextTestApp(owner.ID, setup.Org.ID)

	t.Run("replaces name/content/type", func(t *testing.T) {
		ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "before", "old content", model.AgentContextTypeSkill)
		_, code, body := doJSON(t, app, "PUT", "/agent-context/"+ctx.ID.String(), fiber.Map{
			"name": "after", "content": "new content", "type": "system_prompt",
		})
		require.Equal(t, fiber.StatusOK, code, string(body))

		var got model.AgentContext
		require.NoError(t, database.DB.Where("id = ?", ctx.ID).First(&got).Error)
		assert.Equal(t, "after", got.Name)
		assert.Equal(t, "new content", got.Content)
		assert.Equal(t, model.AgentContextTypeSystemPrompt, got.Type)
	})

	t.Run("missing name is 400", func(t *testing.T) {
		ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "keep", "c", model.AgentContextTypeSkill)
		_, code, _ := doJSON(t, app, "PUT", "/agent-context/"+ctx.ID.String(), fiber.Map{"content": "c", "type": "skill"})
		assert.Equal(t, fiber.StatusBadRequest, code)
	})

	t.Run("invalid type is 400", func(t *testing.T) {
		ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "keep2", "c", model.AgentContextTypeSkill)
		_, code, _ := doJSON(t, app, "PUT", "/agent-context/"+ctx.ID.String(), fiber.Map{"name": "keep2", "type": "bogus"})
		assert.Equal(t, fiber.StatusBadRequest, code)
	})
}

func TestPatchAgentContext(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	app := newAgentContextTestApp(owner.ID, setup.Org.ID)

	t.Run("content-only patch leaves name/type untouched", func(t *testing.T) {
		ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "p1", "before", model.AgentContextTypeSkill)
		_, code, _ := doJSON(t, app, "PATCH", "/agent-context/"+ctx.ID.String(), fiber.Map{"content": "after"})
		require.Equal(t, fiber.StatusOK, code)

		var got model.AgentContext
		require.NoError(t, database.DB.Where("id = ?", ctx.ID).First(&got).Error)
		assert.Equal(t, "p1", got.Name)
		assert.Equal(t, "after", got.Content)
		assert.Equal(t, model.AgentContextTypeSkill, got.Type)
	})

	t.Run("empty body is a no-op", func(t *testing.T) {
		ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "p2", "unchanged", model.AgentContextTypeSkill)
		_, code, _ := doJSON(t, app, "PATCH", "/agent-context/"+ctx.ID.String(), fiber.Map{})
		require.Equal(t, fiber.StatusOK, code)

		var got model.AgentContext
		require.NoError(t, database.DB.Where("id = ?", ctx.ID).First(&got).Error)
		assert.Equal(t, "unchanged", got.Content)
	})

	t.Run("invalid type is 400", func(t *testing.T) {
		ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "p3", "c", model.AgentContextTypeSkill)
		_, code, _ := doJSON(t, app, "PATCH", "/agent-context/"+ctx.ID.String(), fiber.Map{"type": "bogus"})
		assert.Equal(t, fiber.StatusBadRequest, code)
	})
}

func TestDeleteAgentContext(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	app := newAgentContextTestApp(owner.ID, setup.Org.ID)
	ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "doomed", "c", model.AgentContextTypeSkill)

	_, code, _ := doJSON(t, app, "DELETE", "/agent-context/"+ctx.ID.String(), nil)
	require.Equal(t, fiber.StatusNoContent, code)

	_, code, _ = doJSON(t, app, "GET", "/agent-context/"+ctx.ID.String(), nil)
	assert.Equal(t, fiber.StatusNotFound, code, "soft-deleted row must not be reachable")
}

func TestListAgentContexts(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	app := newAgentContextTestApp(owner.ID, setup.Org.ID)

	// agent_contexts is org-scoped, and setup's org is fresh per test, but
	// keep the unique prefix anyway — cheap belt-and-suspenders isolation
	// from any other row sharing this org across sub-tests below.
	prefix := "lac-" + uuid.NewString()[:8]
	seedAgentContext(t, setup.Org.ID, owner.ID, prefix+"-zzz-skill", prefix+" zebra content", model.AgentContextTypeSkill)
	seedAgentContext(t, setup.Org.ID, owner.ID, prefix+"-aaa-skill", prefix+" apple content", model.AgentContextTypeSkill)
	seedAgentContext(t, setup.Org.ID, owner.ID, prefix+"-middle-prompt", prefix+" unique-search-term-xyz", model.AgentContextTypeSystemPrompt)

	listFiltered := func(t *testing.T, query, filterHeader string) []model.AgentContext {
		t.Helper()
		req := httptest.NewRequest("GET", "/agent-context"+query, nil)
		if filterHeader != "" {
			req.Header.Set("Tiga-Filter", filterHeader)
		}
		res, testErr := app.Test(req)
		require.NoError(t, testErr)
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)
		var rows []model.AgentContext
		require.NoError(t, json.NewDecoder(res.Body).Decode(&rows))
		return rows
	}

	t.Run("default order is name asc", func(t *testing.T) {
		rows := listFiltered(t, "", `{"search_term":"`+prefix+`"}`)
		require.Len(t, rows, 3)
		assert.Equal(t, prefix+"-aaa-skill", rows[0].Name)
		assert.Equal(t, prefix+"-middle-prompt", rows[1].Name)
		assert.Equal(t, prefix+"-zzz-skill", rows[2].Name)
	})

	t.Run("includes owner_name", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/agent-context", nil)
		req.Header.Set("Tiga-Filter", `{"search_term":"`+prefix+`-aaa-skill"}`)
		res, testErr := app.Test(req)
		require.NoError(t, testErr)
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		var rows []struct {
			model.AgentContext
			OwnerName string `json:"owner_name"`
		}
		require.NoError(t, json.NewDecoder(res.Body).Decode(&rows))
		require.Len(t, rows, 1)
		assert.Equal(t, owner.Name, rows[0].OwnerName)
	})

	t.Run("includes assigned_agents", func(t *testing.T) {
		assignCtx := seedAgentContext(t, setup.Org.ID, owner.ID, prefix+"-assigned", "c", model.AgentContextTypeSkill)
		agentA := seedOpenHandsAgentWithKey(t, setup.Org.ID, owner.ID)
		agentB := seedOpenHandsAgentWithKey(t, setup.Org.ID, owner.ID)
		require.NoError(t, database.DB.Create(&[]model.AgentContextToAgentConfig{
			{AgentContextId: assignCtx.ID, AgentConfigId: agentA.ID},
			{AgentContextId: assignCtx.ID, AgentConfigId: agentB.ID},
		}).Error)

		req := httptest.NewRequest("GET", "/agent-context", nil)
		req.Header.Set("Tiga-Filter", `{"search_term":"`+prefix+`-assigned"}`)
		res, testErr := app.Test(req)
		require.NoError(t, testErr)
		defer res.Body.Close()
		require.Equal(t, fiber.StatusOK, res.StatusCode)

		var rows []struct {
			model.AgentContext
			AssignedAgents []struct {
				ID   uuid.UUID `json:"id"`
				Name string    `json:"name"`
			} `json:"assigned_agents"`
		}
		require.NoError(t, json.NewDecoder(res.Body).Decode(&rows))
		require.Len(t, rows, 1)
		require.Len(t, rows[0].AssignedAgents, 2)
		gotIds := []uuid.UUID{rows[0].AssignedAgents[0].ID, rows[0].AssignedAgents[1].ID}
		assert.ElementsMatch(t, []uuid.UUID{agentA.ID, agentB.ID}, gotIds)
	})

	t.Run("type query param filters", func(t *testing.T) {
		rows := listFiltered(t, "?type=system_prompt", `{"search_term":"`+prefix+`"}`)
		require.Len(t, rows, 1)
		assert.Equal(t, prefix+"-middle-prompt", rows[0].Name)
	})

	t.Run("Tiga-Filter search_term matches content", func(t *testing.T) {
		rows := listFiltered(t, "", `{"search_term":"`+prefix+` unique-search-term-xyz"}`)
		require.Len(t, rows, 1)
		assert.Equal(t, prefix+"-middle-prompt", rows[0].Name)
	})

	t.Run("invalid Tiga-Filter header is 400", func(t *testing.T) {
		req := httptest.NewRequest("GET", "/agent-context", nil)
		req.Header.Set("Tiga-Filter", `not-json`)
		res, testErr := app.Test(req)
		require.NoError(t, testErr)
		defer res.Body.Close()
		assert.Equal(t, fiber.StatusBadRequest, res.StatusCode)
	})
}

func TestBulkAddAgentContextToAgentConfigs(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	app := newAgentContextTestApp(owner.ID, setup.Org.ID)

	loadBridgeRows := func(t *testing.T, agentContextID uuid.UUID) []model.AgentContextToAgentConfig {
		t.Helper()
		var rows []model.AgentContextToAgentConfig
		require.NoError(t, database.DB.Where("agent_context_id = ?", agentContextID).Find(&rows).Error)
		return rows
	}

	t.Run("attaches to valid agents and ignores unknown/nil ids", func(t *testing.T) {
		ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "bulk-1", "c", model.AgentContextTypeSkill)
		agentA := seedOpenHandsAgentWithKey(t, setup.Org.ID, owner.ID)
		agentB := seedOpenHandsAgentWithKey(t, setup.Org.ID, owner.ID)

		_, code, body := doJSON(t, app, "POST", "/agent-context/bulk-add-to-agents", fiber.Map{
			"agent_context_id": ctx.ID,
			"agent_config_ids": []uuid.UUID{agentA.ID, agentB.ID, uuid.New(), uuid.Nil},
		})
		require.Equal(t, fiber.StatusOK, code, string(body))

		rows := loadBridgeRows(t, ctx.ID)
		require.Len(t, rows, 2)
	})

	t.Run("re-submitting the same set is idempotent", func(t *testing.T) {
		ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "bulk-2", "c", model.AgentContextTypeSkill)
		agentA := seedOpenHandsAgentWithKey(t, setup.Org.ID, owner.ID)

		body := fiber.Map{
			"agent_context_id": ctx.ID,
			"agent_config_ids": []uuid.UUID{agentA.ID},
		}
		_, code, _ := doJSON(t, app, "POST", "/agent-context/bulk-add-to-agents", body)
		require.Equal(t, fiber.StatusOK, code)
		_, code, _ = doJSON(t, app, "POST", "/agent-context/bulk-add-to-agents", body)
		require.Equal(t, fiber.StatusOK, code)

		rows := loadBridgeRows(t, ctx.ID)
		require.Len(t, rows, 1, "re-adding the same agent must not duplicate the bridge row")
	})

	t.Run("unknown agent_context_id is 404", func(t *testing.T) {
		agentA := seedOpenHandsAgentWithKey(t, setup.Org.ID, owner.ID)
		_, code, _ := doJSON(t, app, "POST", "/agent-context/bulk-add-to-agents", fiber.Map{
			"agent_context_id": uuid.New(),
			"agent_config_ids": []uuid.UUID{agentA.ID},
		})
		assert.Equal(t, fiber.StatusNotFound, code)
	})

	t.Run("missing agent_config_ids is 400", func(t *testing.T) {
		ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "bulk-3", "c", model.AgentContextTypeSkill)
		_, code, _ := doJSON(t, app, "POST", "/agent-context/bulk-add-to-agents", fiber.Map{
			"agent_context_id": ctx.ID,
		})
		assert.Equal(t, fiber.StatusBadRequest, code)
	})

	t.Run("all ids unknown is 400", func(t *testing.T) {
		ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "bulk-4", "c", model.AgentContextTypeSkill)
		_, code, _ := doJSON(t, app, "POST", "/agent-context/bulk-add-to-agents", fiber.Map{
			"agent_context_id": ctx.ID,
			"agent_config_ids": []uuid.UUID{uuid.New()},
		})
		assert.Equal(t, fiber.StatusBadRequest, code)
	})
}

// TestAgentContext_RequiresAgentAdmin covers the is_agent_admin check every
// handler makes for itself (see pkg/handlers/agentcontext.go) — a non-agent-
// admin gets 400 Bad Request, not the bare 401 a router-level middleware
// would send. That distinction matters: the frontend's axios interceptor
// treats any 401 as "not logged in" and force-redirects to /login, which
// would be wrong for "logged in but not an agent admin". These are API
// routes, not document/page routes, so a plain 400 (rather than 401/403) is
// enough — the frontend doesn't need to distinguish "bad request" from
// "not authorized" here.
func TestAgentContext_RequiresAgentAdmin(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	app := newAgentContextTestAppAs(owner.ID, setup.Org.ID, false)

	ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "raa-"+uuid.NewString()[:8], "content", model.AgentContextTypeSkill)

	_, code, _ := doJSON(t, app, "GET", "/agent-context", nil)
	assert.Equal(t, fiber.StatusBadRequest, code)

	_, code, _ = doJSON(t, app, "GET", "/agent-context/"+ctx.ID.String(), nil)
	assert.Equal(t, fiber.StatusBadRequest, code)

	_, code, _ = doJSON(t, app, "POST", "/agent-context", fiber.Map{
		"name": "x", "content": "y", "type": model.AgentContextTypeSkill,
	})
	assert.Equal(t, fiber.StatusBadRequest, code)

	_, code, _ = doJSON(t, app, "PUT", "/agent-context/"+ctx.ID.String(), fiber.Map{
		"name": "x", "content": "y", "type": model.AgentContextTypeSkill,
	})
	assert.Equal(t, fiber.StatusBadRequest, code)

	_, code, _ = doJSON(t, app, "PATCH", "/agent-context/"+ctx.ID.String(), fiber.Map{"content": "y"})
	assert.Equal(t, fiber.StatusBadRequest, code)

	_, code, _ = doJSON(t, app, "DELETE", "/agent-context/"+ctx.ID.String(), nil)
	assert.Equal(t, fiber.StatusBadRequest, code)

	_, code, _ = doJSON(t, app, "POST", "/agent-context/bulk-add-to-agents", fiber.Map{
		"agent_context_id": ctx.ID,
		"agent_config_ids": []uuid.UUID{uuid.New()},
	})
	assert.Equal(t, fiber.StatusBadRequest, code)
}

// TestAgentContext_OrgIsolation covers the actual payoff of AgentContext
// gaining OrgId: an agent admin in one org must not be able to see, edit, or
// attach a context that belongs to a different org, even though they're
// otherwise fully authorized (is_agent_admin=true) and know its id.
func TestAgentContext_OrgIsolation(t *testing.T) {
	setupA, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	setupB, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)

	ctxA := seedAgentContext(t, setupA.Org.ID, setupA.Users[0].ID, "org-a-"+uuid.NewString()[:8], "org a content", model.AgentContextTypeSkill)
	appB := newAgentContextTestApp(setupB.Users[0].ID, setupB.Org.ID)

	_, code, _ := doJSON(t, appB, "GET", "/agent-context/"+ctxA.ID.String(), nil)
	assert.Equal(t, fiber.StatusNotFound, code, "org B must not be able to read org A's context")

	_, code, _ = doJSON(t, appB, "PATCH", "/agent-context/"+ctxA.ID.String(), fiber.Map{"content": "hijacked"})
	assert.Equal(t, fiber.StatusNotFound, code, "org B must not be able to patch org A's context")

	_, code, _ = doJSON(t, appB, "DELETE", "/agent-context/"+ctxA.ID.String(), nil)
	assert.Equal(t, fiber.StatusNotFound, code, "org B must not be able to delete org A's context")

	agentB := seedOpenHandsAgentWithKey(t, setupB.Org.ID, setupB.Users[0].ID)
	_, code, _ = doJSON(t, appB, "POST", "/agent-context/bulk-add-to-agents", fiber.Map{
		"agent_context_id": ctxA.ID,
		"agent_config_ids": []uuid.UUID{agentB.ID},
	})
	assert.Equal(t, fiber.StatusNotFound, code, "org B must not be able to attach org A's context to its own agent")

	var got model.AgentContext
	require.NoError(t, database.DB.Where("id = ?", ctxA.ID).First(&got).Error)
	assert.Equal(t, "org a content", got.Content, "org A's context must be untouched")
}

// A skill an agent installed for itself follows that agent's sandbox until an
// admin adds it to the library: until then it can be deleted and nothing else.
func TestAgentOwnedContext(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	app := newAgentContextTestApp(owner.ID, setup.Org.ID)
	agent := seedOpenHandsAgentWithKey(t, setup.Org.ID, owner.ID)
	other := seedOpenHandsAgentWithKey(t, setup.Org.ID, owner.ID)

	seedAgentOwned := func(t *testing.T, name string) model.AgentContext {
		t.Helper()
		agentID := agent.ID
		ctx := model.AgentContext{
			OrgId: setup.Org.ID, OwnerId: owner.ID, Name: name, Content: "from the sandbox",
			Type: model.AgentContextTypeSkill, IsAgentOwned: true,
			SourceAgentConfigId: &agentID, SourcePath: "/root/.pi/agent/skills/" + name,
		}
		require.NoError(t, database.DB.Create(&ctx).Error)
		require.NoError(t, database.DB.Create(&model.AgentContextToAgentConfig{AgentContextId: ctx.ID, AgentConfigId: agent.ID}).Error)
		return ctx
	}
	load := func(t *testing.T, id uuid.UUID) model.AgentContext {
		t.Helper()
		got := model.AgentContext{}
		require.NoError(t, database.DB.Where("id = ?", id).First(&got).Error)
		return got
	}

	t.Run("cannot be edited, attached or detached", func(t *testing.T) {
		ctx := seedAgentOwned(t, "owned-locked")
		url := "/agent-context/" + ctx.ID.String()

		_, code, _ := doJSON(t, app, "PUT", url, fiber.Map{"name": "x", "content": "y", "type": "skill"})
		assert.Equal(t, fiber.StatusConflict, code)
		for _, body := range []fiber.Map{{"content": "y"}, {"name": "x"}, {"type": "system_prompt"}} {
			_, code, _ = doJSON(t, app, "PATCH", url, body)
			assert.Equal(t, fiber.StatusConflict, code, "%v", body)
		}
		_, code, _ = doJSON(t, app, "POST", "/agent-context/bulk-add-to-agents", fiber.Map{
			"agent_context_id": ctx.ID, "agent_config_ids": []uuid.UUID{other.ID},
		})
		assert.Equal(t, fiber.StatusConflict, code)
		_, code, _ = doJSON(t, app, "POST", "/agent-context/bulk-remove-from-agents", fiber.Map{
			"agent_context_id": ctx.ID, "agent_config_ids": []uuid.UUID{agent.ID},
		})
		assert.Equal(t, fiber.StatusConflict, code)

		got := load(t, ctx.ID)
		assert.Equal(t, "owned-locked", got.Name)
		assert.Equal(t, "from the sandbox", got.Content)
		assert.True(t, got.IsAgentOwned)
		var links int64
		require.NoError(t, database.DB.Model(&model.AgentContextToAgentConfig{}).Where("agent_context_id = ?", ctx.ID).Count(&links).Error)
		assert.EqualValues(t, 1, links)
	})

	t.Run("who may attach it can still be changed", func(t *testing.T) {
		ctx := seedAgentOwned(t, "owned-flag")
		_, code, _ := doJSON(t, app, "PATCH", "/agent-context/"+ctx.ID.String(), fiber.Map{"is_admin_manageable_only": false})
		require.Equal(t, fiber.StatusOK, code)
		got := load(t, ctx.ID)
		assert.False(t, got.IsAdminManageableOnly)
		assert.True(t, got.IsAgentOwned)
	})

	t.Run("added to the library it is an ordinary skill", func(t *testing.T) {
		ctx := seedAgentOwned(t, "owned-promoted")
		url := "/agent-context/" + ctx.ID.String()

		_, code, body := doJSON(t, app, "PATCH", url, fiber.Map{"is_agent_owned": false})
		require.Equal(t, fiber.StatusOK, code, string(body))
		got := load(t, ctx.ID)
		assert.False(t, got.IsAgentOwned)
		assert.Equal(t, "from the sandbox", got.Content)
		require.NotNil(t, got.SourceAgentConfigId, "where it came from stays on the row")
		assert.Equal(t, agent.ID, *got.SourceAgentConfigId)

		_, code, _ = doJSON(t, app, "PATCH", url, fiber.Map{"content": "edited"})
		require.Equal(t, fiber.StatusOK, code)
		assert.Equal(t, "edited", load(t, ctx.ID).Content)
		_, code, _ = doJSON(t, app, "POST", "/agent-context/bulk-add-to-agents", fiber.Map{
			"agent_context_id": ctx.ID, "agent_config_ids": []uuid.UUID{other.ID},
		})
		assert.Equal(t, fiber.StatusOK, code)
	})

	t.Run("a library skill cannot be made agent-owned", func(t *testing.T) {
		ctx := seedAgentContext(t, setup.Org.ID, owner.ID, "never-owned", "c", model.AgentContextTypeSkill)
		_, code, _ := doJSON(t, app, "PATCH", "/agent-context/"+ctx.ID.String(), fiber.Map{"is_agent_owned": true})
		assert.Equal(t, fiber.StatusBadRequest, code)
		assert.False(t, load(t, ctx.ID).IsAgentOwned)
	})

	t.Run("can be deleted, and its files go with it", func(t *testing.T) {
		ctx := seedAgentOwned(t, "owned-doomed")
		keep := seedAgentOwned(t, "owned-kept")
		for _, c := range []model.AgentContext{ctx, keep} {
			require.NoError(t, database.DB.Create(&model.AgentContextFile{
				AgentContextId: c.ID, OrgId: c.OrgId, Path: "scripts/run.sh", Content: []byte("x"), Size: 1, Mode: "0755",
			}).Error)
		}
		_, code, _ := doJSON(t, app, "DELETE", "/agent-context/"+ctx.ID.String(), nil)
		assert.Equal(t, fiber.StatusNoContent, code)

		var left []model.AgentContextFile
		require.NoError(t, database.DB.Where("org_id = ?", setup.Org.ID).Find(&left).Error)
		require.Len(t, left, 1)
		assert.Equal(t, keep.ID, left[0].AgentContextId)
	})

	t.Run("file contents are not in the API", func(t *testing.T) {
		ctx := seedAgentOwned(t, "owned-files")
		require.NoError(t, database.DB.Create(&model.AgentContextFile{
			AgentContextId: ctx.ID, OrgId: ctx.OrgId, Path: "notes.md", Content: []byte("file-body-marker"), Size: 16, Mode: "0644",
		}).Error)
		require.NoError(t, database.DB.Table("agent_contexts").Where("id = ?", ctx.ID).
			Updates(map[string]any{"file_count": 1, "files_signature": "sig-marker"}).Error)

		_, code, body := doJSON(t, app, "GET", "/agent-context/"+ctx.ID.String(), nil)
		require.Equal(t, fiber.StatusOK, code)
		assert.Contains(t, string(body), `"file_count":1`)
		assert.NotContains(t, string(body), "file-body-marker")
		assert.NotContains(t, string(body), "sig-marker")
	})
}
