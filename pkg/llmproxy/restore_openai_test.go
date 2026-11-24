package llmproxy

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func chatChunk(delta string, finish string) []byte {
	fr := "null"
	if finish != "" {
		fr = `"` + finish + `"`
	}
	return []byte(`{"id":"cc1","object":"chat.completion.chunk","model":"gpt-4o-mini","choices":[{"index":0,"delta":` + delta + `,"finish_reason":` + fr + `}]}`)
}

func contentDelta(s string) []byte {
	b, _ := marshalNoHTMLEscape(map[string]string{"content": s})
	return chatChunk(string(b), "")
}

func toolArgsDelta(idx int, args string) []byte {
	b, _ := marshalNoHTMLEscape(map[string]any{"tool_calls": []map[string]any{
		{"index": idx, "function": map[string]string{"arguments": args}},
	}})
	return chatChunk(string(b), "")
}

type chatParsed struct {
	Choices []struct {
		Delta struct {
			Content   *string `json:"content"`
			ToolCalls []struct {
				Index    int `json:"index"`
				Function struct {
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}

func parseChat(t *testing.T, data []byte) chatParsed {
	t.Helper()
	var p chatParsed
	if err := json.Unmarshal(data, &p); err != nil {
		t.Fatalf("bad chunk %s: %v", data, err)
	}
	return p
}

// runOpenAIRestorer feeds (name,data) pairs and returns the emitted events;
// an unchanged input is recorded as itself so callers can compare identity.
func runOpenAIRestorer(r *openaiStreamRestorer, in ...sseEvent) (out []sseEvent, changedFlags []bool) {
	for _, ev := range in {
		events, changed := r.Rewrite(ev.Name, ev.Data)
		changedFlags = append(changedFlags, changed)
		if !changed {
			out = append(out, ev)
			continue
		}
		out = append(out, events...)
	}
	return out, changedFlags
}

func TestOpenAIStreamRestorer_ChatContentSplit(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("TIGA_API_KEY")
	unchanged := contentDelta("hi ")
	in := []sseEvent{
		{Data: chatChunk(`{"role":"assistant","content":""}`, "")},
		{Data: unchanged},
		{Data: contentDelta("key=" + ph[:9])},
		{Data: contentDelta(ph[9:20])},
		{Data: contentDelta(ph[20:] + " ok")},
		{Data: chatChunk(`{}`, "stop")},
		{Data: []byte(`{"id":"cc1","choices":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)},
		{Data: []byte("[DONE]")},
	}
	out, changed := runOpenAIRestorer(newOpenAIStreamRestorer(secs), in...)

	if changed[1] {
		t.Error("unchanged content chunk must not be rewritten")
	}
	if changed[len(changed)-1] || changed[len(changed)-2] {
		t.Error("usage chunk and [DONE] must pass through")
	}
	var text strings.Builder
	for _, ev := range out {
		if ev.Name != "" {
			t.Errorf("chat events must stay data-only, got name %q", ev.Name)
		}
		if bytes.Contains(ev.Data, []byte(placeholderPrefix)) {
			t.Errorf("placeholder leaked: %s", ev.Data)
		}
		if bytes.Equal(ev.Data, []byte("[DONE]")) || bytes.Contains(ev.Data, []byte(`"choices":[]`)) {
			continue
		}
		p := parseChat(t, ev.Data)
		if c := p.Choices[0].Delta.Content; c != nil {
			text.WriteString(*c)
		}
	}
	if got, want := text.String(), "hi key="+testTigaValue+" ok"; got != want {
		t.Errorf("content: got %q want %q", got, want)
	}
	if !bytes.Equal(out[len(out)-1].Data, []byte("[DONE]")) {
		t.Error("[DONE] must be last")
	}
}

func TestOpenAIStreamRestorer_ChatToolCallArgsFlushAtFinish(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("PROXY_TOKEN")
	full := `{"cmd":"curl -H 'Authorization: Bearer ` + ph + `'"}`
	cut := strings.Index(full, ph) + 8
	in := []sseEvent{
		{Data: chatChunk(`{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"bash","arguments":""}}]}`, "")},
		{Data: toolArgsDelta(0, full[:cut])},
		{Data: toolArgsDelta(0, full[cut:cut+4])},
		{Data: toolArgsDelta(0, full[cut+4:])},
		// a second tool call whose arguments end in a partial placeholder
		{Data: toolArgsDelta(1, `{"x":"TIGABOT_SE`)},
		{Data: chatChunk(`{}`, "tool_calls")},
	}
	out, _ := runOpenAIRestorer(newOpenAIStreamRestorer(secs), in...)

	args := map[int]*strings.Builder{}
	var finishSeen bool
	for _, ev := range out {
		p := parseChat(t, ev.Data)
		for _, tc := range p.Choices[0].Delta.ToolCalls {
			if args[tc.Index] == nil {
				args[tc.Index] = &strings.Builder{}
			}
			args[tc.Index].WriteString(tc.Function.Arguments)
		}
		if p.Choices[0].FinishReason != nil {
			finishSeen = true
			// the partial for tool 1 must be folded into this chunk
			var found bool
			for _, tc := range p.Choices[0].Delta.ToolCalls {
				if tc.Index == 1 && tc.Function.Arguments == "TIGABOT_SE" {
					found = true
				}
			}
			if !found {
				t.Errorf("finish chunk should carry the flushed partial for tool 1: %s", ev.Data)
			}
		}
	}
	if !finishSeen {
		t.Fatal("finish chunk missing")
	}
	var parsed struct {
		Cmd string `json:"cmd"`
	}
	if err := json.Unmarshal([]byte(args[0].String()), &parsed); err != nil {
		t.Fatalf("tool 0 args invalid: %v\n%s", err, args[0].String())
	}
	if !strings.Contains(parsed.Cmd, "Bearer "+testTokenValue+"'") {
		t.Errorf("tool 0 args not restored: %q", parsed.Cmd)
	}
	if args[1].String() != `{"x":"TIGABOT_SE` {
		t.Errorf("tool 1 args: got %q", args[1].String())
	}
}

func respEvent(name string, fields map[string]any) sseEvent {
	fields["type"] = name
	b, _ := marshalNoHTMLEscape(fields)
	return sseEvent{Name: name, Data: b}
}

func TestOpenAIStreamRestorer_ResponsesDeltaAndDone(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("TIGA_API_KEY")
	full := "key=" + ph + " then TIGAB"
	in := []sseEvent{
		respEvent("response.created", map[string]any{"sequence_number": 0, "response": map[string]any{"id": "resp_1"}}),
		respEvent("response.output_text.delta", map[string]any{"sequence_number": 1, "item_id": "msg_1", "output_index": 0, "content_index": 0, "delta": "key=" + ph[:7]}),
		respEvent("response.output_text.delta", map[string]any{"sequence_number": 2, "item_id": "msg_1", "output_index": 0, "content_index": 0, "delta": ph[7:]}),
		respEvent("response.output_text.delta", map[string]any{"sequence_number": 3, "item_id": "msg_1", "output_index": 0, "content_index": 0, "delta": " then TIGAB"}),
		respEvent("response.output_text.done", map[string]any{"sequence_number": 4, "item_id": "msg_1", "output_index": 0, "content_index": 0, "text": full}),
		respEvent("response.content_part.done", map[string]any{"sequence_number": 5, "item_id": "msg_1", "part": map[string]any{"type": "output_text", "text": full}}),
		respEvent("response.output_item.done", map[string]any{"sequence_number": 6, "item": map[string]any{"id": "msg_1", "type": "message", "content": []map[string]any{{"type": "output_text", "text": full}}}}),
		respEvent("response.completed", map[string]any{"sequence_number": 7, "response": map[string]any{"output": []map[string]any{{"id": "msg_1", "content": []map[string]any{{"text": full}}}}, "usage": map[string]any{"input_tokens": 1}}}),
	}
	out, changed := runOpenAIRestorer(newOpenAIStreamRestorer(secs), in...)
	if changed[0] {
		t.Error("response.created must pass through")
	}
	want := "key=" + testTigaValue + " then TIGAB"
	var text strings.Builder
	for i, ev := range out {
		if ev.Name == "" {
			t.Errorf("event %d lost its name: %s", i, ev.Data)
		}
		if bytes.Contains(ev.Data, []byte(placeholderPrefix)) {
			t.Errorf("placeholder leaked in %s: %s", ev.Name, ev.Data)
		}
		var top map[string]json.RawMessage
		if err := json.Unmarshal(ev.Data, &top); err != nil {
			t.Fatalf("bad event: %v", err)
		}
		if ev.Name == "response.output_text.delta" {
			var d string
			_ = json.Unmarshal(top["delta"], &d)
			text.WriteString(d)
			var id string
			_ = json.Unmarshal(top["item_id"], &id)
			if id != "msg_1" {
				t.Errorf("delta item_id: %q", id)
			}
		}
		if ev.Name == "response.output_text.done" {
			// the event just before must be the synthetic delta carrying "TIGAB"
			prev := out[i-1]
			if prev.Name != "response.output_text.delta" || !bytes.Contains(prev.Data, []byte(`"delta":"TIGAB"`)) {
				t.Errorf("expected synthetic delta before .done, got %s %s", prev.Name, prev.Data)
			}
			if _, has := top["sequence_number"]; !has {
				t.Error(".done should keep its sequence_number")
			}
		}
	}
	if text.String() != want {
		t.Errorf("delta text: got %q want %q", text.String(), want)
	}
	for _, name := range []string{"response.output_text.done", "response.content_part.done", "response.output_item.done", "response.completed"} {
		found := false
		for _, ev := range out {
			if ev.Name == name && bytes.Contains(ev.Data, []byte(testTigaValue)) {
				found = true
			}
		}
		if !found {
			t.Errorf("%s not restored", name)
		}
	}
}

func TestOpenAIStreamRestorer_ResponsesFunctionArgs(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("PROXY_TOKEN")
	in := []sseEvent{
		respEvent("response.function_call_arguments.delta", map[string]any{"item_id": "fc_1", "output_index": 1, "delta": `{"h":"` + ph[:12]}),
		respEvent("response.function_call_arguments.delta", map[string]any{"item_id": "fc_1", "output_index": 1, "delta": ph[12:] + `"}`}),
		respEvent("response.function_call_arguments.done", map[string]any{"item_id": "fc_1", "output_index": 1, "arguments": `{"h":"` + ph + `"}`}),
	}
	out, _ := runOpenAIRestorer(newOpenAIStreamRestorer(secs), in...)
	var joined strings.Builder
	for _, ev := range out {
		if bytes.Contains(ev.Data, []byte(placeholderPrefix)) {
			t.Errorf("placeholder leaked: %s", ev.Data)
		}
		if ev.Name == "response.function_call_arguments.delta" {
			var top struct {
				Delta string `json:"delta"`
			}
			_ = json.Unmarshal(ev.Data, &top)
			joined.WriteString(top.Delta)
		}
	}
	if joined.String() != `{"h":"`+testTokenValue+`"}` {
		t.Errorf("joined args: %q", joined.String())
	}
}

func TestOpenAIStreamRestorer_NoSecretsIsPassthrough(t *testing.T) {
	ph := placeholderFor("TIGA_API_KEY")
	r := newOpenAIStreamRestorer(nil)
	for _, ev := range []sseEvent{
		{Data: contentDelta(ph)},
		respEvent("response.output_text.delta", map[string]any{"item_id": "m", "delta": ph}),
		respEvent("response.completed", map[string]any{"response": map[string]any{"output": []any{}}}),
	} {
		if _, changed := r.Rewrite(ev.Name, ev.Data); changed {
			t.Errorf("expected passthrough for %s", ev.Data)
		}
	}
}
