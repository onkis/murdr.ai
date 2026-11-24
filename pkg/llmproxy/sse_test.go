package llmproxy

import (
	"bufio"
	"bytes"
	"os"
	"strings"
	"testing"
)

func TestSplitSSEEvents_Anthropic(t *testing.T) {
	raw, err := os.ReadFile("testdata/anthropic_stream.sse")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	events := collectEvents(raw)
	if len(events) < 5 {
		t.Fatalf("expected at least 5 events, got %d", len(events))
	}
	if !strings.Contains(events[0], "message_start") {
		t.Errorf("first event should be message_start, got: %q", events[0])
	}
	if !strings.Contains(events[len(events)-1], "message_stop") {
		t.Errorf("last event should be message_stop, got: %q", events[len(events)-1])
	}
}

func TestParseSSEEvent(t *testing.T) {
	raw := "event: message_delta\ndata: {\"type\":\"x\"}"
	name, data := parseSSEEvent([]byte(raw))
	if name != "message_delta" {
		t.Errorf("event name: got %q", name)
	}
	if string(data) != `{"type":"x"}` {
		t.Errorf("data: got %q", data)
	}
}

func collectEvents(raw []byte) []string {
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	sc.Split(splitSSEEvents)
	var out []string
	for sc.Scan() {
		out = append(out, string(sc.Bytes()))
	}
	return out
}

func TestWriteSSEEvent_WithAndWithoutName(t *testing.T) {
	var buf bytes.Buffer
	w := bufio.NewWriter(&buf)
	if err := writeSSEEvent(w, "content_block_delta", []byte(`{"a":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := writeSSEEvent(w, "", []byte(`{"b":2}`)); err != nil {
		t.Fatal(err)
	}
	want := "event: content_block_delta\ndata: {\"a\":1}\n\ndata: {\"b\":2}\n\n"
	if buf.String() != want {
		t.Errorf("got %q want %q", buf.String(), want)
	}
}
