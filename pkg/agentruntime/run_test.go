package agentruntime

import (
	"strings"
	"testing"

	"murdr/pkg/model"
)

// TestBuildAgentsDotMDIsGeneric checks the default instructions: the agent API
// base URL is interpolated, and no product-specific workflow remains.
func TestBuildAgentsDotMDIsGeneric(t *testing.T) {
	t.Setenv("HOST", "https://agents.example.com")
	context := buildAgentsDotMD(model.AgentConfig{}, nil, nil, false)
	for _, want := range []string{"https://agents.example.com", "$MURDR_API_KEY", "$MURDR_BASE", "/api/v1/agent/scheduled-tasks", "## Memory"} {
		if !strings.Contains(context, want) {
			t.Errorf("AGENTS.md missing %q", want)
		}
	}
	lower := strings.ToLower(context)
	for _, banned := range []string{"gtm", "tiga-gtm", "slack", "list-building", "sequence", "hubspot", "salesforce", "%!"} {
		if strings.Contains(lower, banned) {
			t.Errorf("AGENTS.md contains %q", banned)
		}
	}
}

// TestBuildAgentsDotMDWebSearchSectionFollowsFlag keeps AGENTS.md in step with
// prepareSandboxEnv: the agent is told about murdr_websearch only when it has the tool.
func TestBuildAgentsDotMDWebSearchSectionFollowsFlag(t *testing.T) {
	if context := buildAgentsDotMD(model.AgentConfig{}, nil, nil, false); strings.Contains(context, "murdr_websearch") {
		t.Error("AGENTS.md describes murdr_websearch when the agent does not have the tool")
	}
	if context := buildAgentsDotMD(model.AgentConfig{}, nil, nil, true); !strings.Contains(context, "## Web search") || !strings.Contains(context, `"murdr_websearch"`) {
		t.Error("AGENTS.md omits the Web search section when the agent has the tool")
	}
}

func TestBuildAgentsDotMDAppendsCoreInstructions(t *testing.T) {
	t.Setenv("HOST", "https://bot.example.com")

	withoutInstructions := buildAgentsDotMD(model.AgentConfig{}, nil, nil, false)
	withInstructions := buildAgentsDotMD(model.AgentConfig{}, []string{"first attached instructions", "second attached instructions"}, nil, false)

	if !strings.Contains(withInstructions, "first attached instructions") || !strings.Contains(withInstructions, "second attached instructions") {
		t.Errorf("context missing appended core instructions: %q", withInstructions)
	}
	if strings.Contains(withoutInstructions, "attached instructions") {
		t.Error("nil core instructions should not appear in the context")
	}
	// Appending instructions must not change or duplicate the existing
	// sections — only add new content after them.
	if !strings.HasPrefix(withInstructions, strings.TrimSuffix(withoutInstructions, "\n")) {
		t.Errorf("appending core instructions changed the existing sections:\ngot  %q\nbase %q", withInstructions, withoutInstructions)
	}
	if strings.Index(withInstructions, "first attached instructions") > strings.Index(withInstructions, "second attached instructions") {
		t.Error("core instructions were not appended in order")
	}
}

func TestTigaBaseTrimsHost(t *testing.T) {
	t.Setenv("HOST", "  https://bot.example.com/// ")
	if got := murdrBase(); got != "https://bot.example.com" {
		t.Errorf("got %q, want normalized base URL", got)
	}
	t.Setenv("HOST", "")
	if got := murdrBase(); got != "" {
		t.Errorf("empty HOST: got %q, want empty", got)
	}
}

func TestRunProcessEnvIncludesTigaBase(t *testing.T) {
	env := runProcessEnv("prompt", "secret-key", "https://bot.example.com", "thread-123", nil, piEnv("anthropic/model", "thread-123"))
	if env["MURDR_BASE"] != "https://bot.example.com" {
		t.Errorf("MURDR_BASE: got %q", env["MURDR_BASE"])
	}
	if env["MURDR_API_KEY"] != "secret-key" {
		t.Error("MURDR_API_KEY missing from process environment")
	}
	if env["PI_MODEL"] != "anthropic/model" || env["PI_SESSION_ID"] != "thread-123" {
		t.Errorf("pi variables missing from process environment: %v", env)
	}
	t.Setenv("HOST", env["MURDR_BASE"])
	context := buildAgentsDotMD(model.AgentConfig{}, nil, nil, false)
	if strings.Contains(context, env["MURDR_API_KEY"]) {
		t.Error("Tiga API key leaked into AGENTS.md context")
	}
}

// A user secret must never replace a variable the run itself sets.
func TestRunProcessEnvBuiltInsWinOverSecretsAndHarnessVars(t *testing.T) {
	env := runProcessEnv("prompt", "real-key", "https://x", "thread", map[string]string{
		"MURDR_API_KEY": "from-secret", "PI_MODEL": "from-secret", "MY_TOKEN": "kept",
	}, piEnv("openai/gpt-5.5", "thread"))
	if env["MURDR_API_KEY"] != "real-key" || env["PI_MODEL"] != "openai/gpt-5.5" {
		t.Errorf("a secret replaced a built-in variable: %v", env)
	}
	if env["MY_TOKEN"] != "kept" {
		t.Error("user secret missing from process environment")
	}
}

// TestReplaySkipper checks skip behavior.
// The zero value does not skip live runs. A skipper with remaining=N skips the first N calls and passes later calls.
func TestReplaySkipper(t *testing.T) {
	var live replaySkipper
	for i := 0; i < 5; i++ {
		if live.Skip() {
			t.Fatalf("zero-value skipper must never skip (call %d)", i)
		}
	}

	s := replaySkipper{remaining: 3}
	for i := 0; i < 3; i++ {
		if !s.Skip() {
			t.Fatalf("call %d: want skip=true while remaining", i)
		}
	}
	for i := 3; i < 6; i++ {
		if s.Skip() {
			t.Fatalf("call %d: want skip=false once exhausted", i)
		}
	}
}

// TestSkipNDedup_DeterministicReplay checks the recovery deduplication rule.
// Parsing is deterministic. Thus, a replay skipper set to the previous emitted row count passes no rows from the same transcript.

// TestSkipNDedup_DeterministicReplay checks the recovery deduplication rule.
// Parsing is deterministic. Thus, a replay skipper set to the previous emitted row count passes no rows from the same transcript.
func TestSkipNDedup_DeterministicReplay(t *testing.T) {
	transcript := []string{
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"alpha"}]}}`,
		`{"type":"turn_end","message":{"role":"assistant","content":[],"stopReason":"toolUse"}}`, // Result rows participate in replay deduplication.
		`{"type":"tool_execution_start","toolName":"bash","args":{"command":"ls"}}`,
		"Warning: a line from stderr", // The parser gives no row for this line.
		`{"type":"message_update","assistantMessageEvent":{"type":"text_delta","delta":"om"}}`, // Nor for a delta.
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"omega"}]}}`,
	}

	emitWithSkip := func(skip replaySkipper) []string {
		var rows []string
		for _, l := range transcript {
			for _, row := range parsePiLine(l).rows {
				if skip.Skip() {
					continue
				}
				rows = append(rows, row.kind+"|"+row.content)
			}
		}
		return rows
	}

	first := emitWithSkip(replaySkipper{})
	if len(first) != 4 {
		t.Fatalf("baseline: got %d rows, want 4", len(first))
	}
	replay := emitWithSkip(replaySkipper{remaining: len(first)})
	if len(replay) != 0 {
		t.Errorf("full replay with skip=N must pass 0 rows, got %d: %v", len(replay), replay)
	}
	partial := emitWithSkip(replaySkipper{remaining: 3})
	if len(partial) != 1 || partial[0] != first[3] {
		t.Errorf("partial replay must pass exactly the tail row %q, got %v", first[3], partial)
	}
}
