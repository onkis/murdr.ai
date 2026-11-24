package handlers_test

import (
	"bytes"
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

func sessionApp(orgId, userId uuid.UUID, isAdmin bool) *fiber.App {
	app := fiber.New()
	app.Use(func(c fiber.Ctx) error {
		c.Locals("org_id", orgId.String())
		c.Locals("user_id", userId.String())
		c.Locals("is_admin", isAdmin)
		return c.Next()
	})
	app.Get("/api/current-user", handlers.GetCurrentUser)
	app.Get("/api/user/:id", handlers.GetUser)
	app.Put("/api/user/:id", handlers.UpdateUser)
	return app
}

func getJSON(t *testing.T, app *fiber.App, path string) (int, map[string]any) {
	t.Helper()
	res, err := app.Test(httptest.NewRequest("GET", path, nil), fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	got := map[string]any{}
	if res.StatusCode == fiber.StatusOK {
		require.NoError(t, json.NewDecoder(res.Body).Decode(&got))
	}
	return res.StatusCode, got
}

func putJSON(t *testing.T, app *fiber.App, path, body string) int {
	t.Helper()
	req := httptest.NewRequest("PUT", path, bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	return res.StatusCode
}

// /api/current-user carries the slim user and its role grants, nothing else.
func TestGetCurrentUserReturnsOnlySlimFields(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	require.NoError(t, database.DB.Model(&model.Role{}).
		Where("user_id = ? AND org_id = ?", user.ID, setup.Org.ID).
		Updates(map[string]any{"is_admin": true, "permissions": model.Permissions{IsAgentAdmin: true}}).Error)

	status, got := getJSON(t, sessionApp(setup.Org.ID, user.ID, true), "/api/current-user")
	require.Equal(t, fiber.StatusOK, status)

	assert.ElementsMatch(t, []string{
		"id", "name", "email", "is_email_verified", "timezone", "CreatedAt", "UpdatedAt",
		"is_admin", "permissions",
	}, mapKeys(got))
	assert.Equal(t, user.ID.String(), got["id"])
	assert.Equal(t, true, got["is_admin"])
	assert.Equal(t, map[string]any{"is_agent_admin": true}, got["permissions"])
}

func TestGetUserReturnsOnlySlimFields(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	self := setup.Users[0]
	other := setup.Users[1]

	status, got := getJSON(t, sessionApp(setup.Org.ID, self.ID, false), "/api/user/"+self.ID.String())
	require.Equal(t, fiber.StatusOK, status)
	assert.ElementsMatch(t, []string{"email", "name", "timezone", "role_id", "is_admin", "permissions"}, mapKeys(got))

	status, _ = getJSON(t, sessionApp(setup.Org.ID, self.ID, false), "/api/user/"+other.ID.String())
	assert.Equal(t, fiber.StatusUnauthorized, status, "members read only themselves")

	status, _ = getJSON(t, sessionApp(setup.Org.ID, self.ID, true), "/api/user/"+other.ID.String())
	assert.Equal(t, fiber.StatusOK, status, "admins read any member")
}

func TestUpdateUserEditsOnlyNameAndTimezone(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setup.Users[0]
	other := setup.Users[1]
	app := sessionApp(setup.Org.ID, user.ID, false)
	path := "/api/user/" + user.ID.String()

	status := putJSON(t, app, path, `{"name": "Admiral Janeway", "timezone": "America/Chicago", "email": "evil@example.com", "is_email_verified": false, "id": "`+uuid.NewString()+`"}`)
	require.Equal(t, fiber.StatusOK, status)

	saved := model.User{}
	require.NoError(t, database.DB.Where("id = ?", user.ID).First(&saved).Error)
	assert.Equal(t, "Admiral Janeway", saved.Name)
	assert.Equal(t, "America/Chicago", saved.Timezone)
	assert.Equal(t, user.Email, saved.Email, "email is not editable")
	assert.True(t, saved.IsEmailVerified, "is_email_verified is not editable")

	assert.Equal(t, fiber.StatusBadRequest, putJSON(t, app, path, `{"timezone": "Mars/Olympus"}`))
	assert.Equal(t, fiber.StatusBadRequest, putJSON(t, app, path, `{"name": "  "}`))
	assert.Equal(t, fiber.StatusUnauthorized, putJSON(t, app, "/api/user/"+other.ID.String(), `{"name": "x"}`))

	adminApp := sessionApp(setup.Org.ID, user.ID, true)
	require.Equal(t, fiber.StatusOK, putJSON(t, adminApp, "/api/user/"+other.ID.String(), `{"name": "Commander Chakotay"}`))
	savedOther := model.User{}
	require.NoError(t, database.DB.Where("id = ?", other.ID).First(&savedOther).Error)
	assert.Equal(t, "Commander Chakotay", savedOther.Name)
}
