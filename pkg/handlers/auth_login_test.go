package handlers_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/stretchr/testify/assert"
)

// newLoginTestApp wires a bare fiber app for POST /auth/login, initializing
// the session stores that HandleLoginPost (via _checkAuthenticatedSessions)
// requires. middleware.GetSession/GetLaxSession call log.Fatalln if
// SessionStore/LaxSessionStore are nil, so these must be set before the
// handler runs.
func newLoginTestApp() *fiber.App {
	middleware.SessionStore = session.NewStore()
	middleware.LaxSessionStore = session.NewStore()

	app := fiber.New()
	app.Post("/auth/login", handlers.HandleLoginPost)
	return app
}

func postLoginForm(t *testing.T, app *fiber.App, email string) *http.Response {
	t.Helper()
	values := url.Values{"email": {email}}
	req := httptest.NewRequest(http.MethodPost, "/auth/login", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("POST /auth/login: %v", err)
	}
	return resp
}

// TestHandleLoginPost_EmailWithSurroundingWhitespace is a regression test: a
// user's stored email never has surrounding whitespace, but the submitted
// form value might (browser autofill, password managers, copy/paste from a
// signature, mobile keyboard suggestions). HandleLoginPost must trim before
// validating/looking the user up, or a whitespace-padded submission either
// fails email validation outright or silently renders "user not found".
func TestHandleLoginPost_EmailWithSurroundingWhitespace(t *testing.T) {
	t.Setenv("RUN_ENV", "DEV")
	handlers.CODE_FOR_DEV = ""
	db := database.DB

	orgAndUsers, err := testhelper.SetupOrgAndUsersForTesting()
	assert.NoError(t, err)
	user := orgAndUsers.Users[0]

	cases := []struct {
		name  string
		email string
	}{
		{"exact match, no whitespace", user.Email},
		{"leading space", " " + user.Email},
		{"trailing space", user.Email + " "},
		{"leading and trailing space", "  " + user.Email + "  "},
		{"surrounding tab/newline", "\t" + user.Email + "\n"},
		{"uppercase with surrounding whitespace", "  " + strings.ToUpper(user.Email) + "  "},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app := newLoginTestApp()
			resp := postLoginForm(t, app, tc.email)

			assert.Equal(t, http.StatusMovedPermanently, resp.StatusCode,
				"submitting email %q should still resolve the user and send a login code", tc.email)
			assert.Equal(t, "/login-code", resp.Header.Get("Location"))
			assert.NotEmpty(t, handlers.CODE_FOR_DEV, "a login code should have been generated")

			t.Cleanup(func() {
				if handlers.CODE_FOR_DEV != "" {
					model.KVDel(db, "LOGIN_CODE:"+handlers.CODE_FOR_DEV)
					handlers.CODE_FOR_DEV = ""
				}
			})
		})
	}
}
