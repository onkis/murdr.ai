package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/sandboxd/api"
	"tiga-bot/pkg/util"
	"time"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	opencodeConfigPath        = "/root/.config/opencode/opencode.json"
	opencodeAgentsPath        = "/root/.config/opencode/AGENTS.md"
	opencodeMemoryToolPath    = "/root/.config/opencode/tools/memory.ts"
	opencodeWebSearchToolPath = "/root/.config/opencode/tools/tiga_websearch.ts"
	opencodeBoardPostToolPath = "/root/.config/opencode/tools/tiga_board_post.ts"
	opencodeBoardReadToolPath = "/root/.config/opencode/tools/tiga_board_read.ts"
	opencodeDelegateToolPath  = "/root/.config/opencode/tools/tiga_delegate_task.ts"
)

// opencodeRunCmd is the base opencode command for a headless run.
// The --auto flag approves each permission that has no explicit "deny" rule.
// opencode ignores the Claude Code --dangerously-skip-permissions flag.
// Without --auto, no process can answer the permission request in a headless run.
// Thus, a subagent stops before opencode creates a task ID.
// Explicit "deny" rules still apply, such as the task and question rules for the subagent.
// Each attempt adds the session (-s) and prompt ($AGENT_PROMPT) arguments.
const opencodeRunCmd = `/root/.opencode/bin/opencode ` +
	`-m "$OPENCODE_MODEL" run --format json --auto`

// opencodeHarness runs the opencode fork that the image carries.
type opencodeHarness struct{}

func (opencodeHarness) name() string { return RunnerOpencode }

func (opencodeHarness) command(sessionID string) string {
	return opencodeCommand(sessionID != "")
}

func (opencodeHarness) env(modelName, _, sessionID string) map[string]string {
	env := map[string]string{
		"OPENCODE_MODEL":  modelName,
		"OPENCODE_CONFIG": opencodeConfigPath,
	}
	if sessionID != "" {
		env["OPENCODE_SESSION"] = sessionID
	}
	return env
}

// parseLine keeps a line that is not JSON as an assistant_text row (see
// parseOpencodeLine), so opencode never reports a diagnostic line.
func (opencodeHarness) parseLine(line string, hasSession bool) lineEvents {
	if hasSession && isSessionNotFound(line) {
		// Do not emit the stale-session error line.
		// The caller creates a new session, and the new attempt produces the output.
		return lineEvents{staleSession: true}
	}
	ev := lineEvents{sessionID: extractSessionID(line)}
	if kind, content, payload, ok := parseOpencodeLine(line); ok {
		ev.rows = []parsedRow{{kind: kind, content: content, payload: payload}}
	}
	return ev
}

func opencodeCommand(resume bool) string {
	cmd := opencodeRunCmd
	if resume {
		cmd += ` -s "$OPENCODE_SESSION"`
	}
	return cmd + ` -- "$AGENT_PROMPT"`
}

// opencodeBuiltinTools contains all opencode built-in tools.
// prepareSandboxEnv permits each tool so that an approval request does not stop a non-interactive run.
// buildOpencodeConfig then denies websearch; see the comment there.
// Source: https://opencode.ai/docs/tools/
var opencodeBuiltinTools = []string{
	"read", "edit", "write", "glob", "grep", "bash", "task",
	"skill", "lsp", "question", "webfetch", "websearch", "todowrite",
}

// maxEventPayloadBytes sets the maximum size of structured event metadata (approximately 4 KiB).
// If a payload is too large, the application removes its largest optional fields and marks it truncated.
const maxEventPayloadBytes = 4000

// maxErrorMessageChars sets the maximum length of an error message for a user.
// This limit prevents a large upstream message from filling the Content column.
const maxErrorMessageChars = 500

// replaySkipper discards the first N parsed rows of a recovery replay.
// A replay starts at the beginning of the process output.
// parseOpencodeLine always produces the same rows in the same order.
// Thus, rows stored before the failure occur first in the replay.
// The count of existing assistant-role children identifies the duplicate rows.
// The zero value does not discard rows during live runs.
type replaySkipper struct{ remaining int }

// Skip reports whether to discard this parsed row.
// A discarded row does not enter the database or publish an SSE event.
// Each discarded row decreases remaining by one.
func (s *replaySkipper) Skip() bool {
	if s.remaining <= 0 {
		return false
	}
	s.remaining--
	return true
}

// opencodeStartupNoise contains startup messages that are not part of the conversation.
// The application discards these messages instead of storing assistant_text rows.
var opencodeStartupNoise = map[string]bool{
	"Performing one time database migration, may take a few minutes...": true,
	"sqlite-migration:done":                                          true,
	"Database migration complete.":                                   true,
	"[project-id] No .git found at /home/workspace, using path hash": true,
}

func isOpencodeStartupNoise(s string) bool {
	normalized := strings.TrimSpace(s)
	if opencodeStartupNoise[normalized] {
		return true
	}
	return strings.HasPrefix(normalized, "No .git found at ") &&
		strings.HasSuffix(normalized, ", using path hash")
}

// parseOpencodeLine maps one opencode --format json line to a typed row.
//
// A text event becomes assistant_text. Content contains only the prose.
// A tool_use event remains tool_use. Content contains "tool — title". Payload contains {tool,title,status}.
// A step_start event remains step_start. Content is empty. The UI shows a "thinking" marker.
// A step_finish event becomes result. Content is empty. Payload contains {reason,tokens,cost}.
// An error event remains an error. Content contains a short message. Payload contains {name,message,statusCode,isRetryable}.
// A blank event is discarded with ok=false.
//
// A line that is not JSON becomes an assistant_text row.
// This row contains the raw line so that no data is lost.
func parseOpencodeLine(line string) (kind, content string, payload []byte, ok bool) {
	raw := strings.TrimSpace(line)
	if raw == "" || isOpencodeStartupNoise(raw) {
		return "", "", nil, false
	}
	if !gjson.Valid(raw) {
		return model.OH_MSG_KIND_ASSISTANT_TEXT, raw, nil, true
	}
	ev := gjson.Parse(raw)

	switch ev.Get("type").String() {
	case "text":
		part := ev.Get("part")
		if !part.IsObject() {
			return model.OH_MSG_KIND_ASSISTANT_TEXT, raw, nil, true
		}
		text := part.Get("text").String()
		if strings.TrimSpace(text) == "" || isOpencodeStartupNoise(text) {
			return "", "", nil, false
		}
		return model.OH_MSG_KIND_ASSISTANT_TEXT, text, nil, true

	case "tool_use":
		part := ev.Get("part")
		if !part.IsObject() {
			return model.OH_MSG_KIND_ASSISTANT_TEXT, raw, nil, true
		}
		tool, title := part.Get("tool").String(), part.Get("state.title").String()
		detail := title
		if detail == "" {
			detail = part.Get("state.input.description").String()
		}
		if tool == "" {
			tool = "tool"
		}
		summary := tool
		if detail != "" {
			summary = tool + " — " + detail
		}
		// The payload does not include state.input or state.output.
		// The input can contain secrets, and the output can be tens of KiB.
		pl, _ := json.Marshal(map[string]any{
			"tool":   part.Get("tool").String(),
			"title":  title,
			"status": part.Get("state.status").String(),
		})
		if len(pl) > maxEventPayloadBytes {
			pl, _ = json.Marshal(map[string]any{
				"tool":       part.Get("tool").String(),
				"status":     part.Get("state.status").String(),
				"_truncated": true,
			})
		}
		return model.OH_MSG_KIND_TOOL_USE, summary, pl, true

	case "step_start":
		return model.OH_MSG_KIND_STEP_START, "", nil, true

	case "step_finish":
		part := ev.Get("part")
		if !part.IsObject() {
			return model.OH_MSG_KIND_ASSISTANT_TEXT, raw, nil, true
		}
		// Keep the fields needed to diagnose termination and attribute usage.
		// Do not retain the complete event: future opencode versions may add
		// provider-specific data that does not belong in the message log.
		result := map[string]any{}
		if reason := part.Get("reason"); reason.Type == gjson.String {
			text := reason.String()
			if len(text) > maxErrorMessageChars {
				text = text[:maxErrorMessageChars] + "…"
			}
			result["reason"] = text
		}
		if tokens := part.Get("tokens"); tokens.IsObject() {
			// RawMessage preserves integer token counts and the nested cache
			// breakdown instead of converting every number through float64.
			result["tokens"] = json.RawMessage(tokens.Raw)
		}
		if cost := part.Get("cost"); cost.Type == gjson.Number {
			result["cost"] = cost.Float()
		}
		payload, _ := json.Marshal(result)
		if len(payload) > maxEventPayloadBytes {
			// A normal token object is tiny. If a provider adds a large breakdown,
			// keep the termination reason and total cost instead of allowing an
			// unbounded result row.
			delete(result, "tokens")
			result["_truncated"] = true
			payload, _ = json.Marshal(result)
		}
		return model.OH_MSG_KIND_RESULT, "", payload, true

	case "error":
		return parseOpencodeError(raw, ev.Get("error"))

	default:
		// Keep the raw line for an unknown event type so that no data is lost.
		return model.OH_MSG_KIND_ASSISTANT_TEXT, raw, nil, true
	}
}

// parseOpencodeError maps the `error` value of an error event to an error row.
// The opencode error format can differ between events.
// The `data` value can be an object, a string, or absent.
// The `message` value can be in the error object or its `data` value.
// The function uses the first nonempty value in this order:
// data.message, data as a string, message, error as a string, and name.
// If no value contains useful details, the function stores the raw line as assistant_text.
// Thus, the parser does not lose data.
func parseOpencodeError(raw string, e gjson.Result) (kind, content string, payload []byte, ok bool) {
	data := e.Get("data")
	msg := strings.TrimSpace(data.Get("message").String())
	if msg == "" && data.Type == gjson.String {
		msg = strings.TrimSpace(data.String())
	}
	if msg == "" {
		msg = strings.TrimSpace(e.Get("message").String())
	}
	if msg == "" && e.Type == gjson.String {
		msg = strings.TrimSpace(e.String())
	}
	if msg == "" {
		msg = strings.TrimSpace(e.Get("name").String())
	}
	if msg == "" {
		return model.OH_MSG_KIND_ASSISTANT_TEXT, raw, nil, true
	}
	if len(msg) > maxErrorMessageChars {
		msg = msg[:maxErrorMessageChars] + "…"
	}

	// Example: "Agent error: credit limit exceeded (APIError, HTTP 402)".
	// The name goes in parentheses unless it is the message.
	// The function ignores a nonnumeric statusCode, such as "429" as a string.
	name := e.Get("name").String()
	status := data.Get("statusCode")
	var attrs []string
	if name != "" && name != msg {
		attrs = append(attrs, name)
	}
	if status.Type == gjson.Number {
		attrs = append(attrs, fmt.Sprintf("HTTP %d", status.Int()))
	}
	content = "Agent error: " + msg
	if len(attrs) > 0 {
		content += " (" + strings.Join(attrs, ", ") + ")"
	}

	// The payload contains only permitted fields.
	// The function does not read data.responseHeaders or data.responseBody, so these values cannot leak.
	// msg is the only field with a variable size, and its length already has a limit.
	// Thus, the function does not need another maxEventPayloadBytes marshal operation.
	pl := map[string]any{"name": name, "message": msg}
	if status.Type == gjson.Number {
		pl["statusCode"] = status.Int()
	}
	if retry := data.Get("isRetryable"); retry.IsBool() {
		pl["isRetryable"] = retry.Bool()
	}
	payload, _ = json.Marshal(pl)
	return model.OH_MSG_KIND_ERROR, content, payload, true
}

// extractSessionID returns the opencode session ID from a JSON event line.
// It first reads the top-level "sessionID" and then reads "part.sessionID" as a fallback.
// It returns "" for prose or a line that it cannot parse.
func extractSessionID(line string) string {
	j := strings.TrimSpace(line)
	if j == "" {
		return ""
	}
	if !gjson.Valid(j) {
		return ""
	}
	ev := gjson.Parse(j)
	if sid := ev.Get("sessionID").String(); sid != "" {
		return sid
	}
	return ev.Get("part.sessionID").String()
}

// classifySession decides what a run does with the session ID on one stream line.
//
// Our opencode fork emits events for child sessions that the `task` tool creates.
// Each event carries the session ID of the session that produced it.
// Therefore, a stream can contain more than one session ID.
//
// adopt contains a session ID only for the top-level session.
// The run stores this ID and uses it for `-s` on the next turn.
// subagent is true for each other session, so emit can mark the row.
//
// The rules are:
//   - An empty lineSID gives no result. Prose and unparsable lines have no session ID.
//   - An empty current adopts lineSID. This is the first session ID in the stream.
//   - A lineSID equal to current gives no result. This is the top-level session.
//   - Each other lineSID is a child session.
//
// IMPORTANT: The second rule assumes that the top-level session emits before a child session.
// The fork learns a child session ID from a `task` tool part of the parent session.
// Therefore, the parent always emits first, and the first ID in the stream is the top-level session.
// If this order changes, a child ID becomes the stored session, and the next turn resumes the wrong session.
func classifySession(current, lineSID string) (adopt string, subagent bool) {
	switch {
	case lineSID == "":
		return "", false
	case current == "":
		return lineSID, false
	case lineSID == current:
		return "", false
	default:
		return "", true
	}
}

// markSubagentPayload returns payload with a "subagent" member that has the value true.
// A nil or unparsable payload becomes {"subagent":true}, so that an assistant_text row and a step_start row also get the mark.
// The UI can use this member to show the work of a subagent separately.
func markSubagentPayload(payload []byte) []byte {
	obj := map[string]any{}
	if len(payload) > 0 {
		if err := json.Unmarshal(payload, &obj); err != nil {
			obj = map[string]any{}
		}
	}
	obj["subagent"] = true
	marked, err := json.Marshal(obj)
	if err != nil {
		return payload
	}
	return marked
}

// isSessionNotFound reports whether a stream line contains an opencode stale-session error.
// If opencode does not know the ID, `opencode run -s <id>` prints "Error: Session not found".
// This can occur after a sandbox rebuild.
// The command writes an ANSI-wrapped message to stderr and exits with status 1.
// A substring match ignores the surrounding ANSI codes.
func isSessionNotFound(line string) bool {
	return strings.Contains(line, "Session not found")
}

// defaultProcessTimeout bounds one interactive run. sandboxd kills the opencode
// process at this limit. The web path uses this value because a person
// is waiting on the reply. A scheduled run passes 0 instead; see RunOption.
const defaultProcessTimeout = 30 * time.Minute

// runOptions holds the per-run settings that a caller can override.
type runOptions struct {
	processTimeout time.Duration
}

// RunOption overrides one runOptions field. RunAgentMessage accepts these.
type RunOption func(*runOptions)

// WithProcessTimeout sets the limit after which sandboxd kills the run's process.
// A value <= 0 means no limit.
func WithProcessTimeout(d time.Duration) RunOption {
	return func(o *runOptions) { o.processTimeout = d }
}

func newRunOptions(opts []RunOption) runOptions {
	o := runOptions{processTimeout: defaultProcessTimeout}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// opencodeProcessRequest builds the sandboxd request for one opencode run.
// A timeout <= 0 means no time limit.
func opencodeProcessRequest(procName, cmd string, env map[string]string, workDir string, timeout time.Duration) api.StartProcessRequest {
	// Use the sandbox workspace by default.
	// This value makes workspace-relative skill paths work independently of the default WORKDIR of the image.
	if workDir == "" {
		workDir = sandboxWorkDir
	}
	return api.StartProcessRequest{
		Name:           procName,
		Command:        cmd,
		Env:            env,
		Workdir:        workDir,
		TimeoutSeconds: timeoutSeconds(timeout),
	}
}

// RunAgentMessage runs opencode in the sandbox of the agent.
// parentUserMsgID identifies a user prompt that is already stored.
// The function adds an assistant row for each streamed log line.
// It publishes each row on the SSE event bus.
// A stream error or nonzero exit produces one error row.
// This function is synchronous, so the caller runs it in a separate goroutine.
// opts override the per-run settings; see WithProcessTimeout.
func RunAgentMessage(ctx context.Context, db *gorm.DB, agentID, threadID, parentUserMsgID uuid.UUID, prompt string, opts ...RunOption) (retErr error) {
	o := newRunOptions(opts)
	// began anchors the stage timings that the run logs (see runTiming).
	began := time.Now()
	// Set the parent user_prompt to a final status for each exit path.
	// This operation also applies to an early return.
	// Publish the row so that the UI clears its run indicator.
	// A clean run uses COMPLETED, and all other runs use ERRORED.
	runOK := false
	defer func() {
		finalizeParent(ctx, db, threadID, parentUserMsgID, runOK && retErr == nil)
		onRunFinished(ctx, db, threadID, parentUserMsgID)
	}()

	// 1. Load the agent configuration.
	var cfg model.AgentConfig
	if err := db.Where("id = ?", agentID).First(&cfg).Error; err != nil {
		return fmt.Errorf("load agent config %s: %w", agentID, err)
	}
	if cfg.Settings.SandboxName == "" {
		return fmt.Errorf("agent %s has no SandboxName; expected a running sandbox", agentID)
	}
	// A sandbox calls back to the server, and a proxy-mode agent (no BYOK key)
	// also to the LLM proxy. A sandbox that is not on a network with the server
	// uses the public URLs, so a run cannot work while one it needs is unset or
	// local. Say so in the thread.
	if err := ValidateSandboxCallbacks(cfg.Settings.APIKey == ""); err != nil {
		insertRunErrorRow(ctx, db, &cfg, threadID, parentUserMsgID, harnessByName(cfg.Settings.Runner).name(), "run failed: "+err.Error())
		return err
	}

	// 2. Load the thread: its stored session decides which harness runs (see
	// harnessForThread). An empty session means that this is the first run for
	// the conversation; the harness creates one, and emit stores it.
	var thread model.AgentConvoThread
	if err := db.Where("id = ?", threadID).First(&thread).Error; err != nil {
		return fmt.Errorf("load thread %s: %w", threadID, err)
	}
	h := harnessForThread(&cfg, thread.ExternalThreadId)

	// SubmitOpenHandsMessage already stored and published the user-prompt row.
	// This function adds assistant rows under that row.
	parentID := parentUserMsgID
	log.Printf("run %s for agent %s (parent %s) in sandbox %q", h.name(), cfg.ID, parentID, cfg.Settings.SandboxName)

	// 3. Get the shared sandbox client and check that the sandbox exists.
	client, err := sandboxClient()
	if err != nil {
		return err
	}
	if err := client.GetSandbox(ctx, cfg.Settings.SandboxName); err != nil {
		return err
	}

	// 3b. Write the harness files for the LLM configuration, agent configuration, and Tiga context.
	// Get the Tiga API key for the process.
	tigaKey, err := prepareSandboxEnv(ctx, client, &cfg, h)
	if err != nil {
		return fmt.Errorf("prepare sandbox env: %w", err)
	}
	prepared := time.Since(began)
	// User secrets go into the process env. A secret that cannot be decrypted
	// is left out, and the run continues without it. Log names only.
	userSecrets, failedSecrets := cfg.Settings.DecryptedSecrets()
	if len(failedSecrets) > 0 {
		log.Printf("agent %s: skip secrets that cannot be decrypted: %s", cfg.ID, strings.Join(failedSecrets, ", "))
	}

	// 5. Start the harness process without waiting for completion.
	// Stream its logs, and then read its final exit status.
	// harnessRun provides the stream and exit processing for normal runs and post-restart recovery.
	// A nonempty sessionID resumes the conversation for the thread.
	// opencode supplies the history, so the process sends only the newest message.
	attempt := func(sessionID string) (ok, stale bool, err error) {
		procName := runProcPrefix + h.name() + "-" + uuid.NewString()[:8]
		cmd := h.command(sessionID)
		env := runProcessEnv(prompt, tigaKey, sandboxTigaBase(), threadID.String(), userSecrets,
			h.env(cfg.Settings.Model, threadID.String(), sessionID))
		req := opencodeProcessRequest(procName, cmd, env, cfg.Settings.WorkDir, o.processTimeout)
		// Store the process name BEFORE starting the process, and refuse to
		// start if that write fails.
		//
		// The name is the only handle anything else has on this process:
		// RecoverStuckRuns reattaches through it, StopRun kills through it, and
		// the scheduler uses it to confirm a process is gone before freeing the
		// agent. Recording it afterwards left a window where a live process
		// existed under no name, which is unkillable and unbounded — for
		// scheduled runs opencode has no process timeout.
		//
		// Ordered this way, an empty runner_proc_name means the process was
		// never started, which is what lets callers act on that distinction.
		// A name recorded for a start that then fails is harmless: killing it
		// reports ErrProcessNotFound, which is the same answer as "gone".
		abandon, err := launchOpencodeProcess(ctx, db, parentID, cfg.Settings.SandboxName, procName, func() error {
			return client.startProcess(ctx, cfg.Settings.SandboxName, req)
		})
		if err != nil {
			return false, false, err
		}
		log.Printf("started process %q: %s", procName, cmd)
		timing := &runTiming{began: began, prepared: prepared, started: time.Since(began)}
		if abandon {
			// markRunCancelled already stored and published CANCELLED, and
			// finalizeParent preserves that status, so this attempt has nothing
			// left to report. Returning no error keeps the run reported as
			// stopped rather than failed.
			return false, false, nil
		}

		run := &harnessRun{db: db, cfg: &cfg, h: h, timing: timing,
			threadID: threadID, parentID: parentID, procName: procName,
			sessionID: sessionID}
		streamErr, fatal := run.streamAndWait(ctx)
		if fatal != nil {
			return false, false, fatal
		}
		if run.staleSession {
			// Do not call finalizeExit because a recovered failure does not need an error row.
			return false, true, nil
		}
		if streamErr != nil {
			// The opencode process can finish successfully after its log stream fails.
			// A large line or a lost connection can cause this stream failure.
			// Reading the output again gets the full transcript so that the application does not report a successful run as a failure.
			// After successful recovery, remove the stream error.
			// Then finalizeExit uses the actual exit code.
			if run.recoverViaReplay(ctx, client) {
				streamErr = nil
			}
		}
		return run.finalizeExit(ctx, client, streamErr), false, nil
	}

	ok, stale, err := attempt(thread.ExternalThreadId)
	if stale {
		var status string
		if serr := db.Model(&model.AgentMessageLog{}).Where("id = ?", parentID).
			Pluck("status", &status).Error; serr != nil {
			log.Printf("read run status before stale-session retry %s: %v", parentID, serr)
		}
		if status == model.OH_MSG_STATUS_CANCELLED {
			return nil
		}
	}
	if stale {
		// The sandbox lost its session storage, possibly because of a rebuild.
		// Clear the stale ID and run one new session.
		// opencode creates the new session, and emit stores it on the thread.
		log.Printf("opencode session %q stale for thread %s; retrying with a fresh session",
			thread.ExternalThreadId, threadID)
		if uerr := db.Model(&model.AgentConvoThread{}).Where("id = ?", threadID).
			Update("external_thread_id", "").Error; uerr != nil {
			log.Printf("clear stale session on thread %s: %v", threadID, uerr)
		}
		ok, _, err = attempt("")
	}
	if err != nil {
		return err
	}
	runOK = ok
	return nil
}

// launchOpencodeProcess owns the interval between publishing a process name
// and Process.New returning. Reconciliation must not treat ProcessNotFound as
// a confirmed stop during that interval because start can still create the
// process afterward. The advisory lock makes that interval visible across
// service instances and disappears automatically if the launcher crashes.
func launchOpencodeProcess(ctx context.Context, db *gorm.DB, parentID uuid.UUID, sandbox, procName string, start func() error) (bool, error) {
	launchLock, err := acquireRunLaunchLock(ctx, db, parentID)
	if err != nil {
		return false, fmt.Errorf("lock process launch for run %s: %w", parentID, err)
	}
	defer releaseRunLaunchLock(launchLock, parentID)

	if err := db.Model(&model.AgentMessageLog{}).
		Where("id = ?", parentID).
		Update("runner_proc_name", procName).Error; err != nil {
		return false, fmt.Errorf("persist runner_proc_name %q for %s: %w", procName, parentID, err)
	}
	if err := start(); err != nil {
		return false, fmt.Errorf("start opencode process %q: %w", procName, err)
	}

	// The process exists only now. Check for a cancellation before releasing
	// the launch lock; only then may reconciliation accept a missing process as
	// proof that cleanup is complete. StopRun participates in the same lock,
	// while this check also protects other lifecycle paths that may have already
	// recorded a cancellation.
	return honorStopDuringLaunch(ctx, db, parentID, sandbox, procName)
}

// honorStopDuringLaunch kills a process that was created while a stop was being
// answered, and reports whether this attempt must be abandoned.
//
// RunAgentMessage stores runner_proc_name before it starts the process, so
// there is a window in which the name is visible and the process does not exist.
// StopRun now waits on the launch lock before killing, but any other lifecycle
// path that records CANCELLED during this interval still needs the launcher to
// clean up the process before it releases that lock. Otherwise a scheduled run
// with no process timeout could outlive its terminal message in the sandbox the
// next task reuses.
//
// Closing the window by storing the name after the start is not an option: that
// leaves a live process under no name, which nothing can find or kill. So the
// launcher reconciles instead -- it is the first party that knows the process
// now exists.
//
// A failed status read is not treated as a stop. A transient DB error must not
// kill a healthy run, and the scheduler's reconciliation will not free an agent
// on a CANCELLED message until the process is confirmed gone, so the rare
// combination is still covered.
func honorStopDuringLaunch(ctx context.Context, db *gorm.DB, parentID uuid.UUID, sandbox, procName string) (bool, error) {
	var status string
	if err := db.Model(&model.AgentMessageLog{}).Where("id = ?", parentID).
		Pluck("status", &status).Error; err != nil {
		log.Printf("read stop state for run %s: %v", parentID, err)
		return false, nil
	}
	if status != model.OH_MSG_STATUS_CANCELLED {
		return false, nil
	}
	log.Printf("run %s was stopped while process %q was starting; killing it", parentID, procName)
	if err := killRunProcess(ctx, sandbox, procName); err != nil && !errors.Is(err, ErrProcessNotFound) {
		// The caller turns this into a failed run, which keeps the scheduler
		// holding the agent until the process is confirmed gone.
		return true, fmt.Errorf("kill process %q started during stop of run %s: %w", procName, parentID, err)
	}
	return true, nil
}

// runTiming measures how long a run takes to show something, from the moment
// the server picks the prompt up. One log line per run reports it:
//
//	run timing pi scratch-pi-1a2b3c4d: prepare=180ms start=240ms first_line=820ms first_text=1.6s
//
// prepare ends when the harness files are in the sandbox, start when sandboxd
// has started the process, first_line at the first output line, and first_text
// at the first answer text (a streamed delta or a whole assistant message).
// All four are measured from the same instant, so each includes the ones before.
type runTiming struct {
	began             time.Time
	prepared, started time.Duration
	firstLine         time.Duration
	logged            bool
}

// observe notes the first line and logs once the first answer text arrives.
// A nil receiver does nothing, which is the case for a recovery replay.
func (t *runTiming) observe(harnessName, procName string, ev lineEvents) {
	if t == nil || t.logged {
		return
	}
	if t.firstLine == 0 {
		t.firstLine = time.Since(t.began)
	}
	text := ev.delta != ""
	for _, row := range ev.rows {
		text = text || row.kind == model.OH_MSG_KIND_ASSISTANT_TEXT
	}
	if !text {
		return
	}
	t.logged = true
	round := func(d time.Duration) time.Duration { return d.Round(time.Millisecond) }
	log.Printf("run timing %s %s: prepare=%s start=%s first_line=%s first_text=%s",
		harnessName, procName, round(t.prepared), round(t.started), round(t.firstLine), round(time.Since(t.began)))
}

// finalizeParent sets the final status of a parent user_prompt row.
// A clean run uses COMPLETED, and all other runs use ERRORED.
// The function publishes the row so that the UI clears its run indicator.
// The RunAgentMessage exit function and the recovery path use this function.
func finalizeParent(ctx context.Context, db *gorm.DB, threadID, parentID uuid.UUID, ok bool) {
	status := model.OH_MSG_STATUS_ERRORED
	if ok {
		status = model.OH_MSG_STATUS_COMPLETED
	}
	now := time.Now()
	if err := db.Model(&model.AgentMessageLog{}).
		// StopRun and killed-process finalization own the CANCELLED state.
		Where("id = ? AND status = ?", parentID, model.OH_MSG_STATUS_RUNNING).
		Updates(map[string]any{"status": status, "completed_at": now}).Error; err != nil {
		log.Printf("finalize parent %s status=%s: %v", parentID, status, err)
		return
	}
	PublishEvent(ctx, threadID, parentID)
}

// harnessRun contains the common operations for a live run and a post-restart recovery.
// RunAgentMessage starts a live run, and recoverAgentMessage attaches after a restart.
// The sandbox process exists before these operations start.
// These operations emit rows, process logs, replay logs, and set the final exit status.
type harnessRun struct {
	db  *gorm.DB
	cfg *model.AgentConfig
	// h is the harness whose output the run reads. A nil h means opencode,
	// which keeps a zero-value run usable in tests.
	h harness
	// lastDiag is the newest diagnostic line of the harness (see lineEvents.diag).
	lastDiag string
	// deltaSeq numbers the streamed text deltas of this run (see DeltaEvent).
	deltaSeq int64
	// timing is set for a live run and nil for a recovery.
	timing   *runTiming
	threadID uuid.UUID
	parentID uuid.UUID
	procName string
	skip     replaySkipper // A recovery replay sets this value. A live run uses zero.
	// sessionID identifies the top-level opencode session of the process.
	// A new conversation starts with an empty sessionID.
	// opencode creates an ID during a new run, and the first stream line provides it.
	// emit then stores this ID in ExternalThreadId for the thread, and the next run uses it to resume the conversation.
	//
	// emit sets this value one time for each run. See classifySession.
	// A stream also contains events of the child sessions that the `task` tool creates.
	// These IDs must not replace the top-level ID, because `-s <child>` resumes the wrong conversation.
	sessionID string
	// staleSession is true after a run with a sessionID receives "Session not found" from opencode.
	// This error means that the sandbox lost its session storage.
	// The caller clears ExternalThreadId for the thread and tries one new session.
	staleSession bool
}

func (r *harnessRun) harness() harness {
	if r.h == nil {
		return opencodeHarness{}
	}
	return r.h
}

// emit parses one logical harness line, stores its rows, publishes them, and sends them to the applicable delivery service.
func (r *harnessRun) emit(ctx context.Context, line string) {
	ev := r.harness().parseLine(line, r.sessionID != "")
	r.timing.observe(r.harness().name(), r.procName, ev)
	if ev.staleSession {
		r.staleSession = true
		return
	}
	if ev.diag != "" {
		r.lastDiag = ev.diag
		log.Printf("[%s %s] %s", r.harness().name(), r.procName, ev.diag)
	}
	adopt, subagent := classifySession(r.sessionID, ev.sessionID)
	if adopt != "" {
		if err := r.db.Model(&model.AgentConvoThread{}).Where("id = ?", r.threadID).
			Update("external_thread_id", adopt).Error; err != nil {
			log.Printf("persist %s session %q on thread %s: %v", r.harness().name(), adopt, r.threadID, err)
		} else {
			r.sessionID = adopt
		}
	}
	if ev.delta != "" && r.skip.remaining <= 0 {
		// A replay does not stream: its rows arrive whole a moment later.
		r.deltaSeq++
		PublishDelta(ctx, r.threadID, DeltaEvent{ParentID: r.parentID, Seq: r.deltaSeq, Text: ev.delta})
	}
	for _, row := range ev.rows {
		payload := row.payload
		if subagent {
			payload = markSubagentPayload(payload)
		}
		if r.skip.Skip() {
			continue // The recovery replay discards this row because it was stored before the restart.
		}
		r.store(ctx, row.kind, row.content, payload)
	}
}

// store inserts one parsed row and publishes it.
func (r *harnessRun) store(ctx context.Context, kind, content string, payload []byte) {
	// log.Printf("[opencode:%s] %s", kind, content)
	// Rows with kind=error come from opencode error events in the stream.
	// A provider APIError is one example.
	// These rows use the same role, status, and detail format that finalizeExit writes.
	// Thus, each consumer receives one error format.
	role, status, errorDetail := model.OH_MSG_ROLE_ASSISTANT, model.OH_MSG_STATUS_COMPLETED, ""
	if kind == model.OH_MSG_KIND_ERROR {
		role, status, errorDetail = model.OH_MSG_ROLE_ERROR, model.OH_MSG_STATUS_ERRORED, content
	}
	now := time.Now()
	row := model.AgentMessageLog{
		OrgId:               r.cfg.OrgId,
		UserId:              r.cfg.UserId,
		AgentConfigId:       r.cfg.ID,
		AgentConvoThreadId:  r.threadID,
		Role:                role,
		Kind:                kind,
		ParentUserMessageID: &r.parentID,
		Content:             content,
		Status:              status,
		ErrorDetail:         errorDetail,
		RunnerUsed:          r.harness().name(),
		CompletedAt:         &now,
	}
	if payload != nil {
		row.Payload = datatypes.JSON(payload)
	}
	if err := r.db.Create(&row).Error; err != nil {
		log.Printf("insert assistant row: %v", err)
		return
	}
	PublishEvent(ctx, r.threadID, row.ID)
}

// streamAndWait attaches to the process log stream.
// It waits until the process exits or the stream reports an error.
// `opencode --format json` emits one JSON object on each line.
// streamProcessLogs first provides previous logs and then provides live logs.
// Each OnLog call receives one whole line without its newline.
// streamErr contains an error from the stream.
// The caller first reads the output again to try to recover the full transcript.
// If recovery fails, finalizeExit records the stream error.
// fatal means that the attempt to attach to the stream failed.
// OnError writes the local streamErr value, and the function reads it only after Wait returns.
// OnError runs in the goroutine that releases Wait, so these operations do not have a data race.
func (r *harnessRun) streamAndWait(ctx context.Context) (streamErr, fatal error) {
	bx, err := sandboxClient()
	if err != nil {
		return nil, err
	}
	ctrl, err := bx.streamProcessLogs(ctx, r.cfg.Settings.SandboxName, r.procName, logStreamOptions{
		OnLog: func(l string) { r.emit(ctx, l) },
		OnError: func(e error) {
			streamErr = e
			log.Printf("stream error: %v", e)
		},
	})
	if err != nil {
		return nil, fmt.Errorf("stream logs %q: %w", r.procName, err)
	}
	defer ctrl.Close()
	ctrl.Wait()
	return streamErr, nil
}

// recoverViaReplay recovers a run after its live log stream stops before completion.
// A line larger than the streamProcessLogs buffer or a lost connection usually causes this failure.
// replayLogs reads the full transcript again without a limit for each line.
// The function sends the transcript through the same emit process.
// replaySkipper uses the count of stored rows to discard duplicates from the live stream.
// recoverAgentMessage uses the same method after a restart.
// After successful recovery, the function returns true.
// The caller can then remove the stream error, and finalizeExit uses only the actual exit code.
func (r *harnessRun) recoverViaReplay(ctx context.Context, bx *SandboxClient) bool {
	var already int64
	if err := r.db.Model(&model.AgentMessageLog{}).
		Where("parent_user_message_id = ? AND role IN ?", r.parentID,
			[]string{model.OH_MSG_ROLE_ASSISTANT, model.OH_MSG_ROLE_ERROR}).
		Count(&already).Error; err != nil {
		log.Printf("recover-via-replay %s: count existing rows: %v", r.parentID, err)
		return false
	}
	r.skip = replaySkipper{remaining: int(already)}
	if err := r.replayLogs(ctx, bx); err != nil {
		log.Printf("recover-via-replay %s: %v", r.parentID, err)
		return false
	}
	log.Printf("recover-via-replay %s: recovered transcript, skipped %d already-persisted rows",
		r.parentID, already)
	return true
}

// replayLogs reads the transcript of the process from its first byte and sends
// each line through the same emit process as the live stream. It returns when
// the process has finished and its whole output was read.
func (r *harnessRun) replayLogs(ctx context.Context, bx *SandboxClient) error {
	return bx.readProcessOutput(ctx, r.cfg.Settings.SandboxName, r.procName, func(l string) { r.emit(ctx, l) })
}

// finalizeExit reads the final exit status of the process.
// If the run fails, it stores an error row.
// It reports whether the run completed without an error.
func (r *harnessRun) finalizeExit(ctx context.Context, bx *SandboxClient, streamErr error) (runOK bool) {
	exitCode := 0
	var proc ProcessStatus
	// processLost is true when sandboxd no longer knows the process. It keeps
	// finished processes, so this means the sandbox itself restarted during the
	// run. Under gVisor that is what happens when the sandbox hits its memory
	// limit: the whole sandbox is killed and restarted, and the log stream just ends.
	processLost := false
	if st, perr := bx.GetProcess(ctx, r.cfg.Settings.SandboxName, r.procName); perr != nil {
		log.Printf("get process %q status: %v", r.procName, perr)
		processLost = errors.Is(perr, ErrProcessNotFound)
	} else {
		exitCode = st.ExitCode
		proc = st
	}

	if proc.Killed {
		/*
		 * A killed process is normally StopRun, i.e. the user pressed stop.
		 * It is not the only way to get here though: sandboxd enforces the
		 * time limit of the process by killing it, so a run
		 * that simply took too long can land on this path and be recorded
		 * as a user cancel with no error row - a thread that just stops.
		 *
		 * StopRun marks the parent row cancelled, so a row still RUNNING
		 * here points at something else having done the killing. That is a
		 * racy read rather than a reliable signal (StopRun kills before it
		 * marks), so it only drives this log line and not the status we
		 * store. Log it so the next occurrence is diagnosable from the
		 * server log instead of being invisible.
		 */
		var priorStatus string
		if serr := r.db.Model(&model.AgentMessageLog{}).Where("id = ?", r.parentID).
			Pluck("status", &priorStatus).Error; serr != nil {
			log.Printf("read status before finalizing killed run %s: %v", r.parentID, serr)
		}
		if err := markRunCancelled(ctx, r.db, r.threadID, r.parentID); err != nil {
			log.Printf("finalize killed run: %v", err)
		}
		if priorStatus == model.OH_MSG_STATUS_RUNNING {
			log.Printf("done; parent row %s killed while still RUNNING (exit_code=%d, killed_by=%s) - not a user stop as far as this read can tell", r.parentID, exitCode, proc.KilledBy)
		} else {
			log.Printf("done; parent row %s stopped by user (exit_code=%d)", r.parentID, exitCode)
		}
		return false
	}

	if processLost {
		detail := "run failed: the sandbox restarted while the agent was working, so the run was lost. This usually means the sandbox ran out of memory."
		insertRunErrorRow(ctx, r.db, r.cfg, r.threadID, r.parentID, r.harness().name(), detail)
		log.Printf("%s (proc %q, stream_err=%v)", detail, r.procName, streamErr)
	} else if streamErr != nil || exitCode != 0 {
		detail := fmt.Sprintf("run failed: exit_code=%d stream_err=%v", exitCode, streamErr)
		if r.lastDiag != "" {
			// The last line the harness wrote outside its protocol is usually
			// the reason it exited, e.g. "Error: No models available".
			diag := r.lastDiag
			if len(diag) > maxErrorMessageChars {
				diag = diag[:maxErrorMessageChars] + "…"
			}
			detail += ": " + diag
		}
		insertRunErrorRow(ctx, r.db, r.cfg, r.threadID, r.parentID, r.harness().name(), detail)
		log.Print(detail)
	} else {
		runOK = true
	}

	log.Printf("done; parent row %s (exit_code=%d)", r.parentID, exitCode)
	return runOK
}

// insertRunErrorRow stores and publishes the error row that tells the thread
// why a run failed.
func insertRunErrorRow(ctx context.Context, db *gorm.DB, cfg *model.AgentConfig, threadID, parentID uuid.UUID, runner, detail string) {
	now := time.Now()
	errRow := model.AgentMessageLog{
		OrgId:               cfg.OrgId,
		UserId:              cfg.UserId,
		AgentConfigId:       cfg.ID,
		AgentConvoThreadId:  threadID,
		Role:                model.OH_MSG_ROLE_ERROR,
		Kind:                model.OH_MSG_KIND_ERROR,
		ParentUserMessageID: &parentID,
		Content:             detail,
		Status:              model.OH_MSG_STATUS_ERRORED,
		ErrorDetail:         detail,
		RunnerUsed:          runner,
		CompletedAt:         &now,
	}
	if err := db.Create(&errRow).Error; err != nil {
		log.Printf("insert error row: %v", err)
		return
	}
	PublishEvent(ctx, threadID, errRow.ID)
}

// tigaBase returns the public origin from $HOST, normalized by util.PublicHost.
// Use it for links a person opens in a browser.
func tigaBase() string {
	return util.PublicHost()
}

// sandboxTigaBase returns the Tiga API base URL a sandbox calls: TIGA_BASE in
// the process environment and in AGENTS.md. A sandbox on a network the server
// has joined calls the server directly; otherwise it uses the public origin.
func sandboxTigaBase() string {
	if base, direct := sandboxServerBase(); direct {
		return base
	}
	return tigaBase()
}

// sandboxProxyRoot returns the origin a sandbox uses for the LLM proxy, which
// the server serves under /llm-proxy. It is "" when no origin is configured.
func sandboxProxyRoot() string {
	if base, direct := sandboxServerBase(); direct {
		return base
	}
	return os.Getenv("LLM_PROXY_PUBLIC_URL")
}

// opencodeToolFlags says which membership-dependent tools this run gets.
type opencodeToolFlags struct {
	Board     bool // active working-group member
	Delegate  bool // active working-group lead
	WebSearch bool // webSearchEnabled: the server has a search provider key
}

func allowIf(on bool) string {
	if on {
		return "allow"
	}
	return "deny"
}

func buildOpencodeConfig(provider string, options map[string]any, agents []subagentDef, tools opencodeToolFlags) map[string]any {
	// Permit each built-in tool and the custom "memory" tool.
	// This permission prevents opencode from using its default "ask" value for a tool.
	// No process can answer a permission request during this non-interactive run.
	permission := make(map[string]any, len(opencodeBuiltinTools)+1)
	for _, t := range opencodeBuiltinTools {
		permission[t] = "allow"
	}
	permission["memory"] = "allow"
	// The custom tiga_websearch.ts is a separate tool from the built-in websearch, which
	// opencode hides in the sandbox (no search provider), so it needs its own entry.
	// Web search is optional: without a search key the tool is neither written nor listed.
	if tools.WebSearch {
		permission["tiga_websearch"] = "allow"
	}
	// The built-in websearch is hidden only while the sandbox has no search provider
	// (opencode registers it when OPENCODE_ENABLE_EXA / OPENCODE_ENABLE_PARALLEL is set or
	// the provider is opencode). Denying it keeps tiga_websearch the single search path,
	// which is the one that records credits, if a future image or upgrade turns it on.
	permission["websearch"] = "deny"
	// The board tools exist only for active working-group members, and the
	// delegate tool only for active leads. Everyone else gets an explicit
	// deny: sandboxes persist, so a tool file from an earlier membership may
	// still be on disk, and without an entry opencode would fall back to its
	// default ("ask" would stall this headless run).
	permission["tiga_board_post"] = allowIf(tools.Board)
	permission["tiga_board_read"] = allowIf(tools.Board)
	permission["tiga_delegate_task"] = allowIf(tools.Delegate)

	doc := map[string]any{
		"$schema": "https://opencode.ai/config.json",
		"provider": map[string]any{
			provider: map[string]any{"options": options},
		},
		"permission": permission,
	}
	if len(agents) > 0 {
		defs := make(map[string]any, len(agents))
		for _, def := range agents {
			defs[def.Name] = def.Config()
		}
		doc["agent"] = defs
	}
	return doc
}

// runProcessEnv builds the env of the harness process.
// secrets are the user secrets of the agent (see model.AgentSecret).
// They go in first, so a built-in variable always wins. Name validation
// already rejects the built-in names; this order is a second safeguard.
// harnessEnv holds the variables of the harness itself (see harness.env).
func runProcessEnv(prompt, tigaKey, tigaBase, threadID string, secrets, harnessEnv map[string]string) map[string]string {
	env := make(map[string]string, len(secrets)+len(harnessEnv)+5)
	for name, value := range secrets {
		env[name] = value
	}
	for k, v := range harnessEnv {
		env[k] = v
	}
	for k, v := range map[string]string{
		"AGENT_PROMPT": prompt,
		"IS_SANDBOX":   "1",
		"TIGA_API_KEY": tigaKey,
		"TIGA_BASE":    tigaBase,
		// The delegate tool reports which conversation its result returns to.
		"TIGA_THREAD_ID": threadID,
	} {
		env[k] = v
	}
	return env
}

// opencodeProcessEnv is the env of an opencode run that starts a new session.
func opencodeProcessEnv(modelName, prompt, tigaKey, tigaBase, threadID string, secrets map[string]string) map[string]string {
	return runProcessEnv(prompt, tigaKey, tigaBase, threadID, secrets, opencodeHarness{}.env(modelName, threadID, ""))
}

// proxyBaseURL is the opencode baseURL for a provider behind the tiga-bot
// proxy at root (sandboxProxyRoot). A trailing slash on root is dropped
// so the path never starts with //llm-proxy.
func proxyBaseURL(root, provider string) string {
	return strings.TrimRight(root, "/") + "/llm-proxy/" + provider + "/v1"
}

// prepareSandboxEnv works out what the run needs (credentials, optional tools,
// instructions), has the harness write its files into the sandbox, and returns
// the Tiga API key for the process environment.
func prepareSandboxEnv(ctx context.Context, bx *SandboxClient, cfg *model.AgentConfig, h harness) (tigaKey string, err error) {
	// Active working-group members get the board tools and digest. A lookup
	// failure runs the agent as a non-member rather than failing the message.
	board, berr := model.LoadBoardDigestForAgent(database.DB, cfg.ID)
	if berr != nil {
		log.Printf("load board digest for agent %s: %v", cfg.ID, berr)
		board = nil
	}
	in := sandboxInputs{
		Model:     cfg.Settings.Model,
		Provider:  cfg.Settings.ProviderFromModel(),
		Subagents: enabledSubagents(cfg),
		Tools: opencodeToolFlags{
			Board:     board != nil,
			Delegate:  board != nil && board.MemberRole == model.WorkingGroupRoleLead,
			WebSearch: webSearchEnabled(),
		},
	}
	if cfg.Settings.APIKey != "" {
		// BYOK uses the configured key and the optional base URL directly.
		in.APIKey = cfg.Settings.APIKey
		in.BYOKBaseURL = cfg.Settings.BaseURL
	} else {
		// Proxy mode derives the token for the agent from the existing nonce.
		// It sends requests to the tiga-bot proxy.
		secret := os.Getenv("LLM_PROXY_TOKEN_SECRET")
		root := sandboxProxyRoot()
		if secret == "" || root == "" {
			return "", fmt.Errorf("proxy-mode agent needs LLM_PROXY_TOKEN_SECRET and LLM_PROXY_PUBLIC_URL")
		}
		in.APIKey = cfg.DeriveToken([]byte(secret))
		in.ProxyRoot = root
	}

	// The caller adds tigaKey to the process environment as $TIGA_API_KEY.
	// AGENTS.md refers only to the variable and does not contain the key.
	tigaKey, err = cfg.Settings.TigaAPIKey(database.DB.
		Where("org_id = ?", cfg.OrgId))
	if err != nil {
		return "", err
	}
	coreInstructions, err := cfg.GetAdditionalCoreInstructions(database.DB)
	if err != nil {
		// The run continues with the default prompt rather than failing the message.
		log.Printf("load additional core instructions for agent %s: %v", cfg.ID, err)
		coreInstructions = nil
	}
	in.AgentsMD = buildAgentsDotMD(*cfg, coreInstructions, board)

	if err := h.writeFiles(ctx, bx, cfg.Settings.SandboxName, in); err != nil {
		return "", err
	}
	return tigaKey, nil
}

// sandboxFile is one file a harness keeps in step with the run.
type sandboxFile struct {
	path string
	body string
	// remove deletes the file instead of writing it. Sandboxes persist, so a
	// tool file from an earlier membership may still be on disk.
	remove bool
	// required makes a failed write fail the run. Without it the failure is
	// logged and the run continues without the file.
	required bool
}

// toolFile is a tool that exists only while enabled is true.
func toolFile(path, src string, enabled bool) sandboxFile {
	return sandboxFile{path: path, body: src, remove: !enabled}
}

// syncSandboxFiles writes and removes files concurrently: each one is its own
// round trip to the sandbox, and a run waits on all of them before it starts.
func syncSandboxFiles(ctx context.Context, bx *SandboxClient, sandbox string, files []sandboxFile) error {
	errs := make([]error, len(files))
	var wg sync.WaitGroup
	for i, f := range files {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if f.remove {
				// FsDelete treats a file that is already gone as removed.
				if err := bx.FsDelete(ctx, sandbox, f.path); err != nil {
					log.Printf("remove %s: %v", f.path, err)
				}
				return
			}
			if err := bx.FsWrite(ctx, sandbox, f.path, []byte(f.body)); err != nil {
				if f.required {
					errs[i] = fmt.Errorf("write %s: %w", f.path, err)
					return
				}
				log.Printf("write %s: %v", f.path, err)
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// writeFiles writes opencode.json (provider credentials, permissions, runtime
// subagents), AGENTS.md and the custom tools.
func (opencodeHarness) writeFiles(ctx context.Context, bx *SandboxClient, sandbox string, in sandboxInputs) error {
	options := map[string]any{"apiKey": in.APIKey}
	if in.ProxyRoot != "" {
		// opencode uses baseURL as the full versioned prefix, so this URL requires the final /v1.
		options["baseURL"] = proxyBaseURL(in.ProxyRoot, in.Provider)
	} else if in.BYOKBaseURL != "" {
		options["baseURL"] = in.BYOKBaseURL
	}
	body, err := json.Marshal(buildOpencodeConfig(in.Provider, options, in.Subagents, in.Tools))
	if err != nil {
		return fmt.Errorf("marshal opencode config: %w", err)
	}
	return syncSandboxFiles(ctx, bx, sandbox, []sandboxFile{
		{path: opencodeConfigPath, body: string(body), required: true},
		// AGENTS.md and the memory tool are optional: after a write failure
		// the agent runs this turn without them.
		{path: opencodeAgentsPath, body: in.AgentsMD},
		{path: opencodeMemoryToolPath, body: memoryToolSource},
		// The tiga_websearch tool follows webSearchEnabled on every run. After a
		// write failure, the agent has no web search: opencode hides its built-in
		// websearch tool in the sandbox, which has no search provider.
		toolFile(opencodeWebSearchToolPath, webSearchToolSource, in.Tools.WebSearch),
		// Membership-dependent tools follow membership on every run: written for
		// active members (the delegate tool for active leads), removed otherwise.
		// The opencode.json deny entry covers a failed removal.
		toolFile(opencodeBoardPostToolPath, boardPostToolSource, in.Tools.Board),
		toolFile(opencodeBoardReadToolPath, boardReadToolSource, in.Tools.Board),
		toolFile(opencodeDelegateToolPath, delegateToolSource, in.Tools.Delegate),
	})
}
