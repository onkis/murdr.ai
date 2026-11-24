package handlers_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestUpdateOrgForUserWritesOnlyAllowedColumns(t *testing.T) {
	setupResult, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setupResult.Org

	// A stale full-org payload: GTM-era keys for columns that no longer exist
	// and id/created_at must be ignored, not 500 or rewrite the row's identity.
	status := putOrgBody(t, newOrgUpdateApp(org.ID, setupResult.Users[0].ID, true), org.ID, `{
		"id": "00000000-0000-0000-0000-000000000001",
		"created_at": "2001-01-01T00:00:00Z",
		"name": "USS Enterprise",
		"llm_proxy_disabled": true,
		"settings": {"email_settings": {"daily_email_limit": 5}},
		"feature_flags": {"chatwootsupport": true},
		"salesforce_oauth": {"refresh_token": "x"}
	}`)
	require.Equal(t, fiber.StatusOK, status)

	saved := model.Org{}
	require.NoError(t, database.DB.Where("id = ?", org.ID).First(&saved).Error)
	assert.Equal(t, "USS Enterprise", saved.Name)
	assert.True(t, saved.LLMProxyDisabled)
	assert.WithinDuration(t, org.CreatedAt, saved.CreatedAt, 0)
}

func TestUpdateOrgForUserRejectsBadTypes(t *testing.T) {
	setupResult, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setupResult.Org
	app := newOrgUpdateApp(org.ID, setupResult.Users[0].ID, true)

	assert.Equal(t, fiber.StatusBadRequest, putOrgBody(t, app, org.ID, `{"name": 7}`))
	assert.Equal(t, fiber.StatusBadRequest, putOrgBody(t, app, org.ID, `{"llm_proxy_disabled": "yes"}`))

	saved := model.Org{}
	require.NoError(t, database.DB.Where("id = ?", org.ID).First(&saved).Error)
	assert.Equal(t, org.Name, saved.Name)
	assert.False(t, saved.LLMProxyDisabled)
}

// GET /api/org returns the slim org and nothing from the removed GTM columns.
func TestGetOrgForUserReturnsSlimOrg(t *testing.T) {
	setupResult, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setupResult.Org

	app := fiber.New()
	app.Get("/api/org", func(c fiber.Ctx) error {
		c.Locals("org_id", org.ID.String())
		c.Locals("user_id", setupResult.Users[0].ID.String())
		return handlers.GetOrgForUser(c)
	})

	res, err := app.Test(httptest.NewRequest("GET", "/api/org", nil), fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	got := map[string]any{}
	require.NoError(t, json.NewDecoder(res.Body).Decode(&got))
	keys := make([]string, 0, len(got))
	for key := range got {
		keys = append(keys, key)
	}
	assert.ElementsMatch(t, []string{"id", "name", "max_credit_budget", "llm_proxy_disabled", "created_at", "updated_at"}, keys, strings.Join(keys, ","))
}
