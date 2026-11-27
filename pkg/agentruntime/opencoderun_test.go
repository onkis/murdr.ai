package agentruntime

import (
	"encoding/json"
	"strings"
	"testing"

	"tiga-bot/pkg/model"
)

func TestOpencodeRunCmdUsesAutoPermissionFlag(t *testing.T) {
	// --dangerously-skip-permissions is a Claude Code flag that opencode ignores.
	// The opencode automatic approval flag is --auto.
	// The incorrect flag leaves the Task tool permission request unanswered during a headless run.
	// This request interrupts the subagent start before the system creates a task ID.
	if !strings.Contains(opencodeRunCmd, "--auto") {
		t.Errorf("opencodeRunCmd missing --auto: %q", opencodeRunCmd)
	}
	if strings.Contains(opencodeRunCmd, "--dangerously-skip-permissions") {
		t.Errorf("opencodeRunCmd uses the non-opencode --dangerously-skip-permissions flag: %q", opencodeRunCmd)
	}
}

func TestOpencodeCommandQuotesPromptAfterEndOfOptions(t *testing.T) {
	for _, resume := range []bool{false, true} {
		cmd := opencodeCommand(resume)
		if !strings.HasSuffix(cmd, ` -- "$AGENT_PROMPT"`) {
			t.Errorf("resume=%t: command does not protect a prompt beginning with '-': %q", resume, cmd)
		}
		if resume && !strings.Contains(cmd, ` -s "$OPENCODE_SESSION" -- `) {
			t.Errorf("resume command places session after end-of-options marker: %q", cmd)
		}
	}
}

// TestBuildAgentsDotMDIsGeneric checks the default instructions: the agent API
// base URL is interpolated, and no product-specific workflow remains.
func TestBuildAgentsDotMDIsGeneric(t *testing.T) {
	t.Setenv("HOST", "https://agents.example.com")
	context := buildAgentsDotMD(model.AgentConfig{}, nil, nil)
	for _, want := range []string{"https://agents.example.com", "$TIGA_API_KEY", "$TIGA_BASE", "/api/v1/agent/scheduled-tasks", "## Memory"} {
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

// TestBuildAgentsDotMDWebSearchSectionFollowsKey keeps AGENTS.md in step with
// prepareSandboxEnv: the agent is told about tiga_websearch only when it has the tool.
func TestBuildAgentsDotMDWebSearchSectionFollowsKey(t *testing.T) {
	t.Setenv("SCRAPING_BEE_KEY", "")
	if context := buildAgentsDotMD(model.AgentConfig{}, nil, nil); strings.Contains(context, "tiga_websearch") {
		t.Error("AGENTS.md describes tiga_websearch without SCRAPING_BEE_KEY")
	}
	t.Setenv("SCRAPING_BEE_KEY", "sb-test-key")
	if context := buildAgentsDotMD(model.AgentConfig{}, nil, nil); !strings.Contains(context, "## Web search") || !strings.Contains(context, `"tiga_websearch"`) {
		t.Error("AGENTS.md omits the Web search section with SCRAPING_BEE_KEY")
	}
}

func TestBuildAgentsDotMDAppendsCoreInstructions(t *testing.T) {
	t.Setenv("HOST", "https://bot.example.com")

	withoutInstructions := buildAgentsDotMD(model.AgentConfig{}, nil, nil)
	withInstructions := buildAgentsDotMD(model.AgentConfig{}, []string{"first attached instructions", "second attached instructions"}, nil)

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
	if got := tigaBase(); got != "https://bot.example.com" {
		t.Errorf("got %q, want normalized base URL", got)
	}
	t.Setenv("HOST", "")
	if got := tigaBase(); got != "" {
		t.Errorf("empty HOST: got %q, want empty", got)
	}
}

func TestOpencodeProcessEnvIncludesTigaBase(t *testing.T) {
	env := opencodeProcessEnv("anthropic/model", "prompt", "secret-key", "https://bot.example.com", "thread-123", nil)
	if env["TIGA_BASE"] != "https://bot.example.com" {
		t.Errorf("TIGA_BASE: got %q", env["TIGA_BASE"])
	}
	if env["TIGA_API_KEY"] != "secret-key" {
		t.Error("TIGA_API_KEY missing from process environment")
	}
	t.Setenv("HOST", env["TIGA_BASE"])
	context := buildAgentsDotMD(model.AgentConfig{}, nil, nil)
	if strings.Contains(context, env["TIGA_API_KEY"]) {
		t.Error("Tiga API key leaked into AGENTS.md context")
	}
}

func TestParseOpencodeLine_Text(t *testing.T) {
	line := `{"type":"text","part":{"type":"text","text":"Now I have the correct auth header."}}`
	kind, content, payload, ok := parseOpencodeLine(line)
	if !ok {
		t.Fatal("ok: got false, want true")
	}
	if kind != model.OH_MSG_KIND_ASSISTANT_TEXT {
		t.Errorf("kind: got %q, want %q", kind, model.OH_MSG_KIND_ASSISTANT_TEXT)
	}
	if content != "Now I have the correct auth header." {
		t.Errorf("content: got %q, want the prose only (no JSON)", content)
	}
	if payload != nil {
		t.Errorf("payload: got %q, want nil for text", payload)
	}
}

func TestParseOpencodeLine_EmptyTextDropped(t *testing.T) {
	line := `{"type":"text","part":{"type":"text","text":"   "}}`
	if _, _, _, ok := parseOpencodeLine(line); ok {
		t.Error("empty text should be dropped (ok=false)")
	}
}

func TestParseOpencodeLine_ToolUse(t *testing.T) {
	line := `{"type":"tool_use","part":{"type":"tool","tool":"bash","callID":"toolu_1",` +
		`"state":{"status":"completed","input":{"command":"ls -la","description":"List files"},` +
		`"output":"a\nb\nc","title":"List files"}}}`
	kind, content, payload, ok := parseOpencodeLine(line)
	if !ok {
		t.Fatal("ok: got false, want true")
	}
	if kind != model.OH_MSG_KIND_TOOL_USE {
		t.Errorf("kind: got %q, want %q", kind, model.OH_MSG_KIND_TOOL_USE)
	}
	if content != "bash — List files" {
		t.Errorf("content summary: got %q, want %q", content, "bash — List files")
	}

	var pl map[string]any
	if err := json.Unmarshal(payload, &pl); err != nil {
		t.Fatalf("payload not valid JSON: %v", err)
	}
	if pl["tool"] != "bash" {
		t.Errorf("payload.tool: got %v, want bash", pl["tool"])
	}
	if pl["status"] != "completed" {
		t.Errorf("payload.status: got %v, want completed", pl["status"])
	}
	if _, hasOutput := pl["output"]; hasOutput {
		t.Error("payload must NOT carry tool output")
	}
	// The system does not store tool input because it can contain secrets, such as environment variables or API keys in shell commands.
	// The input field stays out of the payload. See "this was leaking secrets".
	if _, hasInput := pl["input"]; hasInput {
		t.Error("payload must NOT carry tool input (can contain secrets)")
	}
}

func TestParseOpencodeLine_ToolUseSummaryFallsBackToDescription(t *testing.T) {
	// When no title exists, the summary uses input.description.
	line := `{"type":"tool_use","part":{"type":"tool","tool":"read",` +
		`"state":{"status":"completed","input":{"filePath":"/etc/hosts","description":"Read hosts"}}}}`
	_, content, _, ok := parseOpencodeLine(line)
	if !ok {
		t.Fatal("ok: got false, want true")
	}
	if content != "read — Read hosts" {
		t.Errorf("content: got %q, want %q", content, "read — Read hosts")
	}
}

func TestParseOpencodeLine_ToolUseOversizeInputTruncated(t *testing.T) {
	// The system does not store tool input because it can contain secrets.
	// Thus, a large input cannot increase the payload beyond the limit.
	// The payload does not need an _truncated marker because it excludes the large field.
	big := strings.Repeat("x", maxEventPayloadBytes+500)
	line := `{"type":"tool_use","part":{"type":"tool","tool":"bash",` +
		`"state":{"status":"completed","input":{"command":"` + big + `"},"title":"big"}}}`
	_, _, payload, ok := parseOpencodeLine(line)
	if !ok {
		t.Fatal("ok: got false, want true")
	}
	if len(payload) > maxEventPayloadBytes {
		t.Errorf("payload len %d exceeds cap %d", len(payload), maxEventPayloadBytes)
	}
	var pl map[string]any
	if err := json.Unmarshal(payload, &pl); err != nil {
		t.Fatalf("payload not valid JSON: %v", err)
	}
	if _, hasInput := pl["input"]; hasInput {
		t.Error("payload must NOT carry tool input (can contain secrets)")
	}
}

func TestParseOpencodeLine_StepStart(t *testing.T) {
	line := `{"type":"step_start","part":{"type":"step-start"}}`
	kind, content, payload, ok := parseOpencodeLine(line)
	if !ok {
		t.Fatal("ok: got false, want true")
	}
	if kind != model.OH_MSG_KIND_STEP_START {
		t.Errorf("kind: got %q, want %q", kind, model.OH_MSG_KIND_STEP_START)
	}
	if content != "" || payload != nil {
		t.Errorf("step_start should have empty content and nil payload, got %q / %q", content, payload)
	}
}

func TestParseOpencodeLine_StepFinish(t *testing.T) {
	line := `{"type":"step_finish","part":{"reason":"tool-calls","tokens":{"total":86782,"input":1,"output":1598,"reasoning":0,"cache":{"write":1660,"read":83523}},"cost":0.0920915}}`
	kind, content, payload, ok := parseOpencodeLine(line)
	if !ok {
		t.Fatal("ok: got false, want true")
	}
	if kind != model.OH_MSG_KIND_RESULT {
		t.Errorf("kind: got %q, want %q", kind, model.OH_MSG_KIND_RESULT)
	}
	if content != "" {
		t.Errorf("content: got %q, want empty", content)
	}
	var got struct {
		Reason string `json:"reason"`
		Tokens struct {
			Total     int64 `json:"total"`
			Input     int64 `json:"input"`
			Output    int64 `json:"output"`
			Reasoning int64 `json:"reasoning"`
			Cache     struct {
				Write int64 `json:"write"`
				Read  int64 `json:"read"`
			} `json:"cache"`
		} `json:"tokens"`
		Cost float64 `json:"cost"`
	}
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if got.Reason != "tool-calls" || got.Tokens.Total != 86782 || got.Tokens.Input != 1 ||
		got.Tokens.Output != 1598 || got.Tokens.Reasoning != 0 || got.Tokens.Cache.Write != 1660 ||
		got.Tokens.Cache.Read != 83523 || got.Cost != 0.0920915 {
		t.Errorf("unexpected payload: %+v", got)
	}
}

func TestParseOpencodeLine_StepFinishCapsPayload(t *testing.T) {
	line := `{"type":"step_finish","part":{"reason":"stop","tokens":{"provider_detail":"` +
		strings.Repeat("x", maxEventPayloadBytes+500) + `"},"cost":0.25}}`
	kind, _, payload, ok := parseOpencodeLine(line)
	if !ok || kind != model.OH_MSG_KIND_RESULT {
		t.Fatalf("got ok=%v kind=%q, want result", ok, kind)
	}
	if len(payload) > maxEventPayloadBytes {
		t.Fatalf("payload len %d exceeds cap %d", len(payload), maxEventPayloadBytes)
	}
	var got map[string]any
	if err := json.Unmarshal(payload, &got); err != nil {
		t.Fatalf("payload: %v", err)
	}
	if got["reason"] != "stop" || got["cost"] != 0.25 || got["_truncated"] != true {
		t.Errorf("unexpected payload: %v", got)
	}
	if _, exists := got["tokens"]; exists {
		t.Errorf("oversize tokens should be omitted: %v", got)
	}
}

func TestParseOpencodeLine_BlankDropped(t *testing.T) {
	if _, _, _, ok := parseOpencodeLine("   "); ok {
		t.Error("blank line should be dropped (ok=false)")
	}
}

func TestParseOpencodeLine_MigrationNoiseDropped(t *testing.T) {
	// opencode prints these one-time SQLite initialization lines as plain non-JSON stdout.
	// Therefore, they reach the parser as raw lines. The parser must discard them.
	noise := []string{
		"Performing one time database migration, may take a few minutes...",
		"sqlite-migration:done",
		"Database migration complete.",
	}
	for _, line := range noise {
		if _, _, _, ok := parseOpencodeLine(line); ok {
			t.Errorf("migration noise %q should be dropped (ok=false)", line)
		}
	}
}

func TestParseOpencodeLine_MigrationNoiseDroppedAsJSONText(t *testing.T) {
	// If opencode puts this output in a JSON text event, the text branch must also discard it.
	line := `{"type":"text","part":{"type":"text","text":"Database migration complete."}}`
	if _, _, _, ok := parseOpencodeLine(line); ok {
		t.Error("JSON-wrapped migration noise should be dropped (ok=false)")
	}
}

func TestParseOpencodeLine_WorkspaceGitWarningDropped(t *testing.T) {
	noise := []string{
		"No .git found at /home/workspace, using path hash",
		`{"type":"text","part":{"type":"text","text":"No .git found at /home/workspace, using path hash"}}`,
	}
	for _, line := range noise {
		if _, _, _, ok := parseOpencodeLine(line); ok {
			t.Errorf("workspace git warning %q should be dropped (ok=false)", line)
		}
	}
}

func TestParseOpencodeLine_WorkspaceGitWarningNotOverMatched(t *testing.T) {
	line := `No .git found at /home/workspace, using path hash, but this sentence has extra context.`
	kind, content, _, ok := parseOpencodeLine(line)
	if !ok {
		t.Fatal("ok: got false, want true (prose must not be over-matched)")
	}
	if kind != model.OH_MSG_KIND_ASSISTANT_TEXT || content != line {
		t.Errorf("got ok=%v kind=%q content=%q, want assistant_text with raw line preserved", ok, kind, content)
	}
}

func TestParseOpencodeLine_MigrationProseNotOverMatched(t *testing.T) {
	// The filter uses an exact match instead of a substring match. Thus, valid prose that mentions migration must remain.
	line := `I ran the database migration complete with a backup.`
	kind, content, _, ok := parseOpencodeLine(line)
	if !ok {
		t.Fatal("ok: got false, want true (prose must not be over-matched)")
	}
	if kind != model.OH_MSG_KIND_ASSISTANT_TEXT || content != line {
		t.Errorf("got ok=%v kind=%q content=%q, want assistant_text with raw line preserved", ok, kind, content)
	}
}

func TestParseOpencodeLine_MalformedFallsBackToRaw(t *testing.T) {
	line := `Can you tell me what lists are in my tiga?`
	kind, content, _, ok := parseOpencodeLine(line)
	if !ok {
		t.Fatal("ok: got false, want true (fallback keeps the line)")
	}
	if kind != model.OH_MSG_KIND_ASSISTANT_TEXT {
		t.Errorf("kind: got %q, want assistant_text fallback", kind)
	}
	if content != line {
		t.Errorf("content: got %q, want raw line preserved", content)
	}
}

func TestParseOpencodeLine_UnknownTypeKeepsRaw(t *testing.T) {
	line := `{"type":"some_future_event","part":{}}`
	kind, content, _, ok := parseOpencodeLine(line)
	if !ok || kind != model.OH_MSG_KIND_ASSISTANT_TEXT || content != line {
		t.Errorf("unknown type should fall back to raw assistant_text; got ok=%v kind=%q content=%q", ok, kind, content)
	}
}

// errorEventLine reconstructs the production error event from convo_example.csv.
// A provider APIError occurred during the stream with a large responseHeaders map and a responseBody.
// The stored payload must not include these fields.
func errorEventLine() string {
	headers := `{"connection":"keep-alive","content-length":"73","content-security-policy-report-only":"` +
		strings.Repeat("default-src 'self'; ", 200) + `"}`
	return `{"type":"error","timestamp":1781192857907,"sessionID":"ses_148a4ab71ffe18xJ54ieDsP9Ik",` +
		`"error":{"name":"APIError","data":{"message":"credit limit exceeded","statusCode":402,` +
		`"isRetryable":false,"responseHeaders":` + headers + `,` +
		`"responseBody":"{\"error\":{\"message\":\"credit limit exceeded\",\"type\":\"insufficient_quota\"}}",` +
		`"metadata":{"url":"https://villageparkrecords.com/llm-proxy/openai/v1/responses"}}}}`
}

func TestParseOpencodeLine_ErrorEvent(t *testing.T) {
	kind, content, payload, ok := parseOpencodeLine(errorEventLine())
	if !ok {
		t.Fatal("ok: got false, want true")
	}
	if kind != model.OH_MSG_KIND_ERROR {
		t.Errorf("kind: got %q, want %q", kind, model.OH_MSG_KIND_ERROR)
	}
	want := "Agent error: credit limit exceeded (APIError, HTTP 402)"
	if content != want {
		t.Errorf("content: got %q, want %q", content, want)
	}
	if strings.Contains(content, "{") {
		t.Errorf("content must not carry raw JSON, got %q", content)
	}

	var pl map[string]any
	if err := json.Unmarshal(payload, &pl); err != nil {
		t.Fatalf("payload not valid JSON: %v", err)
	}
	if pl["name"] != "APIError" {
		t.Errorf("payload.name: got %v, want APIError", pl["name"])
	}
	if pl["statusCode"] != 402.0 {
		t.Errorf("payload.statusCode: got %v, want 402", pl["statusCode"])
	}
	if pl["isRetryable"] != false {
		t.Errorf("payload.isRetryable: got %v, want false", pl["isRetryable"])
	}
	// The system does not decode the headers or body, so they cannot leak.
	// This rule has the same reason as the exclusion of tool input from tool_use payloads.
	if _, has := pl["responseHeaders"]; has {
		t.Error("payload must NOT carry responseHeaders")
	}
	if _, has := pl["responseBody"]; has {
		t.Error("payload must NOT carry responseBody")
	}
	if len(payload) > maxEventPayloadBytes {
		t.Errorf("payload len %d exceeds cap %d", len(payload), maxEventPayloadBytes)
	}
}

func TestParseOpencodeLine_ErrorDataAsString(t *testing.T) {
	line := `{"type":"error","error":{"name":"APIError","data":"socket hang up"}}`
	kind, content, _, ok := parseOpencodeLine(line)
	if !ok || kind != model.OH_MSG_KIND_ERROR {
		t.Fatalf("got ok=%v kind=%q, want error row", ok, kind)
	}
	if want := "Agent error: socket hang up (APIError)"; content != want {
		t.Errorf("content: got %q, want %q", content, want)
	}
}

func TestParseOpencodeLine_ErrorMessageAtErrorLevel(t *testing.T) {
	line := `{"type":"error","error":{"name":"AbortError","message":"operation aborted"}}`
	kind, content, _, ok := parseOpencodeLine(line)
	if !ok || kind != model.OH_MSG_KIND_ERROR {
		t.Fatalf("got ok=%v kind=%q, want error row", ok, kind)
	}
	if want := "Agent error: operation aborted (AbortError)"; content != want {
		t.Errorf("content: got %q, want %q", content, want)
	}
}

func TestParseOpencodeLine_ErrorMissingDataFallsBackToName(t *testing.T) {
	line := `{"type":"error","error":{"name":"UnknownError"}}`
	kind, content, _, ok := parseOpencodeLine(line)
	if !ok || kind != model.OH_MSG_KIND_ERROR {
		t.Fatalf("got ok=%v kind=%q, want error row", ok, kind)
	}
	// The name is also the message, so the system does not add a second "(UnknownError)" suffix.
	if want := "Agent error: UnknownError"; content != want {
		t.Errorf("content: got %q, want %q", content, want)
	}
}

func TestParseOpencodeLine_ErrorNoDetailKeepsRaw(t *testing.T) {
	line := `{"type":"error","timestamp":1}`
	kind, content, _, ok := parseOpencodeLine(line)
	if !ok || kind != model.OH_MSG_KIND_ASSISTANT_TEXT || content != line {
		t.Errorf("detail-less error must keep the raw line; got ok=%v kind=%q content=%q", ok, kind, content)
	}
}

func TestParseOpencodeLine_ErrorUndecodableShapeKeepsRaw(t *testing.T) {
	line := `{"type":"error","error":[1,2]}`
	kind, content, _, ok := parseOpencodeLine(line)
	if !ok || kind != model.OH_MSG_KIND_ASSISTANT_TEXT || content != line {
		t.Errorf("undecodable error must fall back to the raw line; got ok=%v kind=%q content=%q", ok, kind, content)
	}
}

func TestParseOpencodeLine_ErrorStatusCodeAsStringStillYieldsMessage(t *testing.T) {
	// encoding/json continues to decode sibling fields after a type mismatch.
	// Therefore, a string statusCode must not remove the message.
	line := `{"type":"error","error":{"name":"APIError","data":{"message":"rate limited","statusCode":"429"}}}`
	kind, content, _, ok := parseOpencodeLine(line)
	if !ok || kind != model.OH_MSG_KIND_ERROR {
		t.Fatalf("got ok=%v kind=%q, want error row", ok, kind)
	}
	if want := "Agent error: rate limited (APIError)"; content != want {
		t.Errorf("content: got %q, want %q", content, want)
	}
}

func TestParseOpencodeLine_ErrorOversizeMessageTruncated(t *testing.T) {
	big := strings.Repeat("x", maxErrorMessageChars+200)
	line := `{"type":"error","error":{"name":"APIError","data":{"message":"` + big + `"}}}`
	kind, content, payload, ok := parseOpencodeLine(line)
	if !ok || kind != model.OH_MSG_KIND_ERROR {
		t.Fatalf("got ok=%v kind=%q, want error row", ok, kind)
	}
	if !strings.HasSuffix(content, "… (APIError)") {
		t.Errorf("oversize message must be truncated with …; got tail %q", content[len(content)-30:])
	}
	if len(content) > maxErrorMessageChars+100 {
		t.Errorf("content len %d not bounded by the message cap", len(content))
	}
	if len(payload) > maxEventPayloadBytes {
		t.Errorf("payload len %d exceeds cap %d", len(payload), maxEventPayloadBytes)
	}
}

// bigToolUseLine creates a single-line tool_use event with JSON larger than one 4 KiB transport frame.
// It represents a bash call that captures a large API response.
func bigToolUseLine() string {
	output := strings.Repeat(`{\"id\":\"2fa3b9c4\",\"name\":\"Fran\"},`, 400) // The output size is ~14 KiB.
	return `{"type":"tool_use","timestamp":1781122858769,"sessionID":"ses_x",` +
		`"part":{"type":"tool","tool":"bash","callID":"call_1",` +
		`"state":{"status":"completed","input":{"command":"curl ..."},` +
		`"output":"` + output + `","title":"Fetches Tiga lists from API"}}}`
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
func TestSkipNDedup_DeterministicReplay(t *testing.T) {
	transcript := []string{
		`{"type":"text","part":{"type":"text","text":"alpha"}}`,
		`{"type":"step_finish","part":{}}`, // Result rows participate in replay deduplication.
		`{"type":"tool_use","part":{"type":"tool","tool":"bash","state":{"status":"completed","title":"ls"}}}`,
		"Database migration complete.", // The parser discards this event.
		`{"type":"text","part":{"type":"text","text":"omega"}}`,
	}

	emitWithSkip := func(skip replaySkipper) []string {
		var rows []string
		for _, l := range transcript {
			kind, content, _, ok := parseOpencodeLine(l)
			if !ok {
				continue
			}
			if skip.Skip() {
				continue
			}
			rows = append(rows, kind+"|"+content)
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

// extractSessionID supplies ExternalThreadId on AgentConvoThread.
// Each opencode JSON event contains the session ID. Storage of this ID lets later runs resume with `opencode run -s <id>`.
func TestExtractSessionID_TopLevel(t *testing.T) {
	if got := extractSessionID(errorEventLine()); got != "ses_148a4ab71ffe18xJ54ieDsP9Ik" {
		t.Errorf("error event: got %q, want ses_148a4ab71ffe18xJ54ieDsP9Ik", got)
	}
	if got := extractSessionID(bigToolUseLine()); got != "ses_x" {
		t.Errorf("tool_use event: got %q, want ses_x", got)
	}
}

func TestExtractSessionID_PartLevelFallback(t *testing.T) {
	line := `{"type":"text","part":{"sessionID":"ses_part","type":"text","text":"hi"}}`
	if got := extractSessionID(line); got != "ses_part" {
		t.Errorf("got %q, want ses_part", got)
	}
}

func TestExtractSessionID_NoSession(t *testing.T) {
	for _, line := range []string{
		"Can you tell me what lists are in my tiga?",
		"   ",
		`{"type":"step_start","part":{"type":"step-start"}}`,
	} {
		if got := extractSessionID(line); got != "" {
			t.Errorf("line %q: got %q, want empty", line, got)
		}
	}
}

// isSessionNotFound detects a stale session failure.
// If opencode no longer knows the ID, `opencode run -s <id>` writes an ANSI-wrapped "Error: Session not found" to stderr.
// For example, a sandbox rebuild can remove the ID. The command exits with status 1.
func TestIsSessionNotFound(t *testing.T) {
	hits := []string{
		"\x1b[91m\x1b[1mError: \x1b[0mSession not found",
		"opencode: Error: Session not found",
		"Session not found",
	}
	for _, line := range hits {
		if !isSessionNotFound(line) {
			t.Errorf("line %q: got false, want true", line)
		}
	}
	misses := []string{
		`{"type":"text","part":{"type":"text","text":"done"}}`,
		"I started a new session for you",
		"",
	}
	for _, line := range misses {
		if isSessionNotFound(line) {
			t.Errorf("line %q: got true, want false", line)
		}
	}
}

func TestClassifySession_NoSessionOnLine(t *testing.T) {
	// Prose and unparsable lines have no session ID. They must not change the run.
	adopt, subagent := classifySession("ses_parent", "")
	if adopt != "" || subagent {
		t.Errorf("got adopt=%q subagent=%v, want empty and false", adopt, subagent)
	}
}

func TestClassifySession_FirstIDIsTopLevel(t *testing.T) {
	// A new conversation starts with an empty sessionID.
	// The first ID in the stream is the top-level session, so the run adopts it.
	adopt, subagent := classifySession("", "ses_parent")
	if adopt != "ses_parent" {
		t.Errorf("adopt: got %q, want ses_parent", adopt)
	}
	if subagent {
		t.Error("the first session in a stream is the top-level session, not a subagent")
	}
}

func TestClassifySession_SameIDIsNoOp(t *testing.T) {
	adopt, subagent := classifySession("ses_parent", "ses_parent")
	if adopt != "" || subagent {
		t.Errorf("got adopt=%q subagent=%v, want empty and false", adopt, subagent)
	}
}

func TestClassifySession_ChildDoesNotReplaceTopLevel(t *testing.T) {
	// Our opencode fork emits events of the child sessions that the `task` tool creates.
	// A child ID must not become the stored session.
	// `opencode run -s <child>` resumes the wrong conversation or reports "Session not found".
	adopt, subagent := classifySession("ses_parent", "ses_child")
	if adopt != "" {
		t.Errorf("adopt: got %q, want empty; a child session must not replace the top-level session", adopt)
	}
	if !subagent {
		t.Error("a session other than the top-level session is a subagent")
	}
}

func TestMarkSubagentPayload_NilBecomesMarkOnly(t *testing.T) {
	// An assistant_text row and a step_start row have no payload.
	// These rows still need the mark, so the UI can group them with the work of the subagent.
	var got map[string]any
	if err := json.Unmarshal(markSubagentPayload(nil), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["subagent"] != true {
		t.Errorf("got %#v, want subagent=true", got)
	}
	if len(got) != 1 {
		t.Errorf("got %#v, want only the subagent member", got)
	}
}

func TestMarkSubagentPayload_KeepsExistingMembers(t *testing.T) {
	line := `{"type":"tool_use","part":{"tool":"bash","state":{"status":"completed","title":"ls -la"}}}`
	_, _, payload, ok := parseOpencodeLine(line)
	if !ok || payload == nil {
		t.Fatalf("parseOpencodeLine: ok=%v payload=%s", ok, payload)
	}

	var got map[string]any
	if err := json.Unmarshal(markSubagentPayload(payload), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["subagent"] != true {
		t.Errorf("got %#v, want subagent=true", got)
	}
	if got["tool"] != "bash" || got["title"] != "ls -la" || got["status"] != "completed" {
		t.Errorf("mark removed tool payload members: %#v", got)
	}
}

func TestMarkSubagentPayload_UnparsablePayloadStillMarks(t *testing.T) {
	// The mark must not lose the row. An unparsable payload becomes the mark alone.
	var got map[string]any
	if err := json.Unmarshal(markSubagentPayload([]byte("not json")), &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if got["subagent"] != true {
		t.Errorf("got %#v, want subagent=true", got)
	}
}

// A trailing slash on LLM_PROXY_PUBLIC_URL must not produce //llm-proxy.
func TestProxyBaseURLTrimsTrailingSlash(t *testing.T) {
	for _, root := range []string{"https://proxy.example.test", "https://proxy.example.test/", "https://proxy.example.test//"} {
		if got, want := proxyBaseURL(root, "openai"), "https://proxy.example.test/llm-proxy/openai/v1"; got != want {
			t.Errorf("proxyBaseURL(%q) = %q, want %q", root, got, want)
		}
	}
}
