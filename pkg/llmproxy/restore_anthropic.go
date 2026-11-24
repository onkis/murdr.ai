package llmproxy

import (
	"bytes"
	"encoding/json"
	"log"
	"strings"
)

// containsAnyPlaceholder is the cheap pre-check that lets the restore paths
// return the original bytes untouched in the common case.
func containsAnyPlaceholder(b []byte, secrets []Secret) bool {
	for _, s := range secrets {
		if bytes.Contains(b, []byte(s.Placeholder)) {
			return true
		}
	}
	return false
}

// restoreAnthropicBody restores placeholders in a non-streaming Messages
// response. Only text and tool_use blocks are touched: thinking and
// redacted_thinking blocks are signed, and altering them makes the next turn
// fail, so their bytes are forwarded exactly. Returns body itself when there
// is nothing to restore.
func restoreAnthropicBody(body []byte, secrets []Secret) []byte {
	if len(secrets) == 0 || !containsAnyPlaceholder(body, secrets) {
		return body
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(body, &top); err != nil {
		return body
	}
	var blocks []json.RawMessage
	if err := json.Unmarshal(top["content"], &blocks); err != nil {
		return body
	}
	changed := false
	for i, blk := range blocks {
		switch anthropicBlockType(blk) {
		case "text", "tool_use":
			restored := restoreBytes(blk, secrets)
			if !bytes.Equal(restored, blk) {
				blocks[i] = restored
				changed = true
			}
		}
	}
	if !changed {
		return body
	}
	content, err := marshalNoHTMLEscape(blocks)
	if err != nil {
		return body
	}
	top["content"] = content
	out, err := marshalNoHTMLEscape(top)
	if err != nil {
		return body
	}
	return out
}

func anthropicBlockType(blk []byte) string {
	var probe struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(blk, &probe)
	return probe.Type
}

// --- streaming ---

// anthropicBlock is the per-content-block state for an in-flight stream:
// which delta kind the block carries and the hold-back replacer for it.
type anthropicBlock struct {
	deltaType string // "text_delta" | "input_json_delta"
	field     string // "text" | "partial_json"
	r         *streamReplacer
}

// anthropicStreamRestorer rewrites Anthropic-shaped stream payloads (the
// Bedrock chunks) so placeholders split across deltas are restored. Only
// text and tool_use blocks are registered; thinking deltas pass through.
type anthropicStreamRestorer struct {
	secrets []Secret
	blocks  map[int]*anthropicBlock
}

func newAnthropicStreamRestorer(secrets []Secret) *anthropicStreamRestorer {
	return &anthropicStreamRestorer{secrets: secrets, blocks: map[int]*anthropicBlock{}}
}

// Rewrite returns the payload(s) to emit in place of chunk: the chunk itself
// (passthrough), nothing (fully held back), a rewritten delta, or a synthetic
// delta followed by the chunk at content_block_stop.
func (a *anthropicStreamRestorer) Rewrite(evType string, chunk []byte) [][]byte {
	if len(a.secrets) == 0 {
		return [][]byte{chunk}
	}
	switch evType {
	case "content_block_start":
		a.registerBlock(chunk)
		return [][]byte{chunk}
	case "content_block_delta":
		return a.rewriteDelta(chunk)
	case "content_block_stop":
		return a.stopBlock(chunk)
	}
	return [][]byte{chunk}
}

func (a *anthropicStreamRestorer) registerBlock(chunk []byte) {
	var ev struct {
		Index        int `json:"index"`
		ContentBlock struct {
			Type string `json:"type"`
		} `json:"content_block"`
	}
	if err := json.Unmarshal(chunk, &ev); err != nil {
		return
	}
	switch ev.ContentBlock.Type {
	case "text":
		a.blocks[ev.Index] = &anthropicBlock{deltaType: "text_delta", field: "text", r: newStreamReplacer(a.secrets)}
	case "tool_use":
		a.blocks[ev.Index] = &anthropicBlock{deltaType: "input_json_delta", field: "partial_json", r: newStreamReplacer(a.secrets)}
	}
}

func (a *anthropicStreamRestorer) rewriteDelta(chunk []byte) [][]byte {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(chunk, &top); err != nil {
		return [][]byte{chunk}
	}
	var index int
	if err := json.Unmarshal(top["index"], &index); err != nil {
		return [][]byte{chunk}
	}
	blk := a.blocks[index]
	if blk == nil {
		return [][]byte{chunk}
	}
	var delta map[string]json.RawMessage
	if err := json.Unmarshal(top["delta"], &delta); err != nil {
		return [][]byte{chunk}
	}
	var deltaType, text string
	if err := json.Unmarshal(delta["type"], &deltaType); err != nil || deltaType != blk.deltaType {
		return [][]byte{chunk}
	}
	if err := json.Unmarshal(delta[blk.field], &text); err != nil {
		return [][]byte{chunk}
	}
	out := blk.r.Write(text)
	// Invariant: forward the original bytes unless the replacer changed or
	// held something. Re-encoding a delta can mangle split surrogate escapes.
	if out == text && !blk.r.Held() {
		return [][]byte{chunk}
	}
	if out == "" {
		return nil
	}
	encoded, err := marshalNoHTMLEscape(out)
	if err != nil {
		return [][]byte{chunk}
	}
	delta[blk.field] = encoded
	deltaBytes, err := marshalNoHTMLEscape(delta)
	if err != nil {
		return [][]byte{chunk}
	}
	top["delta"] = deltaBytes
	rewritten, err := marshalNoHTMLEscape(top)
	if err != nil {
		return [][]byte{chunk}
	}
	return [][]byte{rewritten}
}

func (a *anthropicStreamRestorer) stopBlock(chunk []byte) [][]byte {
	var ev struct {
		Index int `json:"index"`
	}
	if err := json.Unmarshal(chunk, &ev); err != nil {
		return [][]byte{chunk}
	}
	blk := a.blocks[ev.Index]
	if blk == nil {
		return [][]byte{chunk}
	}
	delete(a.blocks, ev.Index)
	rem := blk.r.Flush()
	if rem == "" {
		return [][]byte{chunk}
	}
	if strings.HasPrefix(rem, placeholderPrefix) {
		log.Printf("llmproxy: block %d ended with a partial placeholder; forwarding as-is", ev.Index)
	}
	synth, err := marshalNoHTMLEscape(map[string]any{
		"type":  "content_block_delta",
		"index": ev.Index,
		"delta": map[string]any{"type": blk.deltaType, blk.field: rem},
	})
	if err != nil {
		return [][]byte{chunk}
	}
	return [][]byte{synth, chunk}
}
