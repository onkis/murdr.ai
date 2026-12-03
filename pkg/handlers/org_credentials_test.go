package handlers_test

import (
	"bytes"
	"io"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	credTestAWSKeyID  = "AKIAIOSFODNN7EXAMPLE"
	credTestAWSSecret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	credTestOpenAIKey = "sk-proj-abcdefghijklmnop1234"
)

// newOrgCredentialsApp mounts the provider-credentials routes behind the admin
// check, with the session set to (sessionOrgId, isAdmin).
func newOrgCredentialsApp(sessionOrgId, userId uuid.UUID, isAdmin bool) *fiber.App {
	app := fiber.New()
	session := func(c fiber.Ctx) error {
		c.Locals("org_id", sessionOrgId.String())
		c.Locals("user_id", userId.String())
		c.Locals("is_admin", isAdmin)
		return c.Next()
	}
	base := "/api/org/:id/provider-credentials"
	app.Get(base, session, middleware.RequiresUserIsAdmin, handlers.GetOrgProviderCredentials)
	app.Put(base+"/aws", session, middleware.RequiresUserIsAdmin, handlers.SetOrgAWSCredentials)
	app.Delete(base+"/aws", session, middleware.RequiresUserIsAdmin, handlers.DeleteOrgAWSCredentials)
	app.Put(base+"/openai", session, middleware.RequiresUserIsAdmin, handlers.SetOrgOpenAIKey)
	app.Delete(base+"/openai", session, middleware.RequiresUserIsAdmin, handlers.DeleteOrgOpenAIKey)
	app.Put(base+"/openrouter", session, middleware.RequiresUserIsAdmin, handlers.SetOrgOpenRouterKey)
	app.Delete(base+"/openrouter", session, middleware.RequiresUserIsAdmin, handlers.DeleteOrgOpenRouterKey)
	app.Put(base+"/scrapingbee", session, middleware.RequiresUserIsAdmin, handlers.SetOrgScrapingBeeKey)
	app.Delete(base+"/scrapingbee", session, middleware.RequiresUserIsAdmin, handlers.DeleteOrgScrapingBeeKey)
	return app
}

func orgCredentialsRequest(t *testing.T, app *fiber.App, method string, orgId uuid.UUID, suffix, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, "/api/org/"+orgId.String()+"/provider-credentials"+suffix, bytes.NewReader([]byte(body)))
	req.Header.Set("Content-Type", "application/json")
	res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	raw, err := io.ReadAll(res.Body)
	require.NoError(t, err)
	return res.StatusCode, string(raw)
}

func TestOrgProviderCredentialsSetShowAndRemove(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	app := newOrgCredentialsApp(orgId, setup.Users[0].ID, true)

	status, body := orgCredentialsRequest(t, app, "GET", orgId, "", "")
	require.Equal(t, fiber.StatusOK, status)
	assert.JSONEq(t, `{
		"aws": {"configured": false, "access_key_id_last4": "", "secret_last4": "", "updated_at": null},
		"openai": {"configured": false, "last4": "", "updated_at": null},
		"openrouter": {"configured": false, "last4": "", "updated_at": null},
		"scrapingbee": {"configured": false, "last4": "", "updated_at": null}
	}`, body)

	status, body = orgCredentialsRequest(t, app, "PUT", orgId, "/aws",
		`{"access_key_id": "`+credTestAWSKeyID+`", "secret_access_key": "`+credTestAWSSecret+`"}`)
	require.Equal(t, fiber.StatusOK, status, body)
	assert.Contains(t, body, `"configured":true`)
	assert.Contains(t, body, `"secret_last4":"EKEY"`)

	status, body = orgCredentialsRequest(t, app, "PUT", orgId, "/openai", `{"api_key": "`+credTestOpenAIKey+`"}`)
	require.Equal(t, fiber.StatusOK, status, body)

	// Neither a response nor the listing ever carries a key.
	status, body = orgCredentialsRequest(t, app, "GET", orgId, "", "")
	require.Equal(t, fiber.StatusOK, status)
	assert.Contains(t, body, `"access_key_id_last4":"MPLE"`)
	assert.Contains(t, body, `"last4":"1234"`)
	for _, secret := range []string{credTestAWSKeyID, credTestAWSSecret, credTestOpenAIKey, "enc:"} {
		assert.NotContains(t, body, secret)
	}

	// The proxy can read back what was saved.
	saved, err := model.LoadOrgProviderCredentials(database.DB, orgId)
	require.NoError(t, err)
	_, secret, ok, err := saved.DecryptedAWS()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, credTestAWSSecret, secret)

	status, body = orgCredentialsRequest(t, app, "DELETE", orgId, "/aws", "")
	require.Equal(t, fiber.StatusOK, status)
	assert.Contains(t, body, `"aws":{"configured":false`)
	saved, err = model.LoadOrgProviderCredentials(database.DB, orgId)
	require.NoError(t, err)
	assert.False(t, saved.View().AWS.Configured)
	assert.True(t, saved.View().OpenAI.Configured, "removing AWS keys must leave the OpenAI key")

	status, _ = orgCredentialsRequest(t, app, "DELETE", orgId, "/openai", "")
	require.Equal(t, fiber.StatusOK, status)
	saved, err = model.LoadOrgProviderCredentials(database.DB, orgId)
	require.NoError(t, err)
	assert.False(t, saved.View().OpenAI.Configured)
}

func TestOrgProviderCredentialsRejectsBadInput(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	app := newOrgCredentialsApp(orgId, setup.Users[0].ID, true)

	for _, tc := range []struct{ suffix, body string }{
		{"/aws", `not json`},
		{"/aws", `{"access_key_id": "` + credTestAWSKeyID + `"}`},
		{"/aws", `{"secret_access_key": "` + credTestAWSSecret + `"}`},
		{"/aws", `{"access_key_id": "has space", "secret_access_key": "` + credTestAWSSecret + `"}`},
		{"/openai", `{}`},
		{"/openai", `{"api_key": "   "}`},
		{"/openrouter", `{}`},
		{"/openrouter", `{"api_key": "has space"}`},
	} {
		status, body := orgCredentialsRequest(t, app, "PUT", orgId, tc.suffix, tc.body)
		assert.Equal(t, fiber.StatusBadRequest, status, tc.body)
		assert.NotEmpty(t, body, "a 400 says what is wrong")
	}

	saved, err := model.LoadOrgProviderCredentials(database.DB, orgId)
	require.NoError(t, err)
	assert.False(t, saved.View().AWS.Configured)
	assert.False(t, saved.View().OpenAI.Configured)
}

func TestOrgProviderCredentialsAdminOfThisOrgOnly(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	other, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	openAIBody := `{"api_key": "` + credTestOpenAIKey + `"}`

	nonAdmin := newOrgCredentialsApp(orgId, setup.Users[0].ID, false)
	status, _ := orgCredentialsRequest(t, nonAdmin, "GET", orgId, "", "")
	assert.Equal(t, fiber.StatusForbidden, status)
	status, _ = orgCredentialsRequest(t, nonAdmin, "PUT", orgId, "/openai", openAIBody)
	assert.Equal(t, fiber.StatusForbidden, status)

	// An admin of another org cannot read or write this org's keys.
	outsider := newOrgCredentialsApp(other.Org.ID, other.Users[0].ID, true)
	for _, tc := range []struct{ method, suffix, body string }{
		{"GET", "", ""},
		{"PUT", "/openai", openAIBody},
		{"PUT", "/aws", `{"access_key_id": "` + credTestAWSKeyID + `", "secret_access_key": "` + credTestAWSSecret + `"}`},
		{"DELETE", "/openai", ""},
		{"PUT", "/openrouter", `{"api_key": "sk-or-v1-abcdefghijklmnop9876"}`},
		{"DELETE", "/openrouter", ""},
		{"DELETE", "/aws", ""},
	} {
		status, _ = orgCredentialsRequest(t, outsider, tc.method, orgId, tc.suffix, tc.body)
		assert.Equal(t, fiber.StatusUnauthorized, status, tc.method+" "+tc.suffix)
	}

	saved, err := model.LoadOrgProviderCredentials(database.DB, orgId)
	require.NoError(t, err)
	assert.False(t, saved.View().OpenAI.Configured)
}

// PUT /api/org/:id must not be a second way to write the keys.
func TestUpdateOrgForUserCannotWriteProviderCredentials(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID

	status := putOrgBody(t, newOrgUpdateApp(orgId, setup.Users[0].ID, true), orgId,
		`{"name": "Renamed", "provider_credentials": {"aws_access_key_id": "AKIAINJECTED00000000", "aws_secret_access_key_enc": "enc:x"}}`)
	require.Equal(t, fiber.StatusOK, status)

	saved, err := model.LoadOrgProviderCredentials(database.DB, orgId)
	require.NoError(t, err)
	assert.Empty(t, saved.AWSAccessKeyID)
}

func TestOrgProviderCredentialsOpenRouterKey(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	app := newOrgCredentialsApp(orgId, setup.Users[0].ID, true)
	const key = "sk-or-v1-abcdefghijklmnop9876"

	status, body := orgCredentialsRequest(t, app, "PUT", orgId, "/openrouter", `{"api_key": "`+key+`"}`)
	require.Equal(t, fiber.StatusOK, status, body)
	assert.Contains(t, body, `"openrouter":{"configured":true,"last4":"9876"`)
	assert.NotContains(t, body, key)

	saved, err := model.LoadOrgProviderCredentials(database.DB, orgId)
	require.NoError(t, err)
	got, ok, err := saved.DecryptedOpenRouterKey()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, key, got)

	nonAdmin := newOrgCredentialsApp(orgId, setup.Users[0].ID, false)
	status, _ = orgCredentialsRequest(t, nonAdmin, "DELETE", orgId, "/openrouter", "")
	assert.Equal(t, fiber.StatusForbidden, status)

	status, body = orgCredentialsRequest(t, app, "DELETE", orgId, "/openrouter", "")
	require.Equal(t, fiber.StatusOK, status)
	assert.Contains(t, body, `"openrouter":{"configured":false`)
}

func TestOrgProviderCredentialsScrapingBeeKey(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	app := newOrgCredentialsApp(orgId, setup.Users[0].ID, true)
	const key = "SBKEYABCDEFGHIJKLMNOP9876"

	status, body := orgCredentialsRequest(t, app, "PUT", orgId, "/scrapingbee", `{"api_key": "`+key+`"}`)
	require.Equal(t, fiber.StatusOK, status, body)
	assert.Contains(t, body, `"scrapingbee":{"configured":true,"last4":"9876"`)
	assert.NotContains(t, body, key)

	saved, err := model.LoadOrgProviderCredentials(database.DB, orgId)
	require.NoError(t, err)
	got, ok, err := saved.DecryptedScrapingBeeKey()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, key, got)

	nonAdmin := newOrgCredentialsApp(orgId, setup.Users[0].ID, false)
	status, _ = orgCredentialsRequest(t, nonAdmin, "DELETE", orgId, "/scrapingbee", "")
	assert.Equal(t, fiber.StatusForbidden, status)

	status, body = orgCredentialsRequest(t, app, "DELETE", orgId, "/scrapingbee", "")
	require.Equal(t, fiber.StatusOK, status)
	assert.Contains(t, body, `"scrapingbee":{"configured":false`)
}
