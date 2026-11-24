package handlers_test

import (
	"encoding/json"
	"io"
	"net/http/httptest"
	"regexp"
	"testing"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"
	"tiga-bot/pkg/views"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/require"
)

func TestAgentAppBootstrapsCurrentUser(t *testing.T) {
	t.Setenv("RUN_ENV", "TEST")
	setupResult, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setupResult.Users[0]
	org := setupResult.Org

	app := fiber.New(fiber.Config{
		Views: views.Initialize(),
	})
	app.Get("/agent", func(c fiber.Ctx) error {
		c.Locals("user_id", user.ID.String())
		c.Locals("org_id", org.ID.String())
		c.Locals("user_name", user.Name)
		c.Locals("user_email", user.Email)
		return handlers.AgentApp(c)
	})

	req := httptest.NewRequest("GET", "/agent", nil)
	res, err := app.Test(req)
	require.NoError(t, err)
	require.Equal(t, fiber.StatusOK, res.StatusCode)

	bodyBytes, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	body := string(bodyBytes)

	re := regexp.MustCompile(`let userString = decodeURIComponent\("([^"]+)"\)`)
	matches := re.FindStringSubmatch(body)
	require.Len(t, matches, 2, "userString script should be present in rendered HTML")

	var unescaped string
	require.NoError(t, json.Unmarshal([]byte(`"`+matches[1]+`"`), &unescaped))

	var parsedCu map[string]interface{}
	require.NoError(t, json.Unmarshal([]byte(unescaped), &parsedCu))
	require.Equal(t, user.ID.String(), parsedCu["id"])
	require.Equal(t, user.Email, parsedCu["email"])
	require.Equal(t, org.Name, parsedCu["org_name"])
	require.Contains(t, parsedCu, "permissions")

	// Only the slim role and permissions reach the page; no staff flag, no
	// legacy permission flags, no feature flags.
	require.ElementsMatch(t, []string{"id", "name", "email", "org_name", "role", "permissions"}, mapKeys(parsedCu))
	require.Equal(t, map[string]interface{}{"is_agent_admin": false}, parsedCu["permissions"])
	role, ok := parsedCu["role"].(map[string]interface{})
	require.True(t, ok)
	require.NotContains(t, role, "is_staff")
	require.Equal(t, map[string]interface{}{"is_agent_admin": false}, role["permissions"])
	require.NotContains(t, body, "FeatureFlags")
	require.Contains(t, body, `src="/static/dist/agent/main.js"`)
	require.NotContains(t, body, "/static/dist/worker/")
}

func mapKeys(m map[string]interface{}) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	return keys
}

// A session whose role was removed (user disabled within the role cache
// window) is sent to /login, not a 500.
func TestAgentAppRedirectsToLoginWhenRoleIsGone(t *testing.T) {
	t.Setenv("RUN_ENV", "TEST")
	setupResult, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := setupResult.Users[1]
	org := setupResult.Org
	require.NoError(t, database.DB.Delete(&model.Role{}, "user_id = ? AND org_id = ?", user.ID, org.ID).Error)

	app := fiber.New(fiber.Config{Views: views.Initialize()})
	app.Get("/agent", func(c fiber.Ctx) error {
		c.Locals("user_id", user.ID.String())
		c.Locals("org_id", org.ID.String())
		return handlers.AgentApp(c)
	})

	res, err := app.Test(httptest.NewRequest("GET", "/agent", nil))
	require.NoError(t, err)
	require.Equal(t, fiber.StatusFound, res.StatusCode)
	require.Equal(t, "/login", res.Header.Get("Location"))
}
