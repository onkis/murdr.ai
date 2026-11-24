package handlers_test

import (
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
)

// newRequireApiKeyApp registers RequireApiKey on the agent board path and on
// a path outside the agent scope, each with a handler that only answers 200,
// so these tests measure the middleware alone.
func newRequireApiKeyApp() *fiber.App {
	app := fiber.New()
	ok := func(c fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) }
	app.Get("/api/v1/agent/board", middleware.RequireApiKey, ok)
	app.Get("/api/v1/other", middleware.RequireApiKey, ok)
	return app
}

// requireStatusTwice sends the request twice: the first resolves the key from
// the database, the second from RequireApiKey's Redis cache. Both must agree.
func requireStatusTwice(t *testing.T, app *fiber.App, path, key string, want int) {
	t.Helper()
	for _, pass := range []string{"database", "cache"} {
		res, err := testhelper.MakeApiRequest(app, fiber.MethodGet, path, key, nil)
		require.NoError(t, err)
		res.Body.Close()
		require.Equal(t, want, res.StatusCode, "%s lookup", pass)
	}
}

func TestRequireApiKey_NonAgentKey_401(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	key := model.ApiKey{OrgId: setup.Org.ID, UserId: setup.Users[0].ID}
	require.NoError(t, database.DB.Create(&key).Error)

	requireStatusTwice(t, newRequireApiKeyApp(), "/api/v1/agent/board", key.Key, fiber.StatusUnauthorized)
}

func TestRequireApiKey_AgentKeyOutsideScope_403(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	_, key, err := testhelper.CreateAgentApiKey(setup.Org.ID, setup.Users[0].ID)
	require.NoError(t, err)

	requireStatusTwice(t, newRequireApiKeyApp(), "/api/v1/other", key.Key, fiber.StatusForbidden)
}

func TestRequireApiKey_AgentKey_BoardAllowed(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	_, key, err := testhelper.CreateAgentApiKey(setup.Org.ID, setup.Users[0].ID)
	require.NoError(t, err)

	requireStatusTwice(t, newRequireApiKeyApp(), "/api/v1/agent/board", key.Key, fiber.StatusOK)
}
