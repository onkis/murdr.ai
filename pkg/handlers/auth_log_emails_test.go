package handlers_test

import (
	"bytes"
	"errors"
	"log"
	"net/url"
	"os"
	"testing"

	"tiga-bot/pkg/handlers"
	"tiga-bot/pkg/testhelper"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// With LOG_EMAILS=true the login code is printed to the server log instead of
// going through Resend, even when RUN_ENV is PRODUCTION (as it is in compose).
func TestLoginPost_LogEmails_PrintsCodeInsteadOfSending(t *testing.T) {
	t.Setenv("RUN_ENV", "PRODUCTION")
	t.Setenv("LOG_EMAILS", "true")
	handlers.CODE_FOR_DEV = ""

	orgAndUsers, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	user := orgAndUsers.Users[0]

	sent := stubEmailSend(t, func() error { return errors.New("email must not be sent") })

	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	app := newLoginFlowApp(t)
	resp := postForm(t, app, "/auth/login", url.Values{"email": {user.Email}})

	assert.Equal(t, "/login-code", resp.Header.Get("Location"), "should move on to the code step")
	assert.Empty(t, *sent, "email must not be sent when LOG_EMAILS=true")
	assert.Contains(t, logs.String(), "login code for "+user.Email+": ")
}
