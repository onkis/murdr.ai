package blaxelagent

import (
	"context"
	"fmt"
	"log"
	"time"

	"tiga-bot/pkg/model"

	blaxel "github.com/blaxel-ai/sdk-go"
	"gorm.io/gorm"
)

// RecoverStuckRuns processes user_prompt rows that remain RUNNING after a server restart.
// Run goroutines stop with the process. Thus, a RUNNING row at startup has no attached streamer.
// Without recovery, the NOT EXISTS guard in the claim query blocks the queue for that thread.
//
// A row without a saved proc name cannot complete. This occurs when the run stops before Process.New or for a legacy row.
// The function sets these rows to ERRORED. A row with a proc name refers to a sandbox process that survives the restart.
// KeepAlive keeps execution on the server, and tiga-bot only streams logs.
// The function starts one goroutine for each process. Each goroutine reconnects, replays missed output, and completes the run through recoverOpencodeMessage.
// This function requires a single-instance deployment. No other server can process these rows at the same time.
// Call this function once during service startup after the DB connects.
func RecoverStuckRuns(db *gorm.DB) {
	// 1. These rows have no proc name, so the function cannot reconnect to them.
	now := time.Now()
	// Remember which rows flip so the run-finished hook can report
	// interrupted delegated tasks to their leads.
	var interrupted []model.AgentMessageLog
	if err := db.Select("id", "agent_convo_thread_id").
		Where("kind = ? AND status = ? AND COALESCE(runner_proc_name, '') = ''",
			model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_RUNNING).
		Find(&interrupted).Error; err != nil {
		log.Printf("recover stuck runs: list interrupted: %v", err)
		return
	}
	res := db.Model(&model.AgentMessageLog{}).
		Where("kind = ? AND status = ? AND COALESCE(runner_proc_name, '') = ''",
			model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_RUNNING).
		Updates(map[string]any{
			"status":       model.OH_MSG_STATUS_ERRORED,
			"error_detail": "interrupted by server restart",
			"completed_at": now,
		})
	if res.Error != nil {
		log.Printf("recover stuck runs: %v", res.Error)
		return
	}
	if res.RowsAffected > 0 {
		log.Printf("recover stuck runs: flipped %d orphaned running rows to errored", res.RowsAffected)
	}
	for _, row := range interrupted {
		onRunFinished(context.Background(), db, row.AgentConvoThreadId, row.ID)
	}

	// 2. Reconnect to each recoverable row in a separate goroutine. A recovered run can stream for many minutes without blocking startup.
	//    Rows stay RUNNING during recovery. The per-thread claim guard blocks new prompts until these rows complete.
	var orphans []model.AgentMessageLog
	if err := db.Where("kind = ? AND status = ? AND COALESCE(runner_proc_name, '') <> ''",
		model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_RUNNING).
		Find(&orphans).Error; err != nil {
		log.Printf("recover stuck runs: list recoverable: %v", err)
		return
	}
	for _, row := range orphans {
		row := row
		go func() {
			if err := recoverOpencodeMessage(context.Background(), db, row); err != nil {
				log.Printf("recover run %s (proc %q): %v", row.ID, row.RunnerProcName, err)
			}
			// Process prompts that entered the queue while the server was unavailable. The claim guard blocked them until this row completed.
			// This call does nothing for an empty queue.
			ThreadRunnerKicker(row.AgentConvoThreadId)
		}()
	}
	if len(orphans) > 0 {
		log.Printf("recover stuck runs: reattaching %d run(s)", len(orphans))
	}

	// 3. Run prompts queued on threads with no active run (e.g. delegation
	//    results posted just before the restart), which nothing else would kick.
	KickPendingThreads(db)
}

// recoverOpencodeMessage reconnects one orphaned RUNNING user_prompt row to its active sandbox process.
// It uses the RunOpencodeMessage flow after "config loaded", but does not prepare the environment or start a process.
// It skips N rows to prevent duplicates from before the failure.
// The Blaxel log replay starts at the beginning of the process output. parseOpencodeLine always produces the same result.
// Thus, the first N parsed rows match the N rows in the DB.
func recoverOpencodeMessage(ctx context.Context, db *gorm.DB, parent model.AgentMessageLog) (retErr error) {
	threadID, parentID, procName := parent.AgentConvoThreadId, parent.ID, parent.RunnerProcName

	runOK := false
	defer func() {
		if retErr != nil {
			if err := db.Model(&model.AgentMessageLog{}).Where("id = ?", parentID).
				Update("error_detail", "recovery after restart failed: "+retErr.Error()).Error; err != nil {
				log.Printf("recover run %s: record error detail: %v", parentID, err)
			}
		}
		finalizeParent(ctx, db, threadID, parentID, runOK && retErr == nil)
		onRunFinished(ctx, db, threadID, parentID)
	}()

	var cfg model.AgentConfig
	if err := db.Where("id = ?", parent.AgentConfigId).First(&cfg).Error; err != nil {
		return fmt.Errorf("load agent config %s: %w", parent.AgentConfigId, err)
	}
	if cfg.Settings.SandboxName == "" {
		return fmt.Errorf("agent %s has no SandboxName; expected a running sandbox", cfg.ID)
	}

	client, err := sandboxClient()
	if err != nil {
		return err
	}
	inst, err := client.sandboxInstance(ctx, cfg.Settings.SandboxName)
	if err != nil {
		return err
	}
	proc, err := inst.Process.Get(ctx, procName)
	if err != nil {
		return fmt.Errorf("get process %q: %w", procName, err)
	}

	// Rows saved before the failure occur first in the replay and have identical content.
	// emit writes role=assistant for normal rows and role=error for stream error events. Both roles count toward the skip limit.
	// A finalizeExit error row cannot occur here. Its presence means finalizeParent ran, so the query does not select its parent.
	var already int64
	if err := db.Model(&model.AgentMessageLog{}).
		Where("parent_user_message_id = ? AND role IN ?", parentID,
			[]string{model.OH_MSG_ROLE_ASSISTANT, model.OH_MSG_ROLE_ERROR}).
		Count(&already).Error; err != nil {
		return fmt.Errorf("count existing children of %s: %w", parentID, err)
	}

	// Set the session ID before emit runs, so emit does not save the current thread value again.
	// If the initial value is empty, the replay causes one redundant update with the same value.
	var thread model.AgentConvoThread
	if err := db.Where("id = ?", threadID).First(&thread).Error; err != nil {
		log.Printf("recover run %s: load thread %s: %v", parentID, threadID, err)
	}

	run := &opencodeRun{db: db, cfg: &cfg, threadID: threadID,
		parentID: parentID, procName: procName,
		sessionID: thread.ExternalThreadId,
		skip:      replaySkipper{remaining: int(already)}}
	log.Printf("recover run %s: proc %q status=%s, skipping %d already-persisted rows",
		parentID, procName, proc.Status, already)

	if proc.Status == blaxel.ProcessResponseStatusRunning {
		// The process still runs. Reconnect to it. streamProcessLogs replays from the start and then streams live output.
		// Wait returns when the process exits. If the process exits after Get but before attachment, the stream replays and ends.
		// In both cases, finalizeExit reads the exit code again.
		streamErr, fatal := run.streamAndWait(ctx)
		if fatal != nil {
			return fatal
		}
		if streamErr != nil {
			// A stopped stream after a clean process exit must not cause a false failure.
			// Get the full transcript through GetLogs. Then finalizeExit uses the actual exit code.
			if run.recoverViaReplay(ctx, inst) {
				streamErr = nil
			}
		}
		runOK = run.finalizeExit(ctx, inst, streamErr)
		return nil
	}

	// The process already exited (completed/failed/killed/stopped). Replay the full transcript, and then complete the run with the saved exit code.
	if err := run.replayLogs(ctx, inst); err != nil {
		return err
	}
	runOK = run.finalizeExit(ctx, inst, nil)
	return nil
}
