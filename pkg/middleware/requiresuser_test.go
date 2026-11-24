package middleware

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
)

// An X-Tiga-Auth header is not a browser session: without a session
// RequiresUser must reject the request, whatever the header names.
func TestRequiresUserIgnoresTigaAuthHeaderWithoutSession(t *testing.T) {
	prev := SessionStore
	SessionStore = session.NewStore()
	t.Cleanup(func() { SessionStore = prev })

	app := fiber.New()
	app.Get("/api/thing", RequiresUser, func(c fiber.Ctx) error {
		return c.SendString("reached")
	})

	req := httptest.NewRequest("GET", "/api/thing", nil)
	req.Header.Set("X-Tiga-Auth", "some-redis-hash-name")
	res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != fiber.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", res.StatusCode)
	}
}
