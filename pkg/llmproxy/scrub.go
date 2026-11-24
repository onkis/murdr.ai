package llmproxy

import (
	"bytes"
	"encoding/json"
)

// Escape-aware scrubbing. IsScrubbable only pins down how *this* process
// encodes a secret (plain ASCII, no escaping), which is what the restore
// direction relies on. It says nothing about how a client encodes the same
// value on the way in: JSON permits \uXXXX for any character, so a body can
// carry the key as "TESTTIGAKEY..." and a byte-level match sees nothing
// while the provider's decoder sees the real key. Tool output adds a layer:
// it is commonly a JSON document serialized into a content string, so the
// secret may sit behind two or more rounds of escaping.
//
// The scanner below walks the raw bytes, decodes only the string tokens that
// contain a backslash, scrubs the decoded value (recursing into it as JSON
// text so nested serialized output is covered), and splices a re-encoded
// token back only when the value actually changed. Every other byte of the
// body is forwarded exactly as received: no whole-document round trip, so key
// order, number formatting, signed thinking blocks and the escapes in other
// strings are preserved.
//
// The only values ever left alone are provider protocol positions on the
// request body itself (isProtocolOpaque): content the provider signed or
// encrypted, identified by the exact path it sits at in the document, never
// by field name or by the shape of the enclosing object alone. A tool_use
// input or tool result that happens to look like a thinking block is data
// the agent produced and is scrubbed like any other. Decoded tool output is
// ordinary text and is scanned with no exclusions, however its fields happen
// to be named. Object keys are scrubbed the same way as values: the
// provider decodes both.

// maxScrubDepth bounds recursion into serialized-JSON-inside-strings.
// Depth 1 is the body's own string values; each further level is a JSON
// document found inside a string at the level above.
const maxScrubDepth = 4

// candidateKeys are the field names that can be opaque when, and only when,
// they sit at a provider protocol position (see isProtocolOpaque).
var candidateKeys = map[string]bool{
	"signature":         true,
	"data":              true,
	"block_binding":     true,
	"encrypted_content": true,
}

// container is one open object or array on the scanner's stack.
type container struct {
	key    string // key this container was opened under; "" for the root or an array element
	kind   byte   // '{' or '['
	start  int    // offset of the opening byte in body
	opaque bool   // whole subtree is a protocol-opaque value
	typ    string // memoized "type" member (objects only)
	typed  bool
}

func (c *container) objectType(body []byte) string {
	if !c.typed {
		c.typ, c.typed = objectType(body, c.start), true
	}
	return c.typ
}

// stackIs reports whether stack has exactly the given container kinds and
// keys, outermost first: kinds[i] is the i-th container's opening byte and
// keys[i] the key it was opened under ("" for the root or an array element).
func stackIs(stack []container, kinds string, keys ...string) bool {
	if len(stack) != len(kinds) || len(stack) != len(keys) {
		return false
	}
	for i := range stack {
		if stack[i].kind != kinds[i] || stack[i].key != keys[i] {
			return false
		}
	}
	return true
}

// isProtocolOpaque reports whether the value about to be read under key,
// inside the container at the top of stack, is one the provider signed or
// encrypted. These are the only positions the scrubber leaves untouched,
// and each is pinned to its exact path in the request body:
//
//   - signature of a {"type":"thinking"} block at messages[i].content[j]
//     (Anthropic Messages API)
//   - data of a {"type":"redacted_thinking"} block at messages[i].content[j]
//     (Anthropic Messages API)
//   - encrypted_content of a {"type":"reasoning"} item at input[i]
//     (OpenAI / xAI Responses API)
//   - block_binding inside the request's top-level "thinking" object
//
// The same names, and the same object shapes, anywhere else (tool_use input,
// tool_result content, tool output, image sources, a bare body) are ordinary
// data.
func isProtocolOpaque(body []byte, key string, stack []container) bool {
	if !candidateKeys[key] || len(stack) == 0 {
		return false
	}
	enc := &stack[len(stack)-1]
	if enc.kind != '{' {
		return false
	}
	switch key {
	case "block_binding":
		return stackIs(stack, "{{", "", "thinking")
	case "signature":
		return stackIs(stack, "{[{[{", "", "messages", "", "content", "") &&
			enc.objectType(body) == "thinking"
	case "data":
		return stackIs(stack, "{[{[{", "", "messages", "", "content", "") &&
			enc.objectType(body) == "redacted_thinking"
	case "encrypted_content":
		return stackIs(stack, "{[{", "", "input", "") &&
			enc.objectType(body) == "reasoning"
	}
	return false
}

// scrubText replaces every secret in s, whether it appears literally or
// behind JSON string escapes (s is treated as JSON text). It is the routine
// applied at every nesting level; depth is how many more levels of
// serialized JSON it may descend into, and protocol is true only for the
// request body itself, where provider-signed positions are skipped. s comes
// back unchanged (same backing array) when there is nothing to do.
func scrubText(s []byte, secrets []Secret, depth int, protocol bool) []byte {
	for _, sec := range secrets {
		if bytes.Contains(s, []byte(sec.Value)) {
			s = bytes.ReplaceAll(s, []byte(sec.Value), []byte(sec.Placeholder))
		}
	}
	if depth > 0 && bytes.IndexByte(s, '\\') >= 0 {
		s = scrubEscapedStrings(s, secrets, depth, protocol)
	}
	return s
}

// scrubEscapedStrings scans body for JSON string tokens containing a
// backslash, decodes each, scrubs the decoded text with scrubText, and
// splices a re-encoded token back only when the text changed. Object keys
// are scrubbed exactly like values (the original key still drives protocol
// position tracking). With protocol set, values at provider-opaque
// positions (and their subtrees, keys included) are skipped. Malformed input
// stops the scan at the first unterminated string and is otherwise returned
// as-is.
func scrubEscapedStrings(body []byte, secrets []Secret, depth int, protocol bool) []byte {
	var out []byte // nil until the first rewrite
	last := 0      // start of the region of body not yet copied to out

	lastKey := "" // key the next value belongs to
	var stack []container
	opaqueDepth := 0 // open containers that are inside an opaque subtree

	// rewrite scrubs the decoded text s of the token body[start:end] and, when
	// it changed, splices the re-encoded token into out.
	rewrite := func(s string, start, end int) {
		ns := scrubText([]byte(s), secrets, depth-1, false)
		if string(ns) == s {
			return
		}
		enc, err := marshalNoHTMLEscape(string(ns))
		if err != nil {
			return
		}
		out = append(out, body[last:start]...)
		out = append(out, enc...)
		last = end
	}

	for i := 0; i < len(body); {
		switch c := body[i]; c {
		case '{', '[':
			opaque := opaqueDepth == 0 && protocol && isProtocolOpaque(body, lastKey, stack)
			stack = append(stack, container{key: lastKey, kind: c, start: i, opaque: opaque})
			if opaque {
				opaqueDepth++
			}
			lastKey = ""
			i++
		case '}', ']':
			if n := len(stack); n > 0 {
				top := stack[n-1]
				stack = stack[:n-1]
				lastKey = top.key
				if top.opaque {
					opaqueDepth--
				}
			}
			i++
		case '"':
			start := i
			end, ok := scanJSONString(body, start)
			if !ok {
				i = len(body)
				continue
			}
			i = end
			tok := body[start:end]

			// A string followed by ':' is an object key.
			j := end
			for j < len(body) && isJSONSpace(body[j]) {
				j++
			}
			if j < len(body) && body[j] == ':' {
				k, decoded := string(tok[1:len(tok)-1]), false
				if bytes.IndexByte(tok, '\\') >= 0 {
					if err := json.Unmarshal(tok, &k); err == nil {
						decoded = true
					}
				}
				lastKey = k
				// The provider decodes keys too, so an escaped secret used as
				// a property name is scrubbed like a value. Literal keys are
				// already covered by the byte-level pass. Keys inside a signed
				// subtree stay put, as its values do.
				if decoded && opaqueDepth == 0 {
					rewrite(k, start, end)
				}
				continue
			}

			if opaqueDepth > 0 || (protocol && isProtocolOpaque(body, lastKey, stack)) {
				continue
			}
			if bytes.IndexByte(tok, '\\') < 0 {
				continue // already covered by the byte-level pass
			}
			var s string
			if err := json.Unmarshal(tok, &s); err != nil {
				continue
			}
			rewrite(s, start, end)
		default:
			i++
		}
	}
	if out == nil {
		return body
	}
	return append(out, body[last:]...)
}

// objectType returns the string value of the "type" member of the object
// opening at body[start], or "" when there is none, the value is not a
// string, or the object is malformed. Only that object's own members are
// examined; nested containers and strings are skipped over.
func objectType(body []byte, start int) string {
	level := 0
	for i := start; i < len(body); {
		switch body[i] {
		case '{', '[':
			level++
			i++
		case '}', ']':
			level--
			if level <= 0 {
				return ""
			}
			i++
		case '"':
			end, ok := scanJSONString(body, i)
			if !ok {
				return ""
			}
			if level == 1 && string(body[i:end]) == `"type"` {
				j := end
				for j < len(body) && isJSONSpace(body[j]) {
					j++
				}
				if j >= len(body) || body[j] != ':' {
					i = end
					continue // a string value that happens to be "type"
				}
				j++
				for j < len(body) && isJSONSpace(body[j]) {
					j++
				}
				if j >= len(body) || body[j] != '"' {
					return ""
				}
				vend, ok := scanJSONString(body, j)
				if !ok {
					return ""
				}
				var v string
				if err := json.Unmarshal(body[j:vend], &v); err != nil {
					return ""
				}
				return v
			}
			i = end
		default:
			i++
		}
	}
	return ""
}

// scanJSONString returns the index just past the closing quote of the string
// token that opens at body[start], honouring backslash escapes. ok is false
// when the string is unterminated.
func scanJSONString(body []byte, start int) (end int, ok bool) {
	for i := start + 1; i < len(body); i++ {
		switch body[i] {
		case '\\':
			i++ // skip the escaped byte; a trailing lone backslash falls out of the loop
		case '"':
			return i + 1, true
		}
	}
	return 0, false
}

func isJSONSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r'
}
