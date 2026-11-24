package llmproxy

import (
	"bytes"
	"encoding/json"
	"sort"
)

// Secret scrubbing: the sandbox holds real credentials (the agent's Tiga API
// key and its proxy bearer token). When those values show up in a prompt —
// tool output from `env`, a cat of opencode.json, an echoed header — the proxy
// swaps them for a placeholder before the provider sees them, and swaps the
// placeholder back in the provider's reply so the agent's tool calls still
// carry working credentials.
//
// Placeholders are deterministic per secret name, so they are stable across
// turns (prompt-cache friendly), the model copies them verbatim into tool
// calls, and after a key rotation old placeholders in history still restore
// to the current key.

const placeholderPrefix = "TIGABOT_SECRET_"

// minSecretLen guards against scrubbing values so short that replacing them
// would mangle unrelated text.
const minSecretLen = 8

// Secret is a value to scrub from prompts and restore in replies. Build one
// with NewSecret so the placeholder and scrubbability check are consistent.
type Secret struct {
	Name        string
	Value       string
	Placeholder string
}

// IsScrubbable reports whether a value is safe to splice into JSON at the
// byte level: every byte must survive json.Marshal unchanged, at any depth of
// JSON-in-a-string (printable ASCII other than space, quotes, backslashes, and
// the HTML-escaped <>&), and the value must be long enough to be unambiguous.
// That guarantees the restore direction (placeholder -> value inside provider
// output, including partial_json) and the proxy's own re-encoding. It
// constrains nothing about how a client encodes the value on the way in,
// which is why scrubRequest also matches decoded string values (see scrub.go).
// Callers that accept user secrets must reject values that fail this check.
func IsScrubbable(v string) bool {
	if len(v) < minSecretLen {
		return false
	}
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c <= ' ' || c > '~' {
			return false
		}
		switch c {
		case '"', '\\', '<', '>', '&':
			return false
		}
	}
	return true
}

func placeholderFor(name string) string {
	return placeholderPrefix + name
}

// NewSecret returns ok=false when the value fails IsScrubbable.
func NewSecret(name, value string) (Secret, bool) {
	if !IsScrubbable(value) {
		return Secret{}, false
	}
	return Secret{Name: name, Value: value, Placeholder: placeholderFor(name)}, true
}

// sortSecrets orders by value length descending so a longer secret that
// contains a shorter one is replaced first. Placeholder ties are broken the
// same way for the reverse direction.
func sortSecrets(s []Secret) {
	sort.SliceStable(s, func(i, j int) bool {
		if len(s[i].Value) != len(s[j].Value) {
			return len(s[i].Value) > len(s[j].Value)
		}
		return len(s[i].Placeholder) > len(s[j].Placeholder)
	})
}

// scrubRequest replaces every secret value in body with its placeholder.
// Two passes: a byte-level replace for values that appear literally, then an
// escape-aware pass (scrub.go) that decodes JSON string tokens so a value
// hidden behind \uXXXX escapes, at any of maxScrubDepth levels of serialized
// JSON, is caught too. Only string tokens that actually held a secret are
// rewritten; every other byte is forwarded as received.
func scrubRequest(body []byte, secrets []Secret) []byte {
	if len(secrets) == 0 {
		return body
	}
	return scrubText(body, secrets, maxScrubDepth, true)
}

// restoreBytes replaces every placeholder in b with its secret value. When
// nothing matches, b is returned as-is (same backing array) so callers can
// forward original bytes untouched.
func restoreBytes(b []byte, secrets []Secret) []byte {
	for _, s := range secrets {
		if bytes.Contains(b, []byte(s.Placeholder)) {
			b = bytes.ReplaceAll(b, []byte(s.Placeholder), []byte(s.Value))
		}
	}
	return b
}

// marshalNoHTMLEscape is json.Marshal without the default HTML escaping, so
// tool commands containing &&, <, > survive a re-serialization intact.
func marshalNoHTMLEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// --- streaming replacer ---

// streamReplacer restores placeholders in text that arrives in arbitrary
// chunks. It emits everything it can prove is not the start of a placeholder
// and holds back the longest suffix that is a proper prefix of one, so a
// placeholder split across deltas is still restored. Emitted output is never
// re-scanned, so a restored value cannot combine with following text into a
// second match.
type streamReplacer struct {
	secrets []Secret
	pending []byte
}

func newStreamReplacer(secrets []Secret) *streamReplacer {
	return &streamReplacer{secrets: secrets}
}

// Write appends s and returns the text that is safe to emit now.
func (r *streamReplacer) Write(s string) string {
	if len(r.secrets) == 0 {
		return s
	}
	r.pending = append(r.pending, s...)
	var out []byte
	for {
		bestIdx, bestSec := -1, -1
		for i, sec := range r.secrets {
			idx := bytes.Index(r.pending, []byte(sec.Placeholder))
			if idx >= 0 && (bestIdx < 0 || idx < bestIdx) {
				bestIdx, bestSec = idx, i
			}
		}
		if bestIdx < 0 {
			break
		}
		out = append(out, r.pending[:bestIdx]...)
		out = append(out, r.secrets[bestSec].Value...)
		r.pending = r.pending[bestIdx+len(r.secrets[bestSec].Placeholder):]
	}
	cut := len(r.pending) - r.holdLen()
	out = append(out, r.pending[:cut]...)
	r.pending = append([]byte(nil), r.pending[cut:]...)
	return string(out)
}

// holdLen is the length of the longest suffix of pending that is a proper
// prefix of some placeholder.
func (r *streamReplacer) holdLen() int {
	best := 0
	for _, sec := range r.secrets {
		ph := sec.Placeholder
		max := len(ph) - 1
		if len(r.pending) < max {
			max = len(r.pending)
		}
		for n := max; n > best; n-- {
			if bytes.Equal(r.pending[len(r.pending)-n:], []byte(ph[:n])) {
				best = n
				break
			}
		}
	}
	return best
}

// Flush returns whatever is still held — a genuine partial the model emitted —
// and clears it.
func (r *streamReplacer) Flush() string {
	out := string(r.pending)
	r.pending = nil
	return out
}

// Held reports whether bytes are being held back.
func (r *streamReplacer) Held() bool { return len(r.pending) > 0 }
