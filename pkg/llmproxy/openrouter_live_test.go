package llmproxy

import (
	"os"
	"strings"
	"testing"
)

// liveOpenRouterModel is a cheap model for the live check.
const liveOpenRouterModel = "deepseek/deepseek-v4.1-flash"

// TestLive_OpenRouter sends real requests through the proxy route to
// openrouter.ai. It needs a key in $OPENROUTER and is skipped without one.
// It checks what the unit tests can only assume: the upstream path, that the
// key is accepted, and that usage comes back with a dollar cost on both a
// plain and a streamed reply.
func TestLive_OpenRouter(t *testing.T) {
	key := os.Getenv("OPENROUTER")
	if key == "" {
		t.Skip("OPENROUTER is not set")
	}
	for _, tc := range []struct{ name, body string }{
		{"non-streaming", `{"model":"` + liveOpenRouterModel + `","max_tokens":16,"messages":[{"role":"user","content":"Reply with the word ok."}]}`},
		{"streaming", `{"model":"` + liveOpenRouterModel + `","max_tokens":16,"stream":true,"messages":[{"role":"user","content":"Reply with the word ok."}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fb := &fakeBackend{creds: &Credentials{OpenRouterKey: key}}
			status, body := proxyPost(t, fb, "/llm-proxy/openrouter/v1/chat/completions", tc.body)
			if status != 200 {
				t.Fatalf("status %d: %s", status, strings.ReplaceAll(body, key, "[key]"))
			}
			if len(fb.recorded) != 1 {
				t.Fatalf("recorded %d usage rows, want 1; body: %.300s", len(fb.recorded), body)
			}
			u := fb.recorded[0]
			t.Logf("usage: model=%s prompt=%d completion=%d costUSD=%g", u.Model, u.PromptTokens, u.CompletionTokens, u.CostUSD)
			if !strings.HasPrefix(u.Model, "openrouter/deepseek/") {
				t.Errorf("usage model: got %q", u.Model)
			}
			if u.PromptTokens == 0 || u.CompletionTokens == 0 {
				t.Errorf("token counts missing: %+v", u)
			}
			if u.CostUSD <= 0 {
				t.Errorf("OpenRouter reported no cost: %+v", u)
			}
		})
	}
}
