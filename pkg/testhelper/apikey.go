package testhelper

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type ApiTestSetup struct {
	App    *fiber.App
	ApiKey model.ApiKey
	Org    model.Org
	Users  []model.User
}

// SetupApiTestApp creates an org, users, an API key for the first user, and a
// Fiber app. The key is not bound to an agent, so RequireApiKey rejects it
// with 401; use CreateAgentApiKey for a key that passes. The caller must pass
// a function that registers routes on the app.
func SetupApiTestApp(registerRoutes func(app *fiber.App)) (ApiTestSetup, error) {
	result := ApiTestSetup{}

	// Create org + users
	orgAndUsers, err := SetupOrgAndUsersForTesting()
	if err != nil {
		return result, err
	}
	result.Org = orgAndUsers.Org
	result.Users = orgAndUsers.Users

	db := database.DB

	// Create API key for first user
	apiKey := model.ApiKey{
		UserId: orgAndUsers.Users[0].ID,
		OrgId:  orgAndUsers.Org.ID,
	}
	if err := db.Create(&apiKey).Error; err != nil {
		return result, err
	}
	result.ApiKey = apiKey

	// Make the first user an org admin
	err = db.Model(&model.Role{}).
		Where("user_id = ? AND org_id = ? AND deleted_at IS NULL", orgAndUsers.Users[0].ID, orgAndUsers.Org.ID).
		Updates(map[string]interface{}{
			"is_admin": true,
		}).Error
	if err != nil {
		return result, err
	}

	// Create Fiber app
	app := fiber.New(fiber.Config{
		ErrorHandler: func(c fiber.Ctx, err error) error {
			status := fiber.StatusInternalServerError
			var fiberErr *fiber.Error
			if errors.As(err, &fiberErr) {
				status = fiberErr.Code
			}
			return c.Status(status).SendString(err.Error())
		},
	})

	registerRoutes(app)
	result.App = app

	return result, nil
}

// CreateAgentApiKey creates an agent owned by userID and the API key bound to
// it, the only kind of key RequireApiKey accepts.
func CreateAgentApiKey(orgID, userID uuid.UUID) (model.AgentConfig, model.ApiKey, error) {
	cfg := model.AgentConfig{OrgId: orgID, UserId: userID, Name: "agent-" + uuid.NewString()[:8]}
	if err := database.DB.Create(&cfg).Error; err != nil {
		return cfg, model.ApiKey{}, err
	}
	key := model.ApiKey{OrgId: orgID, UserId: userID, AgentId: cfg.ID}
	if err := database.DB.Create(&key).Error; err != nil {
		return cfg, key, err
	}
	return cfg, key, nil
}

// MakeApiRequest builds an HTTP request with the X-Tiga-Auth header and calls app.Test().
func MakeApiRequest(app *fiber.App, method, path, apiKey string, body io.Reader) (*http.Response, error) {
	return MakeApiRequestWithHeaders(app, method, path, apiKey, body, nil)
}

func MakeApiRequestWithHeaders(app *fiber.App, method, path, apiKey string, body io.Reader, headers map[string]string) (*http.Response, error) {
	req := httptest.NewRequest(method, path, body)
	if apiKey != "" {
		req.Header.Set("X-Tiga-Auth", apiKey)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	return app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
}

// AssertRequiresApiKey verifies that requests without a valid API key return 401.
func AssertRequiresApiKey(t interface {
	Helper()
	Errorf(format string, args ...interface{})
}, app *fiber.App, method, path string) {
	t.Helper()

	// No header → 401
	resp, err := MakeApiRequest(app, method, path, "", nil)
	if err != nil {
		t.Errorf("request failed: %v", err)
		return
	}
	if resp.StatusCode != 401 {
		t.Errorf("%s %s without auth: expected 401, got %d", method, path, resp.StatusCode)
	}

	// Bad header → 401
	resp, err = MakeApiRequest(app, method, path, "invalid-key-that-does-not-exist", nil)
	if err != nil {
		t.Errorf("request failed: %v", err)
		return
	}
	if resp.StatusCode != 401 {
		t.Errorf("%s %s with bad auth: expected 401, got %d", method, path, resp.StatusCode)
	}
}
