package handlers

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"tiga-bot/pkg/views"

	"github.com/gofiber/fiber/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func oidcHandoffResponse(t *testing.T, destination string) (*http.Response, string) {
	t.Helper()
	t.Setenv("RUN_ENV", "TEST")
	app := fiber.New(fiber.Config{Views: views.Initialize()})
	app.Get("/handoff", func(c fiber.Ctx) error {
		return oidcHandoff(c, destination)
	})
	response, err := app.Test(httptest.NewRequest(http.MethodGet, "/handoff", nil))
	require.NoError(t, err)
	t.Cleanup(func() { response.Body.Close() })
	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return response, string(body)
}

func TestOIDCHandoffNavigatesFromOurOwnOriginInsteadOfRedirecting(t *testing.T) {
	response, body := oidcHandoffResponse(t, "/login-code")

	require.Equal(t, http.StatusOK, response.StatusCode, "a redirect would keep the cross-site initiator")
	assert.Empty(t, response.Header.Get(fiber.HeaderLocation))
	assert.Equal(t, "no-store", response.Header.Get(fiber.HeaderCacheControl))
	assert.Equal(t, "no-referrer", response.Header.Get("Referrer-Policy"))
	assert.Contains(t, response.Header.Get("X-Robots-Tag"), "noindex")
	assert.Contains(t, response.Header.Get(fiber.HeaderContentType), fiber.MIMETextHTML)

	page := html.UnescapeString(body)
	assert.Contains(t, page, "Signing you in…")
	assert.Contains(t, page, `<a id="oauth-success-return"`)
	assert.Contains(t, page, `href="/login-code"`)
	assert.Contains(t, page, "window.location.replace(link.href)",
		"the script must navigate from the link rather than an interpolated URL")
}

// The destination reaches the page through three separate contexts, so an
// ampersand has to survive as a query separator in each of them.
func TestOIDCHandoffKeepsQueryDestinationIntact(t *testing.T) {
	destination := "/login?oidc_error=account_conflict&oidc_provider=google"
	_, body := oidcHandoffResponse(t, destination)

	assert.Contains(t, body, `href="/login?oidc_error=account_conflict&amp;oidc_provider=google"`)
	assert.Equal(t, destination, html.UnescapeString(
		regexp.MustCompile(`<a id="oauth-success-return"[^>]*href="([^"]+)"`).FindStringSubmatch(body)[1]))
}

func TestOIDCHandoffOnlyRunsItsOwnInlineStyleAndScript(t *testing.T) {
	response, body := oidcHandoffResponse(t, "/agent")

	policy := response.Header.Get(fiber.HeaderContentSecurityPolicy)
	nonce := regexp.MustCompile(`script-src 'nonce-([^']+)'`).FindStringSubmatch(policy)
	require.Len(t, nonce, 2, "the page must ship its own policy: %q", policy)
	assert.Contains(t, policy, "default-src 'none'")
	assert.Contains(t, policy, "frame-ancestors 'none'")
	assert.Contains(t, policy, "style-src 'self'")
	assert.Contains(t, body, `<script nonce="`+nonce[1]+`">`,
		"the markup must carry the header's nonce verbatim, with nothing for the parser to unescape")
	assert.NotContains(t, body, "&#", "an escaped nonce would mean the alphabet needs attribute escaping")

	_, otherBody := oidcHandoffResponse(t, "/agent")
	assert.NotEqual(t, body, otherBody, "the nonce must be per-response")
}

func TestOIDCHandoffRefusesDestinationsOutsideTheCallbackSet(t *testing.T) {
	for _, destination := range []string{
		"https://evil.example.com/app",
		"//evil.example.com/app",
		"/\\evil.example.com",
		"http:/app",
		"/api/me",
		"/app/../../etc",
		"/app",
		"/signup",
		"/select-org",
		"",
	} {
		t.Run(destination, func(t *testing.T) {
			assert.Equal(t, "/login", allowedOIDCHandoffDestination(destination))
			_, body := oidcHandoffResponse(t, destination)
			assert.Contains(t, body, `href="/login"`)
			assert.NotContains(t, strings.ToLower(body), "evil.example.com")
		})
	}
}

func TestOIDCHandoffAllowsEveryDestinationTheCallbackUses(t *testing.T) {
	for _, destination := range []string{
		"/login-code",
		"/agent",
		"/login?oidc_error=account_not_found&oidc_provider=microsoft",
	} {
		t.Run(destination, func(t *testing.T) {
			assert.Equal(t, destination, allowedOIDCHandoffDestination(destination))
		})
	}
}
