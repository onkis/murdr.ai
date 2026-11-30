package agentruntime

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"tiga-bot/pkg/keylock"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

var ErrNoActiveRun = errors.New("no active run to stop")

// ErrRunProcessUnknown means a run is still RUNNING but its process name was
// never stored, so StopRun cannot identify a process to kill. New launches
// refuse to start when that write fails, but callers remain conservative for
// legacy rows created before that invariant existed.
//
// It wraps ErrNoActiveRun because StopRun still has nothing it can stop, which
// keeps callers that only ask errors.Is(err, ErrNoActiveRun) behaving as before.
// A caller that must not assume the process is gone -- anything about to free
// the agent for a new run -- has to test for this error first.
var ErrRunProcessUnknown = fmt.Errorf("%w: run process name was never stored", ErrNoActiveRun)

// ErrRunLaunchPending means RunAgentMessage has published the process name
// but Process.New has not returned yet. A missing process is not confirmation
// that the run is stopped in this state: the in-flight launch can still create
// it after the check.
var ErrRunLaunchPending = errors.New("run process launch is still pending")

var killRunProcess = func(ctx context.Context, sandbox, procName string) error {
	bx, err := sandboxClient()
	if err != nil {
		return err
	}
	return bx.KillProcess(ctx, sandbox, procName)
}

// RunLaunchLockKey names the in-process lock (pkg/keylock) held while one
// run's process is being started. Exported so a test in another package can
// hold it to stand in for a launch that has not returned yet.
func RunLaunchLockKey(parentID uuid.UUID) string {
	return "run-launch:" + parentID.String()
}

// acquireRunLaunchLock waits for the launch lock of one run. The process name
// is persisted only while it is held, so any observer that can see the name
// can also discover whether Process.New is still in flight.
//
// It is a lock in this process, not in the database: tiga-bot is one process,
// and a database transaction must never stay open across a sandbox call (it
// would hold the write lock and block every other writer). If the process
// dies the lock goes with it, and RecoverStuckRuns deals with the rows.
func acquireRunLaunchLock(parentID uuid.UUID) (release func()) {
	return keylock.Lock(RunLaunchLockKey(parentID))
}

func tryAcquireRunLaunchLock(parentID uuid.UUID) (release func(), acquired bool) {
	return keylock.TryLock(RunLaunchLockKey(parentID))
}

// KillRunProcess kills the sandbox process recorded against one run message,
// regardless of what status that message now has.
//
// StopRun cannot serve this: it looks for a message still marked running, and a
// run that has already failed has been finalized by then. A caller about to
// free the agent needs to kill the process anyway — the process does not stop
// just because the row says the run is over.
//
// Returns ErrRunLaunchPending while Process.New is unresolved and
// ErrRunProcessUnknown when no process name was recorded. ErrProcessNotFound is
// success only after the launch lock is available: at that point no launcher
// can create the missing process later.
func KillRunProcess(ctx context.Context, db *gorm.DB, parentID uuid.UUID) error {
	release, acquired := tryAcquireRunLaunchLock(parentID)
	if !acquired {
		return ErrRunLaunchPending
	}
	defer release()

	var parent model.AgentMessageLog
	if err := db.WithContext(ctx).Where("id = ?", parentID).First(&parent).Error; err != nil {
		return err
	}
	if parent.RunnerProcName == "" {
		return ErrRunProcessUnknown
	}

	var cfg model.AgentConfig
	if err := db.WithContext(ctx).Where("id = ?", parent.AgentConfigId).First(&cfg).Error; err != nil {
		return err
	}
	if cfg.Settings.SandboxName == "" {
		// No sandbox to hold a process. Nothing can still be running.
		return nil
	}

	if err := killRunProcess(ctx, cfg.Settings.SandboxName, parent.RunnerProcName); err != nil {
		if errors.Is(err, ErrProcessNotFound) {
			return nil
		}
		return err
	}
	return nil
}

// StopRun kills the active process for a thread. Queued prompts are not changed.
func StopRun(ctx context.Context, db *gorm.DB, threadID uuid.UUID) error {
	parent, err := runningParent(ctx, db, threadID)
	if err != nil {
		return err
	}
	return stopParent(ctx, db, threadID, parent)
}

// stopRunIfCurrent stops the thread's run only if parentID is the prompt
// running now, so a caller acting on a specific task (the delegation timeout
// sweep) never stops a different task's run in the same thread.
func stopRunIfCurrent(ctx context.Context, db *gorm.DB, threadID, parentID uuid.UUID) error {
	parent, err := runningParent(ctx, db, threadID)
	if err != nil {
		return err
	}
	if parent.ID != parentID {
		return ErrNoActiveRun
	}
	return stopParent(ctx, db, threadID, parent)
}

func runningParent(ctx context.Context, db *gorm.DB, threadID uuid.UUID) (model.AgentMessageLog, error) {
	var parent model.AgentMessageLog
	err := db.WithContext(ctx).
		Where("agent_convo_thread_id = ?", threadID).
		Where("kind = ?", model.OH_MSG_KIND_USER_PROMPT).
		Where("status = ?", model.OH_MSG_STATUS_RUNNING).
		Order("created_at DESC").
		First(&parent).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return parent, ErrNoActiveRun
	}
	return parent, err
}

func stopParent(ctx context.Context, db *gorm.DB, threadID uuid.UUID, parent model.AgentMessageLog) error {
	// Wait for Process.New to resolve before deciding whether a missing process
	// is already stopped. The launcher holds this lock from before it publishes
	// RunnerProcName until it has either honored a cancellation or established
	// that the process is live. Without this handshake StopRun can return
	// success on ProcessNotFound and the pending launch can create the process
	// afterward.
	defer acquireRunLaunchLock(parent.ID)()

	// The launch or another stop may have completed while this caller waited.
	// Reload under the launch lock before acting on the process name.
	if err := db.WithContext(ctx).Where("id = ?", parent.ID).First(&parent).Error; err != nil {
		return err
	}
	if parent.Status != model.OH_MSG_STATUS_RUNNING {
		return ErrNoActiveRun
	}
	if parent.RunnerProcName == "" {
		return ErrRunProcessUnknown
	}

	var cfg model.AgentConfig
	if err := db.WithContext(ctx).Where("id = ?", parent.AgentConfigId).First(&cfg).Error; err != nil {
		return err
	}
	if cfg.Settings.SandboxName == "" {
		return ErrSessionNotRunning
	}

	if err := killRunProcess(ctx, cfg.Settings.SandboxName, parent.RunnerProcName); err != nil {
		if errors.Is(err, ErrProcessNotFound) {
			log.Printf("stop run %s (proc %q) in thread %s: process already stopped or failed, marking cancelled", parent.ID, parent.RunnerProcName, threadID)
		} else {
			return err
		}
	}
	if err := markRunCancelled(ctx, db, threadID, parent.ID); err != nil {
		return err
	}

	log.Printf("stopped run %s (proc %q) in thread %s", parent.ID, parent.RunnerProcName, threadID)
	return nil
}

func markRunCancelled(ctx context.Context, db *gorm.DB, threadID, parentID uuid.UUID) error {
	now := time.Now()
	res := db.Model(&model.AgentMessageLog{}).
		Where("id = ? AND status = ?", parentID, model.OH_MSG_STATUS_RUNNING).
		Updates(map[string]any{
			"status":       model.OH_MSG_STATUS_CANCELLED,
			"completed_at": now,
		})
	if res.Error != nil {
		return fmt.Errorf("mark run %s cancelled: %w", parentID, res.Error)
	}
	PublishEvent(ctx, threadID, parentID)
	// Report a cancelled delegated task to its lead right away. The thread's
	// own queue is NOT kicked here: the run goroutine's deferred onRunFinished
	// does that once the killed process has fully unwound, as before.
	if res.RowsAffected == 1 {
		completeDelegationFromRun(ctx, db, parentID)
	}
	return nil
}
