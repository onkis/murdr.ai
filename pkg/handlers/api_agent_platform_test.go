package handlers_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"murdr/pkg/database"
	"murdr/pkg/handlers"
	"murdr/pkg/llmproxy/murdrbackend"
	"murdr/pkg/model"
	"murdr/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const platformBase = "/api/v1/agent/platform"

// seedPlatformAgent creates an agent with a key bound to it. platformAccess
// is the setting an agent admin would have saved.
func seedPlatformAgent(t *testing.T, orgID, userID uuid.UUID, name string, platformAccess bool) (model.AgentConfig, string) {
	t.Helper()
	cfg := model.AgentConfig{OrgId: orgID, UserId: userID, Name: name,
		Settings: model.AgentSettings{Model: "openai/gpt-5.5", PlatformAccess: platformAccess}}
	require.NoError(t, database.DB.Create(&cfg).Error)
	key := model.ApiKey{OrgId: orgID, UserId: userID, AgentId: cfg.ID}
	require.NoError(t, database.DB.Create(&key).Error)
	cfg.Settings.TigaApiKeyId = key.ID.String()
	require.NoError(t, database.DB.Model(&cfg).Update("settings", cfg.Settings).Error)
	return cfg, key.Key
}

// makeAgentAdmin gives the user's role the agent-admin permission. Call it
// before the first request with that user's keys: RequireApiKey caches the role.
func makeAgentAdmin(t *testing.T, orgID, userID uuid.UUID) {
	t.Helper()
	res := database.DB.Exec(
		`UPDATE roles SET permissions = json_set(COALESCE(permissions, '{}'), '$.is_agent_admin', json('true')) WHERE org_id = ? AND user_id = ?`,
		orgID, userID)
	require.NoError(t, res.Error)
	require.EqualValues(t, 1, res.RowsAffected)
}

func platformCall(t *testing.T, app *fiber.App, method, path, key string, body any) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		require.NoError(t, err)
		reader = bytes.NewReader(b)
	}
	resp, err := testhelper.MakeApiRequest(app, method, platformBase+path, key, reader)
	require.NoError(t, err)
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, out
}

func TestApiAgentPlatform_NeedsPlatformAccess(t *testing.T) {
	setup, err := setupApiTest()
	require.NoError(t, err)
	user := setup.Users[0]
	makeAgentAdmin(t, setup.Org.ID, user.ID)
	_, key := seedPlatformAgent(t, setup.Org.ID, user.ID, "No Access", false)
	id := uuid.NewString()

	routes := []struct {
		method, path string
		body         any
	}{
		{"GET", "/agents", nil},
		{"POST", "/agents", fiber.Map{"name": "x"}},
		{"GET", "/working-groups", nil},
		{"POST", "/working-groups", fiber.Map{"name": "x"}},
		{"POST", "/working-groups/" + id + "/members", fiber.Map{"agent_id": id, "role": "lead"}},
		{"PATCH", "/working-groups/" + id + "/members/" + id, fiber.Map{"is_active": true}},
	}
	for _, r := range routes {
		testhelper.AssertRequiresApiKey(t, setup.App, r.method, platformBase+r.path)
		code, body := platformCall(t, setup.App, r.method, r.path, key, r.body)
		assert.Equal(t, 403, code, "%s %s: %s", r.method, r.path, body)
		assert.Contains(t, string(body), "platform access is not enabled", "%s %s", r.method, r.path)
	}

	var agents, groups int64
	require.NoError(t, database.DB.Model(&model.AgentConfig{}).Where("org_id = ? AND name = ?", setup.Org.ID, "x").Count(&agents).Error)
	require.NoError(t, database.DB.Model(&model.AgentWorkingGroup{}).Where("org_id = ?", setup.Org.ID).Count(&groups).Error)
	assert.Zero(t, agents)
	assert.Zero(t, groups)
}

func TestApiAgentPlatform_AdminOwnerBuildsAGroup(t *testing.T) {
	setup, err := setupApiTest()
	require.NoError(t, err)
	user := setup.Users[0]
	makeAgentAdmin(t, setup.Org.ID, user.ID)
	self, key := seedPlatformAgent(t, setup.Org.ID, user.ID, "Builder", true)

	// Create two agents.
	created := map[string]uuid.UUID{}
	for _, name := range []string{"Researcher Bot", "Writer Bot"} {
		code, body := platformCall(t, setup.App, "POST", "/agents", key, fiber.Map{
			"name": name, "role_name": "Role of " + name, "role_description": "does things",
		})
		require.Equal(t, 200, code, string(body))
		var got struct {
			ID    uuid.UUID `json:"id"`
			Model string    `json:"model"`
		}
		require.NoError(t, json.Unmarshal(body, &got))
		assert.Equal(t, "openai/gpt-5.5", got.Model, "defaults to the caller's model")
		created[name] = got.ID

		row := model.AgentConfig{}
		require.NoError(t, database.DB.First(&row, "id = ?", got.ID).Error)
		assert.Equal(t, user.ID, row.UserId, "belongs to the caller's owner")
		assert.Equal(t, setup.Org.ID, row.OrgId)
		assert.False(t, row.Settings.PlatformAccess, "a created agent never has platform access")
		assert.Equal(t, self.ID.String(), row.Settings.CreatedByAgentId)
		assert.Empty(t, row.Settings.APIKey)
		assert.Equal(t, "Role of "+name, row.RoleName)
		var keys int64
		require.NoError(t, database.DB.Model(&model.ApiKey{}).Where("agent_id = ?", got.ID).Count(&keys).Error)
		assert.EqualValues(t, 1, keys, "the new agent has its own key")
	}

	// The same name again is refused and names the existing agent.
	code, body := platformCall(t, setup.App, "POST", "/agents", key, fiber.Map{"name": "Writer Bot"})
	assert.Equal(t, 409, code, string(body))
	assert.Contains(t, string(body), created["Writer Bot"].String())

	// An unknown model is refused.
	code, body = platformCall(t, setup.App, "POST", "/agents", key, fiber.Map{"name": "Odd", "model": "nonsense"})
	assert.Equal(t, 400, code, string(body))

	// platform_access in the body is not a field and changes nothing.
	code, body = platformCall(t, setup.App, "POST", "/agents", key, fiber.Map{"name": "Sneaky", "platform_access": true, "settings": fiber.Map{"platform_access": true}})
	require.Equal(t, 200, code, string(body))
	sneaky := model.AgentConfig{}
	require.NoError(t, database.DB.First(&sneaky, "org_id = ? AND name = ?", setup.Org.ID, "Sneaky").Error)
	assert.False(t, sneaky.Settings.PlatformAccess)

	// List shows them, and marks the caller.
	code, body = platformCall(t, setup.App, "GET", "/agents", key, nil)
	require.Equal(t, 200, code, string(body))
	var listed []struct {
		ID     uuid.UUID `json:"id"`
		Name   string    `json:"name"`
		IsSelf bool      `json:"is_self"`
	}
	require.NoError(t, json.Unmarshal(body, &listed))
	names := map[string]bool{}
	for _, a := range listed {
		names[a.Name] = true
		assert.Equal(t, a.ID == self.ID, a.IsSelf)
	}
	assert.True(t, names["Builder"] && names["Researcher Bot"] && names["Writer Bot"])
	assert.NotContains(t, string(body), "api_key")

	// Create a group and add the caller as lead and one specialist.
	code, body = platformCall(t, setup.App, "POST", "/working-groups", key, fiber.Map{"name": "Content Team", "description": "writes"})
	require.Equal(t, 200, code, string(body))
	var group model.WorkingGroupView
	require.NoError(t, json.Unmarshal(body, &group))

	members := "/working-groups/" + group.ID.String() + "/members"
	code, body = platformCall(t, setup.App, "POST", members, key, fiber.Map{"agent_id": self.ID, "role": "lead"})
	require.Equal(t, 200, code, string(body))
	code, body = platformCall(t, setup.App, "POST", members, key, fiber.Map{"agent_id": created["Researcher Bot"], "role": "specialist"})
	require.Equal(t, 200, code, string(body))
	require.NoError(t, json.Unmarshal(body, &group))
	require.Len(t, group.Members, 2)
	var specialist model.WorkingGroupMemberView
	for _, m := range group.Members {
		assert.True(t, m.IsActive, "a member an agent adds is active")
		if m.Role == model.WorkingGroupRoleSpecialist {
			specialist = m
		}
	}

	// A second lead is refused.
	code, _ = platformCall(t, setup.App, "POST", members, key, fiber.Map{"agent_id": created["Writer Bot"], "role": "lead"})
	assert.Equal(t, 409, code)

	// An agent may deactivate a member but cannot delete the membership.
	code, body = platformCall(t, setup.App, "PATCH", members+"/"+specialist.ID.String(), key, fiber.Map{"is_active": false})
	require.Equal(t, 200, code, string(body))
	require.NoError(t, json.Unmarshal(body, &group))
	for _, m := range group.Members {
		if m.ID == specialist.ID {
			assert.False(t, m.IsActive)
		}
	}
	code, body = platformCall(t, setup.App, "DELETE", members+"/"+specialist.ID.String(), key, nil)
	require.Contains(t, []int{404, 405}, code, string(body))
	view, err := model.GetWorkingGroupView(database.DB, setup.Org.ID, group.ID)
	require.NoError(t, err)
	require.Len(t, view.Members, 2)
	assert.Equal(t, specialist.ID, view.Members[1].ID)
	assert.False(t, view.Members[1].IsActive)

	code, body = platformCall(t, setup.App, "GET", "/working-groups", key, nil)
	require.Equal(t, 200, code, string(body))
	assert.Contains(t, string(body), "Content Team")
}

func TestApiAgentPlatform_NonAdminOwner(t *testing.T) {
	setup, err := setupApiTest()
	require.NoError(t, err)
	owner, other := setup.Users[1], setup.Users[2]
	_, key := seedPlatformAgent(t, setup.Org.ID, owner.ID, "Plain", true)
	otherAgent, _ := seedPlatformAgent(t, setup.Org.ID, other.ID, "Someone Else's", false)
	group, err := model.CreateWorkingGroup(database.DB, setup.Org.ID, other.ID, "Existing", "")
	require.NoError(t, err)

	// It can create a plain agent for its owner.
	code, body := platformCall(t, setup.App, "POST", "/agents", key, fiber.Map{"name": "Helper"})
	require.Equal(t, 200, code, string(body))

	// But not set a role, which the page allows only to agent admins.
	code, body = platformCall(t, setup.App, "POST", "/agents", key, fiber.Map{"name": "With Role", "role_name": "Researcher"})
	assert.Equal(t, 403, code, string(body))
	var n int64
	require.NoError(t, database.DB.Model(&model.AgentConfig{}).Where("org_id = ? AND name = ?", setup.Org.ID, "With Role").Count(&n).Error)
	assert.Zero(t, n, "nothing is created when the role is refused")

	// It sees only its owner's agents.
	code, body = platformCall(t, setup.App, "GET", "/agents", key, nil)
	require.Equal(t, 200, code, string(body))
	assert.Contains(t, string(body), "Helper")
	assert.NotContains(t, string(body), otherAgent.ID.String())

	// Every working-group route is refused.
	gid, mid := group.ID.String(), uuid.NewString()
	for _, r := range []struct {
		method, path string
		body         any
	}{
		{"GET", "/working-groups", nil},
		{"POST", "/working-groups", fiber.Map{"name": "Mine"}},
		{"POST", "/working-groups/" + gid + "/members", fiber.Map{"agent_id": otherAgent.ID, "role": "lead"}},
		{"PATCH", "/working-groups/" + gid + "/members/" + mid, fiber.Map{"is_active": true}},
	} {
		code, body := platformCall(t, setup.App, r.method, r.path, key, r.body)
		assert.Equal(t, 403, code, "%s %s: %s", r.method, r.path, body)
		assert.Contains(t, string(body), "agent admin")
	}
	view, err := model.GetWorkingGroupView(database.DB, setup.Org.ID, group.ID)
	require.NoError(t, err)
	assert.Empty(t, view.Members)
}

func TestApiAgentPlatform_StaysInItsOrg(t *testing.T) {
	setup, err := setupApiTest()
	require.NoError(t, err)
	user := setup.Users[0]
	makeAgentAdmin(t, setup.Org.ID, user.ID)
	_, key := seedPlatformAgent(t, setup.Org.ID, user.ID, "Home", true)

	foreign, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	foreignAgent, _ := seedPlatformAgent(t, foreign.Org.ID, foreign.Users[0].ID, "Foreign Agent", false)
	foreignGroup, err := model.CreateWorkingGroup(database.DB, foreign.Org.ID, foreign.Users[0].ID, "Foreign Group", "")
	require.NoError(t, err)
	homeGroup, err := model.CreateWorkingGroup(database.DB, setup.Org.ID, user.ID, "Home Group", "")
	require.NoError(t, err)

	code, body := platformCall(t, setup.App, "GET", "/agents", key, nil)
	require.Equal(t, 200, code)
	assert.NotContains(t, string(body), "Foreign Agent")
	code, body = platformCall(t, setup.App, "GET", "/working-groups", key, nil)
	require.Equal(t, 200, code)
	assert.NotContains(t, string(body), "Foreign Group")

	code, _ = platformCall(t, setup.App, "POST", "/working-groups/"+foreignGroup.ID.String()+"/members", key, fiber.Map{"agent_id": foreignAgent.ID, "role": "lead"})
	assert.Equal(t, 404, code, "another org's group does not exist for this agent")
	code, _ = platformCall(t, setup.App, "POST", "/working-groups/"+homeGroup.ID.String()+"/members", key, fiber.Map{"agent_id": foreignAgent.ID, "role": "lead"})
	assert.Equal(t, 404, code, "another org's agent cannot be added")
}

func TestApiAgentPlatform_CreateLimit(t *testing.T) {
	setup, err := setupApiTest()
	require.NoError(t, err)
	user := setup.Users[0]
	_, key := seedPlatformAgent(t, setup.Org.ID, user.ID, "Prolific", true)
	_, otherKey := seedPlatformAgent(t, setup.Org.ID, user.ID, "Other Creator", true)

	for i := 0; i < 10; i++ {
		code, body := platformCall(t, setup.App, "POST", "/agents", key, fiber.Map{"name": fmt.Sprintf("Made %d", i)})
		require.Equal(t, 200, code, string(body))
	}
	code, body := platformCall(t, setup.App, "POST", "/agents", key, fiber.Map{"name": "One Too Many"})
	assert.Equal(t, 429, code, string(body))
	assert.Contains(t, string(body), "limit")

	// The limit is per creating agent.
	code, body = platformCall(t, setup.App, "POST", "/agents", otherKey, fiber.Map{"name": "From Another"})
	assert.Equal(t, 200, code, string(body))
}

func TestApiAgentPlatform_ConcurrentCreates(t *testing.T) {
	setup, err := setupApiTest()
	require.NoError(t, err)
	owner := setup.Users[0]
	_, key := seedPlatformAgent(t, setup.Org.ID, owner.ID, "Creator", true)
	_, otherKey := seedPlatformAgent(t, setup.Org.ID, owner.ID, "Other creator", true)

	// Race requests on the same SQLite file, not separate parallel tests.
	race := func(keys []string, name func(int) string) map[int]int {
		start := make(chan struct{})
		results := make(chan int, len(keys))
		for i, k := range keys {
			go func() {
				<-start
				body := strings.NewReader(fmt.Sprintf(`{"name":%q}`, name(i)))
				res, err := testhelper.MakeApiRequest(setup.App, "POST", platformBase+"/agents", k, body)
				if err != nil {
					t.Errorf("create: %v", err)
					results <- 0
					return
				}
				res.Body.Close()
				results <- res.StatusCode
			}()
		}
		close(start)
		counts := map[int]int{}
		for range keys {
			counts[<-results]++
		}
		return counts
	}
	// Two creators with one owner share the same name check.
	assert.Equal(t, map[int]int{200: 1, 409: 1}, race([]string{key, otherKey}, func(int) string { return "Shared" }))

	creator, limitKey := seedPlatformAgent(t, setup.Org.ID, owner.ID, "Near limit", true)
	for i := range 9 {
		code, body := platformCall(t, setup.App, "POST", "/agents", limitKey, fiber.Map{"name": fmt.Sprintf("Prior %d", i)})
		require.Equal(t, 200, code, string(body))
	}
	keys := []string{limitKey, limitKey, limitKey, limitKey, limitKey, limitKey}
	assert.Equal(t, map[int]int{200: 1, 429: 5}, race(keys, func(i int) string { return fmt.Sprintf("Concurrent %d", i) }))
	var count int64
	require.NoError(t, database.DB.Model(&model.AgentConfig{}).
		Where("org_id = ?", setup.Org.ID).
		Where("settings ->> 'created_by_agent_id' = ?", creator.ID.String()).
		Count(&count).Error)
	assert.EqualValues(t, 10, count)
}

func TestApiAgentPlatform_CreateRollsBackOnInvalidRole(t *testing.T) {
	setup, err := setupApiTest()
	require.NoError(t, err)
	owner := setup.Users[0]
	makeAgentAdmin(t, setup.Org.ID, owner.ID)
	_, key := seedPlatformAgent(t, setup.Org.ID, owner.ID, "Creator", true)
	var before, after int64
	keys := database.DB.Model(&model.ApiKey{}).Where("org_id = ?", setup.Org.ID)
	require.NoError(t, keys.Count(&before).Error)
	code, body := platformCall(t, setup.App, "POST", "/agents", key, fiber.Map{
		"name": "Helper", "role_name": strings.Repeat("x", model.AgentRoleNameMaxLen+1),
	})
	require.Equal(t, 400, code, string(body))
	require.NoError(t, keys.Count(&after).Error)
	assert.Equal(t, before, after)
	code, body = platformCall(t, setup.App, "POST", "/agents", key, fiber.Map{"name": "Helper"})
	require.Equal(t, 200, code, string(body))
}

func TestPlatformAccessReassignment(t *testing.T) {
	const secret = "platform-transfer-test-secret-32-bytes"
	t.Setenv("LLM_PROXY_TOKEN_SECRET", secret)
	setup, err := setupApiTest()
	require.NoError(t, err)
	owner, admin := setup.Users[1], setup.Users[0]
	makeAgentAdmin(t, setup.Org.ID, admin.ID)
	agent, oldKey := seedPlatformAgent(t, setup.Org.ID, owner.ID, "Transferred", true)
	oldToken := agent.DeriveToken([]byte(secret))
	proxy := murdrbackend.New()
	// Prime both authentication caches before the transfer.
	_, err = proxy.Authenticate(t.Context(), oldToken)
	require.NoError(t, err)
	code, _ := platformCall(t, setup.App, "GET", "/agents", oldKey, nil)
	require.Equal(t, 200, code)

	app := newOpenHandsAdminTestApp(admin.ID, setup.Org.ID, false, true)
	move := func(to uuid.UUID) {
		res, _ := bulkAssignAgentsOwner(t, app, handlers.BulkAssignAgentsOwnerRequest{
			AgentIds: []uuid.UUID{agent.ID}, NewOwnerId: to,
		})
		require.Equal(t, 200, res.StatusCode)
	}
	move(owner.ID)
	code, _ = platformCall(t, setup.App, "GET", "/agents", oldKey, nil)
	require.Equal(t, 200, code, "assigning the existing owner should be a no-op")
	move(admin.ID)
	var current model.AgentConfig
	require.NoError(t, database.DB.First(&current, "id = ?", agent.ID).Error)
	require.False(t, current.Settings.PlatformAccess)
	_, err = agent.TigaAPIKey(database.DB)
	require.Error(t, err, "stale runs cannot fetch the replacement key")
	newKey, err := current.TigaAPIKey(database.DB)
	require.NoError(t, err)
	_, err = proxy.Authenticate(t.Context(), oldToken)
	require.Error(t, err)
	ac, err := proxy.Authenticate(t.Context(), current.DeriveToken([]byte(secret)))
	require.NoError(t, err)
	assert.Equal(t, admin.ID, ac.UserID)
	code, _ = platformCall(t, setup.App, "GET", "/agents", newKey, nil)
	require.Equal(t, 403, code)

	// Explicitly grant access to the new owner. The old key must still fail.
	_, code, _ = doJSON(t, newPlatformAccessTestApp(admin.ID, setup.Org.ID, true), "PUT",
		"/agents/"+agent.ID.String()+"/platform-access", fiber.Map{"enabled": true})
	require.Equal(t, 200, code)
	code, _ = platformCall(t, setup.App, "GET", "/working-groups", oldKey, nil)
	assert.Equal(t, 401, code)
	code, _ = platformCall(t, setup.App, "GET", "/working-groups", newKey, nil)
	assert.Equal(t, 200, code)
}

func TestPlatformAccessRevokedDuringSettingsSave(t *testing.T) {
	setup, err := setupApiTest()
	require.NoError(t, err)
	owner := setup.Users[1]
	agent, key := seedPlatformAgent(t, setup.Org.ID, owner.ID, "Changing provider", true)
	admin := newPlatformAccessTestApp(setup.Users[0].ID, setup.Org.ID, true)
	path := "/agents/" + agent.ID.String()
	// Revoke after the handler reads the agent, while it validates the new key.
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req := httptest.NewRequest("PUT", path+"/platform-access", strings.NewReader(`{"enabled":false}`))
		req.Header.Set("Content-Type", "application/json")
		res, err := admin.Test(req)
		if err != nil {
			t.Errorf("revoke: %v", err)
			w.WriteHeader(500)
			return
		}
		res.Body.Close()
		w.WriteHeader(res.StatusCode)
	}))
	defer provider.Close()
	_, code, body := doJSON(t, newPlatformAccessTestApp(owner.ID, setup.Org.ID, false), "PUT", path,
		fiber.Map{"settings": fiber.Map{"model": "openai/gpt-5.5", "api_key": "test-key", "base_url": provider.URL,
			"platform_access": true, "tiga_api_key_id": uuid.NewString()}})
	require.Equal(t, 200, code, string(body))
	var saved model.AgentConfig
	require.NoError(t, json.Unmarshal(body, &saved))
	assert.True(t, saved.HasApiKey)
	assert.False(t, saved.Settings.PlatformAccess)
	assert.Equal(t, agent.Settings.TigaApiKeyId, saved.Settings.TigaApiKeyId)
	code, _ = platformCall(t, setup.App, "GET", "/agents", key, nil)
	assert.Equal(t, 403, code)
}

func newPlatformAccessTestApp(userID, orgID uuid.UUID, isAgentAdmin bool) *fiber.App {
	app := fiber.New()
	inject := func(h fiber.Handler) fiber.Handler {
		return func(c fiber.Ctx) error {
			c.Locals("user_id", userID.String())
			c.Locals("org_id", orgID.String())
			c.Locals("is_agent_admin", isAgentAdmin)
			return h(c)
		}
	}
	app.Put("/agents/:id/platform-access", inject(handlers.SetOpenHandsAgentPlatformAccess))
	app.Put("/agents/:id", inject(handlers.UpdateOpenHandsAgent))
	app.Post("/agents", inject(handlers.CreateOpenHandsAgent))
	return app
}

func TestSetOpenHandsAgentPlatformAccess(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	agent := model.AgentConfig{OrgId: setup.Org.ID, UserId: user.ID, Name: "Switch",
		Settings: model.AgentSettings{Model: "openai/gpt-5.5", SandboxName: "sb-keep", WorkDir: "/home/workspace"}}
	require.NoError(t, database.DB.Create(&agent).Error)
	path := "/agents/" + agent.ID.String() + "/platform-access"
	load := func() model.AgentConfig {
		got := model.AgentConfig{}
		require.NoError(t, database.DB.First(&got, "id = ?", agent.ID).Error)
		return got
	}

	// The owner, when not an agent admin, cannot turn it on.
	_, code, _ := doJSON(t, newPlatformAccessTestApp(user.ID, setup.Org.ID, false), "PUT", path, fiber.Map{"enabled": true})
	assert.Equal(t, fiber.StatusNotFound, code)
	assert.False(t, load().Settings.PlatformAccess)

	admin := newPlatformAccessTestApp(setup.Users[1].ID, setup.Org.ID, true)
	_, code, body := doJSON(t, admin, "PUT", path, fiber.Map{"enabled": true})
	require.Equal(t, fiber.StatusOK, code, string(body))
	got := load()
	assert.True(t, got.Settings.PlatformAccess)
	assert.Equal(t, "sb-keep", got.Settings.SandboxName, "the rest of the settings is untouched")
	assert.Equal(t, "openai/gpt-5.5", got.Settings.Model)
	assert.Equal(t, "/home/workspace", got.Settings.WorkDir)

	_, code, _ = doJSON(t, admin, "PUT", path, fiber.Map{"enabled": false})
	require.Equal(t, fiber.StatusOK, code)
	assert.False(t, load().Settings.PlatformAccess)

	// An admin of another org cannot reach the agent.
	foreign, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	_, code, _ = doJSON(t, newPlatformAccessTestApp(foreign.Users[0].ID, foreign.Org.ID, true), "PUT", path, fiber.Map{"enabled": true})
	assert.Equal(t, fiber.StatusNotFound, code)
	assert.False(t, load().Settings.PlatformAccess)
}

// Settings arrive from the browser on create and on update. Neither may set
// the server-managed platform fields, and an update must keep the stored ones.
func TestOpenHandsAgentSettings_PlatformFieldsAreServerManaged(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	creator := uuid.NewString()
	for _, isAdmin := range []bool{false, true} {
		app := newPlatformAccessTestApp(user.ID, setup.Org.ID, isAdmin)
		name := fmt.Sprintf("Smuggle %t", isAdmin)

		_, code, body := doJSON(t, app, "POST", "/agents", fiber.Map{"name": name, "settings": fiber.Map{
			"model": "openai/gpt-5.5", "platform_access": true, "created_by_agent_id": creator,
		}})
		require.Equal(t, fiber.StatusOK, code, string(body))
		row := model.AgentConfig{}
		require.NoError(t, database.DB.First(&row, "org_id = ? AND name = ?", setup.Org.ID, name).Error)
		assert.False(t, row.Settings.PlatformAccess, "create must not accept platform_access")
		assert.Empty(t, row.Settings.CreatedByAgentId, "create must not accept created_by_agent_id")

		update := func(settings fiber.Map) model.AgentConfig {
			b, _ := json.Marshal(fiber.Map{"settings": settings})
			req := httptest.NewRequest("PUT", "/agents/"+row.ID.String(), bytes.NewReader(b))
			req.Header.Set("Content-Type", "application/json")
			res, err := app.Test(req)
			require.NoError(t, err)
			res.Body.Close()
			require.Equal(t, fiber.StatusOK, res.StatusCode)
			got := model.AgentConfig{}
			require.NoError(t, database.DB.First(&got, "id = ?", row.ID).Error)
			return got
		}
		got := update(fiber.Map{"model": "openai/gpt-5.5", "platform_access": true, "created_by_agent_id": creator})
		assert.False(t, got.Settings.PlatformAccess, "update must not turn platform access on")
		assert.Empty(t, got.Settings.CreatedByAgentId)

		// With the fields stored, a settings save that leaves them out keeps them.
		require.NoError(t, database.DB.Exec(
			`UPDATE agent_configs SET settings = json_set(settings, '$.platform_access', json('true'), '$.created_by_agent_id', ?) WHERE id = ?`,
			creator, row.ID).Error)
		got = update(fiber.Map{"model": "openai/gpt-5.5"})
		assert.True(t, got.Settings.PlatformAccess, "update must keep the stored platform access")
		assert.Equal(t, creator, got.Settings.CreatedByAgentId)
	}
}
