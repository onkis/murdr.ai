package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newAgentMemoryTestApp registers the four memory handlers behind injected
// session locals, standing in for the middleware stack the way
// newOpenHandsScopedTestApp does.
func newAgentMemoryTestApp(userID, orgID uuid.UUID, isAgentAdmin bool) *fiber.App {
	app := fiber.New()
	inject := func(h fiber.Handler) fiber.Handler {
		return func(c fiber.Ctx) error {
			c.Locals("user_id", userID.String())
			c.Locals("org_id", orgID.String())
			c.Locals("is_agent_admin", isAgentAdmin)
			return h(c)
		}
	}
	app.Get("/agents/:id/memories", inject(handlers.ListAgentMemories))
	app.Post("/agents/:id/memory", inject(handlers.CreateAgentMemory))
	app.Get("/agents/:id/memory/:memory_id", inject(handlers.GetAgentMemory))
	app.Put("/agents/:id/memory/:memory_id", inject(handlers.UpdateAgentMemory))
	return app
}

func doJSON(t *testing.T, app *fiber.App, method, target string, body any) (*fiber.App, int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	req := httptest.NewRequest(method, target, &buf)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := app.Test(req)
	require.NoError(t, err)
	defer res.Body.Close()
	out := new(bytes.Buffer)
	_, err = out.ReadFrom(res.Body)
	require.NoError(t, err)
	return app, res.StatusCode, out.Bytes()
}

func seedAgentMemory(t *testing.T, cfg model.AgentConfig, name, data string, enabled bool) model.AgentMemory {
	t.Helper()
	mem := model.AgentMemory{
		UserId:    cfg.UserId,
		OrgId:     cfg.OrgId,
		AgentId:   cfg.ID,
		IsEnabled: enabled,
		Name:      name,
		Data:      data,
	}
	require.NoError(t, database.DB.Create(&mem).Error)
	return mem
}

func loadMemoryRows(t *testing.T, agentID uuid.UUID) map[string]model.AgentMemory {
	t.Helper()
	var rows []model.AgentMemory
	require.NoError(t, database.DB.Where("agent_id = ?", agentID).Find(&rows).Error)
	byName := map[string]model.AgentMemory{}
	for _, r := range rows {
		byName[r.Name] = r
	}
	return byName
}

// TestSyncAgentMemoriesFromDisk pins the disk-wins reconciliation: files on
// disk refresh or create enabled rows, rows with no backing file are flipped
// to disabled with their Data retained.
func TestSyncAgentMemoriesFromDisk(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	cfg := seedOpenHandsAgentWithKey(t, setup.Org.ID, setup.Users[0].ID)

	seedAgentMemory(t, cfg, "a.md", "old a", true)
	seedAgentMemory(t, cfg, "b.md", "keep me", true)
	seedAgentMemory(t, cfg, "c.md", "disabled data", false)

	files := []agentruntime.MemoryFile{
		{Name: "a.md", Data: "new a"},
		{Name: "d.md", Data: "brand new"},
	}
	require.NoError(t, handlers.SyncAgentMemoriesFromDisk(&cfg, files))

	rows := loadMemoryRows(t, cfg.ID)
	require.Len(t, rows, 4)

	assert.Equal(t, "new a", rows["a.md"].Data, "disk wins: data refreshed")
	assert.True(t, rows["a.md"].IsEnabled)

	assert.False(t, rows["b.md"].IsEnabled, "missing on disk => disabled")
	assert.Equal(t, "keep me", rows["b.md"].Data, "disable retains data")

	assert.False(t, rows["c.md"].IsEnabled, "already-disabled row untouched")
	assert.Equal(t, "disabled data", rows["c.md"].Data)

	d := rows["d.md"]
	assert.True(t, d.IsEnabled, "new file imported enabled")
	assert.Equal(t, "brand new", d.Data)
	assert.Equal(t, cfg.UserId, d.UserId, "imported rows use the agent owner's user id")
	assert.Equal(t, cfg.OrgId, d.OrgId, "imported rows use the agent owner's org id")
}

// TestSyncAgentMemoriesFromDisk_ReEnable: a file reappearing for a disabled
// row re-enables it with the disk contents.
func TestSyncAgentMemoriesFromDisk_ReEnable(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	cfg := seedOpenHandsAgentWithKey(t, setup.Org.ID, setup.Users[0].ID)

	seedAgentMemory(t, cfg, "c.md", "stale", false)

	files := []agentruntime.MemoryFile{{Name: "c.md", Data: "fresh from disk"}}
	require.NoError(t, handlers.SyncAgentMemoriesFromDisk(&cfg, files))

	rows := loadMemoryRows(t, cfg.ID)
	require.Len(t, rows, 1)
	assert.True(t, rows["c.md"].IsEnabled)
	assert.Equal(t, "fresh from disk", rows["c.md"].Data)
}

// TestSyncAgentMemoriesFromDisk_SoftDeletedRow: a soft-deleted row must not
// block importing a live row of the same name.
func TestSyncAgentMemoriesFromDisk_SoftDeletedRow(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	cfg := seedOpenHandsAgentWithKey(t, setup.Org.ID, setup.Users[0].ID)

	dead := seedAgentMemory(t, cfg, "gone.md", "old life", true)
	require.NoError(t, database.DB.Delete(&dead).Error)

	files := []agentruntime.MemoryFile{{Name: "gone.md", Data: "second life"}}
	require.NoError(t, handlers.SyncAgentMemoriesFromDisk(&cfg, files))

	rows := loadMemoryRows(t, cfg.ID)
	require.Len(t, rows, 1, "default scope must exclude the soft-deleted row")
	assert.Equal(t, "second life", rows["gone.md"].Data)
	assert.NotEqual(t, dead.ID, rows["gone.md"].ID)
}

// TestSyncAgentMemoriesFromDisk_InvalidNames: hostile sandbox filenames must
// not become rows the PUT route can't round-trip.
func TestSyncAgentMemoriesFromDisk_InvalidNames(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	cfg := seedOpenHandsAgentWithKey(t, setup.Org.ID, setup.Users[0].ID)

	files := []agentruntime.MemoryFile{
		{Name: "../escape.md", Data: "nope"},
		{Name: ".hidden.md", Data: "nope"},
		{Name: "ok.md", Data: "yes"},
	}
	require.NoError(t, handlers.SyncAgentMemoriesFromDisk(&cfg, files))

	rows := loadMemoryRows(t, cfg.ID)
	require.Len(t, rows, 1)
	assert.Equal(t, "yes", rows["ok.md"].Data)
}

func TestCreateAgentMemory(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	cfg := seedOpenHandsAgentWithKey(t, setup.Org.ID, owner.ID)
	app := newAgentMemoryTestApp(owner.ID, setup.Org.ID, false)
	base := "/agents/" + cfg.ID.String()

	t.Run("creates enabled row with session user ids", func(t *testing.T) {
		_, code, body := doJSON(t, app, "POST", base+"/memory", fiber.Map{"name": "notes.md", "data": "hello"})
		require.Equal(t, fiber.StatusOK, code, string(body))
		var mem model.AgentMemory
		require.NoError(t, json.Unmarshal(body, &mem))
		assert.Equal(t, "notes.md", mem.Name)
		assert.Equal(t, "hello", mem.Data)
		assert.True(t, mem.IsEnabled)
		assert.Equal(t, owner.ID, mem.UserId)
		assert.Equal(t, setup.Org.ID, mem.OrgId)
		assert.Equal(t, cfg.ID, mem.AgentId)

		rows := loadMemoryRows(t, cfg.ID)
		require.Contains(t, rows, "notes.md")
	})

	t.Run("duplicate name is 409", func(t *testing.T) {
		_, code, _ := doJSON(t, app, "POST", base+"/memory", fiber.Map{"name": "notes.md", "data": "again"})
		assert.Equal(t, fiber.StatusConflict, code)
	})

	t.Run("is_enabled false persists", func(t *testing.T) {
		enabled := false
		_, code, body := doJSON(t, app, "POST", base+"/memory", fiber.Map{"name": "off.md", "data": "d", "is_enabled": &enabled})
		require.Equal(t, fiber.StatusOK, code, string(body))
		rows := loadMemoryRows(t, cfg.ID)
		assert.False(t, rows["off.md"].IsEnabled)
	})

	t.Run("invalid names are 400", func(t *testing.T) {
		for _, name := range []string{"", "../x.md", "/abs.md", "notes.txt", ".hidden/x.md"} {
			_, code, _ := doJSON(t, app, "POST", base+"/memory", fiber.Map{"name": name, "data": "d"})
			assert.Equal(t, fiber.StatusBadRequest, code, "name %q", name)
		}
	})

	t.Run("oversized data is 400", func(t *testing.T) {
		_, code, _ := doJSON(t, app, "POST", base+"/memory", fiber.Map{"name": "big.md", "data": strings.Repeat("x", 1<<20+1)})
		assert.Equal(t, fiber.StatusBadRequest, code)
		rows := loadMemoryRows(t, cfg.ID)
		assert.NotContains(t, rows, "big.md")
	})

	t.Run("foreign agent is 404", func(t *testing.T) {
		other := newAgentMemoryTestApp(setup.Users[1].ID, setup.Org.ID, false)
		_, code, _ := doJSON(t, other, "POST", base+"/memory", fiber.Map{"name": "x.md", "data": "d"})
		assert.Equal(t, fiber.StatusNotFound, code)
	})
}

func TestGetAgentMemory(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	alice, bob := setup.Users[0], setup.Users[1]
	cfg := seedOpenHandsAgentWithKey(t, setup.Org.ID, alice.ID)
	mem := seedAgentMemory(t, cfg, "get.md", "payload", true)
	base := "/agents/" + cfg.ID.String()

	t.Run("round-trips the row", func(t *testing.T) {
		app := newAgentMemoryTestApp(alice.ID, setup.Org.ID, false)
		_, code, body := doJSON(t, app, "GET", base+"/memory/"+mem.ID.String(), nil)
		require.Equal(t, fiber.StatusOK, code)
		var got model.AgentMemory
		require.NoError(t, json.Unmarshal(body, &got))
		assert.Equal(t, mem.ID, got.ID)
		assert.Equal(t, "payload", got.Data)
	})

	t.Run("bad memory uuid is 400", func(t *testing.T) {
		app := newAgentMemoryTestApp(alice.ID, setup.Org.ID, false)
		_, code, _ := doJSON(t, app, "GET", base+"/memory/not-a-uuid", nil)
		assert.Equal(t, fiber.StatusBadRequest, code)
	})

	t.Run("memory of another agent is 404", func(t *testing.T) {
		otherCfg := seedOpenHandsAgentWithKey(t, setup.Org.ID, alice.ID)
		app := newAgentMemoryTestApp(alice.ID, setup.Org.ID, false)
		_, code, _ := doJSON(t, app, "GET", "/agents/"+otherCfg.ID.String()+"/memory/"+mem.ID.String(), nil)
		assert.Equal(t, fiber.StatusNotFound, code)
	})

	t.Run("non-admin cannot reach another user's agent", func(t *testing.T) {
		app := newAgentMemoryTestApp(bob.ID, setup.Org.ID, false)
		_, code, _ := doJSON(t, app, "GET", base+"/memory/"+mem.ID.String(), nil)
		assert.Equal(t, fiber.StatusNotFound, code)
	})

	t.Run("agent admin can", func(t *testing.T) {
		app := newAgentMemoryTestApp(bob.ID, setup.Org.ID, true)
		_, code, _ := doJSON(t, app, "GET", base+"/memory/"+mem.ID.String(), nil)
		assert.Equal(t, fiber.StatusOK, code)
	})
}

func TestUpdateAgentMemory(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	cfg := seedOpenHandsAgentWithKey(t, setup.Org.ID, owner.ID)
	app := newAgentMemoryTestApp(owner.ID, setup.Org.ID, false)
	base := "/agents/" + cfg.ID.String()
	memURL := func(m model.AgentMemory) string { return base + "/memory/" + m.ID.String() }

	t.Run("data-only update", func(t *testing.T) {
		mem := seedAgentMemory(t, cfg, "u1.md", "before", true)
		_, code, body := doJSON(t, app, "PUT", memURL(mem), fiber.Map{"data": "after"})
		require.Equal(t, fiber.StatusOK, code, string(body))
		rows := loadMemoryRows(t, cfg.ID)
		assert.Equal(t, "after", rows["u1.md"].Data)
		assert.Equal(t, "u1.md", rows["u1.md"].Name)
		assert.True(t, rows["u1.md"].IsEnabled)
	})

	t.Run("rename", func(t *testing.T) {
		mem := seedAgentMemory(t, cfg, "u2.md", "d", true)
		_, code, _ := doJSON(t, app, "PUT", memURL(mem), fiber.Map{"name": "u2-renamed.md"})
		require.Equal(t, fiber.StatusOK, code)
		rows := loadMemoryRows(t, cfg.ID)
		assert.NotContains(t, rows, "u2.md")
		assert.Equal(t, "d", rows["u2-renamed.md"].Data)
	})

	t.Run("rename onto existing name is 409", func(t *testing.T) {
		a := seedAgentMemory(t, cfg, "u3a.md", "a", true)
		seedAgentMemory(t, cfg, "u3b.md", "b", true)
		_, code, _ := doJSON(t, app, "PUT", memURL(a), fiber.Map{"name": "u3b.md"})
		assert.Equal(t, fiber.StatusConflict, code)
	})

	t.Run("invalid new name is 400", func(t *testing.T) {
		mem := seedAgentMemory(t, cfg, "u4.md", "d", true)
		_, code, _ := doJSON(t, app, "PUT", memURL(mem), fiber.Map{"name": "../evil.md"})
		assert.Equal(t, fiber.StatusBadRequest, code)
	})

	t.Run("disable then re-enable retains data", func(t *testing.T) {
		mem := seedAgentMemory(t, cfg, "u5.md", "precious", true)
		off, on := false, true
		_, code, _ := doJSON(t, app, "PUT", memURL(mem), fiber.Map{"is_enabled": &off})
		require.Equal(t, fiber.StatusOK, code)
		rows := loadMemoryRows(t, cfg.ID)
		assert.False(t, rows["u5.md"].IsEnabled)
		assert.Equal(t, "precious", rows["u5.md"].Data)

		_, code, _ = doJSON(t, app, "PUT", memURL(mem), fiber.Map{"is_enabled": &on})
		require.Equal(t, fiber.StatusOK, code)
		rows = loadMemoryRows(t, cfg.ID)
		assert.True(t, rows["u5.md"].IsEnabled)
		assert.Equal(t, "precious", rows["u5.md"].Data)
	})

	t.Run("oversized data is 400", func(t *testing.T) {
		mem := seedAgentMemory(t, cfg, "u7.md", "small", true)
		_, code, _ := doJSON(t, app, "PUT", memURL(mem), fiber.Map{"data": strings.Repeat("x", 1<<20+1)})
		assert.Equal(t, fiber.StatusBadRequest, code)
		rows := loadMemoryRows(t, cfg.ID)
		assert.Equal(t, "small", rows["u7.md"].Data)
	})

	t.Run("empty body is a no-op", func(t *testing.T) {
		mem := seedAgentMemory(t, cfg, "u6.md", "unchanged", true)
		_, code, _ := doJSON(t, app, "PUT", memURL(mem), fiber.Map{})
		require.Equal(t, fiber.StatusOK, code)
		rows := loadMemoryRows(t, cfg.ID)
		assert.Equal(t, "unchanged", rows["u6.md"].Data)
		assert.True(t, rows["u6.md"].IsEnabled)
	})
}

// TestListAgentMemories_SandboxDown: with no sandbox (test agents have no
// SandboxName), the list endpoint returns DB rows sorted by name and must not
// mutate them — the sync is skipped entirely.
func TestListAgentMemories_SandboxDown(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	owner := setup.Users[0]
	cfg := seedOpenHandsAgentWithKey(t, setup.Org.ID, owner.ID)
	seedAgentMemory(t, cfg, "b.md", "bee", true)
	seedAgentMemory(t, cfg, "a.md", "ay", false)

	app := newAgentMemoryTestApp(owner.ID, setup.Org.ID, false)
	_, code, body := doJSON(t, app, "GET", "/agents/"+cfg.ID.String()+"/memories", nil)
	require.Equal(t, fiber.StatusOK, code, string(body))

	var got []model.AgentMemory
	require.NoError(t, json.Unmarshal(body, &got))
	require.Len(t, got, 2)
	assert.Equal(t, "a.md", got[0].Name)
	assert.Equal(t, "b.md", got[1].Name)
	assert.False(t, got[0].IsEnabled, "sync skipped: enabled flags untouched")
	assert.True(t, got[1].IsEnabled)
	assert.Equal(t, "ay", got[0].Data)
}
