package router

import (
	"net/http/httptest"
	"reflect"
	"testing"

	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/middleware"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/encryptcookie"
)

// TestAdminSandboxRoutesRefuseNonAdmins proves that a signed-in user who is not an
// org admin gets 403 from each fleet-wide sandbox operation, and that the handler
// (which would queue the job) never runs.
//
// It takes each route's registered handler chain from Initialize, checks that it is
// RequiresUser → RequiresUserIsAdmin → the expected handler, and then replays the
// chain after RequiresUser with a non-admin session already resolved and the final
// handler replaced by a sentinel.
func TestAdminSandboxRoutesRefuseNonAdmins(t *testing.T) {
	t.Setenv("COOKIE_SECRET", encryptcookie.GenerateKey(32))
	app := fiber.New()
	Initialize(app)

	ptr := func(h any) uintptr { return reflect.ValueOf(h).Pointer() }
	routes := map[string]fiber.Handler{
		"/api/admin/update-opencode":         handlers.RunOpencodeUpdate,
		"/api/admin/update-sandbox-software": handlers.RunSoftwareUpdate,
		"/api/admin/clean-sandbox-tmp":       handlers.RunSandboxTmpClean,
	}

	for path, want := range routes {
		t.Run(path, func(t *testing.T) {
			var chain []fiber.Handler
			for _, r := range app.GetRoutes(true) {
				if r.Method == fiber.MethodPost && r.Path == path {
					chain = r.Handlers
				}
			}
			if len(chain) != 3 {
				t.Fatalf("POST %s: got %d handlers, want RequiresUser, RequiresUserIsAdmin, handler", path, len(chain))
			}
			if ptr(chain[0]) != ptr(middleware.RequiresUser) || ptr(chain[1]) != ptr(middleware.RequiresUserIsAdmin) {
				t.Fatalf("POST %s is not gated by RequiresUser then RequiresUserIsAdmin", path)
			}
			if ptr(chain[2]) != ptr(want) {
				t.Fatalf("POST %s does not end in the expected handler", path)
			}

			reached := false
			replay := fiber.New()
			replay.Post(path,
				func(c fiber.Ctx) error {
					// What RequiresUser leaves behind for a signed-in non-admin.
					c.Locals("user_id", "00000000-0000-0000-0000-000000000001")
					c.Locals("is_admin", false)
					return c.Next()
				},
				chain[1],
				func(c fiber.Ctx) error { reached = true; return c.SendStatus(200) },
			)
			res, err := replay.Test(httptest.NewRequest(fiber.MethodPost, path, nil))
			if err != nil {
				t.Fatal(err)
			}
			if res.StatusCode != fiber.StatusForbidden {
				t.Errorf("non-admin POST %s: got %d, want 403", path, res.StatusCode)
			}
			if reached {
				t.Errorf("non-admin POST %s reached the handler", path)
			}
		})
	}
}
