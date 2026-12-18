package llmproxy

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// escapeAll renders every byte of s as a JSON \u escape, the most aggressive
// encoding a client can legally use for an ASCII value.
func escapeAll(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		fmt.Fprintf(&b, `\u%04x`, s[i])
	}
	return b.String()
}

// escapeOne replaces the first occurrence of c in s with its \u escape, using
// the given hex case.
func escapeOne(s string, c byte, upper bool) string {
	i := strings.IndexByte(s, c)
	if i < 0 {
		panic("escapeOne: byte not present")
	}
	hex := fmt.Sprintf(`\u%04x`, c)
	if upper {
		hex = fmt.Sprintf(`\u%04X`, c)
	}
	return s[:i] + hex + s[i+1:]
}

// jsonString serializes s as a JSON string literal the way a client that
// embeds tool output in a content field would.
func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// decodedStrings walks body as JSON and returns every string value and key it
// contains, i.e. what a provider's decoder would actually see.
func decodedStrings(t *testing.T, body []byte) []string {
	t.Helper()
	var v any
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatalf("scrubbed body is not valid JSON: %v\n%s", err, body)
	}
	var out []string
	var walk func(any)
	walk = func(x any) {
		switch x := x.(type) {
		case string:
			out = append(out, x)
		case []any:
			for _, e := range x {
				walk(e)
			}
		case map[string]any:
			for k, e := range x {
				out = append(out, k)
				walk(e)
			}
		}
	}
	walk(v)
	return out
}

func assertNoDecodedSecret(t *testing.T, body []byte, secret string) {
	t.Helper()
	for _, s := range decodedStrings(t, body) {
		if strings.Contains(s, secret) {
			t.Fatalf("decoded string still carries the secret: %q\nbody: %s", s, body)
		}
	}
}

func TestScrubRequest_UnicodeEscapedSecret(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")
	cases := []struct {
		name string
		enc  string
	}{
		{"one char lower hex", escapeOne(testTigaValue, 'A', false)},
		{"one char upper hex", escapeOne(testTigaValue, 'J', true)},
		{"every char escaped", escapeAll(testTigaValue)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"messages":[{"role":"user","content":"MURDR_API_KEY=` + tc.enc + `"}]}`)
			got := scrubRequest(body, secs)
			assertNoDecodedSecret(t, got, testTigaValue)
			want := `{"messages":[{"role":"user","content":"MURDR_API_KEY=` + ph + `"}]}`
			if string(got) != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		})
	}
}

func TestScrubRequest_LiteralAndEscapedInOneString(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")
	body := []byte(`{"content":"a=` + testTigaValue + ` b=` + escapeOne(testTigaValue, 'K', false) + `"}`)
	got := scrubRequest(body, secs)
	assertNoDecodedSecret(t, got, testTigaValue)
	if want := `{"content":"a=` + ph + ` b=` + ph + `"}`; string(got) != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestScrubRequest_NestedSerializedToolOutput(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")

	t.Run("escaped inside a serialized tool result", func(t *testing.T) {
		inner := `{"stdout":"MURDR_API_KEY=` + escapeOne(testTigaValue, 'A', false) + `","exit":0}`
		body := []byte(`{"messages":[{"role":"tool","content":` + jsonString(t, inner) + `}]}`)
		got := scrubRequest(body, secs)
		assertNoDecodedSecret(t, got, testTigaValue)

		var msg struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(got, &msg); err != nil {
			t.Fatal(err)
		}
		var tool struct {
			Stdout string `json:"stdout"`
			Exit   int    `json:"exit"`
		}
		if err := json.Unmarshal([]byte(msg.Messages[0].Content), &tool); err != nil {
			t.Fatalf("inner tool output no longer valid JSON: %v\n%s", err, msg.Messages[0].Content)
		}
		if tool.Stdout != "MURDR_API_KEY="+ph || tool.Exit != 0 {
			t.Errorf("inner tool output: %+v", tool)
		}
	})

	t.Run("literal inside a serialized tool result", func(t *testing.T) {
		inner := `{"stdout":"` + testTigaValue + `"}`
		body := []byte(`{"content":` + jsonString(t, inner) + `}`)
		got := scrubRequest(body, secs)
		assertNoDecodedSecret(t, got, testTigaValue)
		if want := `{"content":` + jsonString(t, `{"stdout":"`+ph+`"}`) + `}`; string(got) != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})

	t.Run("three levels deep", func(t *testing.T) {
		l3 := `{"env":"` + escapeAll(testTigaValue) + `"}`
		l2 := `{"stdout":` + jsonString(t, l3) + `}`
		body := []byte(`{"content":` + jsonString(t, l2) + `}`)
		got := scrubRequest(body, secs)
		assertNoDecodedSecret(t, got, testTigaValue)

		var top struct{ Content string }
		var mid struct{ Stdout string }
		var bot struct{ Env string }
		if err := json.Unmarshal(got, &top); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(top.Content), &mid); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(mid.Stdout), &bot); err != nil {
			t.Fatal(err)
		}
		if bot.Env != ph {
			t.Errorf("innermost value: %q", bot.Env)
		}
	})

	t.Run("beyond maxScrubDepth is left alone", func(t *testing.T) {
		s := `{"v":"` + escapeAll(testTigaValue) + `"}`
		for i := 0; i < maxScrubDepth; i++ {
			s = `{"v":` + jsonString(t, s) + `}`
		}
		body := []byte(s)
		got := scrubRequest(body, secs)
		if !bytes.Equal(got, body) {
			t.Errorf("body nested past the depth bound should be untouched:\n%s", got)
		}
	})
}

func TestScrubRequest_OnlyTheMatchingTokenChanges(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")
	prefix := `{"model":"claude-sonnet-4-6","thinking":{"type":"enabled","budget_tokens":1024,"block_binding":{"id":"b\/1"}},` +
		`"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"caf\u00e9 \/ plan","signature":"c2ln\/bmF0dXJl=="},` +
		`{"type":"text","text":"id 12345678901234567890 caf\u00e9 \/ ok"}]},{"role":"user","content":`
	suffix := `}],"max_tokens":10}`
	body := []byte(prefix + `"key=` + escapeOne(testTigaValue, 'A', false) + `"` + suffix)

	got := scrubRequest(body, secs)
	assertNoDecodedSecret(t, got, testTigaValue)
	if want := prefix + `"key=` + ph + `"` + suffix; string(got) != want {
		t.Errorf("bytes outside the rewritten token changed:\n got %s\nwant %s", got, want)
	}
}

func TestScrubRequest_OpaqueFieldsUntouched(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")
	esc := escapeOne(testTigaValue, 'A', false)
	check := func(t *testing.T, body, want string) {
		t.Helper()
		if got := scrubRequest([]byte(body), secs); string(got) != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}

	t.Run("anthropic thinking signature", func(t *testing.T) {
		check(t,
			`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"`+esc+`"},{"type":"text","text":"`+esc+`"}]}]}`,
			`{"messages":[{"role":"assistant","content":[{"type":"thinking","thinking":"t","signature":"`+esc+`"},{"type":"text","text":"`+ph+`"}]}]}`)
	})

	t.Run("signature before type", func(t *testing.T) {
		check(t,
			`{"messages":[{"role":"assistant","content":[{"signature":"`+esc+`","type":"thinking"}]}]}`,
			`{"messages":[{"role":"assistant","content":[{"signature":"`+esc+`","type":"thinking"}]}]}`)
	})

	t.Run("redacted_thinking data but not image data", func(t *testing.T) {
		check(t,
			`{"messages":[{"role":"assistant","content":[{"type":"redacted_thinking","data":"`+esc+`"},{"type":"image","source":{"type":"base64","data":"`+esc+`"}}]}]}`,
			`{"messages":[{"role":"assistant","content":[{"type":"redacted_thinking","data":"`+esc+`"},{"type":"image","source":{"type":"base64","data":"`+ph+`"}}]}]}`)
	})

	t.Run("openai reasoning encrypted_content", func(t *testing.T) {
		check(t,
			`{"input":[{"type":"reasoning","encrypted_content":"`+esc+`","summary":[{"type":"summary_text","text":"`+esc+`"}]}]}`,
			`{"input":[{"type":"reasoning","encrypted_content":"`+esc+`","summary":[{"type":"summary_text","text":"`+ph+`"}]}]}`)
	})

	t.Run("top-level thinking block_binding subtree only", func(t *testing.T) {
		check(t,
			`{"thinking":{"type":"enabled","block_binding":{"x":"`+esc+`","y":["`+esc+`"]}},"messages":[{"block_binding":{"x":"`+esc+`"}}]}`,
			`{"thinking":{"type":"enabled","block_binding":{"x":"`+esc+`","y":["`+esc+`"]}},"messages":[{"block_binding":{"x":"`+ph+`"}}]}`)
	})

	t.Run("sibling after an opaque value is scrubbed", func(t *testing.T) {
		check(t,
			`{"messages":[{"role":"assistant","content":[{"type":"thinking","signature":"`+esc+`"},"`+esc+`"]}],"after":"`+esc+`"}`,
			`{"messages":[{"role":"assistant","content":[{"type":"thinking","signature":"`+esc+`"},"`+ph+`"]}],"after":"`+ph+`"}`)
	})
}

// A protocol-shaped object is opaque only at the provider's protocol path.
// The same {"type":"thinking","signature":...} shape anywhere else (tool_use
// input, tool_result content, a bare body, a serialized string) is data the
// agent produced and must be scrubbed.
func TestScrubRequest_ProtocolShapesOutsideProtocolPathsAreScrubbed(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")
	esc := escapeOne(testTigaValue, 'A', false)
	check := func(t *testing.T, body, want string) {
		t.Helper()
		got := scrubRequest([]byte(body), secs)
		assertNoDecodedSecret(t, got, testTigaValue)
		if string(got) != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	// checkKeepsReal is for bodies that also carry a genuine signed value at
	// its protocol path: that value must survive, so only the bytes are
	// compared.
	checkKeepsReal := func(t *testing.T, body, want string) {
		t.Helper()
		if got := scrubRequest([]byte(body), secs); string(got) != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}
	toolUse := func(input string) string {
		return `{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"f","input":` + input + `}]}]}`
	}

	t.Run("thinking signature inside tool_use input", func(t *testing.T) {
		check(t,
			toolUse(`{"type":"thinking","signature":"`+esc+`"}`),
			toolUse(`{"type":"thinking","signature":"`+ph+`"}`))
	})

	t.Run("redacted_thinking data inside tool_use input", func(t *testing.T) {
		check(t,
			toolUse(`{"type":"redacted_thinking","data":"`+esc+`"}`),
			toolUse(`{"type":"redacted_thinking","data":"`+ph+`"}`))
	})

	t.Run("reasoning encrypted_content inside tool_use input", func(t *testing.T) {
		check(t,
			toolUse(`{"type":"reasoning","encrypted_content":"`+esc+`"}`),
			toolUse(`{"type":"reasoning","encrypted_content":"`+ph+`"}`))
	})

	t.Run("thinking block nested in tool_result content", func(t *testing.T) {
		check(t,
			`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"thinking","signature":"`+esc+`"}]}]}]}`,
			`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"thinking","signature":"`+ph+`"}]}]}]}`)
	})

	t.Run("thinking block without the messages wrapper", func(t *testing.T) {
		check(t,
			`{"content":[{"type":"thinking","signature":"`+esc+`"}]}`,
			`{"content":[{"type":"thinking","signature":"`+ph+`"}]}`)
	})

	t.Run("thinking block directly under messages", func(t *testing.T) {
		check(t,
			`{"messages":[{"type":"thinking","signature":"`+esc+`"}]}`,
			`{"messages":[{"type":"thinking","signature":"`+ph+`"}]}`)
	})

	t.Run("reasoning item nested in an input message", func(t *testing.T) {
		check(t,
			`{"input":[{"type":"message","content":[{"type":"reasoning","encrypted_content":"`+esc+`"}]}]}`,
			`{"input":[{"type":"message","content":[{"type":"reasoning","encrypted_content":"`+ph+`"}]}]}`)
	})

	t.Run("reasoning shape inside serialized function_call arguments", func(t *testing.T) {
		inner := `{"type":"reasoning","encrypted_content":"` + esc + `"}`
		check(t,
			`{"input":[{"type":"function_call","call_id":"c","name":"f","arguments":`+jsonString(t, inner)+`}]}`,
			`{"input":[{"type":"function_call","call_id":"c","name":"f","arguments":`+jsonString(t, `{"type":"reasoning","encrypted_content":"`+ph+`"}`)+`}]}`)
	})

	t.Run("real thinking block kept while a look-alike in tool input is scrubbed", func(t *testing.T) {
		real := `{"type":"thinking","thinking":"t","signature":"` + esc + `"}`
		checkKeepsReal(t,
			`{"messages":[{"role":"assistant","content":[`+real+`,{"type":"tool_use","id":"t","name":"f","input":{"type":"thinking","signature":"`+esc+`"}}]}]}`,
			`{"messages":[{"role":"assistant","content":[`+real+`,{"type":"tool_use","id":"t","name":"f","input":{"type":"thinking","signature":"`+ph+`"}}]}]}`)
	})

	t.Run("real reasoning item kept while a look-alike in a message is scrubbed", func(t *testing.T) {
		real := `{"type":"reasoning","encrypted_content":"` + esc + `"}`
		checkKeepsReal(t,
			`{"input":[`+real+`,{"type":"message","content":[{"type":"reasoning","encrypted_content":"`+esc+`"}]}]}`,
			`{"input":[`+real+`,{"type":"message","content":[{"type":"reasoning","encrypted_content":"`+ph+`"}]}]}`)
	})
}

// Field names alone never exclude anything: tool output routinely uses
// "data", "signature" and friends, and it must be scanned like any other text.
func TestScrubRequest_ToolOutputScannedRegardlessOfFieldNames(t *testing.T) {
	const raw = "TESTSECRET123"
	sec, ok := NewSecret("MURDR_API_KEY", raw)
	if !ok {
		t.Fatal("test secret should be scrubbable")
	}
	secs := []Secret{sec}
	ph := sec.Placeholder
	esc := `\u0054ESTSECRET123`

	t.Run("data.key inside a tool message content string", func(t *testing.T) {
		inner := `{"data":{"key":"` + esc + `"}}`
		body := []byte(`{"messages":[{"role":"tool","tool_call_id":"c1","content":` + jsonString(t, inner) + `}]}`)
		got := scrubRequest(body, secs)
		assertNoDecodedSecret(t, got, raw)

		var msg struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(got, &msg); err != nil {
			t.Fatal(err)
		}
		var tool struct {
			Data struct {
				Key string `json:"key"`
			} `json:"data"`
		}
		if err := json.Unmarshal([]byte(msg.Messages[0].Content), &tool); err != nil {
			t.Fatalf("tool output no longer valid JSON: %v\n%s", err, msg.Messages[0].Content)
		}
		if tool.Data.Key != ph {
			t.Errorf("nested credential not replaced: %q", tool.Data.Key)
		}
	})

	t.Run("other protocol names inside tool output", func(t *testing.T) {
		for _, key := range []string{"signature", "encrypted_content", "block_binding"} {
			inner := `{"type":"thinking","` + key + `":{"v":"` + esc + `"}}`
			body := []byte(`{"content":` + jsonString(t, inner) + `}`)
			got := scrubRequest(body, secs)
			assertNoDecodedSecret(t, got, raw)
			if want := `{"content":` + jsonString(t, `{"type":"thinking","`+key+`":{"v":"`+ph+`"}}`) + `}`; string(got) != want {
				t.Errorf("%s: got  %s\nwant %s", key, got, want)
			}
		}
	})

	t.Run("ordinary top-level JSON using those names", func(t *testing.T) {
		body := []byte(`{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"f","input":{"data":{"key":"` + esc + `"},"signature":"` + esc + `"}}]}]}`)
		want := `{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"f","input":{"data":{"key":"` + ph + `"},"signature":"` + ph + `"}}]}]}`
		got := scrubRequest(body, secs)
		assertNoDecodedSecret(t, got, raw)
		if string(got) != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})

	t.Run("tool_result text block", func(t *testing.T) {
		inner := `{"data":{"key":"` + esc + `"}}`
		body := []byte(`{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"text","text":` + jsonString(t, inner) + `}]}]}]}`)
		got := scrubRequest(body, secs)
		assertNoDecodedSecret(t, got, raw)
		if want := `{"messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"t","content":[{"type":"text","text":` + jsonString(t, `{"data":{"key":"`+ph+`"}}`) + `}]}]}]}`; string(got) != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	})
}

// Object keys are decoded by the provider just like values, so a secret used
// as a property name is scrubbed whether it appears literally or escaped.
func TestScrubRequest_EscapedKeysScrubbed(t *testing.T) {
	secs := testSecrets(t)
	ph := placeholderFor("MURDR_API_KEY")
	esc := escapeOne(testTigaValue, 'A', false)
	check := func(t *testing.T, body, want string) {
		t.Helper()
		got := scrubRequest([]byte(body), secs)
		assertNoDecodedSecret(t, got, testTigaValue)
		if string(got) != want {
			t.Errorf("got  %s\nwant %s", got, want)
		}
	}

	t.Run("top-level escaped key", func(t *testing.T) {
		check(t, `{"`+esc+`":"x"}`, `{"`+ph+`":"x"}`)
	})

	t.Run("top-level literal key", func(t *testing.T) {
		check(t, `{"`+testTigaValue+`":"x"}`, `{"`+ph+`":"x"}`)
	})

	t.Run("escaped key inside tool_use input", func(t *testing.T) {
		check(t,
			`{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"f","input":{"`+esc+`":"value"}}]}]}`,
			`{"messages":[{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"f","input":{"`+ph+`":"value"}}]}]}`)
	})

	t.Run("escaped key in serialized tool output", func(t *testing.T) {
		inner := `{"` + esc + `":"value"}`
		body := []byte(`{"messages":[{"role":"tool","content":` + jsonString(t, inner) + `}]}`)
		got := scrubRequest(body, secs)
		assertNoDecodedSecret(t, got, testTigaValue)

		var msg struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(got, &msg); err != nil {
			t.Fatal(err)
		}
		var tool map[string]string
		if err := json.Unmarshal([]byte(msg.Messages[0].Content), &tool); err != nil {
			t.Fatalf("tool output no longer valid JSON: %v\n%s", err, msg.Messages[0].Content)
		}
		if tool[ph] != "value" || len(tool) != 1 {
			t.Errorf("inner key not replaced: %v", tool)
		}
	})

	t.Run("key following a scrubbed key still tracks protocol positions", func(t *testing.T) {
		// The rewritten key must not disturb key tracking for its siblings:
		// the genuine signature after it still has to be left alone, so only
		// the bytes are compared here.
		checkBytes := func(t *testing.T, body, want string) {
			t.Helper()
			if got := scrubRequest([]byte(body), secs); string(got) != want {
				t.Errorf("got  %s\nwant %s", got, want)
			}
		}
		checkBytes(t,
			`{"`+esc+`":"x","messages":[{"role":"assistant","content":[{"type":"thinking","signature":"`+esc+`"}]}]}`,
			`{"`+ph+`":"x","messages":[{"role":"assistant","content":[{"type":"thinking","signature":"`+esc+`"}]}]}`)
	})

	t.Run("escaped key inside block_binding stays untouched", func(t *testing.T) {
		// The subtree is provider-signed, so its keys are as untouchable as
		// its values; this is the one place a key is deliberately not scrubbed.
		body := []byte(`{"thinking":{"type":"enabled","block_binding":{"` + esc + `":"x"}}}`)
		if got := scrubRequest(body, secs); !bytes.Equal(got, body) {
			t.Errorf("signed block_binding key rewritten: %s", got)
		}
	})
}

func TestScrubRequest_MalformedInputIsSafe(t *testing.T) {
	secs := testSecrets(t)
	esc := escapeOne(testTigaValue, 'A', false)
	for _, in := range []string{
		`{"a":"` + esc,           // unterminated string
		`{"` + esc,               // unterminated key
		`{"` + esc + `":`,        // key with no value
		`not json ` + esc + ` x`, // bare text
		`{"a":"` + esc + `\"}`,   // escape swallows the closing quote
		`"` + esc + `\`,          // trailing lone backslash
		``,
	} {
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("panic on %q: %v", in, r)
				}
			}()
			_ = scrubRequest([]byte(in), secs)
		}()
	}
}

func TestScrubRequest_NoBackslashNoHitReturnsSameSlice(t *testing.T) {
	secs := testSecrets(t)
	in := []byte(`{"text":"nothing here"}`)
	out := scrubRequest(in, secs)
	if &out[0] != &in[0] {
		t.Error("expected the identical slice back when nothing to scrub")
	}
	if out := scrubRequest(in, nil); &out[0] != &in[0] {
		t.Error("expected the identical slice back with no secrets")
	}
}

func TestScrubRequest_OtherEscapesPreservedWhenNoSecret(t *testing.T) {
	secs := testSecrets(t)
	in := []byte(`{"text":"caf\u00e9 \/ line\nbreak \"q\""}`)
	if out := scrubRequest(in, secs); !bytes.Equal(out, in) {
		t.Errorf("token without a secret was re-encoded: %s", out)
	}
}
