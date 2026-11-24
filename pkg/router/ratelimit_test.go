package router

import (
	"net/http/httptest"
	"testing"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/encryptcookie"
)

// The global IP limiter must not throttle token/key-authenticated machine
// traffic (the LLM proxy and the agent API): behind a tunnel or Docker every
// sandbox shares one client IP, so one bucket would throttle the instance.
// Sign-in routes keep a tighter limiter of their own.
func TestRateLimiterExemptsMachineRoutesAndLimitsAuth(t *testing.T) {
	t.Setenv("COOKIE_SECRET", encryptcookie.GenerateKey(32))
	t.Setenv("RUN_ENV", "TEST")

	newApp := func() *fiber.App {
		app := fiber.New()
		MiddlewareConfig(app)
		ok := func(c fiber.Ctx) error { return c.SendStatus(200) }
		app.Post("/llm-proxy/openai/v1/responses", ok)
		app.Post("/api/v1/web-search", ok)
		app.Post("/auth/enter-code", ok)
		app.Get("/login", ok)
		return app
	}
	app := newApp()

	send := func(method, path string, n int) (last int) {
		for i := 0; i < n; i++ {
			res, err := app.Test(httptest.NewRequest(method, path, nil), fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
			if err != nil {
				t.Fatal(err)
			}
			last = res.StatusCode
			if last == fiber.StatusTooManyRequests {
				return last
			}
		}
		return last
	}

	over := globalRateLimitMax() + 10
	if got := send("POST", "/llm-proxy/openai/v1/responses", over); got == fiber.StatusTooManyRequests {
		t.Errorf("/llm-proxy request %d got 429; the LLM proxy must be exempt from the global limiter", over)
	}
	if got := send("POST", "/api/v1/web-search", over); got == fiber.StatusTooManyRequests {
		t.Errorf("/api/v1 request %d got 429; the agent API must be exempt from the global limiter", over)
	}

	// A fresh app, so the global bucket is untouched and only the auth
	// limiter can answer 429.
	app = newApp()
	if got := send("POST", "/auth/enter-code", authRateLimitMax()+1); got != fiber.StatusTooManyRequests {
		t.Errorf("/auth beyond its limit got %d, want 429", got)
	}
	app = newApp()
	if got := send("GET", "/login", authRateLimitMax()+1); got != fiber.StatusTooManyRequests {
		t.Errorf("/login beyond the auth limit got %d, want 429", got)
	}
}
