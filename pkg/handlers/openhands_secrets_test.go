package handlers_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"murdr/pkg/database"
	"murdr/pkg/handlers"
	"murdr/pkg/model"
	"murdr/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const secretsTestValue = "pat-na1-SECRET-value-0042"

func newOpenHandsSecretsTestApp(userID, orgID uuid.UUID) *fiber.App {
	app := fiber.New()
	inject := func(h fiber.Handler) fiber.Handler {
		return func(c fiber.Ctx) error {
			c.Locals("user_id", userID.String())
			c.Locals("org_id", orgID.String())
			c.Locals("is_agent_admin", false)
			return h(c)
		}
	}
	app.Get("/agents", inject(handlers.ListOpenHandsAgents))
	app.Get("/agents/:id", inject(handlers.GetOpenHandsAgent))
	app.Put("/agents/:id", inject(handlers.UpdateOpenHandsAgent))
	app.Get("/agents/:id/secrets", inject(handlers.ListOpenHandsAgentSecrets))
	app.Put("/agents/:id/secrets/:name", inject(handlers.SetOpenHandsAgentSecret))
	app.Delete("/agents/:id/secrets/:name", inject(handlers.DeleteOpenHandsAgentSecret))
	return app
}

func seedRunningSecretsAgent(t *testing.T, orgID, userID uuid.UUID) model.AgentConfig {
	t.Helper()
	cfg := model.AgentConfig{
		OrgId:  orgID,
		UserId: userID,
		Name:   "secrets-test-agent",
		Status: model.OH_AGENT_STATUS_RUNNING,
		Settings: model.AgentSettings{
			Model:       "anthropic/claude-sonnet-4-5-20250929",
			SandboxName: "sbx-secrets-test",
		},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	return cfg
}

func secretsBody(t *testing.T, res *http.Response) string {
	t.Helper()
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return string(b)
}

func secretsReq(t *testing.T, app *fiber.App, method, url string, body any) *http.Response {
	t.Helper()
	var r io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		require.NoError(t, err)
		r = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, url, r)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := app.Test(req)
	require.NoError(t, err)
	return res
}

func loadAgentSecrets(t *testing.T, id uuid.UUID) []model.AgentSecret {
	t.Helper()
	var cfg model.AgentConfig
	require.NoError(t, database.DB.Where("id = ?", id).First(&cfg).Error)
	return cfg.Settings.Secrets
}

func TestSecretSavePreservesPlatformRevocation(t *testing.T) {
	t.Setenv("AES_SECRET", "handlers-test-aes-secret")
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	agent := seedRunningSecretsAgent(t, setup.Org.ID, setup.Users[0].ID)
	agent.Settings.PlatformAccess = true
	require.NoError(t, database.DB.Model(&agent).Update("settings", agent.Settings).Error)
	t.Cleanup(handlers.SetSyncSecretsFileForTest(func(_ context.Context, cfg *model.AgentConfig) error {
		// An admin revokes access while the sandbox write is in flight.
		return database.DB.Exec(`UPDATE agent_configs SET settings = json_remove(settings, '$.platform_access')
			WHERE org_id = ? AND id = ?`, cfg.OrgId, cfg.ID).Error
	}))
	app := newOpenHandsSecretsTestApp(agent.UserId, agent.OrgId)
	res := secretsReq(t, app, "PUT", "/agents/"+agent.ID.String()+"/secrets/TOKEN", fiber.Map{"value": secretsTestValue})
	require.Equal(t, 200, res.StatusCode, secretsBody(t, res))
	var saved model.AgentConfig
	require.NoError(t, database.DB.First(&saved, "id = ?", agent.ID).Error)
	assert.False(t, saved.Settings.PlatformAccess)
	assert.Len(t, saved.Settings.Secrets, 1)
}

func TestOpenHandsAgentSecrets(t *testing.T) {
	t.Setenv("AES_SECRET", "handlers-test-aes-secret")
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	owner := setup.Users[0]
	other := setup.Users[1]
	agent := seedRunningSecretsAgent(t, org.ID, owner.ID)
	app := newOpenHandsSecretsTestApp(owner.ID, org.ID)
	base := "/agents/" + agent.ID.String()

	var synced []map[string]string
	var syncErr error
	restore := handlers.SetSyncSecretsFileForTest(func(_ context.Context, cfg *model.AgentConfig) error {
		if syncErr != nil {
			return syncErr
		}
		values, failed := cfg.Settings.DecryptedSecrets()
		require.Empty(t, failed)
		synced = append(synced, values)
		return nil
	})
	t.Cleanup(restore)

	t.Run("create writes the sandbox and stores ciphertext", func(t *testing.T) {
		res := secretsReq(t, app, "PUT", base+"/secrets/GITHUB_TOKEN", map[string]any{
			"value": secretsTestValue, "description": "GitHub token",
		})
		body := secretsBody(t, res)
		require.Equal(t, fiber.StatusOK, res.StatusCode, body)
		assert.NotContains(t, body, secretsTestValue)
		assert.NotContains(t, body, "enc:")
		var views []model.AgentSecretView
		require.NoError(t, json.Unmarshal([]byte(body), &views))
		require.Len(t, views, 1)
		assert.Equal(t, "GITHUB_TOKEN", views[0].Name)
		assert.Equal(t, "0042", views[0].Last4)

		require.NotEmpty(t, synced)
		assert.Equal(t, secretsTestValue, synced[len(synced)-1]["GITHUB_TOKEN"])

		stored := loadAgentSecrets(t, agent.ID)
		require.Len(t, stored, 1)
		assert.NotContains(t, stored[0].ValueEnc, secretsTestValue)
	})

	t.Run("list returns names without values", func(t *testing.T) {
		body := secretsBody(t, secretsReq(t, app, "GET", base+"/secrets", nil))
		assert.Contains(t, body, "GITHUB_TOKEN")
		assert.NotContains(t, body, secretsTestValue)
		assert.NotContains(t, body, "enc:")
	})

	t.Run("agent responses never include secrets", func(t *testing.T) {
		for _, url := range []string{base, "/agents"} {
			body := secretsBody(t, secretsReq(t, app, "GET", url, nil))
			assert.NotContains(t, body, "GITHUB_TOKEN", url)
			assert.NotContains(t, body, "value_enc", url)
		}
		// GET /agents/:id refreshes the status from the sandbox engine, where this test
		// sandbox does not exist. Restore it for the later subtests.
		require.NoError(t, database.DB.Model(&agent).
			UpdateColumn("status", model.OH_AGENT_STATUS_RUNNING).Error)
	})

	t.Run("a general settings save keeps the secrets", func(t *testing.T) {
		res := secretsReq(t, app, "PUT", base, handlers.UpdateOpenHandsAgentRequest{
			Settings: &model.AgentSettings{Model: "anthropic/claude-opus-4-1"},
		})
		body := secretsBody(t, res)
		require.Equal(t, fiber.StatusOK, res.StatusCode, body)
		assert.NotContains(t, body, "value_enc")
		require.Len(t, loadAgentSecrets(t, agent.ID), 1)
	})

	t.Run("description-only update keeps the value", func(t *testing.T) {
		res := secretsReq(t, app, "PUT", base+"/secrets/GITHUB_TOKEN", map[string]any{"description": "renamed"})
		require.Equal(t, fiber.StatusOK, res.StatusCode, secretsBody(t, res))
		assert.Equal(t, secretsTestValue, synced[len(synced)-1]["GITHUB_TOKEN"])
		assert.Equal(t, "renamed", loadAgentSecrets(t, agent.ID)[0].Description)
	})

	t.Run("validation errors are 400", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			body map[string]any
		}{
			{"lower_case", map[string]any{"value": secretsTestValue}},
			{"MURDR_API_KEY", map[string]any{"value": secretsTestValue}},
			{"MURDR_API_KEY", map[string]any{"value": secretsTestValue}},
			{"NEW_KEY", map[string]any{"description": "no value"}},
			// Values the LLM proxy cannot scrub never reach the sandbox.
			{"NEW_KEY", map[string]any{"value": "short"}},
			{"NEW_KEY", map[string]any{"value": "line-one-abc\nline-two-def"}},
			{"NEW_KEY", map[string]any{"value": "has a space in it"}},
			{"NEW_KEY", map[string]any{"value": `quote"in-value`}},
			{"NEW_KEY", map[string]any{"value": `back\slash-value`}},
		} {
			res := secretsReq(t, app, "PUT", base+"/secrets/"+tc.name, tc.body)
			assert.Equal(t, fiber.StatusBadRequest, res.StatusCode, "%s: %s", tc.name, secretsBody(t, res))
		}
	})

	t.Run("punctuated values are accepted", func(t *testing.T) {
		value := "ab/cd+ef=gh!ij$kl#mn=="
		res := secretsReq(t, app, "PUT", base+"/secrets/PUNCT_KEY", map[string]any{"value": value})
		require.Equal(t, fiber.StatusOK, res.StatusCode, secretsBody(t, res))
		assert.Equal(t, value, synced[len(synced)-1]["PUNCT_KEY"])
		res = secretsReq(t, app, "DELETE", base+"/secrets/PUNCT_KEY", nil)
		require.Equal(t, fiber.StatusOK, res.StatusCode, secretsBody(t, res))
	})

	t.Run("a failed sandbox write saves nothing", func(t *testing.T) {
		syncErr = errors.New("sandbox down")
		defer func() { syncErr = nil }()
		res := secretsReq(t, app, "DELETE", base+"/secrets/GITHUB_TOKEN", nil)
		assert.Equal(t, fiber.StatusBadGateway, res.StatusCode, secretsBody(t, res))
		require.Len(t, loadAgentSecrets(t, agent.ID), 1, "the secret must stay while the file still has it")
	})

	t.Run("delete removes the secret", func(t *testing.T) {
		res := secretsReq(t, app, "DELETE", base+"/secrets/GITHUB_TOKEN", nil)
		require.Equal(t, fiber.StatusOK, res.StatusCode, secretsBody(t, res))
		assert.Empty(t, loadAgentSecrets(t, agent.ID))
		assert.Empty(t, synced[len(synced)-1])

		res = secretsReq(t, app, "DELETE", base+"/secrets/GITHUB_TOKEN", nil)
		assert.Equal(t, fiber.StatusNotFound, res.StatusCode, secretsBody(t, res))
	})

	t.Run("a stopped agent cannot change secrets", func(t *testing.T) {
		stopped := seedRunningSecretsAgent(t, org.ID, owner.ID)
		require.NoError(t, database.DB.Model(&stopped).Update("status", model.OH_AGENT_STATUS_DEACTIVATED).Error)
		res := secretsReq(t, app, "PUT", "/agents/"+stopped.ID.String()+"/secrets/K", map[string]any{"value": secretsTestValue})
		assert.Equal(t, fiber.StatusConflict, res.StatusCode, secretsBody(t, res))
	})

	t.Run("another user cannot see or change the secrets", func(t *testing.T) {
		otherApp := newOpenHandsSecretsTestApp(other.ID, org.ID)
		res := secretsReq(t, otherApp, "GET", base+"/secrets", nil)
		assert.Equal(t, fiber.StatusNotFound, res.StatusCode, secretsBody(t, res))
		res = secretsReq(t, otherApp, "PUT", base+"/secrets/K", map[string]any{"value": secretsTestValue})
		assert.Equal(t, fiber.StatusNotFound, res.StatusCode, secretsBody(t, res))
	})

	t.Run("agent creation drops secrets in the request", func(t *testing.T) {
		createApp := fiber.New()
		createApp.Post("/agents", func(c fiber.Ctx) error {
			c.Locals("user_id", owner.ID.String())
			c.Locals("org_id", org.ID.String())
			c.Locals("is_agent_admin", false)
			return handlers.CreateOpenHandsAgent(c)
		})
		// A plaintext value_enc would bypass both validation and encryption.
		res := secretsReq(t, createApp, "POST", "/agents", map[string]any{
			"name": "create-with-secrets",
			"settings": map[string]any{
				"model":   "anthropic/claude-sonnet-4-5-20250929",
				"secrets": []map[string]any{{"name": "INJECTED", "value_enc": "plain value"}},
			},
		})
		body := secretsBody(t, res)
		require.Equal(t, fiber.StatusOK, res.StatusCode, body)
		var created model.AgentConfig
		require.NoError(t, json.Unmarshal([]byte(body), &created))
		require.NotEqual(t, uuid.Nil, created.ID)
		assert.Empty(t, loadAgentSecrets(t, created.ID))
	})
}
