package llmproxy

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/gofiber/fiber/v3"
)

// fakeBedrockOpenAI stands in for bedrock-runtime's /openai/v1 endpoint and
// records the last request it saw.
type fakeBedrockOpenAI struct {
	mu      sync.Mutex
	path    string
	headers http.Header
	body    []byte
	calls   int
	respond func(w http.ResponseWriter)
}

func (f *fakeBedrockOpenAI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	f.mu.Lock()
	f.calls++
	f.path = r.URL.Path
	f.headers = r.Header.Clone()
	f.body = b
	f.mu.Unlock()
	f.respond(w)
}

func setupXAITest(t *testing.T, respond func(w http.ResponseWriter)) (*fiber.App, *fakeBedrockOpenAI, *fakeBackend) {
	t.Helper()
	fake := &fakeBedrockOpenAI{respond: respond}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	xaiUpstreamBaseOverride = srv.URL + "/openai"
	t.Cleanup(func() { xaiUpstreamBaseOverride = "" })

	withEnv(t, map[string]string{
		"RUN_ENV":                  "DEV",
		"AWS_ACCESS_KEY_ID":        "AKIATESTKEY",
		"AWS_SECRET_ACCESS_KEY":    "testsecret",
		"LLM_PROXY_BEDROCK_REGION": "us-east-1",
	})

	fb := &fakeBackend{}

	app := fiber.New()
	Register(app, fb)
	return app, fake, fb
}

func TestProxy_XAIStreaming_ForwardsToBedrockSignedAndTracksUsage(t *testing.T) {
	stream := "data: {\"id\":\"cc1\",\"object\":\"chat.completion.chunk\",\"model\":\"us.xai.grok-4.6\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"}}]}\n\n" +
		"data: {\"id\":\"cc1\",\"object\":\"chat.completion.chunk\",\"model\":\"us.xai.grok-4.6\",\"choices\":[],\"usage\":{\"prompt_tokens\":12,\"completion_tokens\":8,\"total_tokens\":20}}\n\n" +
		"data: [DONE]\n\n"
	app, fake, fb := setupXAITest(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(stream))
	})

	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/chat/completions",
		strings.NewReader(`{"model":"xai/grok-4.6","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 200 {
		t.Fatalf("status: got %d want 200; body: %s", resp.StatusCode, body)
	}
	if !strings.Contains(string(body), `"content":"hi"`) || !strings.Contains(string(body), "data: [DONE]") {
		t.Errorf("SSE not passed through; body: %s", body)
	}

	if fake.path != "/openai/v1/chat/completions" {
		t.Errorf("upstream path: got %q", fake.path)
	}
	var sent map[string]any
	if err := json.Unmarshal(fake.body, &sent); err != nil {
		t.Fatalf("unmarshal sent body: %v (%s)", err, fake.body)
	}
	if sent["model"] != "us.xai.grok-4.6" {
		t.Errorf("sent model: got %v want us.xai.grok-4.6", sent["model"])
	}
	if !bytes.Contains(fake.body, []byte(`"stream_options":{"include_usage":true}`)) {
		t.Errorf("stream_options not injected; body: %s", fake.body)
	}
	if auth := fake.headers.Get("Authorization"); !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKIATESTKEY/") || !strings.Contains(auth, "/us-east-1/bedrock/aws4_request") {
		t.Errorf("Authorization not SigV4 for bedrock: %q", auth)
	}
	if fake.headers.Get("X-Amz-Date") == "" {
		t.Errorf("X-Amz-Date missing; headers: %v", fake.headers)
	}

	if len(fb.recorded) != 1 {
		t.Fatalf("expected 1 Usage record, got %d", len(fb.recorded))
	}
	got := fb.recorded[0]
	if got.Model != "grok-4.6" {
		t.Errorf("usage Model: got %q want grok-4.6", got.Model)
	}
	if got.PromptTokens != 12 || got.CompletionTokens != 8 {
		t.Errorf("usage tokens: %+v", got)
	}
}

func TestProxy_XAIResponses_ForwardsNonStreamWithoutStreamOptions(t *testing.T) {
	app, fake, fb := setupXAITest(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"id":"resp_1","object":"response","model":"us.xai.grok-4.6","output":[],"usage":{"input_tokens":30,"output_tokens":5,"total_tokens":35}}`))
	})

	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/responses",
		strings.NewReader(`{"model":"grok-4.6","input":"hi"}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 200 {
		t.Fatalf("status: got %d want 200; body: %s", resp.StatusCode, body)
	}
	if !bytes.Contains(body, []byte(`"id":"resp_1"`)) {
		t.Errorf("response not passed through; body: %s", body)
	}
	if fake.path != "/openai/v1/responses" {
		t.Errorf("upstream path: got %q", fake.path)
	}
	if bytes.Contains(fake.body, []byte("stream_options")) {
		t.Errorf("stream_options must not be injected on /v1/responses; body: %s", fake.body)
	}
	if !bytes.Contains(fake.body, []byte(`"model":"us.xai.grok-4.6"`)) {
		t.Errorf("model not rewritten; body: %s", fake.body)
	}
	if len(fb.recorded) != 1 || fb.recorded[0].Model != "grok-4.6" || fb.recorded[0].PromptTokens != 30 || fb.recorded[0].CompletionTokens != 5 {
		t.Errorf("usage: %+v", fb.recorded)
	}
}

func TestProxy_XAIGrok47_RewritesToBedrockProfileAndTracksBareName(t *testing.T) {
	app, fake, fb := setupXAITest(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"id":"cc47","object":"chat.completion","model":"us.xai.grok-4.7","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":2,"total_tokens":5}}`))
	})

	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/chat/completions",
		strings.NewReader(`{"model":"xai/grok-4.7","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 200 {
		t.Fatalf("status: got %d want 200; body: %s", resp.StatusCode, body)
	}
	if !bytes.Contains(fake.body, []byte(`"model":"us.xai.grok-4.7"`)) {
		t.Errorf("sent model not rewritten to us.xai.grok-4.7; body: %s", fake.body)
	}
	if len(fb.recorded) != 1 || fb.recorded[0].Model != "grok-4.7" {
		t.Errorf("usage: got %+v want one record with Model grok-4.7", fb.recorded)
	}
}

func TestProxy_XAIUnknownModel_Returns404WithoutCallingUpstream(t *testing.T) {
	app, fake, _ := setupXAITest(t, func(w http.ResponseWriter) { w.WriteHeader(200) })

	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/chat/completions",
		strings.NewReader(`{"model":"xai/grok-9","messages":[]}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 404 {
		t.Errorf("status: got %d want 404", resp.StatusCode)
	}
	if !bytes.Contains(body, []byte(`"model_not_found"`)) || !bytes.Contains(body, []byte(`"error"`)) {
		t.Errorf("expected OpenAI-shaped model_not_found error, got: %s", body)
	}
	if fake.calls != 0 {
		t.Errorf("upstream should not be called, got %d calls", fake.calls)
	}
}

func TestProxy_XAIMissingBearer_Returns401(t *testing.T) {
	app := fiber.New()
	Register(app, &fakeBackend{})
	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/chat/completions", strings.NewReader(`{}`))
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 401 {
		t.Errorf("status: got %d want 401", resp.StatusCode)
	}
}

// Intermediaries in front of the proxy (tunnel, ALB) add x-forwarded-for and
// x-real-ip, and AWS's front door appends the connecting IP to x-forwarded-for
// after we sign. Any such header in the signed set guarantees a signature
// mismatch, so the xai path must send a fixed, minimal header set.
func TestProxy_XAI_DoesNotForwardHopHeadersIntoSignature(t *testing.T) {
	app, fake, _ := setupXAITest(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{"id":"cc2","object":"chat.completion","model":"us.xai.grok-4.6","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	})

	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/chat/completions",
		strings.NewReader(`{"model":"xai/grok-4.6","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", "32.188.106.129")
	req.Header.Set("X-Real-Ip", "32.188.106.129")
	req.Header.Set("Accept-Encoding", "gzip, deflate, br, zstd")
	req.Header.Set("X-Stainless-Lang", "js")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("status: got %d want 200", resp.StatusCode)
	}

	for _, h := range []string{"X-Forwarded-For", "X-Real-Ip", "Accept-Encoding", "X-Stainless-Lang"} {
		if v := fake.headers.Get(h); v != "" {
			t.Errorf("hop header %s forwarded upstream with value %q", h, v)
		}
	}
	if ct := fake.headers.Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type: got %q", ct)
	}
	auth := fake.headers.Get("Authorization")
	const wantSigned = "SignedHeaders=accept;content-length;content-type;host;x-amz-date,"
	if !strings.Contains(auth, wantSigned) {
		t.Errorf("signed header set: want %q in %q", wantSigned, auth)
	}
}

// --- tool-call coalescing ---

// runCoalescer feeds every SSE event in raw through a fresh coalescer and
// returns the emitted data payloads in order.
func runCoalescer(t *testing.T, raw []byte) [][]byte {
	t.Helper()
	x := newXAIToolCallCoalescer()
	var out [][]byte
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	sc.Split(splitSSEEvents)
	for sc.Scan() {
		name, data := parseSSEEvent(sc.Bytes())
		out = append(out, x.Transform(name, data)...)
	}
	return out
}

type coalescedChunk struct {
	Choices []struct {
		Delta struct {
			Content   *string `json:"content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Type     string `json:"type"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Model string `json:"model"`
}

func TestXAIToolCallCoalescer_MergesSplitDeltas(t *testing.T) {
	raw, err := os.ReadFile("testdata/xai_bedrock_toolcall_stream.sse")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	out := runCoalescer(t, raw)

	var toolChunks []coalescedChunk
	var toolPos, finishPos = -1, -1
	for i, p := range out {
		if bytes.Equal(bytes.TrimSpace(p), []byte("[DONE]")) {
			continue
		}
		var c coalescedChunk
		if err := json.Unmarshal(p, &c); err != nil {
			t.Fatalf("output %d not JSON: %v (%s)", i, err, p)
		}
		if len(c.Choices) == 1 && len(c.Choices[0].Delta.ToolCalls) > 0 {
			toolChunks = append(toolChunks, c)
			toolPos = i
		}
		if len(c.Choices) == 1 && c.Choices[0].FinishReason != nil {
			finishPos = i
			if c.Usage == nil || c.Usage.PromptTokens != 119 || c.Usage.CompletionTokens != 615 {
				t.Errorf("finish chunk lost usage: %+v", c.Usage)
			}
		}
	}
	if len(toolChunks) != 1 {
		t.Fatalf("expected exactly 1 tool_calls chunk, got %d; outputs: %s", len(toolChunks), bytes.Join(out, []byte("\n")))
	}
	tc := toolChunks[0].Choices[0].Delta.ToolCalls
	if len(tc) != 1 {
		t.Fatalf("expected 1 tool call, got %d", len(tc))
	}
	if tc[0].Index != 0 || tc[0].ID != "call_0" || tc[0].Type != "function" || tc[0].Function.Name != "view" ||
		tc[0].Function.Arguments != `{"command":"ls","path":"/memories"}` {
		t.Errorf("merged tool call wrong: %+v", tc[0])
	}
	if toolChunks[0].Model != "us.xai.grok-4.6" {
		t.Errorf("synthetic chunk should copy model; got %q", toolChunks[0].Model)
	}
	if finishPos < 0 || finishPos < toolPos {
		t.Errorf("finish chunk must come after the tool_calls chunk (tool=%d finish=%d)", toolPos, finishPos)
	}
	if !bytes.Equal(bytes.TrimSpace(out[len(out)-1]), []byte("[DONE]")) {
		t.Errorf("last output should be [DONE], got %s", out[len(out)-1])
	}
}

func TestXAIToolCallCoalescer_PassesThroughTextAndUsage(t *testing.T) {
	raw, err := os.ReadFile("testdata/openai_stream.sse")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	out := runCoalescer(t, raw)

	var want [][]byte
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Split(splitSSEEvents)
	for sc.Scan() {
		_, data := parseSSEEvent(sc.Bytes())
		want = append(want, data)
	}
	if len(out) != len(want) {
		t.Fatalf("expected %d passthrough payloads, got %d", len(want), len(out))
	}
	for i := range want {
		if !bytes.Equal(out[i], want[i]) {
			t.Errorf("payload %d changed:\n got %s\nwant %s", i, out[i], want[i])
		}
	}
}

func TestXAIToolCallCoalescer_MultipleToolCalls(t *testing.T) {
	meta := `,"created":1,"id":"cc9","model":"us.xai.grok-4.6","object":"chat.completion.chunk"}`
	raw := []byte("data: " + `{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"","name":"read"},"id":"call_a","index":0,"type":"function"}]},"finish_reason":null,"index":0}]` + meta + "\n\n" +
		"data: " + `{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"","name":"write"},"id":"call_b","index":1,"type":"function"}]},"finish_reason":null,"index":0}]` + meta + "\n\n" +
		"data: " + `{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"{\"a\":"},"index":0}]},"finish_reason":null,"index":0}]` + meta + "\n\n" +
		"data: " + `{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"{\"b\":2}"},"index":1}]},"finish_reason":null,"index":0}]` + meta + "\n\n" +
		"data: " + `{"choices":[{"delta":{"tool_calls":[{"function":{"arguments":"1}"},"index":0}]},"finish_reason":null,"index":0}]` + meta + "\n\n" +
		"data: " + `{"choices":[{"delta":{},"finish_reason":"tool_calls","index":0}]` + meta + "\n\n" +
		"data: [DONE]\n\n")
	out := runCoalescer(t, raw)

	var tool *coalescedChunk
	for _, p := range out {
		var c coalescedChunk
		if json.Unmarshal(p, &c) == nil && len(c.Choices) == 1 && len(c.Choices[0].Delta.ToolCalls) > 0 {
			if tool != nil {
				t.Fatalf("expected a single tool_calls chunk, got another: %s", p)
			}
			cc := c
			tool = &cc
		}
	}
	if tool == nil {
		t.Fatalf("no tool_calls chunk emitted; outputs: %s", bytes.Join(out, []byte("\n")))
	}
	tc := tool.Choices[0].Delta.ToolCalls
	if len(tc) != 2 {
		t.Fatalf("expected 2 tool calls, got %d: %+v", len(tc), tc)
	}
	if tc[0].Index != 0 || tc[0].ID != "call_a" || tc[0].Function.Name != "read" || tc[0].Function.Arguments != `{"a":1}` {
		t.Errorf("tool 0 wrong: %+v", tc[0])
	}
	if tc[1].Index != 1 || tc[1].ID != "call_b" || tc[1].Function.Name != "write" || tc[1].Function.Arguments != `{"b":2}` {
		t.Errorf("tool 1 wrong: %+v", tc[1])
	}
}

func TestProxy_XAIStreaming_CoalescesToolCallsEndToEnd(t *testing.T) {
	fixture, err := os.ReadFile("testdata/xai_bedrock_toolcall_stream.sse")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	app, _, fb := setupXAITest(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = w.Write(fixture)
	})

	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/chat/completions",
		strings.NewReader(`{"model":"xai/grok-4.6","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("status: got %d; body: %s", resp.StatusCode, body)
	}

	var toolChunks int
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	sc.Split(splitSSEEvents)
	for sc.Scan() {
		_, data := parseSSEEvent(sc.Bytes())
		var c coalescedChunk
		if json.Unmarshal(data, &c) != nil || len(c.Choices) != 1 {
			continue
		}
		for _, tc := range c.Choices[0].Delta.ToolCalls {
			toolChunks++
			if tc.ID == "" || tc.Type != "function" || tc.Function.Name == "" {
				t.Errorf("client saw an incomplete tool_call delta: %+v", tc)
			}
		}
	}
	if toolChunks != 1 {
		t.Errorf("expected 1 complete tool_call in client stream, got %d; body: %s", toolChunks, body)
	}
	if len(fb.recorded) != 1 || fb.recorded[0].PromptTokens != 119 || fb.recorded[0].CompletionTokens != 615 || fb.recorded[0].Model != "grok-4.6" {
		t.Errorf("usage: %+v", fb.recorded)
	}
}

// --- secret scrubbing ---

func TestProxy_XAIStreaming_ScrubsRequestAndRestoresSplitPlaceholder(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("TIGA_API_KEY")
	stream := "data: " + string(contentDelta("key="+ph[:10])) + "\n\n" +
		"data: " + string(contentDelta(ph[10:]+" ok")) + "\n\n" +
		"data: " + string(chatChunk(`{}`, "stop")) + "\n\n" +
		`data: {"id":"cc1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}` + "\n\n" +
		"data: [DONE]\n\n"
	app, fake, fb := setupXAITest(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(stream))
	})
	fb.secrets = secs

	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/chat/completions",
		strings.NewReader(`{"model":"xai/grok-4.6","stream":true,"messages":[{"role":"user","content":"TIGA_API_KEY=`+testTigaValue+`"}]}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("status: got %d; body: %s", resp.StatusCode, body)
	}

	if bytes.Contains(fake.body, []byte(testTigaValue)) || !bytes.Contains(fake.body, []byte(ph)) {
		t.Errorf("upstream body not scrubbed: %s", fake.body)
	}
	if bytes.Contains(body, []byte(placeholderPrefix)) {
		t.Errorf("placeholder leaked to client: %s", body)
	}
	var text strings.Builder
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Split(splitSSEEvents)
	for sc.Scan() {
		_, data := parseSSEEvent(sc.Bytes())
		var c coalescedChunk
		if json.Unmarshal(data, &c) != nil || len(c.Choices) != 1 {
			continue
		}
		if c.Choices[0].Delta.Content != nil {
			text.WriteString(*c.Choices[0].Delta.Content)
		}
	}
	if got, want := text.String(), "key="+testTigaValue+" ok"; got != want {
		t.Errorf("content: got %q want %q", got, want)
	}
}

// The chat-completions path runs the tool-call coalescer before the secret
// restorer; a placeholder split across argument deltas must come out whole
// in the single coalesced tool_call the client sees.
func TestProxy_XAIStreaming_RestoresPlaceholderInCoalescedToolCall(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("PROXY_TOKEN")
	head := `{"tool_calls":[{"index":0,"id":"call_0","type":"function","function":{"name":"curl","arguments":""}}]}`
	stream := "data: " + string(chatChunk(head, "")) + "\n\n" +
		"data: " + string(toolArgsDelta(0, `{"token":"`+ph[:7])) + "\n\n" +
		"data: " + string(toolArgsDelta(0, ph[7:]+`"}`)) + "\n\n" +
		"data: " + string(chatChunk(`{}`, "tool_calls")) + "\n\n" +
		`data: {"id":"cc1","object":"chat.completion.chunk","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}` + "\n\n" +
		"data: [DONE]\n\n"
	app, fake, fb := setupXAITest(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(stream))
	})
	fb.secrets = secs

	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/chat/completions",
		strings.NewReader(`{"model":"xai/grok-4.6","stream":true,"messages":[{"role":"user","content":"token is `+testTokenValue+`"}]}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("status: got %d; body: %s", resp.StatusCode, body)
	}

	if bytes.Contains(fake.body, []byte(testTokenValue)) || !bytes.Contains(fake.body, []byte(ph)) {
		t.Errorf("upstream body not scrubbed: %s", fake.body)
	}
	if bytes.Contains(body, []byte(placeholderPrefix)) {
		t.Errorf("placeholder leaked to client: %s", body)
	}
	var args []string
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Split(splitSSEEvents)
	for sc.Scan() {
		_, data := parseSSEEvent(sc.Bytes())
		var c coalescedChunk
		if json.Unmarshal(data, &c) != nil || len(c.Choices) != 1 {
			continue
		}
		for _, tc := range c.Choices[0].Delta.ToolCalls {
			if tc.ID != "call_0" || tc.Function.Name != "curl" {
				t.Errorf("incomplete tool_call delta: %+v", tc)
			}
			args = append(args, tc.Function.Arguments)
		}
	}
	if want := `{"token":"` + testTokenValue + `"}`; len(args) != 1 || args[0] != want {
		t.Errorf("tool_call arguments: got %q want [%q]; body: %s", args, want, body)
	}
}

func TestProxy_XAI_SecretsLoadError_Returns500(t *testing.T) {
	app, fake, fb := setupXAITest(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
		_, _ = w.Write([]byte(`{}`))
	})
	fb.secretsErr = errors.New("db down")

	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/chat/completions",
		strings.NewReader(`{"model":"xai/grok-4.6","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 500 {
		t.Errorf("status: got %d want 500; body: %s", resp.StatusCode, body)
	}
	if !bytes.Contains(body, []byte(codeOpenAIInternal)) {
		t.Errorf("expected %s body, got %s", codeOpenAIInternal, body)
	}
	if fake.calls != 0 {
		t.Error("upstream must not be called when secrets cannot be loaded")
	}
}
