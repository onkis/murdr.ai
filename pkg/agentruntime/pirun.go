package agentruntime

import (
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"strings"

	"tiga-bot/pkg/model"

	"github.com/tidwall/gjson"
)

// This file runs an agent with pi (https://pi.dev, npm package
// @earendil-works/pi-coding-agent) instead of opencode. The image installs a
// pinned version; see infra/agent-base.Dockerfile.
//
// A run is one `pi --mode json` process. It writes one JSON object per line
// (docs/json.md in the pi package), including the text of the answer as it is
// generated, which is why the UI can show an answer while it is written.

// PiVersion is the pi release the sandboxes run. infra/agent-base.Dockerfile
// installs it in the image (ARG PI_VERSION must be the same value), and the
// software-update job installs it in sandboxes that already exist.
const PiVersion = "1.6.1"

// piPackage is the npm package of the pi command.
const piPackage = "@earendil-works/pi-coding-agent"

const (
	piAgentDir = "/root/.pi/agent"
	// piModelsPath holds the provider endpoints and credentials.
	piModelsPath = piAgentDir + "/models.json"
	// piAgentsPath is the global instruction file; pi reads it on every run.
	piAgentsPath = piAgentDir + "/AGENTS.md"
	// pi loads every file in this directory as an extension, with no flag.
	piExtensionsDir = piAgentDir + "/extensions/"

	piMemoryToolPath    = piExtensionsDir + "memory.ts"
	piWebSearchToolPath = piExtensionsDir + "tiga_websearch.ts"
	piBoardPostToolPath = piExtensionsDir + "tiga_board_post.ts"
	piBoardReadToolPath = piExtensionsDir + "tiga_board_read.ts"
	piDelegateToolPath  = piExtensionsDir + "tiga_delegate_task.ts"

	// sandboxSkillsDir is where plugins and AgentContext skills are installed
	// (see skills.go). pi does not look there by itself, so the command names it.
	sandboxSkillsDir = "/root/.claude/skills"
)

// The pi versions of the custom tools. Each is the opencode tool of the same
// name with pi's registration around the same body; keep the two in step
// until opencode is retired.
var (
	//go:embed assets/pi/memory.ts
	piMemoryToolSource string
	//go:embed assets/pi/tiga_websearch.ts
	piWebSearchToolSource string
	//go:embed assets/pi/tiga_board_post.ts
	piBoardPostToolSource string
	//go:embed assets/pi/tiga_board_read.ts
	piBoardReadToolSource string
	//go:embed assets/pi/tiga_delegate_task.ts
	piDelegateToolSource string
)

// piRunCmd is the pi command for one headless run.
//
// The prompt arrives on stdin, not as an argument: pi reads an argument that
// starts with "@" as a file to attach, even after "--", so a prompt such as
// "@dana can you check this" would fail with "File not found".
//
// --session-id opens the session with that ID or creates it, so a thread needs
// no lookup of an ID that pi chose: the run passes the thread's own ID.
//
// pi has no permission prompts, so a headless run needs no approval flag.
//
// The first clause covers a sandbox created from an image without pi: the
// message it prints ends up in the run's error row instead of a bare "exit 127".
const piRunCmd = `command -v pi >/dev/null 2>&1 || { echo "` + piMissingMessage + `" >&2; exit 127; }; ` +
	`printf '%s' "$AGENT_PROMPT" | pi --mode json` +
	` --model "$PI_MODEL" --session-id "$PI_SESSION_ID"` +
	` --skill ` + sandboxSkillsDir

// piMissingMessage tells an admin how to get pi into an older sandbox.
const piMissingMessage = "pi is not installed in this sandbox. An admin can install it with Settings > Update sandbox software, or rebuild the sandbox from the current image."

// piHarness runs pi.
type piHarness struct{}

func (piHarness) name() string { return RunnerPi }

func (piHarness) command(string) string { return piRunCmd }

func (piHarness) env(modelName, threadID, _ string) map[string]string {
	return map[string]string{
		"PI_MODEL":      modelName,
		"PI_SESSION_ID": threadID,
		// No model-catalogue refresh or version check at startup, and no
		// install or update reporting.
		"PI_OFFLINE":   "1",
		"PI_TELEMETRY": "0",
	}
}

// piProxyBaseURL is the pi baseUrl for a provider behind the LLM proxy.
// pi's Anthropic client appends /v1/messages itself, so that URL has no /v1;
// the OpenAI-style clients (openai, xai) expect the versioned prefix.
func piProxyBaseURL(root, provider string) string {
	base := strings.TrimRight(root, "/") + "/llm-proxy/" + provider
	if provider == "anthropic" {
		return base
	}
	return base + "/v1"
}

// piBYOKBaseURL adapts a BYOK base URL, which users enter in opencode's form
// (the full versioned prefix), to what pi expects for the provider.
func piBYOKBaseURL(baseURL, provider string) string {
	if provider == "anthropic" {
		return strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1")
	}
	return baseURL
}

// buildPiModels returns models.json: where each provider is and how to
// authenticate. pi's built-in catalogue already knows the models themselves.
func buildPiModels(in sandboxInputs) map[string]any {
	provider := map[string]any{"apiKey": in.APIKey}
	if in.ProxyRoot != "" {
		provider["baseUrl"] = piProxyBaseURL(in.ProxyRoot, in.Provider)
		if in.Provider == "anthropic" {
			// For Claude 5 models pi sends the effort setting as a message
			// inside the conversation, under a beta that the proxy does not
			// forward to Bedrock, which then rejects the request ("messages.1.
			// output_config: Extra inputs are not permitted"). With this flag
			// off pi sends the effort the ordinary way.
			if id := strings.TrimPrefix(in.Model, "anthropic/"); id != "" {
				provider["modelOverrides"] = map[string]any{
					id: map[string]any{"compat": map[string]any{"supportsMidConvoEffort": false}},
				}
			}
		}
	} else if in.BYOKBaseURL != "" {
		provider["baseUrl"] = piBYOKBaseURL(in.BYOKBaseURL, in.Provider)
	}
	return map[string]any{"providers": map[string]any{in.Provider: provider}}
}

// piAgentsMD adapts the shared instructions to pi's tools: pi has no webfetch
// tool, so a page is read with curl.
func piAgentsMD(md string) string {
	return strings.NewReplacer(
		"Use\n\"webfetch\" to read a page from a result URL.",
		"To read a\npage from a result URL, fetch it with curl in the bash tool.",
	).Replace(md)
}

// writeFiles writes models.json, AGENTS.md and the custom tools.
func (piHarness) writeFiles(ctx context.Context, bx *SandboxClient, sandbox string, in sandboxInputs) error {
	body, err := json.Marshal(buildPiModels(in))
	if err != nil {
		return fmt.Errorf("marshal pi models: %w", err)
	}
	return syncSandboxFiles(ctx, bx, sandbox, []sandboxFile{
		{path: piModelsPath, body: string(body), required: true},
		{path: piAgentsPath, body: piAgentsMD(in.AgentsMD)},
		{path: piMemoryToolPath, body: piMemoryToolSource},
		// pi has no permission list: a tool exists exactly when its file does.
		toolFile(piWebSearchToolPath, piWebSearchToolSource, in.Tools.WebSearch),
		toolFile(piBoardPostToolPath, piBoardPostToolSource, in.Tools.Board),
		toolFile(piBoardReadToolPath, piBoardReadToolSource, in.Tools.Board),
		toolFile(piDelegateToolPath, piDelegateToolSource, in.Tools.Delegate),
	})
}

// maxToolTitleChars bounds the detail shown beside a tool name.
const maxToolTitleChars = 200

// piToolTitle picks the one argument that says what a tool call does. The
// rest of the arguments and the whole result stay out of the message log:
// they can hold file contents, secrets and megabytes of base64 screenshot.
func piToolTitle(tool string, args gjson.Result) string {
	var title string
	switch tool {
	case "bash":
		title = args.Get("command").String()
	case "read", "write", "edit":
		title = args.Get("path").String()
	case "memory":
		title = strings.TrimSpace(args.Get("command").String() + " " + args.Get("path").String())
	case "tiga_websearch":
		title = args.Get("query").String()
	case "tiga_delegate_task":
		title = args.Get("agent").String()
	}
	title = strings.Join(strings.Fields(title), " ")
	if r := []rune(title); len(r) > maxToolTitleChars {
		title = string(r[:maxToolTitleChars]) + "…"
	}
	return title
}

// parseLine maps one line of `pi --mode json` output.
//
//	session                       the session ID, stored on the thread
//	turn_start                    step_start (the UI shows a "thinking" marker)
//	message_update / text_delta   a live text delta, never stored
//	message_end, assistant        assistant_text with the whole text of the message
//	tool_execution_start          tool_use: "tool — title", payload {tool,title,status}
//	turn_end                      result, payload {reason,tokens,cost}
//	agent_end                     error, when the run ended on a failed model call
//
// Every other event is dropped: pi repeats each message several times (start,
// end, turn_end, agent_end), and stores them itself in the session file.
// A line that is not JSON is a diagnostic from stderr.
func (piHarness) parseLine(line string, _ bool) lineEvents {
	raw := strings.TrimSpace(line)
	if raw == "" {
		return lineEvents{}
	}
	if !gjson.Valid(raw) || raw[0] != '{' {
		return lineEvents{diag: raw}
	}
	ev := gjson.Parse(raw)
	switch ev.Get("type").String() {
	case "session":
		if id := ev.Get("id").String(); id != "" {
			return lineEvents{sessionID: piSessionPrefix + id}
		}

	case "turn_start":
		return lineEvents{rows: []parsedRow{{kind: model.OH_MSG_KIND_STEP_START}}}

	case "message_update":
		if ev.Get("assistantMessageEvent.type").String() == "text_delta" {
			return lineEvents{delta: ev.Get("assistantMessageEvent.delta").String()}
		}

	case "message_end":
		msg := ev.Get("message")
		if msg.Get("role").String() != "assistant" {
			return lineEvents{}
		}
		var parts []string
		msg.Get("content").ForEach(func(_, block gjson.Result) bool {
			if block.Get("type").String() == "text" {
				if t := strings.TrimSpace(block.Get("text").String()); t != "" {
					parts = append(parts, t)
				}
			}
			return true
		})
		if len(parts) == 0 {
			return lineEvents{}
		}
		return lineEvents{rows: []parsedRow{{kind: model.OH_MSG_KIND_ASSISTANT_TEXT, content: strings.Join(parts, "\n\n")}}}

	case "tool_execution_start":
		tool := ev.Get("toolName").String()
		if tool == "" {
			tool = "tool"
		}
		title := piToolTitle(tool, ev.Get("args"))
		summary := tool
		if title != "" {
			summary = tool + " — " + title
		}
		payload, _ := json.Marshal(map[string]any{"tool": tool, "title": title, "status": "running"})
		return lineEvents{rows: []parsedRow{{kind: model.OH_MSG_KIND_TOOL_USE, content: summary, payload: payload}}}

	case "turn_end":
		return lineEvents{rows: []parsedRow{{kind: model.OH_MSG_KIND_RESULT, payload: piResultPayload(ev.Get("message"))}}}

	case "agent_end":
		// A failed model call ends the run with exit status 0, so the event is
		// the only sign of it. willRetry means pi tries again by itself; only
		// the failure it gives up on is reported.
		if ev.Get("willRetry").Bool() {
			return lineEvents{}
		}
		msgs := ev.Get("messages").Array()
		if len(msgs) == 0 {
			return lineEvents{}
		}
		last := msgs[len(msgs)-1]
		if last.Get("role").String() == "assistant" && last.Get("stopReason").String() == "error" {
			return lineEvents{rows: []parsedRow{piErrorRow(last.Get("errorMessage").String())}}
		}
	}
	return lineEvents{}
}

// piResultPayload keeps what a result row needs: why the turn stopped and
// what it used, in the shape the opencode result row has.
func piResultPayload(msg gjson.Result) []byte {
	result := map[string]any{}
	if reason := msg.Get("stopReason").String(); reason != "" {
		result["reason"] = reason
	}
	if u := msg.Get("usage"); u.IsObject() {
		result["tokens"] = map[string]any{
			"total":     u.Get("totalTokens").Int(),
			"input":     u.Get("input").Int(),
			"output":    u.Get("output").Int(),
			"reasoning": u.Get("reasoning").Int(),
			"cache":     map[string]any{"read": u.Get("cacheRead").Int(), "write": u.Get("cacheWrite").Int()},
		}
		if cost := u.Get("cost.total"); cost.Type == gjson.Number {
			result["cost"] = cost.Float()
		}
	}
	payload, _ := json.Marshal(result)
	return payload
}

// piErrorRow turns the error text of a failed model call into an error row in
// the format parseOpencodeError writes.
func piErrorRow(msg string) parsedRow {
	msg = strings.TrimSpace(msg)
	if msg == "" {
		msg = "the model call failed"
	}
	if len(msg) > maxErrorMessageChars {
		msg = msg[:maxErrorMessageChars] + "…"
	}
	payload, _ := json.Marshal(map[string]any{"name": "", "message": msg})
	return parsedRow{kind: model.OH_MSG_KIND_ERROR, content: "Agent error: " + msg, payload: payload}
}
