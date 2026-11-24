package llmproxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gofiber/fiber/v3"
)

func TestOpenAIExtractor_Streaming(t *testing.T) {
	raw, err := os.ReadFile("testdata/openai_stream.sse")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	ex := newOpenAIExtractor()
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	sc.Split(splitSSEEvents)
	for sc.Scan() {
		_, data := parseSSEEvent(sc.Bytes())
		ex.Feed("", data)
	}
	u, ok := ex.Result()
	if !ok {
		t.Fatal("expected ok=true")
	}
	if u.Model != "gpt-4o-mini" {
		t.Errorf("model: got %q", u.Model)
	}
	if u.PromptTokens != 12 || u.CompletionTokens != 8 {
		t.Errorf("tokens: got %+v", u)
	}
}

func TestOpenAIExtractor_NonStreaming(t *testing.T) {
	body, err := os.ReadFile("testdata/openai_non_stream.json")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	ex := newOpenAIExtractor()
	ex.ParseBody(body)
	u, ok := ex.Result()
	if !ok {
		t.Fatal("expected ok=true")
	}
	if u.PromptTokens != 50 || u.CompletionTokens != 20 {
		t.Errorf("tokens: got %+v", u)
	}
}

// --- secret scrubbing through the HTTP proxy path ---

// fakeOpenAIUpstream serves canned SSE events (or a JSON body) and records the
// request body it received. Set via openaiUpstreamBaseOverride.
func fakeOpenAIUpstream(t *testing.T, contentType string, chunks ...string) (*httptest.Server, *[]byte) {
	t.Helper()
	var got []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, _ = io.ReadAll(r.Body)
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
	openaiUpstreamBaseOverride = srv.URL
	t.Cleanup(func() { openaiUpstreamBaseOverride = "" })
	return srv, &got
}

func openaiProxyRequest(t *testing.T, fb *fakeBackend, path, body string) []byte {
	t.Helper()
	app := fiber.New()
	Register(app, fb)
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("status %d: %s", resp.StatusCode, out)
	}
	return out
}

func TestProxy_OpenAIChat_Streaming_RestoresSplitPlaceholder(t *testing.T) {
	fb := &fakeBackend{}
	secs := testSecrets(t)
	ph := placeholderFor("TIGA_API_KEY")
	withEnv(t, map[string]string{"LLM_PROXY_OPENAI_KEY": "sk-test"})
	fb.secrets = secs

	_, got := fakeOpenAIUpstream(t, "text/event-stream",
		"data: "+string(contentDelta("key="+ph[:10]))+"\n\n",
		"data: "+string(contentDelta(ph[10:]+" ok"))+"\n\n",
		"data: "+string(chatChunk(`{}`, "stop"))+"\n\n",
		`data: {"id":"cc1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`+"\n\n",
		"data: [DONE]\n\n",
	)

	body := openaiProxyRequest(t, fb, "/llm-proxy/openai/v1/chat/completions",
		`{"model":"gpt-4o-mini","stream":true,"messages":[{"role":"user","content":"TIGA_API_KEY=`+testTigaValue+`"}]}`)

	if bytes.Contains(*got, []byte(testTigaValue)) || !bytes.Contains(*got, []byte(ph)) {
		t.Errorf("upstream body not scrubbed: %s", *got)
	}
	if bytes.Contains(body, []byte(placeholderPrefix)) {
		t.Errorf("placeholder leaked: %s", body)
	}
	if bytes.Contains(body, []byte("event:")) {
		t.Errorf("chat stream must stay data-only: %s", body)
	}
	var text strings.Builder
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Split(splitSSEEvents)
	var last []byte
	for sc.Scan() {
		_, data := parseSSEEvent(sc.Bytes())
		last = append([]byte(nil), data...)
		if bytes.Equal(data, []byte("[DONE]")) || bytes.Contains(data, []byte(`"choices":[]`)) {
			continue
		}
		p := parseChat(t, data)
		if c := p.Choices[0].Delta.Content; c != nil {
			text.WriteString(*c)
		}
	}
	if got, want := text.String(), "key="+testTigaValue+" ok"; got != want {
		t.Errorf("content: got %q want %q", got, want)
	}
	if !bytes.Equal(last, []byte("[DONE]")) {
		t.Errorf("last event should be [DONE], got %s", last)
	}
}

func TestProxy_OpenAIResponses_Streaming_KeepsEventLines(t *testing.T) {
	fb := &fakeBackend{}
	secs := testSecrets(t)
	ph := placeholderFor("PROXY_TOKEN")
	withEnv(t, map[string]string{"LLM_PROXY_OPENAI_KEY": "sk-test"})
	fb.secrets = secs

	ev := func(name string, fields map[string]any) string {
		e := respEvent(name, fields)
		return "event: " + e.Name + "\ndata: " + string(e.Data) + "\n\n"
	}
	full := "tok=" + ph
	_, got := fakeOpenAIUpstream(t, "text/event-stream",
		ev("response.created", map[string]any{"response": map[string]any{"id": "r1"}}),
		ev("response.output_text.delta", map[string]any{"item_id": "m1", "output_index": 0, "content_index": 0, "delta": "tok=" + ph[:8]}),
		ev("response.output_text.delta", map[string]any{"item_id": "m1", "output_index": 0, "content_index": 0, "delta": ph[8:]}),
		ev("response.output_text.done", map[string]any{"item_id": "m1", "output_index": 0, "content_index": 0, "text": full}),
		ev("response.completed", map[string]any{"response": map[string]any{"id": "r1", "model": "gpt-6-luna", "output": []map[string]any{{"id": "m1", "content": []map[string]any{{"text": full}}}}, "usage": map[string]any{"input_tokens": 3, "output_tokens": 4, "total_tokens": 7}}}),
	)

	body := openaiProxyRequest(t, fb, "/llm-proxy/openai/v1/responses",
		`{"model":"gpt-6-luna","stream":true,"input":"token `+testTokenValue+`"}`)

	if bytes.Contains(*got, []byte(testTokenValue)) || !bytes.Contains(*got, []byte(ph)) {
		t.Errorf("upstream body not scrubbed: %s", *got)
	}
	if bytes.Contains(body, []byte(placeholderPrefix)) {
		t.Errorf("placeholder leaked: %s", body)
	}
	seen := map[string]int{}
	var text strings.Builder
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Split(splitSSEEvents)
	for sc.Scan() {
		name, data := parseSSEEvent(sc.Bytes())
		seen[name]++
		switch name {
		case "response.output_text.delta":
			var d struct {
				Delta string `json:"delta"`
			}
			_ = json.Unmarshal(data, &d)
			text.WriteString(d.Delta)
		case "response.output_text.done", "response.completed":
			if !bytes.Contains(data, []byte("tok="+testTokenValue)) {
				t.Errorf("%s not restored: %s", name, data)
			}
		}
	}
	for _, name := range []string{"response.created", "response.output_text.delta", "response.output_text.done", "response.completed"} {
		if seen[name] == 0 {
			t.Errorf("event line %q missing from proxied stream:\n%s", name, body)
		}
	}
	if text.String() != "tok="+testTokenValue {
		t.Errorf("delta text: %q", text.String())
	}
}

func TestProxy_OpenAI_NonStreaming_Restores(t *testing.T) {
	fb := &fakeBackend{}
	secs := testSecrets(t)
	ph := placeholderFor("TIGA_API_KEY")
	withEnv(t, map[string]string{"LLM_PROXY_OPENAI_KEY": "sk-test"})
	fb.secrets = secs

	upstream := `{"id":"cc1","object":"chat.completion","model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"key ` + ph + `","tool_calls":[{"id":"call_1","type":"function","function":{"name":"bash","arguments":"{\"cmd\":\"curl -H 'X: ` + ph + `'\"}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	_, got := fakeOpenAIUpstream(t, "application/json", upstream)

	body := openaiProxyRequest(t, fb, "/llm-proxy/openai/v1/chat/completions",
		`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"`+testTigaValue+`"}]}`)

	if bytes.Contains(*got, []byte(testTigaValue)) || !bytes.Contains(*got, []byte(ph)) {
		t.Errorf("upstream body not scrubbed: %s", *got)
	}
	if !bytes.Contains(body, []byte(`"content":"key `+testTigaValue+`"`)) {
		t.Errorf("message.content not restored: %s", body)
	}
	if !bytes.Contains(body, []byte(`X: `+testTigaValue+`'`)) {
		t.Errorf("tool_calls arguments not restored: %s", body)
	}
	if bytes.Contains(body, []byte(placeholderPrefix)) {
		t.Errorf("placeholder leaked: %s", body)
	}
}

func TestProxy_OpenAIChat_ScrubsUnicodeEscapedSecret(t *testing.T) {
	fb := &fakeBackend{secrets: testSecrets(t)}
	ph := placeholderFor("TIGA_API_KEY")
	withEnv(t, map[string]string{"LLM_PROXY_OPENAI_KEY": "sk-test"})

	upstream := `{"id":"cc1","object":"chat.completion","model":"gpt-4o-mini","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
	_, got := fakeOpenAIUpstream(t, "application/json", upstream)

	toolOut := `{"stdout":"TIGA_API_KEY=` + escapeOne(testTigaValue, 'A', true) + `"}`
	openaiProxyRequest(t, fb, "/llm-proxy/openai/v1/chat/completions",
		`{"model":"gpt-4o-mini","messages":[{"role":"user","content":"env is `+escapeAll(testTigaValue)+`"},{"role":"tool","tool_call_id":"c1","content":`+jsonString(t, toolOut)+`}]}`)

	assertNoDecodedSecret(t, *got, testTigaValue)
	if n := bytes.Count(*got, []byte(ph)); n != 2 {
		t.Errorf("expected the placeholder twice in the upstream body, got %d: %s", n, *got)
	}
}
