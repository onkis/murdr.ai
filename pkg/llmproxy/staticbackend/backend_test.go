package staticbackend

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"tiga-bot/pkg/llmproxy"

	"github.com/google/uuid"
)

func mustNew(t *testing.T, cfg Config) *Backend {
	t.Helper()
	b, err := New(cfg)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return b
}

func TestNew_NoTokensAndNoAuth_Errors(t *testing.T) {
	if _, err := New(Config{}); err == nil {
		t.Fatal("expected error when no tokens are configured and NoAuth is false")
	}
}

func TestAuthenticate_AcceptsConfiguredToken(t *testing.T) {
	b := mustNew(t, Config{Tokens: []string{"tok-one", "tok-two"}})
	ac, err := b.Authenticate(context.Background(), "tok-two")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if ac.AgentID == uuid.Nil || ac.OrgID == uuid.Nil || ac.UserID == uuid.Nil {
		t.Errorf("ids should be non-nil: %+v", ac)
	}
}

func TestAuthenticate_RejectsUnknownToken(t *testing.T) {
	b := mustNew(t, Config{Tokens: []string{"tok-one"}})
	if _, err := b.Authenticate(context.Background(), "tok-nope"); err == nil {
		t.Fatal("expected unknown token to be rejected")
	}
}

func TestAuthenticate_EmptyBearer_MissingAPIKey(t *testing.T) {
	b := mustNew(t, Config{Tokens: []string{"tok-one"}})
	_, err := b.Authenticate(context.Background(), "")
	if err == nil || err.Error() != "missing api key" {
		t.Fatalf("err: got %v want 'missing api key'", err)
	}
}

func TestAuthenticate_IdentityIsDeterministicPerToken(t *testing.T) {
	a := mustNew(t, Config{Tokens: []string{"tok-one", "tok-two"}})
	b := mustNew(t, Config{Tokens: []string{"tok-one", "tok-two"}})
	ac1, _ := a.Authenticate(context.Background(), "tok-one")
	ac2, _ := b.Authenticate(context.Background(), "tok-one")
	other, _ := a.Authenticate(context.Background(), "tok-two")
	if ac1 != ac2 {
		t.Errorf("same token should map to the same identity: %+v vs %+v", ac1, ac2)
	}
	if ac1.AgentID == other.AgentID {
		t.Errorf("different tokens should map to different identities")
	}
	if ac1.AgentID != ac1.OrgID || ac1.AgentID != ac1.UserID {
		t.Errorf("agent/org/user ids should all be the token identity: %+v", ac1)
	}
}

func TestAuthenticate_NoAuthAcceptsAnything(t *testing.T) {
	b := mustNew(t, Config{NoAuth: true})
	for _, bearer := range []string{"", "whatever"} {
		if _, err := b.Authenticate(context.Background(), bearer); err != nil {
			t.Errorf("NoAuth should accept %q: %v", bearer, err)
		}
	}
}

func TestOverLimit_AlwaysFalse(t *testing.T) {
	b := mustNew(t, Config{NoAuth: true})
	over, err := b.OverLimit(context.Background(), llmproxy.AgentCtx{})
	if err != nil || over {
		t.Fatalf("OverLimit: got (%v, %v) want (false, nil)", over, err)
	}
}

func TestLoadSecrets_BearerPlusEnvSecrets(t *testing.T) {
	t.Setenv("MY_API_KEY", "abcdefgh12345678")
	b := mustNew(t, Config{Tokens: []string{"tok-one-long"}, ScrubEnv: []string{"MY_API_KEY"}})
	secs, err := b.LoadSecrets(context.Background(), llmproxy.AgentCtx{}, "tok-one-long")
	if err != nil {
		t.Fatalf("LoadSecrets: %v", err)
	}
	got := map[string]llmproxy.Secret{}
	for _, s := range secs {
		got[s.Name] = s
	}
	if s, ok := got["PROXY_TOKEN"]; !ok || s.Value != "tok-one-long" || s.Placeholder != "TIGABOT_SECRET_PROXY_TOKEN" {
		t.Errorf("PROXY_TOKEN secret: %+v (present=%v)", s, ok)
	}
	if s, ok := got["MY_API_KEY"]; !ok || s.Value != "abcdefgh12345678" || s.Placeholder != "TIGABOT_SECRET_MY_API_KEY" {
		t.Errorf("MY_API_KEY secret: %+v (present=%v)", s, ok)
	}
	if len(secs) != 2 {
		t.Errorf("want exactly 2 secrets, got %d", len(secs))
	}
}

func TestLoadSecrets_ShortBearerIsNotScrubbed(t *testing.T) {
	b := mustNew(t, Config{Tokens: []string{"short"}})
	secs, err := b.LoadSecrets(context.Background(), llmproxy.AgentCtx{}, "short")
	if err != nil {
		t.Fatalf("LoadSecrets: %v", err)
	}
	if len(secs) != 0 {
		t.Errorf("a bearer below the minimum scrub length must be skipped, got %+v", secs)
	}
}

func TestNew_ScrubEnvUnset_Errors(t *testing.T) {
	t.Setenv("DEFINITELY_UNSET_SECRET", "")
	if _, err := New(Config{NoAuth: true, ScrubEnv: []string{"DEFINITELY_UNSET_SECRET"}}); err == nil {
		t.Fatal("expected error for an unset --scrub-env variable")
	}
}

func TestNew_ScrubEnvUnscrubbable_Errors(t *testing.T) {
	t.Setenv("HAS_SPACE", "abc def ghi jkl")
	if _, err := New(Config{NoAuth: true, ScrubEnv: []string{"HAS_SPACE"}}); err == nil {
		t.Fatal("expected error for a value that cannot be scrubbed at the byte level")
	}
}

func TestRecordUsage_WritesOneJSONLine(t *testing.T) {
	var out bytes.Buffer
	b := mustNew(t, Config{Tokens: []string{"tok-one"}, UsageOut: &out})
	ac, _ := b.Authenticate(context.Background(), "tok-one")
	b.RecordUsage(context.Background(), ac, llmproxy.Usage{
		Model: "gpt-4o-mini", PromptTokens: 10, CompletionTokens: 5, TotalTokens: 15,
		CacheReadTokens: 1, CacheCreateTokens: 2, ReasoningTokens: 3,
	})
	line := strings.TrimSpace(out.String())
	if strings.Count(line, "\n") != 0 {
		t.Fatalf("want exactly one line, got: %q", out.String())
	}
	var rec map[string]any
	if err := json.Unmarshal([]byte(line), &rec); err != nil {
		t.Fatalf("not JSON: %v: %q", err, line)
	}
	want := map[string]any{
		"agent_id": ac.AgentID.String(), "model": "gpt-4o-mini",
		"prompt_tokens": 10.0, "completion_tokens": 5.0, "total_tokens": 15.0,
		"cache_read_tokens": 1.0, "cache_create_tokens": 2.0, "reasoning_tokens": 3.0,
	}
	for k, v := range want {
		if rec[k] != v {
			t.Errorf("%s: got %v want %v", k, rec[k], v)
		}
	}
	if _, ok := rec["ts"].(string); !ok {
		t.Errorf("ts missing or not a string: %v", rec["ts"])
	}
}

// The CLI has one set of provider keys for every caller, from its environment.
func TestProviderCredentials_ComeFromTheEnvironment(t *testing.T) {
	t.Setenv("RUN_ENV", "DEV")
	t.Setenv("LLM_PROXY_OPENAI_KEY", "sk-cli-key")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIACLIKEY")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "cli-secret")
	b := mustNew(t, Config{NoAuth: true})

	creds, err := b.ProviderCredentials(context.Background(), llmproxy.AgentCtx{})
	if err != nil {
		t.Fatalf("ProviderCredentials: %v", err)
	}
	if creds.OpenAIKey != "sk-cli-key" {
		t.Errorf("OpenAIKey: got %q want sk-cli-key", creds.OpenAIKey)
	}
	if creds.AWS == nil {
		t.Fatal("AWS credentials are nil")
	}
	got, err := creds.AWS.Retrieve(context.Background())
	if err != nil {
		t.Fatalf("retrieve: %v", err)
	}
	if got.AccessKeyID != "AKIACLIKEY" {
		t.Errorf("AccessKeyID: got %q want AKIACLIKEY", got.AccessKeyID)
	}
}
