package llmproxy

import (
	"bytes"
	"encoding/json"
	"log"
	"strconv"
	"strings"
)

// sseEvent is one rewritten SSE event: Name is the event: line (empty for
// data-only streams such as chat completions), Data the data: payload.
type sseEvent struct {
	Name string
	Data []byte
}

// restoreOpenAIBody restores placeholders in a non-streaming OpenAI response.
// OpenAI carries no signed text, so a whole-body replace is safe.
func restoreOpenAIBody(body []byte, secrets []Secret) []byte {
	return restoreBytes(body, secrets)
}

// --- streaming ---

// chatChoice holds the replacers for one chat-completions choice: one for
// delta.content and one per tool call index.
type chatChoice struct {
	secrets   []Secret
	content   *streamReplacer
	tools     map[int]*streamReplacer
	toolOrder []int
}

// openaiStreamRestorer rewrites chat-completions chunks (data-only events)
// and Responses API events so placeholders split across deltas are restored.
type openaiStreamRestorer struct {
	secrets []Secret
	choices map[int]*chatChoice        // chat completions, keyed by choice index
	items   map[string]*streamReplacer // responses API, keyed by item_id
}

func newOpenAIStreamRestorer(secrets []Secret) *openaiStreamRestorer {
	return &openaiStreamRestorer{
		secrets: secrets,
		choices: map[int]*chatChoice{},
		items:   map[string]*streamReplacer{},
	}
}

// Rewrite returns the events to emit in place of (name, data). changed=false
// means the caller must forward the original raw bytes; changed=true with an
// empty slice means the event is fully held back for now.
func (o *openaiStreamRestorer) Rewrite(name string, data []byte) ([]sseEvent, bool) {
	if len(o.secrets) == 0 {
		return nil, false
	}
	switch name {
	case "":
		return o.rewriteChat(data)
	case "response.output_text.delta", "response.function_call_arguments.delta":
		return o.rewriteResponsesDelta(name, data)
	case "response.output_text.done", "response.function_call_arguments.done":
		return o.rewriteResponsesDone(name, data)
	case "response.content_part.done", "response.output_item.done", "response.completed", "response.incomplete":
		restored := restoreBytes(data, o.secrets)
		if bytes.Equal(restored, data) {
			return nil, false
		}
		return []sseEvent{{Name: name, Data: restored}}, true
	}
	return nil, false
}

func (o *openaiStreamRestorer) choice(idx int) *chatChoice {
	c := o.choices[idx]
	if c == nil {
		c = &chatChoice{secrets: o.secrets, content: newStreamReplacer(o.secrets), tools: map[int]*streamReplacer{}}
		o.choices[idx] = c
	}
	return c
}

func (c *chatChoice) tool(idx int) *streamReplacer {
	r := c.tools[idx]
	if r == nil {
		r = newStreamReplacer(c.secrets)
		c.tools[idx] = r
		c.toolOrder = append(c.toolOrder, idx)
	}
	return r
}

func (o *openaiStreamRestorer) rewriteChat(data []byte) ([]sseEvent, bool) {
	if bytes.Equal(bytes.TrimSpace(data), []byte("[DONE]")) {
		return nil, false
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, false
	}
	var choices []map[string]json.RawMessage
	if err := json.Unmarshal(top["choices"], &choices); err != nil || len(choices) == 0 {
		return nil, false
	}
	changed := false
	for ci, ch := range choices {
		var index int
		_ = json.Unmarshal(ch["index"], &index)
		c := o.choice(index)

		delta := map[string]json.RawMessage{}
		if raw, ok := ch["delta"]; ok {
			_ = json.Unmarshal(raw, &delta)
		}
		deltaChanged := false

		// delta.content
		var content string
		hasContent := false
		if raw, ok := delta["content"]; ok {
			if err := json.Unmarshal(raw, &content); err == nil {
				hasContent = true
			}
		}
		var contentOut string
		if hasContent {
			contentOut = c.content.Write(content)
			if contentOut != content || c.content.Held() {
				deltaChanged = true
			}
		}

		// delta.tool_calls[].function.arguments
		var toolCalls []map[string]json.RawMessage
		toolsChanged := false
		if raw, ok := delta["tool_calls"]; ok {
			_ = json.Unmarshal(raw, &toolCalls)
		}
		seenTool := map[int]int{} // tool index -> position in toolCalls
		for ti, tc := range toolCalls {
			var tidx int
			_ = json.Unmarshal(tc["index"], &tidx)
			seenTool[tidx] = ti
			fn := map[string]json.RawMessage{}
			if raw, ok := tc["function"]; ok {
				_ = json.Unmarshal(raw, &fn)
			}
			raw, ok := fn["arguments"]
			if !ok {
				continue
			}
			var args string
			if err := json.Unmarshal(raw, &args); err != nil {
				continue
			}
			r := c.tool(tidx)
			out := r.Write(args)
			if out != args || r.Held() {
				fn["arguments"] = mustJSONString(out)
				tc["function"], _ = marshalNoHTMLEscape(fn)
				toolsChanged = true
			}
		}

		// A finish_reason ends this choice: fold every held remainder in.
		if finished(ch["finish_reason"]) {
			if rem := c.content.Flush(); rem != "" {
				logPartial(rem)
				if !hasContent {
					hasContent = true
				}
				contentOut += rem
				deltaChanged = true
			}
			for _, tidx := range c.toolOrder {
				rem := c.tools[tidx].Flush()
				if rem == "" {
					continue
				}
				logPartial(rem)
				if pos, ok := seenTool[tidx]; ok {
					fn := map[string]json.RawMessage{}
					_ = json.Unmarshal(toolCalls[pos]["function"], &fn)
					var args string
					_ = json.Unmarshal(fn["arguments"], &args)
					fn["arguments"] = mustJSONString(args + rem)
					toolCalls[pos]["function"], _ = marshalNoHTMLEscape(fn)
				} else {
					fnBytes, _ := marshalNoHTMLEscape(map[string]string{"arguments": rem})
					toolCalls = append(toolCalls, map[string]json.RawMessage{
						"index":    json.RawMessage(strconv.Itoa(tidx)),
						"function": fnBytes,
					})
				}
				toolsChanged = true
			}
			delete(o.choices, index)
		}

		if !deltaChanged && !toolsChanged {
			continue
		}
		if deltaChanged {
			delta["content"] = mustJSONString(contentOut)
		}
		if toolsChanged {
			delta["tool_calls"], _ = marshalNoHTMLEscape(toolCalls)
		}
		deltaBytes, err := marshalNoHTMLEscape(delta)
		if err != nil {
			return nil, false
		}
		choices[ci]["delta"] = deltaBytes
		changed = true
	}
	if !changed {
		return nil, false
	}
	choicesBytes, err := marshalNoHTMLEscape(choices)
	if err != nil {
		return nil, false
	}
	top["choices"] = choicesBytes
	out, err := marshalNoHTMLEscape(top)
	if err != nil {
		return nil, false
	}
	return []sseEvent{{Data: out}}, true
}

func finished(raw json.RawMessage) bool {
	return len(raw) > 0 && !bytes.Equal(raw, []byte("null"))
}

func mustJSONString(s string) json.RawMessage {
	b, _ := marshalNoHTMLEscape(s)
	return b
}

func logPartial(rem string) {
	if strings.HasPrefix(rem, placeholderPrefix) {
		log.Printf("llmproxy: stream ended with a partial placeholder; forwarding as-is")
	}
}

func (o *openaiStreamRestorer) rewriteResponsesDelta(name string, data []byte) ([]sseEvent, bool) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, false
	}
	var itemID, delta string
	if err := json.Unmarshal(top["item_id"], &itemID); err != nil {
		return nil, false
	}
	if err := json.Unmarshal(top["delta"], &delta); err != nil {
		return nil, false
	}
	r := o.items[itemID]
	if r == nil {
		r = newStreamReplacer(o.secrets)
		o.items[itemID] = r
	}
	out := r.Write(delta)
	if out == delta && !r.Held() {
		return nil, false
	}
	if out == "" {
		return []sseEvent{}, true
	}
	top["delta"] = mustJSONString(out)
	b, err := marshalNoHTMLEscape(top)
	if err != nil {
		return nil, false
	}
	return []sseEvent{{Name: name, Data: b}}, true
}

func (o *openaiStreamRestorer) rewriteResponsesDone(name string, data []byte) ([]sseEvent, bool) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(data, &top); err != nil {
		return nil, false
	}
	var events []sseEvent
	var itemID string
	if err := json.Unmarshal(top["item_id"], &itemID); err == nil {
		if r := o.items[itemID]; r != nil {
			delete(o.items, itemID)
			if rem := r.Flush(); rem != "" {
				logPartial(rem)
				deltaName := strings.TrimSuffix(name, ".done") + ".delta"
				synth := map[string]json.RawMessage{}
				for k, v := range top {
					switch k {
					case "sequence_number", "text", "arguments":
						continue
					}
					synth[k] = v
				}
				synth["type"] = mustJSONString(deltaName)
				synth["delta"] = mustJSONString(rem)
				if b, err := marshalNoHTMLEscape(synth); err == nil {
					events = append(events, sseEvent{Name: deltaName, Data: b})
				}
			}
		}
	}
	restored := restoreBytes(data, o.secrets)
	if len(events) == 0 && bytes.Equal(restored, data) {
		return nil, false
	}
	events = append(events, sseEvent{Name: name, Data: restored})
	return events, true
}
