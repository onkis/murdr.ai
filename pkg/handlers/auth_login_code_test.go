package handlers_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/extractors"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
)

// newLoginCodeTestApp wires a bare fiber app for POST /auth/enter-code,
// initializing the session stores that HandleLoginCodePost (via
// _setSessionValues) requires. middleware.GetSession/SaveSession call
// log.Fatalln if SessionStore/LaxSessionStore are nil, so these must be set
// before the handler runs.
func newLoginCodeTestApp() *fiber.App {
	middleware.SessionStore = session.NewStore()
	middleware.LaxSessionStore = session.NewStore()

	app := fiber.New()
	app.Post("/auth/enter-code", handlers.HandleLoginCodePost)
	return app
}

func postLoginCodeForm(t *testing.T, app *fiber.App, code string) *http.Response {
	t.Helper()
	values := url.Values{"code": {code}}
	req := httptest.NewRequest(http.MethodPost, "/auth/enter-code", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("POST /auth/enter-code: %v", err)
	}
	return resp
}

// seedLoginCode stores value under LOGIN_CODE:<code> directly, bypassing
// SendLoginCodeForEmail, so expiry can be controlled precisely.
func seedLoginCode(t *testing.T, code string, value string, expireAt *time.Time) {
	t.Helper()
	key := "LOGIN_CODE:" + code
	if err := model.KVSet(database.DB, key, value, expireAt); err != nil {
		t.Fatalf("seed login code %s: %v", code, err)
	}
	t.Cleanup(func() { model.KVDel(database.DB, key) })
}

func TestSendLoginCodeForEmail_GeneratesUppercaseCode(t *testing.T) {
	t.Setenv("RUN_ENV", "DEV")
	db := database.DB

	orgAndUsers, err := testhelper.SetupOrgAndUsersForTesting()
	assert.NoError(t, err)
	user := orgAndUsers.Users[0]

	code, err := handlers.SendLoginCodeForEmail(db, context.Background(), user.Email, user.ID)
	assert.NoError(t, err)
	t.Cleanup(func() { model.KVDel(db, "LOGIN_CODE:"+code) })

	// util.RandomString only draws from an uppercase alphabet, so a
	// generated code must already be all-uppercase.
	assert.Equal(t, strings.ToUpper(code), code, "generated login codes must always be uppercase")
	assert.Len(t, code, 6)

	val, err := model.KVGet(db, "LOGIN_CODE:"+code)
	assert.NoError(t, err)
	assert.Equal(t, user.ID.String(), val.Value)
}

// TestHandleLoginCodePost_CaseInsensitiveCode is a regression test: a code
// is always generated/stored uppercase, but a client can submit it in any
// case (e.g. a phone keyboard that autocapitalizes, or a user typing it by
// hand). HandleLoginCodePost must normalize with strings.ToUpper before
// looking the key up, or a lowercase submission won't match the
// uppercase-stored key.
func TestHandleLoginCodePost_CaseInsensitiveCode(t *testing.T) {
	t.Setenv("RUN_ENV", "DEV")
	handlers.CODE_FOR_DEV = ""
	db := database.DB

	orgAndUsers, err := testhelper.SetupOrgAndUsersForTesting()
	assert.NoError(t, err)
	user := orgAndUsers.Users[0]

	cases := []struct {
		name      string
		transform func(code string) string
	}{
		{"stored uppercase submitted as-is", func(c string) string { return c }},
		{"lowercase from client", strings.ToLower},
		{"mixed case from client", func(c string) string {
			b := []byte(strings.ToLower(c))
			for i := 0; i < len(b); i += 2 {
				b[i] = strings.ToUpper(string(b[i]))[0]
			}
			return string(b)
		}},
		{"lowercase with surrounding whitespace", func(c string) string {
			return "  " + strings.ToLower(c) + "  "
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, err := handlers.SendLoginCodeForEmail(db, context.Background(), user.Email, user.ID)
			assert.NoError(t, err)
			t.Cleanup(func() { model.KVDel(db, "LOGIN_CODE:"+code) })

			app := newLoginCodeTestApp()
			resp := postLoginCodeForm(t, app, tc.transform(code))

			assert.Equal(t, http.StatusFound, resp.StatusCode,
				"submitting code %q should still authenticate", tc.transform(code))

			// One-time use: the KV row must be gone after a successful login.
			_, kvErr := model.KVGet(db, "LOGIN_CODE:"+code)
			assert.Error(t, kvErr, "login code should be deleted after successful use")
		})
	}
}

func TestHandleLoginCodePost_InvalidCode(t *testing.T) {
	t.Setenv("RUN_ENV", "DEV")
	handlers.CODE_FOR_DEV = ""

	app := newLoginCodeTestApp()
	resp := postLoginCodeForm(t, app, "NOPE99")

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestHandleLoginCodePost_ExpiredCode(t *testing.T) {
	t.Setenv("RUN_ENV", "DEV")
	handlers.CODE_FOR_DEV = ""

	orgAndUsers, err := testhelper.SetupOrgAndUsersForTesting()
	assert.NoError(t, err)
	user := orgAndUsers.Users[0]

	code := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:6])
	past := time.Now().Add(-time.Minute)
	seedLoginCode(t, code, user.ID.String(), &past)

	app := newLoginCodeTestApp()
	// Submit lowercase too: an expired code must stay rejected regardless
	// of casing normalization.
	resp := postLoginCodeForm(t, app, strings.ToLower(code))

	assert.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

func TestHandleLoginCodePost_CodeIsOneTimeUse(t *testing.T) {
	t.Setenv("RUN_ENV", "DEV")
	handlers.CODE_FOR_DEV = ""
	db := database.DB

	orgAndUsers, err := testhelper.SetupOrgAndUsersForTesting()
	assert.NoError(t, err)
	user := orgAndUsers.Users[1]

	code, err := handlers.SendLoginCodeForEmail(db, context.Background(), user.Email, user.ID)
	assert.NoError(t, err)
	t.Cleanup(func() { model.KVDel(db, "LOGIN_CODE:"+code) })

	app := newLoginCodeTestApp()

	first := postLoginCodeForm(t, app, code)
	assert.Equal(t, http.StatusFound, first.StatusCode)

	second := postLoginCodeForm(t, app, code)
	assert.Equal(t, http.StatusUnauthorized, second.StatusCode, "a login code must not be usable a second time")
}

// newLoginCodeSessionProbeApp is newLoginCodeTestApp with distinct cookie names
// for the two stores (as InitSession configures them) plus a probe route that
// returns every key in both sessions, so a test can inspect what login stored.
func newLoginCodeSessionProbeApp() *fiber.App {
	middleware.SessionStore = session.NewStore(session.Config{Extractor: extractors.FromCookie(middleware.SessionCookieName)})
	middleware.LaxSessionStore = session.NewStore(session.Config{Extractor: extractors.FromCookie(middleware.LaxSessionCookieName)})

	app := fiber.New()
	app.Post("/auth/enter-code", handlers.HandleLoginCodePost)
	app.Get("/probe", func(c fiber.Ctx) error {
		dump := func(s *session.Session, err error) map[string]any {
			if err != nil {
				return map[string]any{"error": err.Error()}
			}
			defer s.Release()
			out := map[string]any{}
			for _, k := range s.Keys() {
				out[k.(string)] = s.Get(k)
			}
			return out
		}
		return c.JSON(fiber.Map{
			"strict": dump(middleware.GetSession(c)),
			"lax":    dump(middleware.GetLaxSession(c)),
		})
	})
	return app
}

func probeSessions(t *testing.T, app *fiber.App, login *http.Response) map[string]map[string]any {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/probe", nil)
	for _, ck := range login.Cookies() {
		req.AddCookie(ck)
	}
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("GET /probe: %v", err)
	}
	out := map[string]map[string]any{}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode probe: %v", err)
	}
	return out
}

// createLoginCodeUser inserts a user with a unique email and one role per org,
// with the given ids and created_at values, in the order given.
func createLoginCodeUser(t *testing.T, roles []model.Role) model.User {
	t.Helper()
	db := database.DB
	user := model.User{
		ID:    uuid.New(),
		Name:  "Login Code",
		Email: "login-code-" + uuid.NewString() + "@example.test",
	}
	if err := db.Create(&user).Error; err != nil {
		t.Fatalf("create user: %v", err)
	}
	for i := range roles {
		if roles[i].ID == uuid.Nil {
			roles[i].ID = uuid.New()
		}
		roles[i].UserId = user.ID
		if err := db.Create(&roles[i]).Error; err != nil {
			t.Fatalf("create role: %v", err)
		}
	}
	t.Cleanup(func() {
		db.Unscoped().Where("user_id = ?", user.ID).Delete(&model.Role{})
		db.Unscoped().Delete(&user)
	})
	return user
}

func TestLoginCodePost_RedirectsToAgent(t *testing.T) {
	t.Setenv("RUN_ENV", "DEV")
	db := database.DB

	org, err := model.CreateOrg(db, "Login Code Org")
	assert.NoError(t, err)
	user := createLoginCodeUser(t, []model.Role{{OrgId: org.ID}})

	code, err := handlers.SendLoginCodeForEmail(db, context.Background(), user.Email, user.ID)
	assert.NoError(t, err)
	t.Cleanup(func() { model.KVDel(db, "LOGIN_CODE:"+code) })

	app := newLoginCodeSessionProbeApp()
	resp := postLoginCodeForm(t, app, code)

	assert.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Equal(t, "/agent", resp.Header.Get("Location"))

	sessions := probeSessions(t, app, resp)
	for _, name := range []string{"strict", "lax"} {
		sess := sessions[name]
		assert.Equal(t, user.ID.String(), sess["user_id"], "%s session user_id", name)
		assert.Equal(t, org.ID.String(), sess["org_id"], "%s session org_id", name)
		for key := range sess {
			lower := strings.ToLower(key)
			assert.NotContains(t, lower, "trial", "%s session must not carry trial key %q", name, key)
			assert.NotContains(t, lower, "paid", "%s session must not carry paid key %q", name, key)
		}
	}
}

// A user with roles in more than one org signs into the oldest one, matching
// the OIDC path, regardless of the physical row order.
func TestLoginCodePost_PicksOldestRole(t *testing.T) {
	t.Setenv("RUN_ENV", "DEV")
	db := database.DB

	newerOrg, err := model.CreateOrg(db, "Newer Org")
	assert.NoError(t, err)
	olderOrg, err := model.CreateOrg(db, "Older Org")
	assert.NoError(t, err)

	// gorm's First orders by primary key, so give the newer role the lower id:
	// without an explicit created_at order it would win.
	lowID, highID := uuid.New(), uuid.New()
	lowID[0], highID[0] = 0x00, 0xff

	now := time.Now()
	user := createLoginCodeUser(t, []model.Role{
		{ID: lowID, OrgId: newerOrg.ID, CreatedAt: now},
		{ID: highID, OrgId: olderOrg.ID, CreatedAt: now.Add(-time.Hour)},
	})

	code, err := handlers.SendLoginCodeForEmail(db, context.Background(), user.Email, user.ID)
	assert.NoError(t, err)
	t.Cleanup(func() { model.KVDel(db, "LOGIN_CODE:"+code) })

	app := newLoginCodeSessionProbeApp()
	resp := postLoginCodeForm(t, app, code)
	assert.Equal(t, http.StatusFound, resp.StatusCode)

	sessions := probeSessions(t, app, resp)
	assert.Equal(t, olderOrg.ID.String(), sessions["strict"]["org_id"])
	assert.Equal(t, olderOrg.ID.String(), sessions["lax"]["org_id"])
}
