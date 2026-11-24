package views

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/template/pug/v3"
)

func TestOAuthSuccessSupportsManualAndAutomaticReturn(t *testing.T) {
	engine := pug.NewFileSystem(http.Dir("."), ".pug")
	if err := engine.Load(); err != nil {
		t.Fatalf("load templates: %v", err)
	}

	var output bytes.Buffer
	if err := engine.Render(&output, "oauth_success", map[string]any{
		"provider":  "Google",
		"returnUrl": "/app#/settings/profile",
	}); err != nil {
		t.Fatalf("render manual OAuth success: %v", err)
	}
	if !strings.Contains(output.String(), "successfully authenticated Google") ||
		!strings.Contains(output.String(), `href="/app#/settings/profile"`) {
		t.Fatal("manual OAuth success no longer renders its existing provider and return link")
	}
	if strings.Contains(output.String(), "window.location.replace") {
		t.Fatal("existing OAuth success callers must remain manual")
	}

	output.Reset()
	if err := engine.Render(&output, "oauth_success", map[string]any{
		"message":      "Signing you in…",
		"returnUrl":    "/agent",
		"autoRedirect": true,
		"nonce":        "test-nonce",
	}); err != nil {
		t.Fatalf("render automatic OAuth success: %v", err)
	}
	if !strings.Contains(output.String(), "Signing you in…") ||
		!strings.Contains(output.String(), `nonce="test-nonce"`) ||
		!strings.Contains(output.String(), "window.location.replace") {
		t.Fatal("automatic OAuth success does not render its message, nonce, and navigation")
	}
}
