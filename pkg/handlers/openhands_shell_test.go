package handlers_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestRunOpenHandsAgentShellCommand covers the request checks that run
// before a command reaches the sandbox.
func TestRunOpenHandsAgentShellCommand(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	owner := setup.Users[0]
	other := setup.Users[1]
	seeded := seedOpenHandsAgentWithKey(t, org.ID, owner.ID)
	require.Empty(t, seeded.Settings.SandboxName, "this test covers an agent that is not running")

	post := func(t *testing.T, userID uuid.UUID, command string) *http.Response {
		t.Helper()
		app := fiber.New()
		app.Post("/agents/:id/shell", func(c fiber.Ctx) error {
			c.Locals("user_id", userID.String())
			c.Locals("org_id", org.ID.String())
			return handlers.RunOpenHandsAgentShellCommand(c)
		})
		body, err := json.Marshal(map[string]string{"command": command})
		require.NoError(t, err)
		req := httptest.NewRequest("POST", "/agents/"+seeded.ID.String()+"/shell", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		res, err := app.Test(req)
		require.NoError(t, err)
		return res
	}

	t.Run("an empty command is rejected", func(t *testing.T) {
		res := post(t, owner.ID, "   ")
		defer res.Body.Close()
		assert.Equal(t, fiber.StatusBadRequest, res.StatusCode)
	})

	t.Run("a stopped agent is a conflict", func(t *testing.T) {
		res := post(t, owner.ID, "echo hi")
		defer res.Body.Close()
		assert.Equal(t, fiber.StatusConflict, res.StatusCode)
	})

	t.Run("another user's agent is not found", func(t *testing.T) {
		res := post(t, other.ID, "echo hi")
		defer res.Body.Close()
		assert.Equal(t, fiber.StatusNotFound, res.StatusCode)
	})
}
