package handlers_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/middleware"
	instancesetup "tiga-bot/pkg/setup"
	"tiga-bot/pkg/testhelper"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/gofiber/template/pug/v3"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// useEmptyInstance points database.DB at a transaction in which no org
// exists, so setup.Bootstrap sees a fresh instance. The transaction is
// rolled back and database.DB restored when the test ends.
func useEmptyInstance(t *testing.T) *gorm.DB {
	t.Helper()
	prev := database.DB
	tx := prev.Begin()
	require.NoError(t, tx.Error)
	database.DB = tx
	t.Cleanup(func() {
		database.DB = prev
		tx.Rollback()
	})
	require.NoError(t, tx.Exec("DELETE FROM orgs").Error)
	return tx
}

type sentEmail struct {
	to, subject, html string
}

// stubEmailSend replaces the Resend send with fn and records every call.
func stubEmailSend(t *testing.T, fn func() error) *[]sentEmail {
	t.Helper()
	sent := &[]sentEmail{}
	restore := handlers.SetSendHTMLEmail(func(_ context.Context, to, subject, html string) error {
		*sent = append(*sent, sentEmail{to: to, subject: subject, html: html})
		return fn()
	})
	t.Cleanup(restore)
	return sent
}

func newLoginFlowApp(t *testing.T) *fiber.App {
	t.Helper()
	middleware.SessionStore = session.NewStore()
	middleware.LaxSessionStore = session.NewStore()

	engine := pug.NewFileSystem(http.Dir("../views"), ".pug")
	require.NoError(t, engine.Load())

	app := fiber.New(fiber.Config{Views: engine})
	app.Post("/auth/login", handlers.HandleLoginPost)
	app.Post("/auth/enter-code", handlers.HandleLoginCodePost)
	return app
}

func postForm(t *testing.T, app *fiber.App, path string, values url.Values) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	return resp
}

func TestLoginFlow_BootstrappedAdmin(t *testing.T) {
	t.Setenv("RUN_ENV", "DEV")
	handlers.CODE_FOR_DEV = ""
	t.Cleanup(func() { handlers.CODE_FOR_DEV = "" })
	db := useEmptyInstance(t)

	_, _, err := instancesetup.Bootstrap(db, "admin@x.com", "Ada Admin", "Acme")
	require.NoError(t, err)

	app := newLoginFlowApp(t)
	resp := postForm(t, app, "/auth/login", url.Values{"email": {" Admin@X.com "}})
	require.Equal(t, http.StatusMovedPermanently, resp.StatusCode)
	require.Equal(t, "/login-code", resp.Header.Get("Location"))
	require.NotEmpty(t, handlers.CODE_FOR_DEV, "the DEV seam should expose the code")

	resp = postForm(t, app, "/auth/enter-code", url.Values{"code": {handlers.CODE_FOR_DEV}})
	assert.Equal(t, http.StatusFound, resp.StatusCode)
	assert.Equal(t, "/agent", resp.Header.Get("Location"))
}

func TestLoginPost_SESFailure_ShowsError(t *testing.T) {
	t.Setenv("RUN_ENV", "TEST")
	t.Setenv("LOG_EMAILS", "") // .env may set it; this test needs the send path
	handlers.CODE_FOR_DEV = ""

	orgAndUsers, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := orgAndUsers.Users[0]

	sent := stubEmailSend(t, func() error { return errors.New("MessageRejected: Email address is not verified") })

	app := newLoginFlowApp(t)
	resp := postForm(t, app, "/auth/login", url.Values{"email": {user.Email}})

	assert.NotEqual(t, "/login-code", resp.Header.Get("Location"), "must not move on to the code step")
	assert.Equal(t, http.StatusServiceUnavailable, resp.StatusCode, "must re-render with an error, not redirect")
	body, _ := io.ReadAll(resp.Body)
	assert.Contains(t, string(body), "Sign in to murdr.ai", "should re-render the login page")
	assert.Contains(t, string(body), "couldn’t send your login code")
	require.Len(t, *sent, 1)
	assert.Equal(t, "murdr.ai login code", (*sent)[0].subject)
}
