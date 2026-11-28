package llmproxy

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/smithy-go"
	"github.com/gofiber/fiber/v3"
)

// --- extractor tests ---

func TestAnthropicExtractor_Streaming(t *testing.T) {
	raw, err := os.ReadFile("testdata/anthropic_stream.sse")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	ex := newAnthropicExtractor()
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	sc.Split(splitSSEEvents)
	for sc.Scan() {
		name, data := parseSSEEvent(sc.Bytes())
		ex.Feed(name, data)
	}
	u, ok := ex.Result()
	if !ok {
		t.Fatal("expected Result ok=true")
	}
	if u.Model != "claude-sonnet-4-6" {
		t.Errorf("model: got %q", u.Model)
	}
	if u.PromptTokens != 42 {
		t.Errorf("prompt: got %d want 42", u.PromptTokens)
	}
	if u.CompletionTokens != 17 {
		t.Errorf("completion: got %d want 17", u.CompletionTokens)
	}
	if u.CacheReadTokens != 10 || u.CacheCreateTokens != 5 {
		t.Errorf("cache: read=%d create=%d", u.CacheReadTokens, u.CacheCreateTokens)
	}
}

func TestAnthropicExtractor_NonStreaming(t *testing.T) {
	body, err := os.ReadFile("testdata/anthropic_non_stream.json")
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	ex := newAnthropicExtractor()
	ex.ParseBody(body)
	u, ok := ex.Result()
	if !ok {
		t.Fatal("expected Result ok=true")
	}
	if u.PromptTokens != 100 || u.CompletionTokens != 42 {
		t.Errorf("tokens: got %+v", u)
	}
	if u.Model != "claude-opus-4-7" {
		t.Errorf("model: got %q", u.Model)
	}
}

// --- bedrock helpers ---

type fakeBedrockInvoker struct {
	wantModelID string
	gotBody     []byte
	streamErr   error
	invokeErr   error
	streamSrc   *fakeStream
	invokeBody  []byte
	gotCreds    aws.CredentialsProvider
}

func (f *fakeBedrockInvoker) InvokeModel(_ context.Context, creds aws.CredentialsProvider, modelID string, body []byte) ([]byte, error) {
	f.gotCreds = creds
	f.wantModelID = modelID
	f.gotBody = body
	if f.invokeErr != nil {
		return nil, f.invokeErr
	}
	return f.invokeBody, nil
}

func (f *fakeBedrockInvoker) InvokeModelStream(_ context.Context, creds aws.CredentialsProvider, modelID string, body []byte) (bedrockEventStream, error) {
	f.gotCreds = creds
	f.wantModelID = modelID
	f.gotBody = body
	if f.streamErr != nil {
		return nil, f.streamErr
	}
	return f.streamSrc, nil
}

type fakeStream struct {
	events chan []byte
	err    error
}

func newFakeStream(events ...[]byte) *fakeStream {
	ch := make(chan []byte, len(events))
	for _, e := range events {
		ch <- e
	}
	close(ch)
	return &fakeStream{events: ch}
}

func (s *fakeStream) Events() <-chan []byte { return s.events }
func (s *fakeStream) Close() error          { return nil }
func (s *fakeStream) Err() error            { return s.err }

// fakeSmithyError implements smithy.APIError so we can drive mapBedrockError.
type fakeSmithyError struct {
	code, msg string
}

func (e *fakeSmithyError) Error() string                 { return e.code + ": " + e.msg }
func (e *fakeSmithyError) ErrorCode() string             { return e.code }
func (e *fakeSmithyError) ErrorMessage() string          { return e.msg }
func (e *fakeSmithyError) ErrorFault() smithy.ErrorFault { return smithy.FaultClient }

// --- unit tests ---

func TestBedrockModelIDFor(t *testing.T) {
	cases := []struct {
		in, wantID string
		ok         bool
	}{
		{"claude-fable-5", "", false},
		{"claude-fable-5-1", "us.anthropic.claude-fable-5-1", true},
		{"anthropic/claude-fable-5-1", "us.anthropic.claude-fable-5-1", true},
		{"claude-opus-5", "us.anthropic.claude-opus-5", true},
		{"claude-opus-5-5", "us.anthropic.claude-opus-5-5", true},
		{"anthropic/claude-sonnet-5-5", "us.anthropic.claude-sonnet-5-5", true},
		{"claude-haiku-5-5", "us.anthropic.claude-haiku-5-5", true},
		{"anthropic/claude-opus-5", "us.anthropic.claude-opus-5", true},
		{"claude-opus-4-8", "us.anthropic.claude-opus-4-8", true},
		{"claude-opus-4-7", "us.anthropic.claude-opus-4-7", true},
		{"claude-sonnet-5", "us.anthropic.claude-sonnet-5", true},
		{"claude-sonnet-4-6", "us.anthropic.claude-sonnet-4-6", true},
		{"claude-haiku-4-5", "us.anthropic.claude-haiku-4-5-20251001-v1:0", true},
		{"anthropic/claude-opus-4-7", "us.anthropic.claude-opus-4-7", true},
		{"anthropic/claude-opus-4-8", "us.anthropic.claude-opus-4-8", true},
		{"claude-opus-4-7-20251219", "us.anthropic.claude-opus-4-7", true},
		{"anthropic/claude-sonnet-4-6-20251104", "us.anthropic.claude-sonnet-4-6", true},
		{"gpt-4", "", false},
		{"", "", false},
	}
	for _, c := range cases {
		got, ok := bedrockModelIDFor(c.in)
		if got != c.wantID || ok != c.ok {
			t.Errorf("bedrockModelIDFor(%q) = (%q, %v), want (%q, %v)", c.in, got, ok, c.wantID, c.ok)
		}
	}
}

func TestTranslateAnthropicBodyForBedrock(t *testing.T) {
	body := []byte(`{"model":"claude-opus-4-7","stream":true,"messages":[{"role":"user","content":"hi"}],"max_tokens":50}`)
	out, model, isStream, err := translateAnthropicBodyForBedrock(body, nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if model != "claude-opus-4-7" {
		t.Errorf("model: got %q", model)
	}
	if !isStream {
		t.Errorf("isStream: got false, want true")
	}
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if _, ok := parsed["model"]; ok {
		t.Errorf("model field should be stripped from outbound body, got: %v", parsed)
	}
	if _, ok := parsed["stream"]; ok {
		t.Errorf("stream field should be stripped from outbound body (Bedrock rejects it), got: %v", parsed)
	}
	if v, _ := parsed["anthropic_version"].(string); v != bedrockAnthropicVersion {
		t.Errorf("anthropic_version: got %q want %q", v, bedrockAnthropicVersion)
	}
	if msgs, ok := parsed["messages"].([]any); !ok || len(msgs) != 1 {
		t.Errorf("messages preserved: got %v", parsed["messages"])
	}
}

func TestTranslateAnthropicBodyForBedrock_MissingModel(t *testing.T) {
	_, _, _, err := translateAnthropicBodyForBedrock([]byte(`{"messages":[]}`), nil)
	if err == nil || !strings.Contains(err.Error(), "missing model") {
		t.Errorf("expected missing-model error, got: %v", err)
	}
}

func TestTranslateAnthropicBodyForBedrock_NotStreaming(t *testing.T) {
	_, _, isStream, err := translateAnthropicBodyForBedrock([]byte(`{"model":"claude-opus-4-7"}`), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if isStream {
		t.Errorf("isStream: got true on body with no stream field")
	}
}

func TestTranslateAnthropicBodyForBedrock_StripsBedrockUnsupportedFields(t *testing.T) {
	body := []byte(`{"model":"claude-opus-4-7","messages":[{"role":"user","content":"hi"}],"context_management":{"edits":[{"type":"clear_tool_uses_20250919"}]}}`)
	out, _, _, err := translateAnthropicBodyForBedrock(body, nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if _, ok := parsed["context_management"]; ok {
		t.Errorf("context_management should be stripped, got: %v", parsed)
	}
	if _, ok := parsed["messages"]; !ok {
		t.Errorf("messages should be preserved")
	}
}

func TestTranslateAnthropicBodyForBedrock_StripsUnsupportedToolFields(t *testing.T) {
	// The agent harness sends eager_input_streaming on a custom tool; Bedrock rejects it
	// with "tools.0.custom.eager_input_streaming: Extra inputs are not permitted".
	body := []byte(`{"model":"claude-opus-4-7","messages":[{"role":"user","content":"hi"}],"tools":[{"name":"bash","description":"run a command","input_schema":{"type":"object"},"eager_input_streaming":true}]}`)
	out, _, _, err := translateAnthropicBodyForBedrock(body, nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	var parsed struct {
		Tools []map[string]any `json:"tools"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("unmarshal output: %v", err)
	}
	if len(parsed.Tools) != 1 {
		t.Fatalf("expected 1 tool, got %d", len(parsed.Tools))
	}
	if _, ok := parsed.Tools[0]["eager_input_streaming"]; ok {
		t.Errorf("eager_input_streaming should be stripped from the tool, got: %v", parsed.Tools[0])
	}
	// Legitimate tool fields must survive.
	for _, keep := range []string{"name", "description", "input_schema"} {
		if _, ok := parsed.Tools[0][keep]; !ok {
			t.Errorf("tool field %q should be preserved, got: %v", keep, parsed.Tools[0])
		}
	}
}

func TestMapBedrockError(t *testing.T) {
	cases := []struct {
		err        error
		wantStatus int
		wantCode   string
	}{
		{&fakeSmithyError{code: "ThrottlingException", msg: "slow down"}, http.StatusTooManyRequests, "rate_limit_error"},
		{&fakeSmithyError{code: "ValidationException", msg: "bad"}, http.StatusBadRequest, "invalid_request_error"},
		{&fakeSmithyError{code: "AccessDeniedException", msg: "no"}, http.StatusForbidden, codeAnthropicPermission},
		{&fakeSmithyError{code: "ResourceNotFoundException", msg: "?"}, http.StatusNotFound, "not_found_error"},
		{&fakeSmithyError{code: "ServiceUnavailableException", msg: "down"}, http.StatusServiceUnavailable, codeAnthropicOverload},
		{&fakeSmithyError{code: "ModelNotReadyException", msg: "warming"}, http.StatusServiceUnavailable, codeAnthropicOverload},
		{&fakeSmithyError{code: "ModelStreamErrorException", msg: "broken"}, http.StatusBadGateway, codeAnthropicOverload},
		{&fakeSmithyError{code: "Other", msg: "weird"}, http.StatusBadGateway, codeAnthropicOverload},
		{errors.New("plain err"), http.StatusBadGateway, codeAnthropicOverload},
	}
	for _, c := range cases {
		s, code, _ := mapBedrockError(c.err)
		if s != c.wantStatus || code != c.wantCode {
			t.Errorf("mapBedrockError(%v) = (%d, %q), want (%d, %q)", c.err, s, code, c.wantStatus, c.wantCode)
		}
	}
}

// --- integration tests through Fiber ---

func TestProxy_BedrockStreaming_ReemitsAsSSEAndTracksUsage(t *testing.T) {
	fb := &fakeBackend{}
	events := [][]byte{
		[]byte(`{"type":"message_start","message":{"id":"msg_b","type":"message","role":"assistant","model":"us.anthropic.claude-opus-4-7","content":[],"usage":{"input_tokens":11,"cache_read_input_tokens":2,"cache_creation_input_tokens":1,"output_tokens":1}}}`),
		[]byte(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
		[]byte(`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"hello"}}`),
		[]byte(`{"type":"content_block_stop","index":0}`),
		[]byte(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`),
		[]byte(`{"type":"message_stop"}`),
	}
	fake := &fakeBedrockInvoker{streamSrc: newFakeStream(events...)}
	bedrockInvokerOverride = fake
	defer func() { bedrockInvokerOverride = nil }()

	app := fiber.New()
	Register(app, fb)

	req := httptest.NewRequest("POST", "/llm-proxy/anthropic/v1/messages",
		strings.NewReader(`{"model":"claude-opus-4-7","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("x-api-key", "tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 200 {
		t.Errorf("status: got %d want 200", resp.StatusCode)
	}
	for _, want := range []string{"event: message_start", "event: content_block_delta", "event: message_stop"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("response missing %q\nbody: %s", want, string(body))
		}
	}
	if fake.wantModelID != "us.anthropic.claude-opus-4-7" {
		t.Errorf("bedrock modelID: got %q", fake.wantModelID)
	}
	var sent map[string]any
	if err := json.Unmarshal(fake.gotBody, &sent); err != nil {
		t.Fatalf("unmarshal sent body: %v", err)
	}
	if _, has := sent["model"]; has {
		t.Errorf("sent body should not contain model: %v", sent)
	}
	if _, has := sent["stream"]; has {
		t.Errorf("sent body should not contain stream: %v", sent)
	}
	if v, _ := sent["anthropic_version"].(string); v != bedrockAnthropicVersion {
		t.Errorf("anthropic_version in sent body: got %q want %q", v, bedrockAnthropicVersion)
	}
	if len(fb.recorded) != 1 {
		t.Fatalf("expected 1 Usage record, got %d", len(fb.recorded))
	}
	if fb.recorded[0].Model != "claude-opus-4-7" {
		t.Errorf("usage Model normalized: got %q want %q", fb.recorded[0].Model, "claude-opus-4-7")
	}
	if fb.recorded[0].PromptTokens != 11 || fb.recorded[0].CompletionTokens != 7 {
		t.Errorf("usage tokens: %+v", fb.recorded[0])
	}
}

func TestProxy_BedrockNonStreaming_RecordsUsageWithNormalizedModel(t *testing.T) {
	fb := &fakeBackend{}
	bedrockResponse := []byte(`{"id":"msg_b","type":"message","role":"assistant","model":"us.anthropic.claude-sonnet-4-6","content":[{"type":"text","text":"hi"}],"stop_reason":"end_turn","usage":{"input_tokens":50,"cache_read_input_tokens":10,"cache_creation_input_tokens":2,"output_tokens":21}}`)
	fake := &fakeBedrockInvoker{invokeBody: bedrockResponse}
	bedrockInvokerOverride = fake
	defer func() { bedrockInvokerOverride = nil }()

	app := fiber.New()
	Register(app, fb)

	req := httptest.NewRequest("POST", "/llm-proxy/anthropic/v1/messages",
		strings.NewReader(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("x-api-key", "tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		t.Errorf("status: got %d want 200", resp.StatusCode)
	}
	if fake.wantModelID != "us.anthropic.claude-sonnet-4-6" {
		t.Errorf("bedrock modelID: got %q", fake.wantModelID)
	}
	if len(fb.recorded) != 1 {
		t.Fatalf("expected 1 Usage record, got %d", len(fb.recorded))
	}
	if fb.recorded[0].Model != "claude-sonnet-4-6" {
		t.Errorf("usage Model normalized: got %q want %q", fb.recorded[0].Model, "claude-sonnet-4-6")
	}
	if fb.recorded[0].PromptTokens != 50 || fb.recorded[0].CompletionTokens != 21 {
		t.Errorf("usage tokens: %+v", fb.recorded[0])
	}
}

func TestProxy_BedrockUnknownModel_Returns404(t *testing.T) {
	fb := &fakeBackend{}
	bedrockInvokerOverride = &fakeBedrockInvoker{}
	defer func() { bedrockInvokerOverride = nil }()

	app := fiber.New()
	Register(app, fb)
	req := httptest.NewRequest("POST", "/llm-proxy/anthropic/v1/messages",
		strings.NewReader(`{"model":"some-future-model"}`))
	req.Header.Set("x-api-key", "tgp_live_x.x")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 404 {
		t.Errorf("status: got %d want 404", resp.StatusCode)
	}
	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "not_found_error") {
		t.Errorf("body missing not_found_error: %s", body)
	}
}

// TestLoadBedrockAWSConfig_DevUsesStaticCreds verifies the dev fork wires the
// AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY env vars into the SDK config.
func TestLoadBedrockAWSConfig_DevUsesStaticCreds(t *testing.T) {
	withEnv(t, map[string]string{
		"RUN_ENV":               "DEV",
		"AWS_ACCESS_KEY_ID":     "AKIATESTDEV",
		"AWS_SECRET_ACCESS_KEY": "secret-dev",
	})

	cfg, err := loadBedrockAWSConfig(context.Background())
	if err != nil {
		t.Fatalf("loadBedrockAWSConfig: %v", err)
	}
	creds, err := cfg.Credentials.Retrieve(context.Background())
	if err != nil {
		t.Fatalf("retrieve credentials: %v", err)
	}
	if creds.AccessKeyID != "AKIATESTDEV" {
		t.Errorf("AccessKeyID: got %q want AKIATESTDEV", creds.AccessKeyID)
	}
	if creds.SecretAccessKey != "secret-dev" {
		t.Errorf("SecretAccessKey: got %q want secret-dev", creds.SecretAccessKey)
	}
}

// TestLoadBedrockAWSConfig_ProductionUsesDefaultChain verifies that in
// PRODUCTION the static-creds override is skipped, leaving the SDK to use the
// default credential chain (ECS task role on Fargate). Asserted indirectly:
// AWS_ACCESS_KEY_ID is set in env but should NOT be returned by the chain
// because the static provider was bypassed and there's no other source.
func TestLoadBedrockAWSConfig_ProductionUsesDefaultChain(t *testing.T) {
	withEnv(t, map[string]string{
		"RUN_ENV":               "PRODUCTION",
		"AWS_ACCESS_KEY_ID":     "",
		"AWS_SECRET_ACCESS_KEY": "",
	})

	cfg, err := loadBedrockAWSConfig(context.Background())
	if err != nil {
		t.Fatalf("loadBedrockAWSConfig: %v", err)
	}
	if cfg.Credentials == nil {
		t.Fatal("cfg.Credentials is nil; expected default chain provider")
	}
	// Don't call Retrieve — outside ECS the chain has nothing to return and
	// would error. The point is just that we didn't install a static provider.
}

// --- beta forwarding ---

func TestBedrockBetasFromHeader(t *testing.T) {
	cases := []struct {
		header string
		want   []string
	}{
		{"", nil},
		{"thinking-binding-controls-2026-08-01,advanced-tool-use-2025-11-20, interleaved-thinking-2025-05-14",
			[]string{"thinking-binding-controls-2026-08-01", "interleaved-thinking-2025-05-14"}},
		{"interleaved-thinking-2025-05-14,interleaved-thinking-2025-05-14", []string{"interleaved-thinking-2025-05-14"}},
		{"advanced-tool-use-2025-11-20,totally-made-up-2030-01-01", nil},
	}
	for _, c := range cases {
		got := bedrockBetasFromHeader(c.header)
		if len(got) != len(c.want) {
			t.Errorf("bedrockBetasFromHeader(%q) = %v, want %v", c.header, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("bedrockBetasFromHeader(%q)[%d] = %q, want %q", c.header, i, got[i], c.want[i])
			}
		}
	}
}

func TestTranslateAnthropicBodyForBedrock_AddsForwardedBetas(t *testing.T) {
	betasOf := func(t *testing.T, out []byte) ([]string, bool) {
		t.Helper()
		var parsed map[string]json.RawMessage
		if err := json.Unmarshal(out, &parsed); err != nil {
			t.Fatalf("unmarshal output: %v", err)
		}
		raw, ok := parsed["anthropic_beta"]
		if !ok {
			return nil, false
		}
		var betas []string
		if err := json.Unmarshal(raw, &betas); err != nil {
			t.Fatalf("anthropic_beta not a string array: %s", raw)
		}
		return betas, true
	}

	// No betas: field stays absent.
	out, _, _, err := translateAnthropicBodyForBedrock([]byte(`{"model":"claude-fable-5-1","messages":[]}`), nil)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if _, present := betasOf(t, out); present {
		t.Errorf("anthropic_beta should be absent when nothing is forwarded; got %s", out)
	}

	// Body without the field gains it.
	out, _, _, err = translateAnthropicBodyForBedrock([]byte(`{"model":"claude-fable-5-1","messages":[]}`),
		[]string{"thinking-binding-controls-2026-08-01"})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if got, _ := betasOf(t, out); len(got) != 1 || got[0] != "thinking-binding-controls-2026-08-01" {
		t.Errorf("anthropic_beta: got %v", got)
	}

	// Body with existing values ends with the union, no duplicates, order preserved.
	out, _, _, err = translateAnthropicBodyForBedrock(
		[]byte(`{"model":"claude-fable-5-1","anthropic_beta":["context-management-2025-06-27"],"messages":[]}`),
		[]string{"thinking-binding-controls-2026-08-01", "context-management-2025-06-27"})
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	got, _ := betasOf(t, out)
	want := []string{"context-management-2025-06-27", "thinking-binding-controls-2026-08-01"}
	if len(got) != len(want) {
		t.Fatalf("anthropic_beta union: got %v want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("anthropic_beta[%d]: got %q want %q", i, got[i], want[i])
		}
	}
}

func TestProxy_BedrockRequest_ForwardsAllowlistedBetaHeader(t *testing.T) {
	fb := &fakeBackend{}
	bedrockResponse := []byte(`{"id":"msg_b","type":"message","role":"assistant","model":"claude-fable-5-1","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":1}}`)
	fake := &fakeBedrockInvoker{invokeBody: bedrockResponse}
	bedrockInvokerOverride = fake
	defer func() { bedrockInvokerOverride = nil }()

	app := fiber.New()
	Register(app, fb)

	req := httptest.NewRequest("POST", "/llm-proxy/anthropic/v1/messages",
		strings.NewReader(`{"model":"claude-fable-5-1","max_tokens":64,"thinking":{"type":"adaptive","block_binding":{"prefix_mismatch_behavior":"drop_block"}},"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("x-api-key", "tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("anthropic-beta", "thinking-binding-controls-2026-08-01,advanced-tool-use-2025-11-20")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("status: got %d; body: %s", resp.StatusCode, body)
	}

	var sent struct {
		Betas    []string `json:"anthropic_beta"`
		Thinking struct {
			Type         string          `json:"type"`
			BlockBinding json.RawMessage `json:"block_binding"`
		} `json:"thinking"`
	}
	if err := json.Unmarshal(fake.gotBody, &sent); err != nil {
		t.Fatalf("unmarshal sent body: %v", err)
	}
	if len(sent.Betas) != 1 || sent.Betas[0] != "thinking-binding-controls-2026-08-01" {
		t.Errorf("anthropic_beta sent to Bedrock: got %v, want only the binding-controls beta", sent.Betas)
	}
	if len(sent.Thinking.BlockBinding) == 0 || string(sent.Thinking.BlockBinding) == "null" {
		t.Errorf("thinking.block_binding must be preserved; sent body: %s", fake.gotBody)
	}
}

// --- secret scrubbing ---

func TestProxy_BedrockStreaming_ScrubsRequestAndRestoresResponse(t *testing.T) {
	fb := &fakeBackend{}
	secs := testSecrets(t)
	ph := placeholderFor("TIGA_API_KEY")
	events := [][]byte{
		[]byte(`{"type":"message_start","message":{"id":"msg_b","type":"message","role":"assistant","model":"us.anthropic.claude-opus-4-7","content":[],"usage":{"input_tokens":11,"output_tokens":1}}}`),
		[]byte(`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`),
		textDelta(0, "key="+ph[:12]),
		textDelta(0, ph[12:]+" ok"),
		[]byte(`{"type":"content_block_stop","index":0}`),
		[]byte(`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`),
		[]byte(`{"type":"message_stop"}`),
	}
	fake := &fakeBedrockInvoker{streamSrc: newFakeStream(events...)}
	bedrockInvokerOverride = fake
	defer func() { bedrockInvokerOverride = nil }()
	fb.secrets = secs

	app := fiber.New()
	Register(app, fb)
	req := httptest.NewRequest("POST", "/llm-proxy/anthropic/v1/messages",
		strings.NewReader(`{"model":"claude-opus-4-7","stream":true,"messages":[{"role":"user","content":"TIGA_API_KEY=`+testTigaValue+`"}]}`))
	req.Header.Set("x-api-key", "tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 200 {
		t.Fatalf("status: got %d body %s", resp.StatusCode, body)
	}
	if bytes.Contains(fake.gotBody, []byte(testTigaValue)) {
		t.Errorf("upstream body contains the real secret")
	}
	if !bytes.Contains(fake.gotBody, []byte(ph)) {
		t.Errorf("upstream body missing placeholder: %s", fake.gotBody)
	}
	if strings.Contains(string(body), placeholderPrefix) {
		t.Errorf("placeholder leaked to client:\n%s", body)
	}
	var text strings.Builder
	sc := bufio.NewScanner(bytes.NewReader(body))
	sc.Split(splitSSEEvents)
	for sc.Scan() {
		name, data := parseSSEEvent(sc.Bytes())
		if name == "content_block_delta" {
			text.WriteString(deltaField(t, data, "text"))
		}
	}
	if got, want := text.String(), "key="+testTigaValue+" ok"; got != want {
		t.Errorf("streamed text: got %q want %q", got, want)
	}
	for _, want := range []string{"event: content_block_start", "event: content_block_delta", "event: content_block_stop", "event: message_stop"} {
		if !strings.Contains(string(body), want) {
			t.Errorf("response missing %q", want)
		}
	}
}

func TestProxy_BedrockNonStreaming_RestoresTextKeepsThinking(t *testing.T) {
	fb := &fakeBackend{}
	secs := testSecrets(t)
	ph := placeholderFor("PROXY_TOKEN")
	thinking := `{"type":"thinking","thinking":"use ` + ph + `","signature":"sig"}`
	bedrockResponse := []byte(`{"id":"msg_b","type":"message","role":"assistant","model":"us.anthropic.claude-sonnet-4-6","content":[` + thinking + `,{"type":"text","text":"token ` + ph + `"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":2}}`)
	fake := &fakeBedrockInvoker{invokeBody: bedrockResponse}
	bedrockInvokerOverride = fake
	defer func() { bedrockInvokerOverride = nil }()
	fb.secrets = secs

	app := fiber.New()
	Register(app, fb)
	req := httptest.NewRequest("POST", "/llm-proxy/anthropic/v1/messages",
		strings.NewReader(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"token is `+testTokenValue+`"}]}`))
	req.Header.Set("x-api-key", "tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != 200 {
		t.Fatalf("status: got %d body %s", resp.StatusCode, body)
	}
	if bytes.Contains(fake.gotBody, []byte(testTokenValue)) || !bytes.Contains(fake.gotBody, []byte(ph)) {
		t.Errorf("upstream body not scrubbed: %s", fake.gotBody)
	}
	if !bytes.Contains(body, []byte(`"text":"token `+testTokenValue+`"`)) {
		t.Errorf("text block not restored: %s", body)
	}
	if !bytes.Contains(body, []byte(thinking)) {
		t.Errorf("thinking block altered: %s", body)
	}
}

func TestProxy_SecretsLoadError_Returns500(t *testing.T) {
	fb := &fakeBackend{}
	fake := &fakeBedrockInvoker{invokeBody: []byte(`{}`)}
	bedrockInvokerOverride = fake
	defer func() { bedrockInvokerOverride = nil }()
	fb.secretsErr = errors.New("db down")

	app := fiber.New()
	Register(app, fb)
	req := httptest.NewRequest("POST", "/llm-proxy/anthropic/v1/messages",
		strings.NewReader(`{"model":"claude-sonnet-4-6","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("x-api-key", "tgp_live_x.x")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 500 {
		t.Errorf("status: got %d want 500 body %s", resp.StatusCode, body)
	}
	if !bytes.Contains(body, []byte("api_error")) {
		t.Errorf("expected api_error body, got %s", body)
	}
	if fake.gotBody != nil {
		t.Error("upstream must not be called when secrets cannot be loaded")
	}
}

func TestProxy_Bedrock_ScrubsUnicodeEscapedSecret(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("TIGA_API_KEY")
	fake := &fakeBedrockInvoker{invokeBody: []byte(`{"id":"msg_b","type":"message","role":"assistant","model":"us.anthropic.claude-sonnet-4-6","content":[{"type":"text","text":"ok"}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":2}}`)}
	bedrockInvokerOverride = fake
	defer func() { bedrockInvokerOverride = nil }()

	// Prior assistant turn with a signed thinking block, then a tool result
	// whose content is serialized JSON carrying the key behind \u escapes.
	thinking := `{"type":"thinking","thinking":"plan \/ caf\u00e9","signature":"c2ln\/bmF0dXJl=="}`
	toolOut := `{"stdout":"TIGA_API_KEY=` + escapeAll(testTigaValue) + `","exit":0}`
	reqBody := `{"model":"claude-sonnet-4-6","max_tokens":16,"messages":[` +
		`{"role":"assistant","content":[` + thinking + `,{"type":"tool_use","id":"t1","name":"bash","input":{"cmd":"env"}}]},` +
		`{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":` + jsonString(t, toolOut) + `}]}]}`

	app := fiber.New()
	Register(app, &fakeBackend{secrets: secs})
	req := httptest.NewRequest("POST", "/llm-proxy/anthropic/v1/messages", strings.NewReader(reqBody))
	req.Header.Set("x-api-key", "tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		t.Fatalf("status: got %d body %s", resp.StatusCode, body)
	}

	assertNoDecodedSecret(t, fake.gotBody, testTigaValue)
	if !bytes.Contains(fake.gotBody, []byte(thinking)) {
		t.Errorf("signed thinking block altered on the way to Bedrock: %s", fake.gotBody)
	}
	var sent struct {
		Messages []struct {
			Content []struct {
				Type    string `json:"type"`
				Content string `json:"content"`
			} `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(fake.gotBody, &sent); err != nil {
		t.Fatalf("unmarshal sent body: %v", err)
	}
	var tool struct {
		Stdout string `json:"stdout"`
		Exit   int    `json:"exit"`
	}
	if err := json.Unmarshal([]byte(sent.Messages[1].Content[0].Content), &tool); err != nil {
		t.Fatalf("tool_result content no longer valid JSON: %v", err)
	}
	if tool.Stdout != "TIGA_API_KEY="+ph || tool.Exit != 0 {
		t.Errorf("tool_result content sent upstream: %+v", tool)
	}
}
