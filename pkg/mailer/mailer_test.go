package mailer

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/resend/resend-go/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type resendCall struct {
	path string
	auth string
	body map[string]any
}

// stubResend points the Resend client at a local server that answers every
// request with status and responseBody, and records the requests it gets.
func stubResend(t *testing.T, status int, responseBody string) *[]resendCall {
	t.Helper()
	calls := &[]resendCall{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		call := resendCall{path: r.URL.Path, auth: r.Header.Get("Authorization")}
		_ = json.Unmarshal(raw, &call.body)
		*calls = append(*calls, call)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, responseBody)
	}))
	t.Cleanup(srv.Close)

	original := newResendClient
	newResendClient = func(apiKey string) *resend.Client {
		client := resend.NewClient(apiKey)
		base, err := url.Parse(srv.URL + "/")
		require.NoError(t, err)
		client.BaseURL = base
		return client
	}
	t.Cleanup(func() { newResendClient = original })
	return calls
}

// captureLog collects what the standard logger prints during the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	original := log.Writer()
	log.SetOutput(buf)
	t.Cleanup(func() { log.SetOutput(original) })
	return buf
}

// sendingEnv sets the environment so that email is really sent.
func sendingEnv(t *testing.T) {
	t.Helper()
	t.Setenv("RUN_ENV", "PRODUCTION")
	t.Setenv("LOG_EMAILS", "")
	t.Setenv("SEND_EMAILS_IN_DEV", "")
	t.Setenv("RESEND_API_KEY", "re_test_key")
	t.Setenv("EMAIL_SENDER", "bot@example.com")
}

func TestSendHTMLEmail_SendsThroughResend(t *testing.T) {
	sendingEnv(t)
	calls := stubResend(t, http.StatusOK, `{"id":"email-123"}`)
	logs := captureLog(t)

	err := SendHTMLEmail(context.Background(), " ada@example.com ", "Hello", "<p>secret-body</p>")

	require.NoError(t, err)
	require.Len(t, *calls, 1)
	call := (*calls)[0]
	assert.Equal(t, "/emails", call.path)
	assert.Equal(t, "Bearer re_test_key", call.auth)
	assert.Equal(t, "bot@example.com", call.body["from"])
	assert.Equal(t, []any{"ada@example.com"}, call.body["to"])
	assert.Equal(t, "Hello", call.body["subject"])
	assert.Equal(t, "<p>secret-body</p>", call.body["html"])
	assert.NotContains(t, logs.String(), "secret-body", "a sent email is not logged")
}

func TestSendHTMLEmail_SendFailureReturnsErrorAndLogsEmail(t *testing.T) {
	sendingEnv(t)
	calls := stubResend(t, http.StatusForbidden, `{"statusCode":403,"name":"validation_error","message":"domain is not verified"}`)
	logs := captureLog(t)

	err := SendHTMLEmail(context.Background(), "ada@example.com", "Hello", "<p>secret-body</p>")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "domain is not verified")
	assert.Len(t, *calls, 1)
	assert.Contains(t, logs.String(), "ada@example.com")
	assert.Contains(t, logs.String(), "Hello")
	assert.Contains(t, logs.String(), "secret-body")
}

func TestSendHTMLEmail_MissingAPIKeyLogsEmail(t *testing.T) {
	sendingEnv(t)
	t.Setenv("RESEND_API_KEY", "  ")
	t.Setenv("EMAIL_SENDER", "") // not needed when nothing is sent
	calls := stubResend(t, http.StatusOK, `{"id":"email-123"}`)
	logs := captureLog(t)

	err := SendHTMLEmail(context.Background(), "ada@example.com", "Hello", "<p>secret-body</p>")

	require.NoError(t, err)
	assert.Empty(t, *calls)
	assert.Contains(t, logs.String(), "RESEND_API_KEY is not set")
	assert.Contains(t, logs.String(), "secret-body")
}

func TestSendHTMLEmail_BadSenderIsAnError(t *testing.T) {
	for _, sender := range []string{"", "not-an-address"} {
		sendingEnv(t)
		t.Setenv("EMAIL_SENDER", sender)
		calls := stubResend(t, http.StatusOK, `{"id":"email-123"}`)

		err := SendHTMLEmail(context.Background(), "ada@example.com", "Hello", "<p>hi</p>")

		require.Error(t, err, "sender %q", sender)
		assert.Contains(t, err.Error(), "EMAIL_SENDER")
		assert.Empty(t, *calls)
	}
}

func TestSendHTMLEmail_LogEmailsDoesNotSend(t *testing.T) {
	sendingEnv(t)
	t.Setenv("LOG_EMAILS", "true")
	calls := stubResend(t, http.StatusOK, `{"id":"email-123"}`)
	logs := captureLog(t)

	err := SendHTMLEmail(context.Background(), "ada@example.com", "Hello", "<p>secret-body</p>")

	require.NoError(t, err)
	assert.Empty(t, *calls)
	assert.Contains(t, logs.String(), "secret-body")
}

func TestSendHTMLEmail_InvalidRecipient(t *testing.T) {
	sendingEnv(t)
	calls := stubResend(t, http.StatusOK, `{"id":"email-123"}`)

	err := SendHTMLEmail(context.Background(), "nope", "Hello", "<p>hi</p>")

	require.Error(t, err)
	assert.Empty(t, *calls)
}
