package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"tiga-bot/pkg/oidcauth"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeOIDCFlow struct {
	beginRequest    oidcauth.AuthorizationRequest
	beginError      error
	beginProvider   oidcauth.Provider
	beginIntent     oidcauth.Intent
	beginBinding    string
	completeResult  oidcauth.AuthorizationResult
	completeError   error
	completeInput   oidcauth.AuthorizationResponse
	completeBinding string
}

func (flow *fakeOIDCFlow) Begin(_ context.Context, provider oidcauth.Provider, intent oidcauth.Intent, binding string) (oidcauth.AuthorizationRequest, error) {
	flow.beginProvider = provider
	flow.beginIntent = intent
	flow.beginBinding = binding
	return flow.beginRequest, flow.beginError
}

func (flow *fakeOIDCFlow) Complete(_ context.Context, _ oidcauth.Provider, response oidcauth.AuthorizationResponse, binding string) (oidcauth.AuthorizationResult, error) {
	flow.completeInput = response
	flow.completeBinding = binding
	return flow.completeResult, flow.completeError
}

func configureFakeOIDCFlow(t *testing.T, flow OIDCFlowService) {
	t.Helper()
	oidcHandlerRuntime.Lock()
	previousService := oidcHandlerRuntime.service
	previousHandler := oidcHandlerRuntime.verifiedHandler
	oidcHandlerRuntime.service = flow
	oidcHandlerRuntime.verifiedHandler = nil
	oidcHandlerRuntime.Unlock()
	t.Cleanup(func() {
		oidcHandlerRuntime.Lock()
		oidcHandlerRuntime.service = previousService
		oidcHandlerRuntime.verifiedHandler = previousHandler
		oidcHandlerRuntime.Unlock()
	})
}

func TestHandleOIDCAuthorizeSetsBoundSecureCookie(t *testing.T) {
	t.Setenv("RUN_ENV", "PROD")
	flow := &fakeOIDCFlow{beginRequest: oidcauth.AuthorizationRequest{URL: "https://accounts.example.test/authorize"}}
	configureFakeOIDCFlow(t, flow)
	app := fiber.New(fiber.Config{Views: oidcTestViews{}})
	app.Get("/auth/oidc/:provider", HandleOIDCAuthorize)

	request := httptest.NewRequest(http.MethodGet, "/auth/oidc/google?intent=signup", nil)
	response, err := app.Test(request)
	require.NoError(t, err)
	defer response.Body.Close()

	assert.Equal(t, fiber.StatusFound, response.StatusCode)
	assert.Equal(t, "https://accounts.example.test/authorize", response.Header.Get(fiber.HeaderLocation))
	assert.Equal(t, "no-store", response.Header.Get(fiber.HeaderCacheControl))
	assert.Equal(t, oidcauth.ProviderGoogle, flow.beginProvider)
	assert.Equal(t, oidcauth.IntentSignup, flow.beginIntent)
	assert.True(t, oidcauth.ValidBrowserBinding(flow.beginBinding))

	cookies := response.Cookies()
	require.Len(t, cookies, 1)
	assert.Equal(t, OIDCBrowserBindingCookieName, cookies[0].Name)
	assert.Equal(t, flow.beginBinding, cookies[0].Value)
	assert.Equal(t, "/", cookies[0].Path)
	assert.True(t, cookies[0].Secure)
	assert.True(t, cookies[0].HttpOnly)
	assert.Equal(t, http.SameSiteLaxMode, cookies[0].SameSite)
}

func TestHandleOIDCCallbackPassesOnlyVerifiedResultToHook(t *testing.T) {
	t.Setenv("RUN_ENV", "PROD")
	binding, err := oidcauth.GenerateBrowserBinding()
	require.NoError(t, err)
	want := oidcauth.AuthorizationResult{
		Intent: oidcauth.IntentLogin,
		Identity: oidcauth.VerifiedIdentity{
			Provider: oidcauth.ProviderMicrosoft,
			Issuer:   "https://login.microsoftonline.com/tenant/v2.0",
			Subject:  "stable-subject",
			Email:    "ada@example.com",
		},
	}
	flow := &fakeOIDCFlow{completeResult: want}
	configureFakeOIDCFlow(t, flow)
	var received oidcauth.AuthorizationResult
	SetOIDCVerifiedIdentityHandler(func(c fiber.Ctx, result oidcauth.AuthorizationResult) error {
		received = result
		return c.SendStatus(fiber.StatusNoContent)
	})
	app := fiber.New(fiber.Config{Views: oidcTestViews{}})
	app.Get("/auth/oidc/:provider/callback", HandleOIDCCallback)

	request := httptest.NewRequest(http.MethodGet, "/auth/oidc/microsoft/callback?state=opaque-state&code=one-time-code", nil)
	request.AddCookie(&http.Cookie{Name: OIDCBrowserBindingCookieName, Value: binding})
	response, err := app.Test(request)
	require.NoError(t, err)
	defer response.Body.Close()

	assert.Equal(t, fiber.StatusNoContent, response.StatusCode)
	assert.Equal(t, want, received)
	assert.Equal(t, "opaque-state", flow.completeInput.State)
	assert.Equal(t, "one-time-code", flow.completeInput.Code)
	assert.Equal(t, binding, flow.completeBinding)
}

func TestHandleOIDCCallbackUsesProviderSpecificPersonalAccountError(t *testing.T) {
	t.Setenv("RUN_ENV", "PROD")
	flow := &fakeOIDCFlow{
		completeResult: oidcauth.AuthorizationResult{Intent: oidcauth.IntentSignup},
		completeError:  oidcauth.ErrPersonalAccount,
	}
	configureFakeOIDCFlow(t, flow)
	app := fiber.New(fiber.Config{Views: oidcTestViews{}})
	app.Get("/auth/oidc/:provider/callback", HandleOIDCCallback)

	request := httptest.NewRequest(http.MethodGet, "/auth/oidc/google/callback?state=opaque-state&code=one-time-code", nil)
	response, err := app.Test(request)
	require.NoError(t, err)
	defer response.Body.Close()

	requireOIDCHandoffTo(t, response, "/login?oidc_error=google_workspace_required&oidc_provider=google")
}

func TestPublicOIDCErrorCodes(t *testing.T) {
	tests := []struct {
		err      error
		provider oidcauth.Provider
		want     string
	}{
		{oidcauth.ErrPersonalAccount, oidcauth.ProviderGoogle, "google_workspace_required"},
		{oidcauth.ErrPersonalAccount, oidcauth.ProviderMicrosoft, "microsoft_organization_required"},
		{oidcauth.ErrAuthorizationDenied, oidcauth.ProviderGoogle, "access_denied"},
		{oidcauth.ErrInvalidState, oidcauth.ProviderGoogle, "session_expired"},
		{oidcauth.ErrInvalidBrowserBinding, oidcauth.ProviderGoogle, "session_expired"},
		{oidcauth.ErrProviderDisabled, oidcauth.ProviderGoogle, "provider_unavailable"},
		{oidcauth.ErrIDTokenInvalid, oidcauth.ProviderGoogle, "invalid_identity"},
		{errors.New("unexpected"), oidcauth.ProviderGoogle, "provider_error"},
	}
	for _, test := range tests {
		assert.Equal(t, test.want, publicOIDCError(test.err, test.provider))
	}
}
