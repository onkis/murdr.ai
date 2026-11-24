package llmproxy

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

const (
	testTigaValue  = "TESTTIGAKEY0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ0" // 48 upper-alnum
	testTokenValue = "tgp_live_abc-_.def"
)

func testSecrets(t *testing.T) []Secret {
	t.Helper()
	tiga, ok := NewSecret("TIGA_API_KEY", testTigaValue)
	if !ok {
		t.Fatal("tiga test value should be scrubbable")
	}
	tok, ok := NewSecret("PROXY_TOKEN", testTokenValue)
	if !ok {
		t.Fatal("token test value should be scrubbable")
	}
	s := []Secret{tiga, tok}
	sortSecrets(s)
	return s
}

func TestPlaceholderFor_DeterministicAndNeutral(t *testing.T) {
	a := placeholderFor("TIGA_API_KEY")
	b := placeholderFor("TIGA_API_KEY")
	if a != b {
		t.Fatalf("placeholder not deterministic: %q vs %q", a, b)
	}
	if a != "TIGABOT_SECRET_TIGA_API_KEY" {
		t.Errorf("placeholder: got %q", a)
	}
	for _, r := range a {
		if !(r == '_' || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')) {
			t.Errorf("placeholder contains non-neutral char %q", r)
		}
	}
}

func TestNewSecret_Guard(t *testing.T) {
	cases := []struct {
		name  string
		value string
		ok    bool
	}{
		{"too short", "abc1234", false},
		{"quote", `abcdefgh"ij`, false},
		{"backslash", `abcdefgh\ij`, false},
		{"lt", "abcdefgh<ij", false},
		{"amp", "abcdefgh&ij", false},
		{"space", "abcdefgh ij", false},
		{"gt", "abcdefgh>ij", false},
		{"newline", "abcdefgh\nij", false},
		{"tab", "abcdefgh\tij", false},
		{"del", "abcdefgh\x7fij", false},
		{"unicode", "abcdefghé", false},
		{"base64 punctuation", "ab/cd+ef==", true},
		{"other punctuation", "a!b#c$d%e'f(g)h*i,j:k;l?m@n[o]p^q`r{s|t}u~", true},
		{"empty", "", false},
		{"token shape", testTokenValue, true},
		{"tiga shape", testTigaValue, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ok := NewSecret("X", tc.value)
			if ok != tc.ok {
				t.Errorf("NewSecret(%q): ok=%v want %v", tc.value, ok, tc.ok)
			}
		})
	}
}

func TestScrubRequest_AndRestoreBytes_RoundTrip(t *testing.T) {
	secs := testSecrets(t)
	body := []byte(`{"messages":[{"role":"user","content":"TIGA_API_KEY=` + testTigaValue +
		`\n{\"apiKey\":\"` + testTokenValue + `\"}"}]}`)

	scrubbed := scrubRequest(body, secs)
	if bytes.Contains(scrubbed, []byte(testTigaValue)) || bytes.Contains(scrubbed, []byte(testTokenValue)) {
		t.Fatalf("scrubbed body still contains a secret: %s", scrubbed)
	}
	if !bytes.Contains(scrubbed, []byte("TIGABOT_SECRET_TIGA_API_KEY")) || !bytes.Contains(scrubbed, []byte("TIGABOT_SECRET_PROXY_TOKEN")) {
		t.Fatalf("scrubbed body missing placeholders: %s", scrubbed)
	}
	if got := restoreBytes(scrubbed, secs); !bytes.Equal(got, body) {
		t.Errorf("round trip mismatch:\n got %s\nwant %s", got, body)
	}
}

// TestScrubRestore_PunctuatedSecret covers a user credential with JSON-safe
// punctuation: it is scrubbed in literal and escaped ("\/") form, and the
// restored value is valid JSON even inside a double-encoded partial_json.
func TestScrubRestore_PunctuatedSecret(t *testing.T) {
	value := "ab/cd+ef=gh!ij$kl'mn"
	sec, ok := NewSecret("USER_API_KEY", value)
	if !ok {
		t.Fatal("punctuated value should be scrubbable")
	}
	secs := []Secret{sec}

	escaped := strings.ReplaceAll(value, "/", `\/`)
	body := []byte(`{"messages":[{"role":"user","content":"key=` + value + ` again=` + escaped + `"}]}`)
	scrubbed := scrubRequest(body, secs)
	assertNoDecodedSecret(t, scrubbed, value)
	if bytes.Contains(scrubbed, []byte(escaped)) {
		t.Fatalf("escaped form not scrubbed: %s", scrubbed)
	}

	inner, err := json.Marshal(map[string]string{"token": sec.Placeholder})
	if err != nil {
		t.Fatal(err)
	}
	outer, err := json.Marshal(map[string]string{"partial_json": string(inner)})
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		PartialJSON string `json:"partial_json"`
	}
	if err := json.Unmarshal(restoreBytes(outer, secs), &got); err != nil {
		t.Fatalf("restored outer JSON invalid: %v", err)
	}
	var tok map[string]string
	if err := json.Unmarshal([]byte(got.PartialJSON), &tok); err != nil {
		t.Fatalf("restored inner JSON invalid: %v", err)
	}
	if tok["token"] != value {
		t.Errorf("restored %q, want %q", tok["token"], value)
	}
}

func TestRestoreBytes_NoHitReturnsSameSlice(t *testing.T) {
	secs := testSecrets(t)
	in := []byte(`{"text":"nothing here"}`)
	out := restoreBytes(in, secs)
	if &out[0] != &in[0] {
		t.Error("expected the identical slice back when nothing to restore")
	}
}

// drive feeds s to r split at the given cut points and returns the concatenated
// output including the final Flush.
func drive(r *streamReplacer, s string, cuts ...int) string {
	var out strings.Builder
	prev := 0
	for _, c := range cuts {
		out.WriteString(r.Write(s[prev:c]))
		prev = c
	}
	out.WriteString(r.Write(s[prev:]))
	out.WriteString(r.Flush())
	return out.String()
}

func TestStreamReplacer_SplitAtEveryBoundary(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("TIGA_API_KEY")
	in := "use " + ph + " now"
	want := "use " + testTigaValue + " now"
	for i := 0; i <= len(in); i++ {
		if got := drive(newStreamReplacer(secs), in, i); got != want {
			t.Fatalf("cut %d: got %q want %q", i, got, want)
		}
		for j := i; j <= len(in); j++ {
			if got := drive(newStreamReplacer(secs), in, i, j); got != want {
				t.Fatalf("cuts %d,%d: got %q want %q", i, j, got, want)
			}
		}
	}
}

func TestStreamReplacer_SharedPrefixTwoPlaceholders(t *testing.T) {
	secs := testSecrets(t)
	in := "a=" + placeholderFor("TIGA_API_KEY") + " b=" + placeholderFor("PROXY_TOKEN") + "!"
	want := "a=" + testTigaValue + " b=" + testTokenValue + "!"
	// split inside the shared prefix of each placeholder
	if got := drive(newStreamReplacer(secs), in, 5, 12, len(in)-8); got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestStreamReplacer_FalseStartReleased(t *testing.T) {
	secs := testSecrets(t)
	r := newStreamReplacer(secs)
	if got := r.Write("TIGABOT_SECRET_NOPE"); got != "TIGABOT_SECRET_NOPE" {
		t.Errorf("false start not released: %q", got)
	}
	if r.Held() {
		t.Error("nothing should be held after a definite mismatch")
	}
	r = newStreamReplacer(secs)
	if got := r.Write("go T"); got != "go " {
		t.Errorf("expected 'T' held, got %q", got)
	}
	if !r.Held() {
		t.Error("expected Held()")
	}
	if got := r.Write("o"); got != "To" {
		t.Errorf("expected release on mismatch, got %q", got)
	}
}

func TestStreamReplacer_FlushEmitsPartialRaw(t *testing.T) {
	secs := testSecrets(t)
	r := newStreamReplacer(secs)
	ph := placeholderFor("TIGA_API_KEY")
	if got := r.Write(ph[:10]); got != "" {
		t.Errorf("partial should be held, got %q", got)
	}
	if got := r.Flush(); got != ph[:10] {
		t.Errorf("flush: got %q want %q", got, ph[:10])
	}
	if r.Held() {
		t.Error("nothing held after flush")
	}
}

func TestStreamReplacer_NoRescanOfReplacedOutput(t *testing.T) {
	// A restored value ending in "G" followed by model text "ANDALF_SECRET_X"
	// must not be re-matched across the boundary.
	s, ok := NewSecret("X", "ENDSWITHG")
	if !ok {
		t.Fatal("test secret should be scrubbable")
	}
	secs := []Secret{s}
	in := placeholderFor("X") + "ANDALF_SECRET_X"
	want := "ENDSWITHG" + "ANDALF_SECRET_X"
	if got := drive(newStreamReplacer(secs), in); got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestStreamReplacer_NoSecretsIsIdentity(t *testing.T) {
	r := newStreamReplacer(nil)
	if got := r.Write("TIGABOT_SECRET_TIGA_API_KEY"); got != "TIGABOT_SECRET_TIGA_API_KEY" {
		t.Errorf("got %q", got)
	}
	if r.Held() {
		t.Error("nothing should be held with no secrets")
	}
}

func TestMarshalNoHTMLEscape(t *testing.T) {
	out, err := marshalNoHTMLEscape(map[string]string{"cmd": "a && b < c > d"})
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != `{"cmd":"a && b < c > d"}` {
		t.Errorf("got %s", out)
	}
}
