package agentruntime

import (
	"context"
	"encoding/json"
	"log"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// KickThreadRunner starts a goroutine that processes a conversation thread's
// queue of PENDING user_prompt rows: delegated tasks and delegation results
// (see runOnePendingPrompt). It processes one row at a time in arrival order.
// Calls from every run-finished hook are safe. The claim query rejects a claim
// while another thread row is RUNNING. Thus, a duplicate runner exits
// immediately. The active runner processes a message that arrives during a run
// in its next loop iteration.
func KickThreadRunner(threadID uuid.UUID) {
	go runThread(threadID)
}

func runThread(threadID uuid.UUID) {
	ctx := context.Background()
	db := database.DB
	for {
		msgID, ok := claimNextPendingPrompt(db, threadID)
		if !ok {
			return
		}
		runOnePendingPrompt(ctx, db, threadID, msgID)
	}
}

// claimNextPendingPrompt atomically changes the thread's oldest PENDING user_prompt row to RUNNING and returns its id.
// One UPDATE prevents two concurrent runners from claiming the same row.
// The NOT EXISTS condition rejects a claim while any user_prompt in the thread is RUNNING.
// This condition includes web-submitted rows, which start as RUNNING. The advisory lock serializes the claims for the thread.
func claimNextPendingPrompt(db *gorm.DB, threadID uuid.UUID) (uuid.UUID, bool) {
	var claimed struct{ ID uuid.UUID }
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", threadID.String()).Error; err != nil {
			return err
		}
		return tx.Raw(`
			UPDATE agent_message_logs SET status = ?, updated_at = now()
			WHERE id = (
				SELECT id FROM agent_message_logs
				WHERE agent_convo_thread_id = ? AND kind = ? AND status = ?
				ORDER BY created_at ASC LIMIT 1
			)
			AND NOT EXISTS (
				SELECT 1 FROM agent_message_logs
				WHERE agent_convo_thread_id = ? AND kind = ? AND status = ?
			)
			RETURNING id`,
			model.OH_MSG_STATUS_RUNNING,
			threadID, model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_PENDING,
			threadID, model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_RUNNING,
		).Scan(&claimed).Error
	})
	if err != nil {
		log.Printf("thread runner: claim next message for thread %s: %v", threadID, err)
		return uuid.Nil, false
	}
	if claimed.ID == uuid.Nil {
		return uuid.Nil, false
	}
	return claimed.ID, true
}

// ThreadRunnerKicker starts a thread's queue runner. Internal callers use
// this indirection (tests replace it so nothing spawns real runs). It's set
// in init because the runner itself reaches it (via failPendingPrompt), which
// a package-level initializer would reject as an initialization cycle.
var ThreadRunnerKicker func(threadID uuid.UUID)

func init() {
	ThreadRunnerKicker = KickThreadRunner
}

// runOpencode is RunOpencodeMessage behind a seam for tests.
var runOpencode = RunOpencodeMessage

// promptMeta is the part of a user_prompt's source_metadata the runner reads.
type promptMeta struct {
	Source string     `json:"source"`
	TaskId *uuid.UUID `json:"delegation_task_id"`
}

func promptSource(meta datatypes.JSON) promptMeta {
	m := promptMeta{}
	if len(meta) > 0 {
		_ = json.Unmarshal(meta, &m)
	}
	return m
}

// runOnePendingPrompt runs one claimed (RUNNING) prompt according to where
// it came from.
func runOnePendingPrompt(ctx context.Context, db *gorm.DB, threadID, msgID uuid.UUID) {
	row := model.AgentMessageLog{}
	if err := db.Where("id = ?", msgID).First(&row).Error; err != nil {
		log.Printf("thread runner: load claimed message %s: %v", msgID, err)
		return
	}
	switch m := promptSource(row.SourceMetadata); m.Source {
	case sourceDelegationTask:
		runDelegationTaskPrompt(ctx, db, row, m)
	default:
		runPlainPendingPrompt(ctx, db, row)
	}
}

// runPlainPendingPrompt runs a system-queued prompt (e.g. a delegation
// result) on the row's own agent, failing it if the sandbox isn't running.
func runPlainPendingPrompt(ctx context.Context, db *gorm.DB, row model.AgentMessageLog) {
	cfg := model.AgentConfig{}
	if err := db.Where("id = ?", row.AgentConfigId).First(&cfg).Error; err != nil {
		failPendingPrompt(ctx, db, row, "This agent no longer exists.")
		return
	}
	if cfg.Status != model.OH_AGENT_STATUS_RUNNING || cfg.Settings.SandboxName == "" {
		failPendingPrompt(ctx, db, row, "This agent isn't running, so the queued message could not run.")
		return
	}
	if err := runOpencode(ctx, db, cfg.ID, row.AgentConvoThreadId, row.ID, row.Content); err != nil {
		log.Printf("thread runner: run message %s: %v", row.ID, err)
	}
}

// failPendingPrompt marks a claimed prompt ERRORED without running it and
// lets the thread's queue move on.
func failPendingPrompt(ctx context.Context, db *gorm.DB, row model.AgentMessageLog, msg string) {
	if err := db.Model(&model.AgentMessageLog{}).
		Where("id = ? AND status = ?", row.ID, model.OH_MSG_STATUS_RUNNING).
		Updates(map[string]any{"status": model.OH_MSG_STATUS_ERRORED, "error_detail": msg, "completed_at": time.Now()}).Error; err != nil {
		log.Printf("thread runner: mark message %s errored: %v", row.ID, err)
	}
	PublishEvent(ctx, row.AgentConvoThreadId, row.ID)
	onRunFinished(ctx, db, row.AgentConvoThreadId, row.ID)
}

// pendingKickMaxAge bounds which queued prompts the startup sweep restarts.
const pendingKickMaxAge = 24 * time.Hour

// KickPendingThreads starts the runner for every thread with a queued
// prompt. Called on startup so prompts queued before a restart don't sit
// until something else kicks their thread.
func KickPendingThreads(db *gorm.DB) {
	var threads []uuid.UUID
	if err := db.Model(&model.AgentMessageLog{}).
		Where("kind = ? AND status = ?", model.OH_MSG_KIND_USER_PROMPT, model.OH_MSG_STATUS_PENDING).
		// Only recent rows: older ones would answer long-dead conversations.
		Where("created_at > ?", time.Now().Add(-pendingKickMaxAge)).
		Distinct().Pluck("agent_convo_thread_id", &threads).Error; err != nil {
		log.Printf("kick pending threads: %v", err)
		return
	}
	for _, id := range threads {
		ThreadRunnerKicker(id)
	}
	if len(threads) > 0 {
		log.Printf("kick pending threads: %d thread(s)", len(threads))
	}
}
