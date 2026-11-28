package llmproxy

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

// fakeBackend is the test Backend. Its zero value authenticates any non-empty
// bearer as a fresh agent, passes the limit check, scrubs nothing, and
// appends every usage record to recorded.
type fakeBackend struct {
	authErr    error
	overLimit  bool
	secrets    []Secret
	secretsErr error
	recorded   []Usage
	// creds, when set, replaces the default test credentials.
	creds    *Credentials
	credsErr error
}

// testCredentials are what fakeBackend hands the proxy unless a test sets
// creds: every provider configured.
func testCredentials() Credentials {
	return Credentials{
		OpenAIKey:     "sk-test",
		OpenRouterKey: "sk-or-test",
		AWS:           credentials.NewStaticCredentialsProvider("AKIATESTKEY", "testsecret", ""),
	}
}

func (f *fakeBackend) ProviderCredentials(context.Context, AgentCtx) (Credentials, error) {
	if f.credsErr != nil {
		return Credentials{}, f.credsErr
	}
	if f.creds != nil {
		return *f.creds, nil
	}
	return testCredentials(), nil
}

func (f *fakeBackend) Authenticate(_ context.Context, bearer string) (AgentCtx, error) {
	if f.authErr != nil {
		return AgentCtx{}, f.authErr
	}
	if bearer == "" {
		return AgentCtx{}, errors.New("missing api key")
	}
	return AgentCtx{AgentID: uuid.New(), OrgID: uuid.New(), UserID: uuid.New()}, nil
}

func (f *fakeBackend) OverLimit(context.Context, AgentCtx) (bool, error) {
	return f.overLimit, nil
}

func (f *fakeBackend) LoadSecrets(context.Context, AgentCtx, string) ([]Secret, error) {
	return f.secrets, f.secretsErr
}

func (f *fakeBackend) RecordUsage(_ context.Context, _ AgentCtx, u Usage) {
	f.recorded = append(f.recorded, u)
}

func TestProxy_OverLimitReturns402(t *testing.T) {
	fb := &fakeBackend{overLimit: true}
	app := fiber.New()
	Register(app, fb)
	req := httptest.NewRequest("POST", "/llm-proxy/openai/v1/chat/completions", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 402 {
		t.Errorf("status: got %d want 402", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !bytes.Contains(body, []byte("insufficient_quota")) {
		t.Errorf("body missing insufficient_quota; got: %q", body)
	}
}

func TestProxy_MissingBearerReturns401(t *testing.T) {
	app := fiber.New()
	Register(app, &fakeBackend{})
	req := httptest.NewRequest("POST", "/llm-proxy/anthropic/v1/messages", strings.NewReader(`{}`))
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Errorf("status: got %d want 401", resp.StatusCode)
	}
}

func TestProxy_AuthErrorReturns401WithMessage(t *testing.T) {
	app := fiber.New()
	Register(app, &fakeBackend{authErr: errors.New("nonce mismatch")})
	req := httptest.NewRequest("POST", "/llm-proxy/openai/v1/chat/completions", strings.NewReader(`{}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Errorf("status: got %d want 401", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !bytes.Contains(body, []byte("nonce mismatch")) {
		t.Errorf("body missing backend error; got: %q", body)
	}
}

// withEnv sets env vars for a test and restores them on cleanup.
func withEnv(t *testing.T, kv map[string]string) {
	t.Helper()
	prev := map[string]string{}
	for k, v := range kv {
		prev[k] = os.Getenv(k)
		_ = os.Setenv(k, v)
	}
	t.Cleanup(func() {
		for k, v := range prev {
			if v == "" {
				_ = os.Unsetenv(k)
			} else {
				_ = os.Setenv(k, v)
			}
		}
	})
}
