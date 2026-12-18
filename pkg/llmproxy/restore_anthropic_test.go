package llmproxy

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
)

func TestRestoreAnthropicBody_RestoresTextAndToolUseOnly(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")
	thinking := `{"type":"thinking","thinking":"I will use ` + ph + ` here","signature":"sig123"}`
	body := []byte(`{"id":"msg_1","type":"message","role":"assistant","model":"claude-sonnet-4-6","content":[` +
		thinking + `,` +
		`{"type":"text","text":"key is ` + ph + `"},` +
		`{"type":"tool_use","id":"tu_1","name":"bash","input":{"command":"curl -H 'Authorization: Bearer ` + ph + `' x"}}` +
		`],"usage":{"input_tokens":1,"output_tokens":2}}`)

	out := restoreAnthropicBody(body, secs)

	var parsed struct {
		Content []json.RawMessage `json:"content"`
		Usage   json.RawMessage   `json:"usage"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("restored body invalid json: %v\n%s", err, out)
	}
	if len(parsed.Content) != 3 {
		t.Fatalf("content len %d", len(parsed.Content))
	}
	if string(parsed.Content[0]) != thinking {
		t.Errorf("thinking block altered:\n got %s\nwant %s", parsed.Content[0], thinking)
	}
	if !bytes.Contains(parsed.Content[1], []byte(`"text":"key is `+testTigaValue+`"`)) {
		t.Errorf("text block not restored: %s", parsed.Content[1])
	}
	if !bytes.Contains(parsed.Content[2], []byte(`Bearer `+testTigaValue+`'`)) {
		t.Errorf("tool_use input not restored: %s", parsed.Content[2])
	}
	if string(parsed.Usage) != `{"input_tokens":1,"output_tokens":2}` {
		t.Errorf("usage altered: %s", parsed.Usage)
	}
}

func TestRestoreAnthropicBody_NoPlaceholderReturnsSameBytes(t *testing.T) {
	secs := testSecrets(t)
	body := []byte(`{"content":[{"type":"text","text":"hi"}]}`)
	out := restoreAnthropicBody(body, secs)
	if &out[0] != &body[0] {
		t.Error("expected original slice when nothing to restore")
	}
}

// --- streaming ---

func anthEvent(s string) []byte { return []byte(s) }

func blockStart(idx int, kind string) []byte {
	if kind == "tool_use" {
		return anthEvent(`{"type":"content_block_start","index":` + itoa(idx) + `,"content_block":{"type":"tool_use","id":"tu_1","name":"bash","input":{}}}`)
	}
	return anthEvent(`{"type":"content_block_start","index":` + itoa(idx) + `,"content_block":{"type":"` + kind + `","` + kind + `":""}}`)
}

func textDelta(idx int, text string) []byte {
	b, _ := marshalNoHTMLEscape(map[string]any{"type": "content_block_delta", "index": idx,
		"delta": map[string]any{"type": "text_delta", "text": text}})
	return b
}

func jsonDelta(idx int, partial string) []byte {
	b, _ := marshalNoHTMLEscape(map[string]any{"type": "content_block_delta", "index": idx,
		"delta": map[string]any{"type": "input_json_delta", "partial_json": partial}})
	return b
}

func thinkingDelta(idx int, text string) []byte {
	b, _ := marshalNoHTMLEscape(map[string]any{"type": "content_block_delta", "index": idx,
		"delta": map[string]any{"type": "thinking_delta", "thinking": text}})
	return b
}

func blockStop(idx int) []byte {
	return anthEvent(`{"type":"content_block_stop","index":` + itoa(idx) + `}`)
}

func itoa(i int) string { return strconv.Itoa(i) }

// runAnthropicRestorer feeds chunks and returns every emitted payload.
func runAnthropicRestorer(r *anthropicStreamRestorer, chunks ...[]byte) [][]byte {
	var out [][]byte
	for _, c := range chunks {
		out = append(out, r.Rewrite(extractEventType(c), c)...)
	}
	return out
}

func deltaField(t *testing.T, payload []byte, key string) string {
	t.Helper()
	var ev struct {
		Type  string                     `json:"type"`
		Delta map[string]json.RawMessage `json:"delta"`
	}
	if err := json.Unmarshal(payload, &ev); err != nil {
		t.Fatalf("bad payload %s: %v", payload, err)
	}
	if ev.Type != "content_block_delta" {
		return ""
	}
	var s string
	if raw, ok := ev.Delta[key]; ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

func TestAnthropicStreamRestorer_TextSplitAcrossDeltas(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")
	unchanged := textDelta(0, "hello ")
	chunks := [][]byte{
		blockStart(0, "text"),
		unchanged,
		textDelta(0, "key="+ph[:9]),
		textDelta(0, ph[9:20]),
		textDelta(0, ph[20:]+" done"),
		blockStop(0),
	}
	out := runAnthropicRestorer(newAnthropicStreamRestorer(secs), chunks...)

	var text strings.Builder
	for _, p := range out {
		if bytes.Contains(p, []byte(placeholderPrefix)) {
			t.Errorf("emitted payload contains placeholder prefix: %s", p)
		}
		text.WriteString(deltaField(t, p, "text"))
	}
	if got, want := text.String(), "hello key="+testTigaValue+" done"; got != want {
		t.Errorf("concatenated text: got %q want %q", got, want)
	}
	// The unchanged delta must be forwarded as the identical slice.
	found := false
	for _, p := range out {
		if len(p) > 0 && len(unchanged) > 0 && &p[0] == &unchanged[0] {
			found = true
		}
	}
	if !found {
		t.Error("unchanged delta was re-marshaled instead of forwarded")
	}
	if string(out[len(out)-1]) != string(blockStop(0)) {
		t.Errorf("last payload should be the stop event: %s", out[len(out)-1])
	}
}

func TestAnthropicStreamRestorer_PartialAtStop(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")
	out := runAnthropicRestorer(newAnthropicStreamRestorer(secs),
		blockStart(0, "text"),
		textDelta(0, "x "+ph[:11]),
		blockStop(0),
	)
	// expect: start, rewritten delta "x ", synthetic delta with the partial, stop
	if len(out) != 4 {
		t.Fatalf("want 4 payloads, got %d: %s", len(out), bytes.Join(out, []byte("\n")))
	}
	if got := deltaField(t, out[1], "text"); got != "x " {
		t.Errorf("first delta: %q", got)
	}
	if got := deltaField(t, out[2], "text"); got != ph[:11] {
		t.Errorf("synthetic delta: got %q want %q", got, ph[:11])
	}
	if string(out[3]) != string(blockStop(0)) {
		t.Errorf("last: %s", out[3])
	}
}

func TestAnthropicStreamRestorer_ToolUsePartialJSON(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("PROXY_TOKEN")
	full := `{"command":"curl -H 'Authorization: Bearer ` + ph + `' https://x"}`
	cut := strings.Index(full, ph) + 7
	out := runAnthropicRestorer(newAnthropicStreamRestorer(secs),
		blockStart(1, "tool_use"),
		jsonDelta(1, full[:cut]),
		jsonDelta(1, full[cut:cut+5]),
		jsonDelta(1, full[cut+5:]),
		blockStop(1),
	)
	var joined strings.Builder
	for _, p := range out {
		var ev struct {
			Type  string `json:"type"`
			Delta struct {
				Type string `json:"type"`
			} `json:"delta"`
		}
		_ = json.Unmarshal(p, &ev)
		if ev.Type == "content_block_delta" && ev.Delta.Type != "input_json_delta" {
			t.Errorf("delta type changed: %s", p)
		}
		joined.WriteString(deltaField(t, p, "partial_json"))
	}
	var args struct {
		Command string `json:"command"`
	}
	if err := json.Unmarshal([]byte(joined.String()), &args); err != nil {
		t.Fatalf("joined partial_json not valid: %v\n%s", err, joined.String())
	}
	if !strings.Contains(args.Command, "Bearer "+testTokenValue+"'") {
		t.Errorf("value not restored in tool input: %q", args.Command)
	}
}

func TestAnthropicStreamRestorer_ThinkingUntouched(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")
	start := blockStart(0, "thinking")
	delta := thinkingDelta(0, "use "+ph+" now")
	stop := blockStop(0)
	out := runAnthropicRestorer(newAnthropicStreamRestorer(secs), start, delta, stop)
	if len(out) != 3 {
		t.Fatalf("want 3 payloads got %d", len(out))
	}
	for i, want := range [][]byte{start, delta, stop} {
		if &out[i][0] != &want[0] {
			t.Errorf("payload %d not forwarded byte-identical: %s", i, out[i])
		}
	}
}

func TestAnthropicStreamRestorer_PassthroughEvents(t *testing.T) {
	secs := testSecrets(t)
	ping := anthEvent(`{"type":"ping"}`)
	msgStop := anthEvent(`{"type":"message_stop","amazon-bedrock-invocationMetrics":{"inputTokenCount":1}}`)
	out := runAnthropicRestorer(newAnthropicStreamRestorer(secs), ping, msgStop)
	if len(out) != 2 || &out[0][0] != &ping[0] || &out[1][0] != &msgStop[0] {
		t.Errorf("non-content events must be forwarded as-is")
	}
}

func TestAnthropicStreamRestorer_NoSecretsPassthrough(t *testing.T) {
	ph := placeholderFor("MURDR_API_KEY")
	d := textDelta(0, ph)
	out := runAnthropicRestorer(newAnthropicStreamRestorer(nil), blockStart(0, "text"), d, blockStop(0))
	if len(out) != 3 || &out[1][0] != &d[0] {
		t.Error("with no secrets every payload must be forwarded as-is")
	}
}
