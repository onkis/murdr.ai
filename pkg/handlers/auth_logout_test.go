package handlers_test

import (
	"net/http/httptest"
	"net/url"
	"testing"

	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/middleware"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/stretchr/testify/require"
)

// Logout's ?r= redirect accepts only a same-site path: anything that could
// leave the site (absolute URL, scheme-relative //host, backslash tricks)
// falls back to /login.
func TestHandleLogout_RedirectOnlyToLocalPaths(t *testing.T) {
	prevStrict, prevLax := middleware.SessionStore, middleware.LaxSessionStore
	middleware.SessionStore = session.NewStore()
	middleware.LaxSessionStore = session.NewStore()
	t.Cleanup(func() { middleware.SessionStore, middleware.LaxSessionStore = prevStrict, prevLax })

	app := fiber.New()
	app.Get("/logout", handlers.HandleLogout)

	cases := map[string]string{
		"":                     "/login",
		"/agent":               "/agent",
		"/agent?tab=1":         "/agent?tab=1",
		"https://evil.example": "/login",
		"//evil.example":       "/login",
		"/\\evil.example":      "/login",
		"\\\\evil.example":     "/login",
		"javascript:alert(1)":  "/login",
		"evil.example/path":    "/login",
		"/%2F%2Fevil.example":  "/%2F%2Fevil.example",
		" //evil.example":      "/login",
		"/\t/evil.example":     "/login",
	}
	for r, want := range cases {
		target := "/logout"
		if r != "" {
			target += "?r=" + url.QueryEscape(r)
		}
		res, err := app.Test(httptest.NewRequest("GET", target, nil), fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
		require.NoError(t, err)
		require.Equal(t, fiber.StatusFound, res.StatusCode, "r=%q", r)
		require.Equal(t, want, res.Header.Get("Location"), "r=%q", r)
	}
}
