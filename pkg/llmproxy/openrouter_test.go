package llmproxy

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// fakeOpenRouter is an upstream that records the request and answers with
// the given content type and chunks.
type fakeOpenRouter struct {
	path string
	auth string
	body []byte
}

func newFakeOpenRouter(t *testing.T, contentType string, chunks ...string) *fakeOpenRouter {
	t.Helper()
	f := &fakeOpenRouter{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.path = r.URL.Path
		f.auth = r.Header.Get("Authorization")
		f.body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", contentType)
		w.WriteHeader(200)
		fl, _ := w.(http.Flusher)
		for _, c := range chunks {
			_, _ = w.Write([]byte(c))
			if fl != nil {
				fl.Flush()
			}
		}
	}))
	t.Cleanup(srv.Close)
	// The real base ends in /api/v1; the route's own /v1 must not be added to it.
	openrouterUpstreamBaseOverride = srv.URL + "/api/v1"
	t.Cleanup(func() { openrouterUpstreamBaseOverride = "" })
	return f
}

func TestProxy_OpenRouterChat_ForwardsWithTheOrgsKeyAndRecordsCost(t *testing.T) {
	up := newFakeOpenRouter(t, "application/json",
		`{"id":"gen-1","model":"google/gemini-2.5-pro","choices":[{"message":{"role":"assistant","content":"hi"}}],`+
			`"usage":{"prompt_tokens":120,"completion_tokens":30,"total_tokens":150,"cost":0.0123}}`)
	fb := &fakeBackend{creds: &Credentials{OpenRouterKey: "sk-or-org-key", OpenAIKey: "sk-openai-must-not-be-used"}}

	status, body := proxyPost(t, fb, "/llm-proxy/openrouter/v1/chat/completions",
		`{"model":"google/gemini-2.5-pro","messages":[{"role":"user","content":"hi"}]}`)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	if up.path != "/api/v1/chat/completions" {
		t.Errorf("upstream path: got %q want /api/v1/chat/completions", up.path)
	}
	if up.auth != "Bearer sk-or-org-key" {
		t.Errorf("upstream Authorization: got %q want the org's OpenRouter key", up.auth)
	}
	if !bytes.Contains(up.body, []byte(`"model":"google/gemini-2.5-pro"`)) {
		t.Errorf("model must reach OpenRouter unchanged: %s", up.body)
	}
	if len(fb.recorded) != 1 {
		t.Fatalf("recorded %d usage rows, want 1", len(fb.recorded))
	}
	u := fb.recorded[0]
	if u.Model != "openrouter/google/gemini-2.5-pro" {
		t.Errorf("usage model: got %q want the openrouter/ id", u.Model)
	}
	if u.PromptTokens != 120 || u.CompletionTokens != 30 {
		t.Errorf("tokens: got %d/%d want 120/30", u.PromptTokens, u.CompletionTokens)
	}
	if u.CostUSD != 0.0123 {
		t.Errorf("CostUSD: got %v want 0.0123", u.CostUSD)
	}
}

// OpenRouter sends SSE comment lines while it waits for the model, and puts
// usage with cost on the last chunk.
func TestProxy_OpenRouterChat_Streaming(t *testing.T) {
	up := newFakeOpenRouter(t, "text/event-stream",
		": OPENROUTER PROCESSING\n\n",
		`data: {"id":"gen-1","model":"deepseek/deepseek-chat","choices":[{"index":0,"delta":{"content":"hel"}}]}`+"\n\n",
		": OPENROUTER PROCESSING\n\n",
		`data: {"id":"gen-1","model":"deepseek/deepseek-chat","choices":[{"index":0,"delta":{"content":"lo"},"finish_reason":"stop"}]}`+"\n\n",
		`data: {"id":"gen-1","model":"deepseek/deepseek-chat","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],`+
			`"usage":{"prompt_tokens":10,"completion_tokens":2,"total_tokens":12,"cost":0.00042}}`+"\n\n",
		"data: [DONE]\n\n",
	)
	fb := &fakeBackend{}

	status, body := proxyPost(t, fb, "/llm-proxy/openrouter/v1/chat/completions",
		`{"model":"deepseek/deepseek-chat","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	if up.auth != "Bearer sk-or-test" {
		t.Errorf("upstream Authorization: got %q", up.auth)
	}
	if !strings.Contains(body, `"content":"hel"`) || !strings.Contains(body, `"content":"lo"`) || !strings.Contains(body, "[DONE]") {
		t.Errorf("stream not forwarded intact: %s", body)
	}
	if len(fb.recorded) != 1 {
		t.Fatalf("recorded %d usage rows, want 1", len(fb.recorded))
	}
	u := fb.recorded[0]
	if u.Model != "openrouter/deepseek/deepseek-chat" || u.PromptTokens != 10 || u.CompletionTokens != 2 || u.CostUSD != 0.00042 {
		t.Errorf("usage: got %+v", u)
	}
}

func TestProxy_OpenRouterResponses_RecordsCostFromCompletedEvent(t *testing.T) {
	up := newFakeOpenRouter(t, "text/event-stream",
		`event: response.completed`+"\n"+
			`data: {"type":"response.completed","response":{"model":"qwen/qwen3-max","usage":{"input_tokens":7,"output_tokens":3,"total_tokens":10,"cost":0.002}}}`+"\n\n",
	)
	fb := &fakeBackend{}

	status, body := proxyPost(t, fb, "/llm-proxy/openrouter/v1/responses", `{"model":"qwen/qwen3-max","stream":true,"input":"hi"}`)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	if up.path != "/api/v1/responses" {
		t.Errorf("upstream path: got %q want /api/v1/responses", up.path)
	}
	if len(fb.recorded) != 1 || fb.recorded[0].CostUSD != 0.002 || fb.recorded[0].PromptTokens != 7 {
		t.Errorf("usage: got %+v", fb.recorded)
	}
}

func TestProxy_OpenRouter_ScrubsSecretsAndRestoresThem(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")
	up := newFakeOpenRouter(t, "application/json",
		`{"id":"gen-1","model":"x/y","choices":[{"message":{"role":"assistant","content":"key=`+ph+`"}}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2,"cost":0.001}}`)
	fb := &fakeBackend{secrets: secs}

	status, body := proxyPost(t, fb, "/llm-proxy/openrouter/v1/chat/completions",
		`{"model":"x/y","messages":[{"role":"user","content":"MURDR_API_KEY=`+testTigaValue+`"}]}`)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	if bytes.Contains(up.body, []byte(testTigaValue)) || !bytes.Contains(up.body, []byte(ph)) {
		t.Errorf("secret reached OpenRouter unscrubbed: %s", up.body)
	}
	if !strings.Contains(body, testTigaValue) {
		t.Errorf("placeholder not restored in the reply: %s", body)
	}
}

// OpenAI itself reports no cost, so its usage keeps CostUSD at zero and is
// priced from the token table as before.
func TestProxy_OpenAIUsageHasNoCost(t *testing.T) {
	fakeOpenAIUpstream(t, "application/json",
		`{"id":"x","model":"gpt-5.5-2026-04-23","choices":[],"usage":{"prompt_tokens":5,"completion_tokens":1,"total_tokens":6}}`)
	fb := &fakeBackend{}
	status, body := proxyPost(t, fb, "/llm-proxy/openai/v1/chat/completions", `{"model":"gpt-5.5","messages":[]}`)
	if status != 200 {
		t.Fatalf("status %d: %s", status, body)
	}
	if len(fb.recorded) != 1 || fb.recorded[0].CostUSD != 0 || fb.recorded[0].Model != "gpt-5.5-2026-04-23" {
		t.Errorf("usage: got %+v", fb.recorded)
	}
}

// pi asks its OpenRouter base URL for GET /models/user to narrow its model
// list to what the key may use, and keeps its whole list on a 404. The proxy
// must answer that 404 itself: the server it is mounted on answers unknown
// GETs with the web app's HTML, which pi cannot parse.
func TestProxy_OpenRouterModelsUserIs404(t *testing.T) {
	app := fiber.New()
	Register(app, &fakeBackend{})
	// Stands in for the server's catch-all page route.
	app.Get("/*", func(c fiber.Ctx) error { return c.Type("html").SendString("<html>app</html>") })

	req := httptest.NewRequest("GET", "/llm-proxy/openrouter/v1/models/user", nil)
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("status: got %d want 404 (%s)", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"error"`) || strings.Contains(string(body), "<html>") {
		t.Errorf("want a JSON error body, got: %s", body)
	}
}
