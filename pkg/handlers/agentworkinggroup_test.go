package handlers_test

import (
	"encoding/json"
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

func newWorkingGroupTestApp(userID, orgID uuid.UUID, isAgentAdmin bool) *fiber.App {
	app := fiber.New()
	inject := func(h fiber.Handler) fiber.Handler {
		return func(c fiber.Ctx) error {
			c.Locals("user_id", userID.String())
			c.Locals("org_id", orgID.String())
			c.Locals("is_agent_admin", isAgentAdmin)
			return h(c)
		}
	}
	app.Get("/working-groups", inject(handlers.ListAgentWorkingGroups))
	app.Post("/working-groups", inject(handlers.CreateAgentWorkingGroup))
	app.Put("/working-groups/:id", inject(handlers.UpdateAgentWorkingGroup))
	app.Delete("/working-groups/:id", inject(handlers.DeleteAgentWorkingGroup))
	app.Post("/working-groups/:id/members", inject(handlers.AddAgentWorkingGroupMember))
	app.Patch("/working-groups/:id/members/:memberId", inject(handlers.UpdateAgentWorkingGroupMember))
	app.Delete("/working-groups/:id/members/:memberId", inject(handlers.RemoveAgentWorkingGroupMember))
	app.Put("/agents/:id/role", inject(handlers.SetOpenHandsAgentRole))
	app.Get("/agents/:id", inject(handlers.GetOpenHandsAgent))
	app.Delete("/agents/:id", inject(handlers.DeleteOpenHandsAgent))
	return app
}

func seedWGHandlerAgent(t *testing.T, orgID, userID uuid.UUID, name string) model.AgentConfig {
	t.Helper()
	cfg := model.AgentConfig{OrgId: orgID, UserId: userID, Name: name}
	require.NoError(t, database.DB.Create(&cfg).Error)
	return cfg
}

func TestSetOpenHandsAgentRole(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	agent := seedWGHandlerAgent(t, setup.Org.ID, user.ID, "Role Agent")

	t.Run("admin sets role", func(t *testing.T) {
		app := newWorkingGroupTestApp(user.ID, setup.Org.ID, true)
		_, code, body := doJSON(t, app, "PUT", "/agents/"+agent.ID.String()+"/role", fiber.Map{
			"role_name": "Researcher", "role_description": "Finds sources",
		})
		require.Equal(t, fiber.StatusOK, code, string(body))
		var got model.AgentConfig
		require.NoError(t, database.DB.First(&got, "id = ?", agent.ID).Error)
		assert.Equal(t, "Researcher", got.RoleName)
	})

	t.Run("too long is 400", func(t *testing.T) {
		app := newWorkingGroupTestApp(user.ID, setup.Org.ID, true)
		long := make([]byte, model.AgentRoleNameMaxLen+1)
		for i := range long {
			long[i] = 'x'
		}
		_, code, _ := doJSON(t, app, "PUT", "/agents/"+agent.ID.String()+"/role", fiber.Map{"role_name": string(long)})
		assert.Equal(t, fiber.StatusBadRequest, code)
	})

	t.Run("non-admin owner is 404", func(t *testing.T) {
		app := newWorkingGroupTestApp(user.ID, setup.Org.ID, false)
		_, code, _ := doJSON(t, app, "PUT", "/agents/"+agent.ID.String()+"/role", fiber.Map{"role_name": "x"})
		assert.Equal(t, fiber.StatusNotFound, code)
	})
}

func TestGetOpenHandsAgent_IncludesWorkingGroup(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	agent := seedWGHandlerAgent(t, setup.Org.ID, user.ID, "Grouped")
	loner := seedWGHandlerAgent(t, setup.Org.ID, user.ID, "Loner")
	g, err := model.CreateWorkingGroup(database.DB, setup.Org.ID, user.ID, "Squad", "")
	require.NoError(t, err)
	_, err = model.AddWorkingGroupMember(database.DB, setup.Org.ID, g.ID, agent.ID, model.WorkingGroupRoleLead)
	require.NoError(t, err)

	app := newWorkingGroupTestApp(user.ID, setup.Org.ID, false)
	_, code, body := doJSON(t, app, "GET", "/agents/"+agent.ID.String(), nil)
	require.Equal(t, fiber.StatusOK, code, string(body))
	var got struct {
		WorkingGroup *model.AgentWorkingGroupSummary `json:"working_group"`
	}
	require.NoError(t, json.Unmarshal(body, &got))
	require.NotNil(t, got.WorkingGroup)
	assert.Equal(t, "Squad", got.WorkingGroup.Name)
	assert.Equal(t, model.WorkingGroupRoleLead, got.WorkingGroup.MemberRole)
	assert.False(t, got.WorkingGroup.IsActive)

	_, code, body = doJSON(t, app, "GET", "/agents/"+loner.ID.String(), nil)
	require.Equal(t, fiber.StatusOK, code)
	got.WorkingGroup = nil
	require.NoError(t, json.Unmarshal(body, &got))
	assert.Nil(t, got.WorkingGroup)
}

func TestDeleteOpenHandsAgent_RemovesMembership(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	agent := seedWGHandlerAgent(t, setup.Org.ID, user.ID, "Doomed")
	g, err := model.CreateWorkingGroup(database.DB, setup.Org.ID, user.ID, "Doomed Squad", "")
	require.NoError(t, err)
	_, err = model.AddWorkingGroupMember(database.DB, setup.Org.ID, g.ID, agent.ID, model.WorkingGroupRoleSpecialist)
	require.NoError(t, err)

	app := newWorkingGroupTestApp(user.ID, setup.Org.ID, true)
	_, code, body := doJSON(t, app, "DELETE", "/agents/"+agent.ID.String(), nil)
	require.Equal(t, fiber.StatusOK, code, string(body))

	var n int64
	database.DB.Model(&model.AgentWorkingGroupMember{}).Where("agent_config_id = ?", agent.ID).Count(&n)
	assert.Zero(t, n)
	var still model.AgentWorkingGroup
	assert.NoError(t, database.DB.First(&still, "id = ?", g.ID).Error, "group survives")
}

func TestWorkingGroupHandlers_NonAdminRejected(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	app := newWorkingGroupTestApp(setup.Users[0].ID, setup.Org.ID, false)
	id := uuid.New().String()
	for _, r := range []struct{ method, path string }{
		{"GET", "/working-groups"},
		{"POST", "/working-groups"},
		{"PUT", "/working-groups/" + id},
		{"DELETE", "/working-groups/" + id},
		{"POST", "/working-groups/" + id + "/members"},
		{"PATCH", "/working-groups/" + id + "/members/" + id},
		{"DELETE", "/working-groups/" + id + "/members/" + id},
	} {
		_, code, _ := doJSON(t, app, r.method, r.path, fiber.Map{})
		assert.Equal(t, fiber.StatusBadRequest, code, r.method+" "+r.path)
	}
}

func TestWorkingGroupHandlers_Flow(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	app := newWorkingGroupTestApp(user.ID, setup.Org.ID, true)
	lead := seedWGHandlerAgent(t, setup.Org.ID, user.ID, "Flow Lead")
	spec := seedWGHandlerAgent(t, setup.Org.ID, user.ID, "Flow Spec")
	foreign := seedWGHandlerAgent(t, uuid.New(), user.ID, "Foreign")

	_, code, body := doJSON(t, app, "POST", "/working-groups", fiber.Map{"name": "Flow Squad", "description": "d"})
	require.Equal(t, fiber.StatusOK, code, string(body))
	var g model.WorkingGroupView
	require.NoError(t, json.Unmarshal(body, &g))
	assert.Equal(t, "Flow Squad", g.Name)
	assert.Empty(t, g.Members)
	base := "/working-groups/" + g.ID.String()

	_, code, _ = doJSON(t, app, "POST", "/working-groups", fiber.Map{"name": "Flow Squad"})
	assert.Equal(t, fiber.StatusConflict, code, "duplicate name")
	_, code, _ = doJSON(t, app, "POST", "/working-groups", fiber.Map{"name": " "})
	assert.Equal(t, fiber.StatusBadRequest, code, "blank name")

	_, code, body = doJSON(t, app, "POST", base+"/members", fiber.Map{"agent_id": lead.ID, "role": "lead"})
	require.Equal(t, fiber.StatusOK, code, string(body))
	_, code, body = doJSON(t, app, "POST", base+"/members", fiber.Map{"agent_id": spec.ID, "role": "specialist"})
	require.Equal(t, fiber.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &g))
	require.Len(t, g.Members, 2)
	assert.Equal(t, "Flow Lead", g.Members[0].AgentName)
	specMemberID := g.Members[1].ID.String()

	_, code, _ = doJSON(t, app, "POST", base+"/members", fiber.Map{"agent_id": spec.ID, "role": "specialist"})
	assert.Equal(t, fiber.StatusConflict, code, "already in a group")
	_, code, _ = doJSON(t, app, "POST", base+"/members", fiber.Map{"agent_id": foreign.ID, "role": "specialist"})
	assert.Equal(t, fiber.StatusNotFound, code, "agent from another org")
	_, code, _ = doJSON(t, app, "PATCH", base+"/members/"+specMemberID, fiber.Map{"role": "lead"})
	assert.Equal(t, fiber.StatusConflict, code, "second lead")

	_, code, body = doJSON(t, app, "PATCH", base+"/members/"+specMemberID, fiber.Map{"is_active": true})
	require.Equal(t, fiber.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &g))
	assert.True(t, g.Members[1].IsActive)

	_, code, body = doJSON(t, app, "PUT", base, fiber.Map{"name": "Renamed", "description": ""})
	require.Equal(t, fiber.StatusOK, code, string(body))

	_, code, body = doJSON(t, app, "GET", "/working-groups", nil)
	require.Equal(t, fiber.StatusOK, code)
	var list []model.WorkingGroupView
	require.NoError(t, json.Unmarshal(body, &list))
	require.Len(t, list, 1)
	assert.Equal(t, "Renamed", list[0].Name)

	_, code, body = doJSON(t, app, "DELETE", base+"/members/"+specMemberID, nil)
	require.Equal(t, fiber.StatusOK, code, string(body))
	require.NoError(t, json.Unmarshal(body, &g))
	assert.Len(t, g.Members, 1)

	_, code, _ = doJSON(t, app, "DELETE", base, nil)
	require.Equal(t, fiber.StatusOK, code)
	_, code, _ = doJSON(t, app, "DELETE", base, nil)
	assert.Equal(t, fiber.StatusNotFound, code)
}

func TestWorkingGroupHandlers_OtherOrgGroupIs404(t *testing.T) {
	setupA, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	setupB, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	g, err := model.CreateWorkingGroup(database.DB, setupA.Org.ID, setupA.Users[0].ID, "A's group", "")
	require.NoError(t, err)

	app := newWorkingGroupTestApp(setupB.Users[0].ID, setupB.Org.ID, true)
	_, code, _ := doJSON(t, app, "PUT", "/working-groups/"+g.ID.String(), fiber.Map{"name": "hijack"})
	assert.Equal(t, fiber.StatusNotFound, code)
	_, code, _ = doJSON(t, app, "DELETE", "/working-groups/"+g.ID.String(), nil)
	assert.Equal(t, fiber.StatusNotFound, code)

	_, code, body := doJSON(t, app, "GET", "/working-groups", nil)
	require.Equal(t, fiber.StatusOK, code)
	assert.JSONEq(t, "[]", string(body))
}
