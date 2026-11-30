package handlers_test

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/extractors"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

// newLiveRoleTestApp mounts the real RequiresUser chain on a member route, an
// admin route and the admin role/disable handlers. /test-login/:user/:org
// writes the session the way a real sign-in does (oidc_identity.go), taking
// is_admin/is_agent_admin from the role at sign-in time.
func newLiveRoleTestApp(t *testing.T) *fiber.App {
	t.Helper()
	prevStrict, prevLax := middleware.SessionStore, middleware.LaxSessionStore
	middleware.SessionStore = session.NewStore(session.Config{Extractor: extractors.FromCookie(middleware.SessionCookieName)})
	middleware.LaxSessionStore = session.NewStore(session.Config{Extractor: extractors.FromCookie(middleware.LaxSessionCookieName)})
	t.Cleanup(func() { middleware.SessionStore, middleware.LaxSessionStore = prevStrict, prevLax })

	app := fiber.New()
	app.Get("/test-login/:user/:org", func(c fiber.Ctx) error {
		role := model.Role{}
		if err := database.DB.Where("user_id = ? AND org_id = ?", c.Params("user"), c.Params("org")).First(&role).Error; err != nil {
			return err
		}
		sess, sessErr := middleware.GetSession(c)
		if sessErr != nil {
			return sessErr
		}
		sess.Set("user_id", c.Params("user"))
		sess.Set("org_id", c.Params("org"))
		sess.Set("user_email", "someone@example.test")
		sess.Set("user_name", "Someone")
		sess.Set("is_agent_admin", role.Permissions.IsAgentAdmin)
		sess.Set("is_admin", role.IsAdmin)
		if err := middleware.SaveSession(sess); err != nil {
			return err
		}
		return c.SendStatus(200)
	})
	app.Get("/api/member", middleware.RequiresUser, func(c fiber.Ctx) error { return c.SendStatus(200) })
	app.Get("/api/admin-only", middleware.RequiresUser, middleware.RequiresUserIsAdmin, func(c fiber.Ctx) error { return c.SendStatus(200) })
	app.Get("/page", middleware.RequiresUser, func(c fiber.Ctx) error { return c.SendStatus(200) })
	app.Delete("/api/user/:id", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.DisableUser)
	app.Post("/api/user/:id/reactivate", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.ReActivate)
	app.Post("/api/role/:id", middleware.RequiresUser, middleware.RequiresUserIsAdmin, handlers.UpdateRole)
	return app
}

func liveRoleLogin(t *testing.T, app *fiber.App, userID, orgID uuid.UUID) []*http.Cookie {
	t.Helper()
	res, err := app.Test(httptest.NewRequest("GET", "/test-login/"+userID.String()+"/"+orgID.String(), nil), fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	require.Equal(t, 200, res.StatusCode)
	return res.Cookies()
}

func liveRoleDo(t *testing.T, app *fiber.App, cookies []*http.Cookie, method, path, body string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, ck := range cookies {
		req.AddCookie(ck)
	}
	res, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	return res
}

func makeAdmin(t *testing.T, userID, orgID uuid.UUID) model.Role {
	t.Helper()
	require.NoError(t, database.DB.Model(&model.Role{}).
		Where("user_id = ? AND org_id = ?", userID, orgID).Update("is_admin", true).Error)
	return roleFor(t, userID, orgID)
}

// A disabled user's existing session stops working at once: 401 on API
// routes, and the session is destroyed so reactivation does not revive it.
func TestRequiresUser_DisabledUserGets401(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgID := setup.Org.ID
	admin, member := setup.Users[0], setup.Users[1]
	makeAdmin(t, admin.ID, orgID)

	app := newLiveRoleTestApp(t)
	adminCookies := liveRoleLogin(t, app, admin.ID, orgID)
	memberCookies := liveRoleLogin(t, app, member.ID, orgID)

	require.Equal(t, 200, liveRoleDo(t, app, memberCookies, "GET", "/api/member", "").StatusCode)

	require.Equal(t, 204, liveRoleDo(t, app, adminCookies, "DELETE", "/api/user/"+member.ID.String(), "").StatusCode)
	require.Equal(t, 401, liveRoleDo(t, app, memberCookies, "GET", "/api/member", "").StatusCode)

	res := liveRoleDo(t, app, memberCookies, "GET", "/page", "")
	require.Equal(t, 302, res.StatusCode)
	require.Equal(t, "/login", res.Header.Get("Location"))

	require.Equal(t, 200, liveRoleDo(t, app, adminCookies, "POST", "/api/user/"+member.ID.String()+"/reactivate", "").StatusCode)
	require.Equal(t, 401, liveRoleDo(t, app, memberCookies, "GET", "/api/member", "").StatusCode,
		"the disabled user's old session was destroyed, so reactivation needs a fresh sign-in")
}

// A demoted admin loses admin routes without signing in again.
func TestRequiresUser_DemotedAdminGets403(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgID := setup.Org.ID
	admin, other := setup.Users[0], setup.Users[1]
	makeAdmin(t, admin.ID, orgID)
	otherRole := makeAdmin(t, other.ID, orgID)

	app := newLiveRoleTestApp(t)
	adminCookies := liveRoleLogin(t, app, admin.ID, orgID)
	otherCookies := liveRoleLogin(t, app, other.ID, orgID)

	require.Equal(t, 200, liveRoleDo(t, app, otherCookies, "GET", "/api/admin-only", "").StatusCode)

	require.Equal(t, 200, liveRoleDo(t, app, adminCookies, "POST", "/api/role/"+otherRole.ID.String(),
		`{"is_admin":false,"permissions":{"is_agent_admin":false}}`).StatusCode)
	require.Equal(t, 403, liveRoleDo(t, app, otherCookies, "GET", "/api/admin-only", "").StatusCode)
	require.Equal(t, 200, liveRoleDo(t, app, otherCookies, "GET", "/api/member", "").StatusCode)
}

// A promoted member gains admin routes without signing in again.
func TestRequiresUser_PromotedUserGetsAdmin(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgID := setup.Org.ID
	admin, member := setup.Users[0], setup.Users[1]
	makeAdmin(t, admin.ID, orgID)
	memberRole := roleFor(t, member.ID, orgID)

	app := newLiveRoleTestApp(t)
	adminCookies := liveRoleLogin(t, app, admin.ID, orgID)
	memberCookies := liveRoleLogin(t, app, member.ID, orgID)

	require.Equal(t, 403, liveRoleDo(t, app, memberCookies, "GET", "/api/admin-only", "").StatusCode)

	require.Equal(t, 200, liveRoleDo(t, app, adminCookies, "POST", "/api/role/"+memberRole.ID.String(),
		`{"is_admin":true,"permissions":{"is_agent_admin":true}}`).StatusCode)
	require.Equal(t, 200, liveRoleDo(t, app, memberCookies, "GET", "/api/admin-only", "").StatusCode)
}

// The last live admin can be neither demoted nor disabled.
func TestUpdateRoleAndDisableUser_RefuseRemovingLastAdmin(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgID := setup.Org.ID
	admin, other := setup.Users[0], setup.Users[1]
	adminRole := makeAdmin(t, admin.ID, orgID)
	otherRole := makeAdmin(t, other.ID, orgID)

	app := newLiveRoleTestApp(t)
	adminCookies := liveRoleLogin(t, app, admin.ID, orgID)

	// Two admins: demoting the other is fine.
	require.Equal(t, 200, liveRoleDo(t, app, adminCookies, "POST", "/api/role/"+otherRole.ID.String(),
		`{"is_admin":false}`).StatusCode)

	// Now admin is the last one: demoting them is refused.
	res := liveRoleDo(t, app, adminCookies, "POST", "/api/role/"+adminRole.ID.String(), `{"is_admin":false}`)
	require.Equal(t, fiber.StatusConflict, res.StatusCode)
	require.True(t, roleFor(t, admin.ID, orgID).IsAdmin)

	// DisableUser: the route needs a live admin who cannot disable
	// themselves, so this guard only bites on races (two admins disabling
	// each other). Call the handler directly as a non-admin to reach it.
	direct := fiber.New()
	direct.Delete("/user/:id", func(c fiber.Ctx) error {
		c.Locals("user_id", other.ID.String())
		c.Locals("org_id", orgID.String())
		return handlers.DisableUser(c)
	})
	res, err = direct.Test(httptest.NewRequest("DELETE", "/user/"+admin.ID.String(), nil), fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	require.Equal(t, fiber.StatusConflict, res.StatusCode)
	require.True(t, roleFor(t, admin.ID, orgID).IsAdmin, "the last admin's role is still live")
}
