package router

import (
	"reflect"
	"testing"

	"tiga-bot/pkg/middleware"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/encryptcookie"
)

// TestAgentCallableSpendRoutesCheckAgentCredits fails when a route that an
// agent's API key can call — and that charges credits attributed to that
// agent — skips AgentMustHaveCredits. That middleware checks the org budget,
// the agent's limits and its owner's limit; without it the agent keeps
// spending past its cap (the LLM proxy only stops it on its next model call).
func TestAgentCallableSpendRoutesCheckAgentCredits(t *testing.T) {
	t.Setenv("COOKIE_SECRET", encryptcookie.GenerateKey(32))
	app := fiber.New()
	Initialize(app)

	agentMustHaveCredits := reflect.ValueOf(middleware.AgentMustHaveCredits).Pointer()

	tests := []struct {
		method string
		path   string
	}{
		{fiber.MethodPost, "/api/v1/web-search"},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			var found, hasAgentCheck bool
			for _, r := range app.GetRoutes(true) {
				if r.Method != tt.method || r.Path != tt.path {
					continue
				}
				found = true
				for _, h := range r.Handlers {
					if reflect.ValueOf(h).Pointer() == agentMustHaveCredits {
						hasAgentCheck = true
					}
				}
			}

			if !found {
				t.Fatalf("route %s %s is not registered", tt.method, tt.path)
			}
			if !hasAgentCheck {
				t.Errorf("route %s %s is missing middleware.AgentMustHaveCredits", tt.method, tt.path)
			}
		})
	}
}
