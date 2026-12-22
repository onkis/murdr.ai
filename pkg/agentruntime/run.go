package agentruntime

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"sync"
	"murdr/pkg/database"
	"murdr/pkg/model"
	"murdr/pkg/sandboxd/api"
	"murdr/pkg/util"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// maxErrorMessageChars sets the maximum length of an error message for a user.
// This limit prevents a large upstream message from filling the Content column.
const maxErrorMessageChars = 500

// replaySkipper discards the first N parsed rows of a recovery replay.
// A replay starts at the beginning of the process output.
// parsePiLine always produces the same rows in the same order.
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

// defaultProcessTimeout bounds one interactive run. sandboxd kills the pi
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

// runProcessRequest builds the sandboxd request for one pi run.
// A timeout <= 0 means no time limit.
func runProcessRequest(procName, cmd string, env map[string]string, workDir string, timeout time.Duration) api.StartProcessRequest {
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

// RunAgentMessage runs pi in the sandbox of the agent.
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
		insertRunErrorRow(ctx, db, &cfg, threadID, parentUserMsgID, "run failed: "+err.Error())
		return err
	}

	// SubmitOpenHandsMessage already stored and published the user-prompt row.
	// This function adds assistant rows under that row.
	parentID := parentUserMsgID
	// An imported thread's first run carries the imported messages: pi has
	// no session for them. The stored prompt row is left as the user wrote it.
	prompt, carriesImport := importedTranscriptPrompt(db, threadID, parentID, prompt)
	log.Printf("run pi for agent %s (parent %s) in sandbox %q", cfg.ID, parentID, cfg.Settings.SandboxName)

	// 2. Get the shared sandbox client and check that the sandbox exists.
	client, err := sandboxClient()
	if err != nil {
		return err
	}
	if err := client.GetSandbox(ctx, cfg.Settings.SandboxName); err != nil {
		return err
	}

	// 3. Write the pi files for the LLM configuration, the instructions and the tools.
	// Get the Tiga API key for the process.
	tigaKey, err := prepareSandboxEnv(ctx, client, &cfg)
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

	// 4. Start the pi process without waiting for completion.
	// Stream its logs, and then read its final exit status.
	// agentRun provides the stream and exit processing for normal runs and post-restart recovery.
	// pi keeps the conversation of the thread in a session named after the
	// thread, so the process sends only the newest message.
	procName := runProcPrefix + RunnerPi + "-" + uuid.NewString()[:8]
	env := runProcessEnv(prompt, tigaKey, sandboxMurdrBase(), threadID.String(), userSecrets,
		piEnv(cfg.Settings.Model, threadID.String()))
	req := runProcessRequest(procName, piRunCmd, env, cfg.Settings.WorkDir, o.processTimeout)
	// Store the process name BEFORE starting the process, and refuse to
	// start if that write fails.
	//
	// The name is the only handle anything else has on this process:
	// RecoverStuckRuns reattaches through it, StopRun kills through it, and
	// the scheduler uses it to confirm a process is gone before freeing the
	// agent. Recording it afterwards left a window where a live process
	// existed under no name, which is unkillable and unbounded — a
	// scheduled run has no process timeout.
	//
	// Ordered this way, an empty runner_proc_name means the process was
	// never started, which is what lets callers act on that distinction.
	// A name recorded for a start that then fails is harmless: killing it
	// reports ErrProcessNotFound, which is the same answer as "gone".
	abandon, err := launchRunProcess(ctx, db, parentID, cfg.Settings.SandboxName, procName, func() error {
		return client.startProcess(ctx, cfg.Settings.SandboxName, req)
	})
	if err != nil {
		return err
	}
	log.Printf("started process %q", procName)
	if abandon {
		// markRunCancelled already stored and published CANCELLED, and
		// finalizeParent preserves that status, so this run has nothing
		// left to report. Returning no error keeps the run reported as
		// stopped rather than failed.
		return nil
	}

	run := &agentRun{db: db, cfg: &cfg,
		timing:   &runTiming{began: began, prepared: prepared, started: time.Since(began)},
		threadID: threadID, parentID: parentID, procName: procName}
	streamErr, fatal := run.streamAndWait(ctx)
	if fatal != nil {
		return fatal
	}
	if streamErr != nil {
		// The pi process can finish successfully after its log stream fails.
		// A large line or a lost connection can cause this stream failure.
		// Reading the output again gets the full transcript so that the application does not report a successful run as a failure.
		// After successful recovery, remove the stream error.
		// Then finalizeExit uses the actual exit code.
		if run.recoverViaReplay(ctx, client) {
			streamErr = nil
		}
	}
	runOK = run.finalizeExit(ctx, client, streamErr)
	if runOK && carriesImport {
		// pi's session now holds the imported messages. A failed run leaves
		// the mark, so the next one carries them again.
		clearImportContextPending(db, threadID)
	}
	// The agent may have installed a skill for itself during the run; the
	// worker adds it to the Contexts library (ReconcileAgentSkills).
	if err := PushAgentSkillScanJob(cfg.ID); err != nil {
		log.Printf("agent %s: queue skill scan: %v", cfg.ID, err)
	}
	return nil
}

// launchRunProcess owns the interval between publishing a process name
// and Process.New returning. Reconciliation must not treat ProcessNotFound as
// a confirmed stop during that interval because start can still create the
// process afterward. The launch lock makes that interval visible to StopRun and
// KillRunProcess, and disappears with the process if the server crashes.
func launchRunProcess(ctx context.Context, db *gorm.DB, parentID uuid.UUID, sandbox, procName string, start func() error) (bool, error) {
	defer acquireRunLaunchLock(parentID)()
	// Waiting for the lock is not bounded by ctx. If the run was abandoned
	// meanwhile, publish nothing and start nothing.
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("launch of run %s abandoned: %w", parentID, err)
	}

	if err := db.Model(&model.AgentMessageLog{}).
		Where("id = ?", parentID).
		Update("runner_proc_name", procName).Error; err != nil {
		return false, fmt.Errorf("persist runner_proc_name %q for %s: %w", procName, parentID, err)
	}
	if err := start(); err != nil {
		return false, fmt.Errorf("start pi process %q: %w", procName, err)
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
//	run timing scratch-pi-1a2b3c4d: prepare=180ms start=240ms first_line=820ms first_text=1.6s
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
func (t *runTiming) observe(procName string, ev lineEvents) {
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
	log.Printf("run timing %s: prepare=%s start=%s first_line=%s first_text=%s",
		procName, round(t.prepared), round(t.started), round(t.firstLine), round(time.Since(t.began)))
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

// agentRun contains the common operations for a live run and a post-restart recovery.
// RunAgentMessage starts a live run, and recoverAgentMessage attaches after a restart.
// The sandbox process exists before these operations start.
// These operations emit rows, process logs, replay logs, and set the final exit status.
type agentRun struct {
	db  *gorm.DB
	cfg *model.AgentConfig
	// lastDiag is the newest diagnostic line of pi (see lineEvents.diag).
	lastDiag string
	// deltaSeq numbers the streamed text deltas of this run (see DeltaEvent).
	deltaSeq int64
	// timing is set for a live run and nil for a recovery.
	timing   *runTiming
	threadID uuid.UUID
	parentID uuid.UUID
	procName string
	skip     replaySkipper // A recovery replay sets this value. A live run uses zero.
}

// emit parses one output line of pi, stores its rows and publishes them.
func (r *agentRun) emit(ctx context.Context, line string) {
	ev := parsePiLine(line)
	r.timing.observe(r.procName, ev)
	if ev.diag != "" {
		r.lastDiag = ev.diag
		log.Printf("[pi %s] %s", r.procName, ev.diag)
	}
	if ev.delta != "" && r.skip.remaining <= 0 {
		// A replay does not stream: its rows arrive whole a moment later.
		r.deltaSeq++
		PublishDelta(ctx, r.threadID, DeltaEvent{ParentID: r.parentID, Seq: r.deltaSeq, Text: ev.delta})
	}
	for _, row := range ev.rows {
		if r.skip.Skip() {
			continue // The recovery replay discards this row because it was stored before the restart.
		}
		r.store(ctx, row.kind, row.content, row.payload)
	}
}

// store inserts one parsed row and publishes it.
func (r *agentRun) store(ctx context.Context, kind, content string, payload []byte) {
	// Rows with kind=error come from failed model calls in the stream (see parsePiLine).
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
		RunnerUsed:          RunnerPi,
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
// `pi --mode json` emits one JSON object on each line.
// streamProcessLogs first provides previous logs and then provides live logs.
// Each OnLog call receives one whole line without its newline.
// streamErr contains an error from the stream.
// The caller first reads the output again to try to recover the full transcript.
// If recovery fails, finalizeExit records the stream error.
// fatal means that the attempt to attach to the stream failed.
// OnError writes the local streamErr value, and the function reads it only after Wait returns.
// OnError runs in the goroutine that releases Wait, so these operations do not have a data race.
func (r *agentRun) streamAndWait(ctx context.Context) (streamErr, fatal error) {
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
func (r *agentRun) recoverViaReplay(ctx context.Context, bx *SandboxClient) bool {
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
func (r *agentRun) replayLogs(ctx context.Context, bx *SandboxClient) error {
	return bx.readProcessOutput(ctx, r.cfg.Settings.SandboxName, r.procName, func(l string) { r.emit(ctx, l) })
}

// finalizeExit reads the final exit status of the process.
// If the run fails, it stores an error row.
// It reports whether the run completed without an error.
func (r *agentRun) finalizeExit(ctx context.Context, bx *SandboxClient, streamErr error) (runOK bool) {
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
		insertRunErrorRow(ctx, r.db, r.cfg, r.threadID, r.parentID, detail)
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
		insertRunErrorRow(ctx, r.db, r.cfg, r.threadID, r.parentID, detail)
		log.Print(detail)
	} else {
		runOK = true
	}

	log.Printf("done; parent row %s (exit_code=%d)", r.parentID, exitCode)
	return runOK
}

// insertRunErrorRow stores and publishes the error row that tells the thread
// why a run failed.
func insertRunErrorRow(ctx context.Context, db *gorm.DB, cfg *model.AgentConfig, threadID, parentID uuid.UUID, detail string) {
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
		RunnerUsed:          RunnerPi,
		CompletedAt:         &now,
	}
	if err := db.Create(&errRow).Error; err != nil {
		log.Printf("insert error row: %v", err)
		return
	}
	PublishEvent(ctx, threadID, errRow.ID)
}

// murdrBase returns the public origin from $HOST, normalized by util.PublicHost.
// Use it for links a person opens in a browser.
func murdrBase() string {
	return util.PublicHost()
}

// sandboxMurdrBase returns the murdr.ai API base URL a sandbox calls: MURDR_BASE in
// the process environment and in AGENTS.md. A sandbox on a network the server
// has joined calls the server directly; otherwise it uses the public origin.
func sandboxMurdrBase() string {
	if base, direct := sandboxServerBase(); direct {
		return base
	}
	return murdrBase()
}

// sandboxProxyRoot returns the origin a sandbox uses for the LLM proxy, which
// the server serves under /llm-proxy. It is "" when no origin is configured.
func sandboxProxyRoot() string {
	if base, direct := sandboxServerBase(); direct {
		return base
	}
	return os.Getenv("LLM_PROXY_PUBLIC_URL")
}

// toolFlags says which membership-dependent tools this run gets.
type toolFlags struct {
	Board     bool // active working-group member
	Delegate  bool // active working-group lead
	WebSearch bool // webSearchEnabled: the org has a web search key
	Platform  bool // AgentSettings.PlatformAccess: an agent admin turned it on
}

// runProcessEnv builds the env of the harness process.
// secrets are the user secrets of the agent (see model.AgentSecret).
// They go in first, so a built-in variable always wins. Name validation
// already rejects the built-in names; this order is a second safeguard.
// harnessEnv holds the variables of the harness itself (see harness.env).
func runProcessEnv(prompt, agentKey, baseURL, threadID string, secrets, harnessEnv map[string]string) map[string]string {
	env := make(map[string]string, len(secrets)+len(harnessEnv)+5)
	for name, value := range secrets {
		env[name] = value
	}
	for k, v := range harnessEnv {
		env[k] = v
	}
	for k, v := range map[string]string{
		"AGENT_PROMPT":  prompt,
		"IS_SANDBOX":    "1",
		"MURDR_API_KEY": agentKey,
		"MURDR_BASE":    baseURL,
		// The delegate tool reports which conversation its result returns to.
		"MURDR_THREAD_ID": threadID,
	} {
		env[k] = v
	}
	return env
}

// prepareSandboxEnv works out what the run needs (credentials, optional tools,
// instructions), has the harness write its files into the sandbox, and returns
// the agent API key for the process environment.
func prepareSandboxEnv(ctx context.Context, bx *SandboxClient, cfg *model.AgentConfig) (agentKey string, err error) {
	// Active working-group members get the board tools and digest. A lookup
	// failure runs the agent as a non-member rather than failing the message.
	board, berr := model.LoadBoardDigestForAgent(database.DB, cfg.ID)
	if berr != nil {
		log.Printf("load board digest for agent %s: %v", cfg.ID, berr)
		board = nil
	}
	webSearch := webSearchEnabled(cfg.OrgId)
	in := sandboxInputs{
		Model:    cfg.Settings.Model,
		Provider: cfg.Settings.ProviderFromModel(),
		Tools: toolFlags{
			Board:     board != nil,
			Delegate:  board != nil && board.MemberRole == model.WorkingGroupRoleLead,
			WebSearch: webSearch,
			Platform:  cfg.Settings.PlatformAccess,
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

	// The caller adds agentKey to the process environment as $MURDR_API_KEY.
	// AGENTS.md refers only to the variable and does not contain the key.
	agentKey, err = cfg.Settings.TigaAPIKey(database.DB.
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
	in.AgentsMD = buildAgentsDotMD(*cfg, coreInstructions, board, webSearch)

	if err := writePiFiles(ctx, bx, cfg.Settings.SandboxName, in); err != nil {
		return "", err
	}
	return agentKey, nil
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
