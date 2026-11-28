package agentruntime

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"tiga-bot/pkg/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The lines below are trimmed copies of what `pi --mode json` 1.6.1 wrote in
// a sandbox on 2026-11-27.

func TestPiParseLine_TextDeltaIsLiveTextAndNotARow(t *testing.T) {
	ev := parsePiLine(`{"type":"message_update","usage":{"input":0},"assistantMessageEvent":{"type":"text_delta","contentIndex":0,"delta":"Hel lo "}}`)
	assert.Equal(t, "Hel lo ", ev.delta, "a delta keeps its spaces")
	assert.Empty(t, ev.rows)

	// Tool-call arguments and thinking also stream as message_update; neither is answer text.
	for _, line := range []string{
		`{"type":"message_update","assistantMessageEvent":{"type":"toolcall_delta","contentIndex":1,"delta":"{\"comm"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"thinking_delta","contentIndex":0,"delta":"hmm"}}`,
		`{"type":"message_update","assistantMessageEvent":{"type":"text_end","contentIndex":0,"content":"Hello"}}`,
	} {
		assert.Equal(t, lineEvents{}, parsePiLine(line), line)
	}
}

func TestPiParseLine_AssistantMessageEndBecomesOneTextRow(t *testing.T) {
	line := `{"type":"message_end","message":{"role":"assistant","content":[` +
		`{"type":"thinking","thinking":"private","thinkingSignature":"sig"},` +
		`{"type":"text","text":"First part."},` +
		`{"type":"toolCall","id":"call_1","name":"bash","arguments":{"command":"ls"}},` +
		`{"type":"text","text":"  Second part.\n"}],"stopReason":"toolUse"}}`
	ev := parsePiLine(line)
	require.Len(t, ev.rows, 1)
	assert.Equal(t, model.OH_MSG_KIND_ASSISTANT_TEXT, ev.rows[0].kind)
	assert.Equal(t, "First part.\n\nSecond part.", ev.rows[0].content)
	assert.NotContains(t, ev.rows[0].content, "private")
}

func TestPiParseLine_MessagesThatAreNotAssistantTextGiveNoRow(t *testing.T) {
	for _, line := range []string{
		// The prompt, the system prompt and tool results are echoed as messages.
		`{"type":"message_end","message":{"role":"user","content":[{"type":"text","text":"hi"}]}}`,
		`{"type":"message_end","message":{"role":"system","content":"","sections":{"preamble":"You are"}}}`,
		`{"type":"message_end","message":{"role":"toolResult","toolName":"bash","content":[{"type":"text","text":"out"}]}}`,
		// A message that only calls a tool has no text.
		`{"type":"message_end","message":{"role":"assistant","content":[{"type":"toolCall","id":"c","name":"bash","arguments":{}}]}}`,
		`{"type":"message_start","message":{"role":"assistant","content":[{"type":"text","text":"early"}]}}`,
		// The session header: the thread ID names the session, so nothing is read from it.
		`{"type":"session","version":3,"id":"11111111-2222-3333-4444-555555555555","cwd":"/home/workspace"}`,
		`{"type":"agent_start"}`,
		`{"type":"agent_settled","aborted":false}`,
		`{"type":"some_future_event","text":"x"}`,
		``,
	} {
		assert.Equal(t, lineEvents{}, parsePiLine(line), line)
	}
}

func TestPiParseLine_ToolStartKeepsOnlyNameAndTitle(t *testing.T) {
	ev := parsePiLine(`{"type":"tool_execution_start","toolCallId":"call_x|fc_y","toolName":"bash","args":{"command":"echo  hi-there\n  && ls","timeout":10}}`)
	require.Len(t, ev.rows, 1)
	row := ev.rows[0]
	assert.Equal(t, model.OH_MSG_KIND_TOOL_USE, row.kind)
	assert.Equal(t, "bash — echo hi-there && ls", row.content)
	assert.JSONEq(t, `{"tool":"bash","title":"echo hi-there && ls","status":"running"}`, string(row.payload))

	// A write carries the whole file in its arguments; only the path is kept.
	ev = parsePiLine(`{"type":"tool_execution_start","toolName":"write","args":{"path":"/home/workspace/a.txt","content":"SECRET BODY"}}`)
	require.Len(t, ev.rows, 1)
	assert.Equal(t, "write — /home/workspace/a.txt", ev.rows[0].content)
	assert.NotContains(t, string(ev.rows[0].payload), "SECRET BODY")

	// An unknown tool shows its name alone, never its arguments.
	ev = parsePiLine(`{"type":"tool_execution_start","toolName":"custom_thing","args":{"token":"abc"}}`)
	require.Len(t, ev.rows, 1)
	assert.Equal(t, "custom_thing", ev.rows[0].content)
	assert.NotContains(t, string(ev.rows[0].payload), "abc")
}

func TestPiParseLine_LongToolTitleIsCut(t *testing.T) {
	cmd := strings.Repeat("é", maxToolTitleChars+50)
	body, _ := json.Marshal(map[string]any{"type": "tool_execution_start", "toolName": "bash", "args": map[string]any{"command": cmd}})
	ev := parsePiLine(string(body))
	require.Len(t, ev.rows, 1)
	assert.Equal(t, "bash — "+strings.Repeat("é", maxToolTitleChars)+"…", ev.rows[0].content)
}

func TestPiParseLine_ToolResultsAreDropped(t *testing.T) {
	// A screenshot comes back as base64 in the result; one such line was 431 KB.
	big := strings.Repeat("A", 500_000)
	for _, line := range []string{
		`{"type":"tool_execution_end","toolName":"read","result":{"content":[{"type":"image","data":"` + big + `","mimeType":"image/png"}]},"isError":false}`,
		`{"type":"tool_execution_update","toolName":"bash","args":{"command":"ls"},"partialResult":{"content":[{"type":"text","text":"x"}]}}`,
	} {
		assert.Equal(t, lineEvents{}, parsePiLine(line))
	}
}

func TestPiParseLine_TurnEndBecomesResultWithUsage(t *testing.T) {
	line := `{"type":"turn_end","message":{"role":"assistant","content":[{"type":"text","text":"done"}],` +
		`"usage":{"input":141,"output":5,"cacheRead":1280,"cacheWrite":0,"reasoning":0,"totalTokens":1426,` +
		`"cost":{"input":0.0001,"output":0.00002,"cacheRead":0.00009,"cacheWrite":0,"total":0.00022425}},"stopReason":"stop"},"toolResults":[]}`
	ev := parsePiLine(line)
	require.Len(t, ev.rows, 1)
	assert.Equal(t, model.OH_MSG_KIND_RESULT, ev.rows[0].kind)
	assert.Empty(t, ev.rows[0].content)
	assert.JSONEq(t, `{"reason":"stop","cost":0.00022425,"tokens":{"total":1426,"input":141,"output":5,"reasoning":0,"cache":{"read":1280,"write":0}}}`,
		string(ev.rows[0].payload))
}

func TestPiParseLine_TurnStartIsStepStart(t *testing.T) {
	ev := parsePiLine(`{"type":"turn_start"}`)
	require.Len(t, ev.rows, 1)
	assert.Equal(t, model.OH_MSG_KIND_STEP_START, ev.rows[0].kind)
}

func TestPiParseLine_FailedRunBecomesErrorRow(t *testing.T) {
	// pi exits 0 after a failed model call; agent_end is the only sign of it.
	line := `{"type":"agent_end","messages":[{"role":"user","content":[{"type":"text","text":"hi"}]},` +
		`{"role":"assistant","content":[],"stopReason":"error","errorMessage":"xai API error (404): {\"message\":\"model not available\"}"}],"willRetry":false}`
	ev := parsePiLine(line)
	require.Len(t, ev.rows, 1)
	assert.Equal(t, model.OH_MSG_KIND_ERROR, ev.rows[0].kind)
	assert.Equal(t, `Agent error: xai API error (404): {"message":"model not available"}`, ev.rows[0].content)
}

func TestPiParseLine_RetriedOrSuccessfulRunGivesNoErrorRow(t *testing.T) {
	for _, line := range []string{
		// pi retries this failure itself.
		`{"type":"agent_end","messages":[{"role":"assistant","content":[],"stopReason":"error","errorMessage":"529 overloaded"}],"willRetry":true}`,
		`{"type":"agent_end","messages":[{"role":"assistant","content":[{"type":"text","text":"ok"}],"stopReason":"stop"}],"willRetry":false}`,
		// A stop is not an error: StopRun records the cancellation.
		`{"type":"agent_end","messages":[{"role":"assistant","content":[],"stopReason":"aborted"}],"willRetry":false}`,
		`{"type":"agent_end","messages":[],"willRetry":false}`,
	} {
		assert.Equal(t, lineEvents{}, parsePiLine(line), line)
	}
}

func TestPiParseLine_LongErrorMessageIsCut(t *testing.T) {
	body, _ := json.Marshal(map[string]any{"type": "agent_end", "willRetry": false, "messages": []any{
		map[string]any{"role": "assistant", "stopReason": "error", "errorMessage": strings.Repeat("x", 5000)},
	}})
	ev := parsePiLine(string(body))
	require.Len(t, ev.rows, 1)
	assert.LessOrEqual(t, len(ev.rows[0].content), maxErrorMessageChars+len("Agent error: …"))
}

func TestPiParseLine_NonJSONLineIsADiagnosticNotAMessage(t *testing.T) {
	// stderr shares the stream. pi warns here when it creates the session.
	for _, line := range []string{
		`Warning: No project session found with id 'abc'; creating a new session with that id.`,
		`sh: 1: pi: not found`,
		`42`,
	} {
		ev := parsePiLine(line)
		assert.Equal(t, line, ev.diag)
		assert.Empty(t, ev.rows, "a diagnostic must not become an assistant message")
	}
}

func TestPiParseLine_SameLineAlwaysGivesSameRows(t *testing.T) {
	// A replay after a restart skips rows by count, so parsing must be repeatable.
	line := `{"type":"tool_execution_start","toolName":"memory","args":{"command":"view","path":"/memories"}}`
	assert.Equal(t, parsePiLine(line), parsePiLine(line))
	assert.Equal(t, "memory — view /memories", parsePiLine(line).rows[0].content)
}

func TestPiCommand_PromptOnStdinAndThreadAsSession(t *testing.T) {
	// An argument that starts with "@" is a file to pi, so the prompt is piped.
	assert.Contains(t, piRunCmd, `printf '%s' "$AGENT_PROMPT" | pi --mode json`)
	assert.NotContains(t, piRunCmd, `-- "$AGENT_PROMPT"`)
	assert.Contains(t, piRunCmd, `--session-id "$PI_SESSION_ID"`)
	assert.Contains(t, piRunCmd, "--skill /root/.claude/skills")

	env := piEnv("openai/gpt-5.6-terra", "thread-1")
	assert.Equal(t, "openai/gpt-5.6-terra", env["PI_MODEL"])
	assert.Equal(t, "thread-1", env["PI_SESSION_ID"])
	assert.Equal(t, "1", env["PI_OFFLINE"])
}

// A sandbox from before pi was the runner has no pi. The command installs the
// pinned version first, quietly, because stdout carries pi's JSON lines.
func TestPiCommand_InstallsPiWhenMissing(t *testing.T) {
	want := `command -v pi >/dev/null 2>&1 || npm install -g --ignore-scripts --no-audit --no-fund ` +
		piPackage + "@" + PiVersion + ` >/dev/null 2>&1 || { echo "`
	assert.True(t, strings.HasPrefix(piRunCmd, want), piRunCmd)
	assert.Contains(t, piRunCmd, `exit 127; }; printf`)
}

func TestBuildPiModels_Proxy(t *testing.T) {
	providers := func(in sandboxInputs) map[string]any {
		return buildPiModels(in)["providers"].(map[string]any)
	}

	anth := providers(sandboxInputs{Model: "anthropic/claude-sonnet-5-5", Provider: "anthropic", APIKey: "tok", ProxyRoot: "http://tiga-server:3000/"})
	a := anth["anthropic"].(map[string]any)
	assert.Equal(t, "http://tiga-server:3000/llm-proxy/anthropic", a["baseUrl"], "pi's Anthropic client adds /v1 itself")
	assert.Equal(t, "tok", a["apiKey"])
	body, _ := json.Marshal(a["modelOverrides"])
	assert.JSONEq(t, `{"claude-sonnet-5-5":{"compat":{"supportsMidConvoEffort":false}}}`, string(body))
	assert.Len(t, anth, 1, "only the agent's provider is configured")

	for _, p := range []string{"openai", "xai", "openrouter"} {
		got := providers(sandboxInputs{Model: p + "/m", Provider: p, APIKey: "tok", ProxyRoot: "http://tiga-server:3000"})[p].(map[string]any)
		assert.Equal(t, "http://tiga-server:3000/llm-proxy/"+p+"/v1", got["baseUrl"])
		assert.NotContains(t, got, "modelOverrides")
	}
}

func TestBuildPiModels_BYOK(t *testing.T) {
	get := func(in sandboxInputs) map[string]any {
		return buildPiModels(in)["providers"].(map[string]any)[in.Provider].(map[string]any)
	}
	// No base URL: pi uses the provider's own endpoint.
	got := get(sandboxInputs{Model: "openai/gpt-5.5", Provider: "openai", APIKey: "sk-own"})
	assert.Equal(t, map[string]any{"apiKey": "sk-own"}, got)

	// A BYOK base URL is entered as the versioned prefix; Anthropic's must lose its /v1.
	got = get(sandboxInputs{Model: "anthropic/claude-opus-5-5", Provider: "anthropic", APIKey: "sk-own", BYOKBaseURL: "https://gw.example.com/v1/"})
	assert.Equal(t, "https://gw.example.com", got["baseUrl"])
	assert.NotContains(t, got, "modelOverrides", "the override works around the proxy, not the provider")

	got = get(sandboxInputs{Model: "openai/gpt-5.5", Provider: "openai", APIKey: "sk-own", BYOKBaseURL: "https://gw.example.com/v1"})
	assert.Equal(t, "https://gw.example.com/v1", got["baseUrl"])
}

func TestAgentsMD_DoesNotNameAToolPiLacks(t *testing.T) {
	assert.NotContains(t, agentsMDWebSearch, "webfetch")
	assert.Contains(t, agentsMDWebSearch, "curl")
	assert.Contains(t, agentsMDWebSearch, "tiga_websearch")
}

func TestPrepareSandboxEnv_Pi_WritesModelsInstructionsAndTools(t *testing.T) {
	t.Setenv("SCRAPING_BEE_KEY", "sb-test-key")
	bx, fs := newFakeSandbox(t)
	cfg := seedEnvAgent(t)
	cfg.Settings.Model = "openai/gpt-5.5"

	_, err := prepareSandboxEnv(context.Background(), bx, cfg)
	require.NoError(t, err)

	raw, ok := fs.file(piModelsPath)
	require.True(t, ok, "models.json not written")
	assert.JSONEq(t, `{"providers":{"openai":{"apiKey":"sk-test"}}}`, raw)

	md, ok := fs.file(piAgentsPath)
	require.True(t, ok, "AGENTS.md not written")
	assert.NotContains(t, md, "webfetch")

	for path, src := range map[string]string{piMemoryToolPath: memoryToolSource, piWebSearchToolPath: webSearchToolSource} {
		got, ok := fs.file(path)
		require.True(t, ok, path)
		assert.Equal(t, src, got)
	}
	// Not a working-group member: no board or delegate tool.
	for _, path := range []string{piBoardPostToolPath, piBoardReadToolPath, piDelegateToolPath} {
		_, ok := fs.file(path)
		assert.False(t, ok, path)
	}
}

func TestTools_ArePiExtensions(t *testing.T) {
	for name, src := range map[string]string{
		"memory": memoryToolSource, "tiga_websearch": webSearchToolSource,
		"tiga_board_post": boardPostToolSource, "tiga_board_read": boardReadToolSource,
		"tiga_delegate_task": delegateToolSource,
	} {
		assert.Contains(t, src, `name: "`+name+`"`, name)
		assert.Contains(t, src, "pi.registerTool(", name)
		assert.NotContains(t, src, "@opencode-ai/plugin", name)
	}
	// The memory tool and the Memory tab of the UI must read the same directory.
	assert.Contains(t, memoryToolSource, `const MEMORY_ROOT = "`+MemoryRoot+`"`)
	assert.NotContains(t, webSearchToolSource, "webfetch")
}

func TestPiVersion_MatchesTheImage(t *testing.T) {
	dockerfile, err := os.ReadFile("../../infra/agent-base.Dockerfile")
	require.NoError(t, err)
	m := regexp.MustCompile(`(?m)^ARG PI_VERSION=(\S+)$`).FindSubmatch(dockerfile)
	require.NotNil(t, m, "infra/agent-base.Dockerfile has no ARG PI_VERSION")
	assert.Equal(t, PiVersion, string(m[1]), "the image and the software-update job must install the same pi")
	assert.Contains(t, softwareUpdateCmd(), piInstallCmd)
}
