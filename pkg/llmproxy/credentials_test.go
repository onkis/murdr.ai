package llmproxy

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/gofiber/fiber/v3"
)

// proxyPost sends one authenticated request to a proxy route.
func proxyPost(t *testing.T, fb *fakeBackend, path, body string) (int, string) {
	t.Helper()
	app := fiber.New()
	Register(app, fb)
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	req.Header.Set("x-api-key", "tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(out)
}

// An org with no key gets a 403 that says where to add one. Keys in the
// server's environment are not a fallback.
func TestProxy_MissingCredentialsReturn403(t *testing.T) {
	withEnv(t, map[string]string{
		"RUN_ENV":               "DEV",
		"LLM_PROXY_OPENAI_KEY":  "sk-from-env",
		"OPENAI_API_KEY":        "sk-from-env",
		"OPENROUTER_API_KEY":    "sk-or-from-env",
		"AWS_ACCESS_KEY_ID":     "AKIAFROMENV",
		"AWS_SECRET_ACCESS_KEY": "secret-from-env",
	})
	invoker := &fakeBedrockInvoker{invokeBody: []byte(`{}`)}
	bedrockInvokerOverride = invoker
	defer func() { bedrockInvokerOverride = nil }()
	upstreamHit := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		upstreamHit = true
		w.WriteHeader(200)
	}))
	defer srv.Close()
	openaiUpstreamBaseOverride = srv.URL
	xaiUpstreamBaseOverride = srv.URL
	openrouterUpstreamBaseOverride = srv.URL
	defer func() {
		openaiUpstreamBaseOverride, xaiUpstreamBaseOverride, openrouterUpstreamBaseOverride = "", "", ""
	}()

	for _, tc := range []struct{ name, path, body, wantCode, wantMsg string }{
		{"openai", "/llm-proxy/openai/v1/chat/completions",
			`{"model":"gpt-4o-mini","messages":[]}`, "permission_error", "OpenAI API key is not set"},
		{"openrouter", "/llm-proxy/openrouter/v1/chat/completions",
			`{"model":"google/gemini-2.5-pro","messages":[]}`, "permission_error", "OpenRouter API key is not set"},
		{"anthropic", "/llm-proxy/anthropic/v1/messages",
			`{"model":"claude-sonnet-5-5","max_tokens":10,"messages":[]}`, "permission_error", "AWS credentials for Bedrock are not set"},
		{"xai", "/llm-proxy/xai/v1/chat/completions",
			`{"model":"xai/grok-4.6","messages":[]}`, "permission_error", "AWS credentials for Bedrock are not set"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := proxyPost(t, &fakeBackend{creds: &Credentials{}}, tc.path, tc.body)
			if status != http.StatusForbidden {
				t.Fatalf("status: got %d want 403 (%s)", status, body)
			}
			if !strings.Contains(body, tc.wantCode) || !strings.Contains(body, tc.wantMsg) || !strings.Contains(body, "Settings") {
				t.Errorf("body should name the missing key and point at Settings: %s", body)
			}
		})
	}
	if upstreamHit || invoker.gotBody != nil {
		t.Error("a request without credentials must not reach the provider")
	}
}

func TestProxy_CredentialsLoadErrorReturns500(t *testing.T) {
	for _, path := range []string{
		"/llm-proxy/openai/v1/chat/completions",
		"/llm-proxy/anthropic/v1/messages",
		"/llm-proxy/xai/v1/chat/completions",
		"/llm-proxy/openrouter/v1/chat/completions",
	} {
		status, body := proxyPost(t, &fakeBackend{credsErr: errors.New("decrypt sk-leaky-detail")}, path, `{"model":"xai/grok-4.6","messages":[]}`)
		if status != http.StatusInternalServerError {
			t.Errorf("%s status: got %d want 500", path, status)
		}
		if strings.Contains(body, "leaky") {
			t.Errorf("%s leaked the backend error: %s", path, body)
		}
	}
}

func TestProxy_OpenAIUsesTheCallersKey(t *testing.T) {
	withEnv(t, map[string]string{"LLM_PROXY_OPENAI_KEY": "sk-from-env"})
	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"x","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()
	openaiUpstreamBaseOverride = srv.URL
	defer func() { openaiUpstreamBaseOverride = "" }()

	status, body := proxyPost(t, &fakeBackend{creds: &Credentials{OpenAIKey: "sk-org-key"}},
		"/llm-proxy/openai/v1/chat/completions", `{"model":"gpt-4o-mini","messages":[]}`)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	if gotAuth != "Bearer sk-org-key" {
		t.Errorf("upstream Authorization: got %q want the org's key", gotAuth)
	}
}

func TestProxy_AnthropicPassesTheCallersAWSCredentialsToBedrock(t *testing.T) {
	invoker := &fakeBedrockInvoker{invokeBody: []byte(`{"id":"m","type":"message","role":"assistant","content":[],"usage":{"input_tokens":1,"output_tokens":1}}`)}
	bedrockInvokerOverride = invoker
	defer func() { bedrockInvokerOverride = nil }()

	creds := Credentials{AWS: credentials.NewStaticCredentialsProvider("AKIAORGKEY", "org-secret", "")}
	status, body := proxyPost(t, &fakeBackend{creds: &creds}, "/llm-proxy/anthropic/v1/messages",
		`{"model":"claude-sonnet-5-5","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	if invoker.gotCreds == nil {
		t.Fatal("invoker got no credentials")
	}
	got, err := invoker.gotCreds.Retrieve(context.Background())
	if err != nil {
		t.Fatalf("retrieve: %v", err)
	}
	if got.AccessKeyID != "AKIAORGKEY" || got.SecretAccessKey != "org-secret" {
		t.Errorf("invoker credentials: got %q", got.AccessKeyID)
	}
}

func TestProxy_XAISignsWithTheCallersAWSCredentials(t *testing.T) {
	app, fake, fb := setupXAITest(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"x","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	})
	fb.creds = &Credentials{AWS: credentials.NewStaticCredentialsProvider("AKIAORGKEY", "org-secret", "")}

	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/chat/completions",
		strings.NewReader(`{"model":"xai/grok-4.6","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	if auth := fake.headers.Get("Authorization"); !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKIAORGKEY/") {
		t.Errorf("upstream Authorization not signed with the org's key: %q", auth)
	}
}

// EnvCredentials is what the standalone llmproxy binary uses.
func TestEnvCredentials(t *testing.T) {
	t.Run("prefers the proxy's own OpenAI key", func(t *testing.T) {
		withEnv(t, map[string]string{"RUN_ENV": "DEV", "LLM_PROXY_OPENAI_KEY": "sk-proxy", "OPENAI_API_KEY": "sk-shared"})
		c, err := EnvCredentials(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if c.OpenAIKey != "sk-proxy" {
			t.Errorf("OpenAIKey: got %q want sk-proxy", c.OpenAIKey)
		}
	})
	t.Run("reads the OpenRouter key, the proxy's own first", func(t *testing.T) {
		withEnv(t, map[string]string{"RUN_ENV": "DEV", "LLM_PROXY_OPENROUTER_KEY": "", "OPENROUTER_API_KEY": "sk-or-shared"})
		c, err := EnvCredentials(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if c.OpenRouterKey != "sk-or-shared" {
			t.Errorf("OpenRouterKey: got %q want sk-or-shared", c.OpenRouterKey)
		}
		withEnv(t, map[string]string{"LLM_PROXY_OPENROUTER_KEY": "sk-or-proxy"})
		if c, _ = EnvCredentials(context.Background()); c.OpenRouterKey != "sk-or-proxy" {
			t.Errorf("OpenRouterKey: got %q want sk-or-proxy", c.OpenRouterKey)
		}
	})
	t.Run("falls back to OPENAI_API_KEY and reads static AWS keys in dev", func(t *testing.T) {
		withEnv(t, map[string]string{
			"RUN_ENV": "DEV", "LLM_PROXY_OPENAI_KEY": "", "OPENAI_API_KEY": "sk-shared",
			"AWS_ACCESS_KEY_ID": "AKIATESTDEV", "AWS_SECRET_ACCESS_KEY": "secret-dev",
		})
		c, err := EnvCredentials(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if c.OpenAIKey != "sk-shared" {
			t.Errorf("OpenAIKey: got %q want sk-shared", c.OpenAIKey)
		}
		got, err := c.AWS.Retrieve(context.Background())
		if err != nil {
			t.Fatalf("retrieve: %v", err)
		}
		if got.AccessKeyID != "AKIATESTDEV" {
			t.Errorf("AccessKeyID: got %q", got.AccessKeyID)
		}
	})
}

// The shared SDK client has no credentials of its own; each call must be
// signed with the ones passed to it.
func TestSDKBedrockInvoker_SignsEachCallWithItsOwnCredentials(t *testing.T) {
	var auths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auths = append(auths, r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()

	cfg, err := bedrockSharedConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	inv := &sdkBedrockInvoker{cli: bedrockruntime.NewFromConfig(cfg, func(o *bedrockruntime.Options) {
		o.BaseEndpoint = aws.String(srv.URL)
	})}

	for _, keyID := range []string{"AKIAORGONE", "AKIAORGTWO"} {
		creds := credentials.NewStaticCredentialsProvider(keyID, "secret-"+keyID, "")
		if _, err := inv.InvokeModel(context.Background(), creds, "us.anthropic.claude-sonnet-5-5", []byte(`{}`)); err != nil {
			t.Fatalf("InvokeModel as %s: %v", keyID, err)
		}
	}
	if len(auths) != 2 ||
		!strings.Contains(auths[0], "Credential=AKIAORGONE/") ||
		!strings.Contains(auths[1], "Credential=AKIAORGTWO/") {
		t.Errorf("calls were not signed with their own keys: %q", auths)
	}
}
