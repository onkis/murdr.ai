package views

import (
	"bytes"
	"net/http"
	"strings"
	"testing"

	"github.com/gofiber/template/pug/v3"
)

func TestLoginPageHeading(t *testing.T) {
	engine := pug.NewFileSystem(http.Dir("."), ".pug")
	if err := engine.Load(); err != nil {
		t.Fatalf("load templates: %v", err)
	}

	var output bytes.Buffer
	if err := engine.Render(&output, "login", map[string]any{"title": "Login"}); err != nil {
		t.Fatalf("render login: %v", err)
	}
	if !strings.Contains(output.String(), "Sign in to murdr.ai") {
		t.Fatal("login page heading should read \"Sign in to murdr.ai\"")
	}
}
