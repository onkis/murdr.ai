package llmproxy

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"strings"
	"sync/atomic"
	"time"
)

// A provider answers a streaming request with its headers at once and the
// events afterwards, so the request log line (time to the headers) says
// nothing about how the stream went. This file adds the two things that were
// missing when a stream went silent for minutes: a log line per stream with
// its timing, and a deadline for an upstream that is connected but sends nothing.

// defaultStreamIdleTimeout is how long an upstream may send nothing before the
// proxy ends the stream. A model that thinks before it answers is silent for a
// while, so this is well above an ordinary pause; without it the only limit is
// the client's own (pi: five minutes).
const defaultStreamIdleTimeout = 120 * time.Second

// streamIdleTimeout returns the deadline: LLM_PROXY_STREAM_IDLE_TIMEOUT as a
// Go duration ("90s", "3m"), "0" for none, the default when unset or unreadable.
func streamIdleTimeout() time.Duration {
	raw := strings.TrimSpace(os.Getenv("LLM_PROXY_STREAM_IDLE_TIMEOUT"))
	if raw == "" {
		return defaultStreamIdleTimeout
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d < 0 {
		log.Printf("llmproxy: LLM_PROXY_STREAM_IDLE_TIMEOUT=%q is not a duration; using %s", raw, defaultStreamIdleTimeout)
		return defaultStreamIdleTimeout
	}
	return d
}

// errStreamIdle is what a read returns after the idle deadline closed the body.
var errStreamIdle = errors.New("upstream sent nothing for too long")

// idleBody is a response body that closes itself when no byte arrives for idle.
type idleBody struct {
	rc       io.ReadCloser
	idle     time.Duration
	timer    *time.Timer
	timedOut atomic.Bool
}

// newIdleBody wraps rc. idle <= 0 returns rc unchanged.
func newIdleBody(rc io.ReadCloser, idle time.Duration) io.ReadCloser {
	if idle <= 0 {
		return rc
	}
	b := &idleBody{rc: rc, idle: idle}
	// Closing the body is what unblocks a Read that waits on the network.
	b.timer = time.AfterFunc(idle, func() {
		b.timedOut.Store(true)
		rc.Close()
	})
	return b
}

func (b *idleBody) Read(p []byte) (int, error) {
	n, err := b.rc.Read(p)
	if n > 0 {
		b.timer.Reset(b.idle)
	}
	if err != nil && b.timedOut.Load() {
		err = errStreamIdle
	}
	return n, err
}

func (b *idleBody) Close() error {
	b.timer.Stop()
	return b.rc.Close()
}

// streamTiming measures one stream as its events pass.
type streamTiming struct {
	start, last time.Time
	firstEvent  time.Duration
	maxGap      time.Duration
	events      int
}

func newStreamTiming() *streamTiming {
	now := time.Now()
	return &streamTiming{start: now, last: now}
}

// event notes that one event arrived from upstream.
func (t *streamTiming) event() {
	now := time.Now()
	gap := now.Sub(t.last)
	if t.events == 0 {
		t.firstEvent = gap
	} else if gap > t.maxGap {
		t.maxGap = gap
	}
	t.last = now
	t.events++
}

// log writes the line for a finished stream:
//
//	llmproxy: stream agent=… provider=xai model=grok-4.6 events=212 first_event=1.2s max_gap=48s total=57s end=ok
//
// first_event counts from the upstream's headers. max_gap is the longest
// silence between two events, or after the last one: a stream that is slow all
// along has a small max_gap and a large total, one that stalls has a large max_gap.
func (t *streamTiming) log(agentID, provider, model, end string) {
	if tail := time.Since(t.last); t.events > 0 && tail > t.maxGap {
		t.maxGap = tail
	}
	round := func(d time.Duration) time.Duration { return d.Round(10 * time.Millisecond) }
	first := "none"
	if t.events > 0 {
		first = round(t.firstEvent).String()
	}
	log.Printf("llmproxy: stream agent=%s provider=%s model=%s events=%d first_event=%s max_gap=%s total=%s end=%s",
		agentID, provider, model, t.events, first, round(t.maxGap), round(time.Since(t.start)), end)
}

// String names a provider in log lines.
func (p provider) String() string {
	switch p {
	case providerAnthropic:
		return "anthropic"
	case providerOpenAI:
		return "openai"
	case providerXAI:
		return "xai"
	case providerOpenRouter:
		return "openrouter"
	}
	return "unknown"
}

// streamErrorEvent returns the event that tells a client its stream failed,
// in the shape its provider uses, so that the client reports an error (and
// can retry) instead of taking a stream that just stopped for a short answer.
func streamErrorEvent(p provider, upstreamURL, msg string) (name string, data []byte) {
	switch {
	case p == providerAnthropic:
		data, _ = json.Marshal(map[string]any{
			"type":  "error",
			"error": map[string]any{"type": codeAnthropicOverload, "message": msg},
		})
		return "error", data
	case strings.HasSuffix(upstreamURL, "/responses"):
		data, _ = json.Marshal(map[string]any{"type": "error", "code": "server_error", "message": msg})
		return "error", data
	}
	data, _ = json.Marshal(map[string]any{
		"error": map[string]any{"type": "server_error", "code": "server_error", "message": msg},
	})
	return "", data
}
