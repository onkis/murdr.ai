package llmproxy

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gofiber/fiber/v3"
)

// captureLog collects what the package logs during a test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	buf := &bytes.Buffer{}
	prev := log.Writer()
	log.SetOutput(buf)
	t.Cleanup(func() { log.SetOutput(prev) })
	return buf
}

func postXAIResponses(t *testing.T, app *fiber.App) (int, string) {
	t.Helper()
	req := httptest.NewRequest("POST", "/llm-proxy/xai/v1/responses",
		strings.NewReader(`{"model":"xai/grok-4.6","stream":true,"input":"hi"}`))
	req.Header.Set("Authorization", "Bearer tgp_live_x.x")
	req.Header.Set("Content-Type", "application/json")
	resp, err := app.Test(req, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	if err != nil {
		t.Fatalf("app.Test: %v", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(body)
}

// An upstream that sends its headers and one event and then nothing: the case
// that left an agent waiting for minutes. The proxy must end the stream at the
// deadline and tell the client it failed.
func TestProxy_StreamIdleDeadlineEndsASilentUpstream(t *testing.T) {
	withEnv(t, map[string]string{"LLM_PROXY_STREAM_IDLE_TIMEOUT": "150ms"})
	logs := captureLog(t)
	release := make(chan struct{})
	app, _, fb := setupXAITest(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		_, _ = w.Write([]byte("event: response.created\ndata: {\"type\":\"response.created\"}\n\n"))
		w.(http.Flusher).Flush()
		<-release
	})
	// Registered after the fake server's own cleanup, so it runs before it:
	// the server waits for its handler when it closes.
	t.Cleanup(func() { close(release) })

	began := time.Now()
	status, body := postXAIResponses(t, app)
	took := time.Since(began)

	if status != 200 {
		t.Fatalf("status: got %d; body: %s", status, body)
	}
	if took < 150*time.Millisecond || took > 5*time.Second {
		t.Errorf("stream ended after %s, want shortly after the 150ms deadline", took)
	}
	if !strings.Contains(body, `"type":"response.created"`) {
		t.Errorf("the event before the silence was not passed on; body: %s", body)
	}
	if !strings.Contains(body, "event: error\ndata: {") || !strings.Contains(body, `"type":"error"`) || !strings.Contains(body, "stopped sending data") {
		t.Errorf("no error event at the end of the stream; body: %s", body)
	}
	if len(fb.recorded) != 0 {
		t.Errorf("a stream without usage must record none, got %d", len(fb.recorded))
	}
	out := logs.String()
	if !strings.Contains(out, "sent nothing for 150ms") {
		t.Errorf("the deadline was not logged; log: %s", out)
	}
	if !strings.Contains(out, "provider=xai model=grok-4.6 events=1") || !strings.Contains(out, "end=idle_timeout") {
		t.Errorf("no timing line for the stream; log: %s", out)
	}
}

// A stream that keeps sending is not cut, however long it runs in total, and
// its timing line shows the gap.
func TestProxy_StreamTimingLineForAHealthyStream(t *testing.T) {
	withEnv(t, map[string]string{"LLM_PROXY_STREAM_IDLE_TIMEOUT": "400ms"})
	logs := captureLog(t)
	app, _, fb := setupXAITest(t, func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		// Three events 250ms apart: 500ms in total, never 400ms of silence.
		for i, ev := range []string{
			"event: response.created\ndata: {\"type\":\"response.created\"}\n\n",
			"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"item_id\":\"m1\",\"delta\":\"hi\"}\n\n",
			"event: response.completed\ndata: {\"type\":\"response.completed\",\"response\":{\"model\":\"us.xai.grok-4.6\",\"usage\":{\"input_tokens\":3,\"output_tokens\":2,\"total_tokens\":5}}}\n\n",
		} {
			if i > 0 {
				time.Sleep(250 * time.Millisecond)
			}
			_, _ = w.Write([]byte(ev))
			w.(http.Flusher).Flush()
		}
	})

	status, body := postXAIResponses(t, app)
	if status != 200 || !strings.Contains(body, "response.completed") || strings.Contains(body, "event: error") {
		t.Fatalf("a healthy stream was not passed through whole: status=%d body=%s", status, body)
	}
	if len(fb.recorded) != 1 {
		t.Errorf("expected 1 usage record, got %d", len(fb.recorded))
	}
	out := logs.String()
	if !strings.Contains(out, "events=3") || !strings.Contains(out, "end=ok") {
		t.Errorf("timing line missing or wrong; log: %s", out)
	}
	if !strings.Contains(out, "max_gap=2") { // 250ms and a little, rounded to 10ms
		t.Errorf("max_gap should be about 250ms; log: %s", out)
	}
}

func TestStreamIdleTimeout_Env(t *testing.T) {
	for raw, want := range map[string]time.Duration{
		"":      defaultStreamIdleTimeout,
		"90s":   90 * time.Second,
		"3m":    3 * time.Minute,
		"0":     0,
		"soon":  defaultStreamIdleTimeout,
		"-5s":   defaultStreamIdleTimeout,
		" 45s ": 45 * time.Second,
	} {
		os.Setenv("LLM_PROXY_STREAM_IDLE_TIMEOUT", raw)
		if got := streamIdleTimeout(); got != want {
			t.Errorf("LLM_PROXY_STREAM_IDLE_TIMEOUT=%q: got %s want %s", raw, got, want)
		}
	}
	os.Unsetenv("LLM_PROXY_STREAM_IDLE_TIMEOUT")
}

// A zero deadline leaves the body as it is.
func TestNewIdleBody_ZeroIsOff(t *testing.T) {
	rc := io.NopCloser(strings.NewReader("x"))
	if got := newIdleBody(rc, 0); got != rc {
		t.Errorf("idle 0 must return the body unchanged")
	}
}
