package router

import (
	"reflect"
	"sort"
	"testing"

	"tiga-bot/pkg/middleware"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/encryptcookie"
)

// TestEveryApiKeyRouteIsAgentScoped fails when a route registered with
// RequireApiKey is outside the fixed agent-key scope: every request to it
// would get a 403, so it is either a mistake or needs the scope widened.
func TestEveryApiKeyRouteIsAgentScoped(t *testing.T) {
	// Initialize panics without a cookie key; the env var is normally unset in tests.
	t.Setenv("COOKIE_SECRET", encryptcookie.GenerateKey(32))
	app := fiber.New()
	Initialize(app)

	requireApiKey := reflect.ValueOf(middleware.RequireApiKey).Pointer()
	found := 0
	var outside []string
	for _, r := range app.GetRoutes(true) {
		usesApiKey := false
		for _, h := range r.Handlers {
			if reflect.ValueOf(h).Pointer() == requireApiKey {
				usesApiKey = true
				break
			}
		}
		if !usesApiKey {
			continue
		}
		found++
		if !middleware.AgentKeyRouteAllowed(r.Method, r.Path) {
			outside = append(outside, r.Method+" "+r.Path)
		}
	}
	sort.Strings(outside)

	if found == 0 {
		t.Fatal("found no RequireApiKey routes; the handler pointer comparison is broken")
	}
	if len(outside) > 0 {
		t.Errorf("RequireApiKey routes outside the agent-key scope:\n%v", outside)
	}
}
