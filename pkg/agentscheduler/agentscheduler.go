package agentscheduler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	dueBatchSize      = 50
	dueEnqueueTimeout = 30 * time.Second
	// prodMaxInFlightScheduledRuns caps the scheduled runs in flight at once.
	// RunTaskRun no longer blocks a queue worker for the length of a run, so the
	// worker count is no longer that bound. Each in-flight run holds one
	// goroutine and one long-lived sandbox log stream, so the cap has to be
	// explicit. See admitScheduledRun for how it is counted.
	prodMaxInFlightScheduledRuns = 25
	devMaxInFlightScheduledRuns  = 2
	// ScheduledRunLimitEnv overrides both, so a deployment can tune the cap and
	// a test can pin a limit it controls instead of the ambient one.
	ScheduledRunLimitEnv = "AGENT_SCHEDULED_RUN_LIMIT"
	// reconcileInterval is how often the watchdog sweeps. Runs finish on their
	// own schedule, so this only bounds how long a finished run waits for its
	// terminal status and its notification.
	reconcileInterval = 30 * time.Second
	// reconcileSweepTimeout bounds one sweep. Each sweep gets its own budget so
	// a slow one cannot starve the sweeps that follow it.
	reconcileSweepTimeout = 2 * time.Minute
	// killConfirmTimeout bounds one kill attempt made while confirming that a
	// run's sandbox process is gone. SandboxClient.KillProcess retries behind
	// withWorkloadRetry on a five-minute budget bounded only by its context, so
	// without a shorter deadline a single unreachable sandbox would consume a
	// whole sweep and the runs behind it would never be read. An attempt that
	// runs out of time counts as unconfirmed, which holds the agent and leaves
	// the run for the next sweep.
	killConfirmTimeout = 30 * time.Second
	// runFinalizeTimeout bounds the write that ends a run. The escalation path
	// runs it on a context detached from the sweep; see FailOverdueRuns.
	runFinalizeTimeout = 15 * time.Second
	reconcileBatchSize = 100
	// maxScheduledRunDuration is a leak-stopper, not a product limit. A
	// scheduled run passes no process timeout, so without this a wedged
	// opencode process keeps its run in an active status forever and
	// EnqueueDueRuns stops enqueueing every task on that agent. Raise it freely;
	// nothing else depends on the value.
	maxScheduledRunDuration = 12 * time.Hour
	// overdueKillGrace is how long FailOverdueRuns keeps retrying a kill it
	// could not confirm before it frees the agent anyway. Both failure modes are
	// bad and this bounds each: until the kill is confirmed a new run could
	// start beside a process that is still executing, and a sandbox that stays
	// unreachable would otherwise keep its agent blocked forever.
	overdueKillGrace = time.Hour
	// abandonedQueuedRunGrace is how long a run may sit queued without a message
	// before the watchdog checks whether its job is still alive. It only needs
	// to clear the worker's claim latency.
	abandonedQueuedRunGrace        = 15 * time.Minute
	scheduledTaskExecutionContract = `

This is an unattended scheduled-task execution. Your final user-facing message must begin
with exactly one of these prefixes:

Completed: — only when the requested work has actually been carried out and verified.
Needs input: — when you need approval, clarification, credentials, or any other user action.

If an approval or safety rule prevents the work, use Needs input: and explain what is
required. Never report completion merely because your process or tools exited cleanly.`
)

var activeRunStatuses = []string{
	model.AgentScheduledTaskRunStatusQueued,
	model.AgentScheduledTaskRunStatusRunning,
}

// ErrAgentBusy means a different scheduled task is already running on this
// agent. Only one scheduled run executes per agent at a time, so a manual run
// cannot start yet. The HTTP layer maps this to 409 rather than queuing the
// run, because a queued job would claim a worker and spin on queue.ErrTryLater
// until the active run ends, and a scheduled run now has no duration limit.
var ErrAgentBusy = errors.New("another run is already active for this agent")

var (
	scheduledRunMu           sync.Mutex
	scheduledRunReservations int
)

// scheduledRunCap reads the environment at call time, not at package
// initialization, because util.LoadENV populates it in main.
func scheduledRunCap() int {
	if raw := os.Getenv(ScheduledRunLimitEnv); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
		log.Printf("agent scheduler: ignoring invalid %s=%q", ScheduledRunLimitEnv, raw)
	}
	if os.Getenv("RUN_ENV") == "PRODUCTION" {
		return prodMaxInFlightScheduledRuns
	}
	return devMaxInFlightScheduledRuns
}

// admitScheduledRun reports whether one more scheduled run may launch, and
// takes a reservation when it may. The caller must call releaseScheduledRun
// once the run row reaches RUNNING, or on any path that abandons the launch.
//
// The gate counts the scheduled runs already RUNNING in the database rather
// than only the runs this process started. agentruntime.RecoverStuckRuns
// reattaches to every sandbox process that survived a restart without passing
// through here, and those processes outlive the goroutines that stream them: a
// process-local counter resets on restart while the work does not. Counting
// rows instead means recovered runs still occupy the cap they were admitted
// under, so repeated restarts cannot stack 25 recovered plus 25 fresh, then 50
// plus 25, and so on.
//
// The reservation covers only the window between this check and
// createThreadAndPrompt committing status=running, which the count cannot see
// yet.
func admitScheduledRun(ctx context.Context, db *gorm.DB) (bool, error) {
	// The count has to happen under the mutex, not before it.
	//
	// Counting outside meant two workers could each read active = cap-1, and
	// the reservation that was supposed to cover the gap did not: worker A
	// takes a reservation, commits status=running, and releases it. Worker B
	// then enters with its stale count, sees zero reservations, and admits —
	// so the row A just committed is invisible to both halves of B's check.
	// Every racing worker could admit one run over the cap.
	//
	// This serializes admissions behind one COUNT. They happen once per
	// scheduled run against an indexed status column, and the alternative is a
	// cap that does not hold.
	scheduledRunMu.Lock()
	defer scheduledRunMu.Unlock()

	var active int64
	if err := db.WithContext(ctx).Model(&model.AgentScheduledTaskRun{}).
		Where("status = ?", model.AgentScheduledTaskRunStatusRunning).
		Count(&active).Error; err != nil {
		return false, err
	}

	if int(active)+scheduledRunReservations >= scheduledRunCap() {
		return false, nil
	}
	scheduledRunReservations++
	return true, nil
}

// releaseScheduledRun drops one reservation. It floors at zero so a release
// without a matching admission cannot make the gate count backwards.
func releaseScheduledRun() {
	scheduledRunMu.Lock()
	defer scheduledRunMu.Unlock()
	if scheduledRunReservations > 0 {
		scheduledRunReservations--
	}
}

func PushDueScheduledTaskRuns(ctx context.Context) error {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()

	for {
		enqueueCtx, cancel := context.WithTimeout(ctx, dueEnqueueTimeout)
		count, err := EnqueueDueRuns(enqueueCtx, database.DB, time.Now().UTC())
		cancel()
		if err != nil {
			log.Printf("agent scheduler: enqueue due runs after enqueueing %d run(s): %v", count, err)
		} else if count > 0 {
			log.Printf("agent scheduler: enqueued %d scheduled task run(s)", count)
		}

		select {
		case <-ctx.Done():
			log.Println("agent scheduler: stopping due task producer")
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func EnqueueDueRuns(ctx context.Context, db *gorm.DB, now time.Time) (int, error) {
	if db == nil {
		return 0, errors.New("db is nil")
	}
	eligibleDueTasks := func(q *gorm.DB) *gorm.DB {
		return q.
			Where("agent_scheduled_tasks.enabled = ?", true).
			Where("agent_scheduled_tasks.next_run_at > ?", time.Time{}).
			Where("agent_scheduled_tasks.next_run_at <= ?", now)
	}
	enqueued := 0
	for enqueued < dueBatchSize {
		claimed := false
		err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			// Agent is the serialization boundary for the active-run invariant.
			// Lock it before the task, matching EnqueueManualRun. SKIP LOCKED lets
			// another producer or manual request own one agent without preventing
			// this producer from finding due work for a different agent.
			lockedAgent := model.AgentConfig{}
			agentQuery := eligibleDueTasks(tx.Model(&model.AgentConfig{}).
				Select("agent_configs.*").
				Clauses(clause.Locking{
					Strength: "UPDATE",
					Table:    clause.Table{Name: "agent_configs"},
					Options:  "SKIP LOCKED",
				}).
				Joins("JOIN agent_scheduled_tasks ON agent_scheduled_tasks.agent_config_id = agent_configs.id AND agent_scheduled_tasks.deleted_at IS NULL"))
			agentResult := agentQuery.Where(`NOT EXISTS (
					SELECT 1 FROM agent_scheduled_task_runs
					WHERE agent_scheduled_task_runs.agent_config_id = agent_configs.id
					AND agent_scheduled_task_runs.status IN ?
				)`, activeRunStatuses).
				// A disabled owner (no live role in the agent's org) runs
				// nothing; their tasks stay due and resume on reactivation.
				Where(`EXISTS (
					SELECT 1 FROM roles
					WHERE roles.user_id = agent_configs.user_id
					AND roles.org_id = agent_configs.org_id
					AND roles.deleted_at IS NULL
				)`).
				Order("agent_scheduled_tasks.next_run_at ASC").
				Limit(1).
				Find(&lockedAgent)
			if agentResult.Error != nil {
				return agentResult.Error
			}
			if agentResult.RowsAffected == 0 {
				return nil
			}

			// Recheck after acquiring the agent lock. Any manual or scheduled
			// enqueuer for this agent must acquire the same lock before inserting,
			// so this count and the insert below are one serialized decision.
			var agentActive int64
			if err := tx.Model(&model.AgentScheduledTaskRun{}).
				Where("agent_config_id = ?", lockedAgent.ID).
				Where("status IN ?", activeRunStatuses).
				Count(&agentActive).Error; err != nil {
				return err
			}
			if agentActive > 0 {
				return nil
			}

			task := model.AgentScheduledTask{}
			taskQuery := eligibleDueTasks(tx.Model(&model.AgentScheduledTask{}).
				Clauses(clause.Locking{
					Strength: "UPDATE",
					Table:    clause.Table{Name: "agent_scheduled_tasks"},
				}).
				Where("agent_scheduled_tasks.agent_config_id = ?", lockedAgent.ID))
			taskResult := taskQuery.
				Order("agent_scheduled_tasks.next_run_at ASC").
				Limit(1).
				Find(&task)
			if taskResult.Error != nil {
				return taskResult.Error
			}
			if taskResult.RowsAffected == 0 {
				return nil
			}
			claimed = true
			scheduledFor := task.NextRunAt
			run := model.AgentScheduledTaskRun{
				AgentScheduledTaskId: task.ID,
				OrgId:                task.OrgId,
				UserId:               task.UserId,
				AgentConfigId:        task.AgentConfigId,
				Trigger:              model.AgentScheduledTaskRunTriggerScheduled,
				Status:               model.AgentScheduledTaskRunStatusQueued,
				ScheduledFor:         scheduledFor,
				Notification:         task.Notification,
			}
			if err := tx.Create(&run).Error; err != nil {
				return err
			}
			if err := createRunJob(tx, &run); err != nil {
				return err
			}
			occurrenceCount := task.OccurrenceCount + 1
			nextRunAt, err := task.Schedule.NextRunAfter(now, occurrenceCount)
			if err != nil {
				return fmt.Errorf("compute next run for scheduled task %s: %w", task.ID, err)
			}
			updates := map[string]any{
				"occurrence_count": occurrenceCount,
				"updated_at":       now,
				"next_run_at":      nextRunAt,
			}
			if err := tx.Model(&model.AgentScheduledTask{}).
				Where("id = ?", task.ID).
				UpdateColumns(updates).Error; err != nil {
				return err
			}
			return nil
		})
		if err != nil {
			return enqueued, err
		}
		if !claimed {
			break
		}
		enqueued++
	}
	return enqueued, nil
}

func EnqueueManualRun(ctx context.Context, db *gorm.DB, task model.AgentScheduledTask, now time.Time) (*model.AgentScheduledTaskRun, error) {
	if db == nil {
		return nil, errors.New("db is nil")
	}
	run := &model.AgentScheduledTaskRun{}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// Lock the agent before the task. The per-agent check below reads a
		// shared invariant, so locking only the task row would let two manual
		// runs for different tasks on one agent lock different rows, both read
		// no active run, and both enqueue. The second would then sit queued
		// while the backstop in createThreadAndPrompt spun its job on
		// queue.ErrTryLater for the length of the first run, which no longer has
		// a duration limit.
		//
		// Blocking FOR UPDATE rather than SKIP LOCKED: the second request has to
		// wait and then observe the first request's committed run. Agent before
		// task is also the only lock order here, so it cannot deadlock against
		// createThreadAndPrompt or EnqueueDueRuns.
		lockedAgent := model.AgentConfig{}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ? AND org_id = ?", task.AgentConfigId, task.OrgId).
			First(&lockedAgent).Error; err != nil {
			return err
		}

		lockedTask := model.AgentScheduledTask{}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", task.ID).
			First(&lockedTask).Error; err != nil {
			return err
		}

		if err := tx.Where("agent_scheduled_task_id = ? AND status IN ?", lockedTask.ID, activeRunStatuses).
			Order("created_at ASC").
			First(run).Error; err == nil {
			return nil
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}

		// This task has no active run, but another task on the same agent may.
		var agentActive int64
		if err := tx.Model(&model.AgentScheduledTaskRun{}).
			Where("agent_config_id = ? AND status IN ?", lockedTask.AgentConfigId, activeRunStatuses).
			Count(&agentActive).Error; err != nil {
			return err
		}
		if agentActive > 0 {
			return ErrAgentBusy
		}

		*run = model.AgentScheduledTaskRun{
			AgentScheduledTaskId: lockedTask.ID,
			OrgId:                lockedTask.OrgId,
			UserId:               lockedTask.UserId,
			AgentConfigId:        lockedTask.AgentConfigId,
			Trigger:              model.AgentScheduledTaskRunTriggerManual,
			Status:               model.AgentScheduledTaskRunStatusQueued,
			ScheduledFor:         now,
			Notification:         lockedTask.Notification,
		}
		if err := tx.Create(run).Error; err != nil {
			return err
		}
		return createRunJob(tx, run)
	})
	if err != nil {
		return nil, err
	}
	return run, nil
}

func createRunJob(tx *gorm.DB, run *model.AgentScheduledTaskRun) error {
	payload, err := json.Marshal(model.AgentScheduledTaskJob{RunId: run.ID})
	if err != nil {
		return err
	}
	job := model.Job{
		Channel:  queue.AGENT_SCHEDULED_TASK_RUN,
		Data:     payload,
		Status:   queue.PENDING,
		Priority: 0,
		UserId:   run.UserId,
		OrgId:    run.OrgId,
	}
	if err := tx.Create(&job).Error; err != nil {
		return err
	}
	run.JobId = &job.ID
	return tx.Model(run).Update("job_id", job.ID).Error
}

func Worker() {
	duration := 2 * time.Second
	numWorkers := 1
	if os.Getenv("RUN_ENV") == "PRODUCTION" {
		numWorkers = 10
	}
	queue.Worker(queue.AGENT_SCHEDULED_TASK_RUN, duration, numWorkers, func(job *model.Job) error {
		return ProcessJob(context.Background(), database.DB, job)
	})
	queue.Worker(queue.AGENT_SCHEDULED_TASK_NOTIFY, duration, numWorkers, func(job *model.Job) error {
		return ProcessNotificationJob(context.Background(), database.DB, job)
	})
}

func ProcessJob(ctx context.Context, db *gorm.DB, job *model.Job) error {
	if db == nil {
		return errors.New("db is nil")
	}
	if job == nil {
		return errors.New("job is nil")
	}
	payload := model.AgentScheduledTaskJob{}
	if err := json.Unmarshal(job.Data, &payload); err != nil {
		return err
	}
	if payload.RunId == uuid.Nil {
		return errors.New("run_id is required")
	}
	return RunTaskRun(ctx, db, payload.RunId, &job.ID)
}

func RunTaskRun(ctx context.Context, db *gorm.DB, runID uuid.UUID, jobID *uuid.UUID) error {
	run, err := loadRunForUpdate(ctx, db, runID)
	if err != nil {
		return err
	}
	if run.IsTerminal() {
		return nil
	}
	if jobID != nil && run.JobId == nil {
		if err := db.WithContext(ctx).Model(&run).Update("job_id", *jobID).Error; err != nil {
			return err
		}
		run.JobId = jobID
	}
	if run.MessageId != nil {
		// This run already launched, so reconcile once and release the job
		// whether or not it finished. ReconcileRunningRunsInterval owns
		// completion from here. Returning queue.ErrTryLater instead would reset
		// the job to pending with started_at cleared (see queue.StopJob) and a
		// worker would re-claim it roughly every two seconds for the rest of the
		// run, which no longer has a thirty-minute ceiling.
		if _, err := reconcileRunFromMessage(ctx, db, &run); err != nil {
			return err
		}
		return nil
	}

	task, cfg, err := loadTaskAndAgent(ctx, db, run)
	if err != nil {
		return failRun(ctx, db, &run, err.Error())
	}
	if task.DeletedAt.Valid {
		return skipRun(ctx, db, &run, "scheduled task was deleted")
	}
	if run.Trigger == model.AgentScheduledTaskRunTriggerScheduled && !task.Enabled {
		return skipRun(ctx, db, &run, "scheduled task is disabled")
	}
	if cfg.Status != model.OH_AGENT_STATUS_RUNNING || cfg.Settings.SandboxName == "" {
		return failRun(ctx, db, &run, "agent container is not running")
	}

	// Admit before createThreadAndPrompt, so a rejected attempt does not leave
	// an empty "Scheduled: ..." thread in the agent's sidebar.
	admitted, err := admitScheduledRun(ctx, db)
	if err != nil {
		// A transient counting failure must not fail the run outright: a failed
		// job is not retried, and the run would sit queued until
		// FailAbandonedQueuedRuns cleared it.
		log.Printf("agent scheduler: admit run %s: %v", run.ID, err)
		return queue.ErrTryLater
	}
	if !admitted {
		return queue.ErrTryLater
	}
	reserved := true
	defer func() {
		if reserved {
			releaseScheduledRun()
		}
	}()

	threadID, messageID, err := createThreadAndPrompt(ctx, db, task, &run, &cfg)
	if err != nil {
		if errors.Is(err, queue.ErrTryLater) {
			return queue.ErrTryLater
		}
		return failRun(ctx, db, &run, err.Error())
	}
	// createThreadAndPrompt committed status=running, so admitScheduledRun's
	// count now covers this run and the reservation has done its job.
	releaseScheduledRun()
	reserved = false

	agentruntime.PublishEvent(ctx, threadID, messageID)

	prompt := strings.TrimSpace(task.Prompt) + scheduledTaskExecutionContract

	// Stream the run in its own goroutine and let the job finish here.
	// RunOpencodeMessage blocks on the sandbox log stream until opencode exits,
	// and a scheduled run passes no process timeout, so waiting on it would hold
	// a queue worker for as long as the task takes. createThreadAndPrompt has
	// already committed everything needed to finish this run without the job:
	// status=running, the thread id, the message id, and started_at.
	// ReconcileRunningRunsInterval closes the run out, and RecoverStuckRuns
	// reattaches to the sandbox process after a restart via runner_proc_name.
	//
	// WithProcessTimeout(0) removes sandboxd's time limit for the process.
	// FailOverdueRuns is what bounds a run that never ends.
	//
	// context.Background() rather than ctx: this goroutine outlives the job, so
	// it must not inherit a context the caller can cancel. Same reasoning as
	// SubmitOpenHandsMessage in pkg/handlers/openhands.go.
	go func(launched model.AgentScheduledTaskRun, agentID, threadID, messageID uuid.UUID, prompt string) {
		err := agentruntime.RunOpencodeMessage(context.Background(), db,
			agentID, threadID, messageID, prompt,
			agentruntime.WithProcessTimeout(0))
		if err == nil {
			return
		}
		// RunOpencodeMessage can fail before opencode even starts, and its
		// deferred finalizeParent records only a status on the message, not a
		// reason. Record the reason on the run here, or the reconciler has
		// nothing to read it from and falls back to the generic "agent run
		// failed".
		log.Printf("agent scheduler: run %s: %v", launched.ID, err)
		bgCtx := context.Background()
		// Re-read first. ReconcileRunningRuns skips terminal runs because its
		// query filters on status, but finishRun itself does not guard on
		// status, so writing blind here could overwrite a reason the reconciler
		// already recorded.
		current := model.AgentScheduledTaskRun{}
		if lerr := db.WithContext(bgCtx).Where("id = ?", launched.ID).First(&current).Error; lerr != nil {
			log.Printf("agent scheduler: reload run %s: %v", launched.ID, lerr)
			return
		}
		if current.IsTerminal() {
			return
		}

		// Kill the sandbox process before failing the run.
		//
		// RunOpencodeMessage can return an error with opencode still running:
		// it starts the process, then attaches to its log stream, and a failure
		// to attach returns without stopping anything. Scheduled runs pass
		// WithProcessTimeout(0), so sandboxd will not kill it either, and the
		// process outlives the run indefinitely — in a sandbox the next
		// scheduled task will reuse.
		//
		// Marking the run failed is what frees the agent, so it has to come
		// second. If the process cannot be confirmed gone, the run stays
		// running on purpose: the active statuses are the only ones the
		// watchdog sweeps can still act on. Failing the run here would put it
		// beyond every cleanup path there is.
		if !confirmRunProcessStopped(bgCtx, db, &current) {
			log.Printf("agent scheduler: run %s: leaving run running for the watchdog sweeps", launched.ID)
			return
		}

		if ferr := failRun(bgCtx, db, &current, err.Error()); ferr != nil {
			log.Printf("agent scheduler: record failure for run %s: %v", launched.ID, ferr)
		}
	}(run, cfg.ID, threadID, messageID, prompt)

	return nil
}

func loadRunForUpdate(ctx context.Context, db *gorm.DB, runID uuid.UUID) (model.AgentScheduledTaskRun, error) {
	run := model.AgentScheduledTaskRun{}
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		return tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("id = ?", runID).
			First(&run).Error
	})
	return run, err
}

func loadTaskAndAgent(ctx context.Context, db *gorm.DB, run model.AgentScheduledTaskRun) (model.AgentScheduledTask, model.AgentConfig, error) {
	task := model.AgentScheduledTask{}
	if err := db.WithContext(ctx).Unscoped().Where("id = ?", run.AgentScheduledTaskId).First(&task).Error; err != nil {
		return task, model.AgentConfig{}, fmt.Errorf("scheduled task not found: %w", err)
	}
	cfg := model.AgentConfig{}
	if err := db.WithContext(ctx).
		Where("id = ? AND org_id = ?", run.AgentConfigId, run.OrgId).
		First(&cfg).Error; err != nil {
		return task, cfg, fmt.Errorf("agent not found: %w", err)
	}
	return task, cfg, nil
}

func createThreadAndPrompt(ctx context.Context, db *gorm.DB, task model.AgentScheduledTask, run *model.AgentScheduledTaskRun, cfg *model.AgentConfig) (uuid.UUID, uuid.UUID, error) {
	now := time.Now().UTC()
	var thread model.AgentConvoThread
	var msg model.AgentMessageLog
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		lockedAgent := model.AgentConfig{}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE", Options: "SKIP LOCKED"}).
			Where("id = ? AND org_id = ?", task.AgentConfigId, task.OrgId).
			First(&lockedAgent).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return queue.ErrTryLater
			}
			return err
		}
		if lockedAgent.Status != model.OH_AGENT_STATUS_RUNNING || lockedAgent.Settings.SandboxName == "" {
			return errors.New("agent container is not running")
		}
		*cfg = lockedAgent

		var runningCount int64
		if err := tx.Model(&model.AgentScheduledTaskRun{}).
			Where("agent_config_id = ? AND status = ? AND id <> ?", task.AgentConfigId, model.AgentScheduledTaskRunStatusRunning, run.ID).
			Count(&runningCount).Error; err != nil {
			return err
		}
		if runningCount > 0 {
			return queue.ErrTryLater
		}

		// The producer clears NextRunAt when it queues the final occurrence.
		// Disable the schedule only in the transaction that accepts that run;
		// every admission rejection above leaves it enabled for the retry.
		if run.Trigger == model.AgentScheduledTaskRunTriggerScheduled && task.NextRunAt.IsZero() {
			if err := tx.Model(&task).
				Where("org_id = ?", task.OrgId).
				Update("enabled", false).Error; err != nil {
				return err
			}
		}

		thread = model.AgentConvoThread{
			AgentConfigId: task.AgentConfigId,
			Title:         "Scheduled: " + task.Name,
		}
		if err := tx.Create(&thread).Error; err != nil {
			return err
		}
		metadata, err := json.Marshal(map[string]string{
			"source":                  "scheduled_task",
			"agent_scheduled_task_id": task.ID.String(),
			"agent_scheduled_run_id":  run.ID.String(),
			"trigger":                 run.Trigger,
		})
		if err != nil {
			return err
		}
		msg = model.AgentMessageLog{
			OrgId:              task.OrgId,
			UserId:             task.UserId,
			AgentConfigId:      task.AgentConfigId,
			AgentConvoThreadId: thread.ID,
			Role:               model.OH_MSG_ROLE_USER,
			Kind:               model.OH_MSG_KIND_USER_PROMPT,
			Content:            task.Prompt,
			Status:             model.OH_MSG_STATUS_RUNNING,
			RunnerUsed:         "opencode",
			SourceMetadata:     datatypes.JSON(metadata),
		}
		if err := tx.Create(&msg).Error; err != nil {
			return err
		}
		run.ThreadId = &thread.ID
		run.MessageId = &msg.ID
		run.Status = model.AgentScheduledTaskRunStatusRunning
		run.StartedAt = &now
		return tx.Model(run).Updates(map[string]any{
			"agent_convo_thread_id": thread.ID,
			"agent_message_log_id":  msg.ID,
			"status":                model.AgentScheduledTaskRunStatusRunning,
			"started_at":            now,
		}).Error
	})
	return thread.ID, msg.ID, err
}

// ReconcileRunningRunsInterval is the watchdog for scheduled runs. RunTaskRun
// launches a run and returns immediately, so this loop is what gives every run
// a terminal status: it finishes runs whose agent turn ended, ends runs that
// outlived maxScheduledRunDuration, and ends runs whose job died before the run
// ever launched.
//
// Without this loop a run stays in an active status forever, and the per-agent
// guard in EnqueueDueRuns then stops enqueueing every task on that agent, so
// those tasks silently never fire again.
//
// Call it once from cronjobs.IntervalBasedJobProducer.
func ReconcileRunningRunsInterval(ctx context.Context) error {
	ticker := time.NewTicker(reconcileInterval)
	defer ticker.Stop()

	for {
		now := time.Now().UTC()
		// A separate deadline per sweep. Sharing one budget let a slow
		// FailOverdueRuns -- one unreachable sandbox is enough -- exhaust it and
		// leave FailAbandonedQueuedRuns with a dead context every tick, so the
		// abandoned runs it exists to clear were never reached.
		runSweep(ctx, "reconcile running runs", func(c context.Context) error {
			return ReconcileRunningRuns(c, database.DB)
		})
		runSweep(ctx, "fail overdue runs", func(c context.Context) error {
			return FailOverdueRuns(c, database.DB, now)
		})
		runSweep(ctx, "fail abandoned queued runs", func(c context.Context) error {
			return FailAbandonedQueuedRuns(c, database.DB, now)
		})

		select {
		case <-ctx.Done():
			log.Println("agent scheduler: stopping run reconciler")
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

// runSweep gives one sweep its own deadline and logs what it returns. The
// sweeps are sequential, so a tick that overruns reconcileInterval simply
// starts the next one immediately; two sweeps never run at once.
func runSweep(ctx context.Context, name string, fn func(context.Context) error) {
	sweepCtx, cancel := context.WithTimeout(ctx, reconcileSweepTimeout)
	defer cancel()
	if err := fn(sweepCtx); err != nil {
		log.Printf("agent scheduler: %s: %v", name, err)
	}
}

// sweepCursor carries a sweep's position across invocations.
//
// Without it every sweep restarted at the lowest id, and a sweep that ran out
// of time never reached the rows behind the ones that consumed it. One kill is
// allowed 30s against a 2m sweep budget, so four unreachable sandboxes exhaust
// a sweep — and because those rows stay eligible and ordering is id ASC, the
// next sweep retried the same four and stalled in the same place. Runs further
// down the table were never cleaned up at all.
//
// Keyset paging guarantees progress within one completed sweep. This extends
// that guarantee across sweeps that do not complete.
type sweepCursor struct {
	mu sync.Mutex
	id uuid.UUID
}

func (c *sweepCursor) load() uuid.UUID {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.id
}

func (c *sweepCursor) store(id uuid.UUID) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.id = id
}

// Each sweep keeps its own position: they filter on different rows and must not
// advance one another past work they have not done.
var (
	reconcileSweepCursor sweepCursor
	overdueSweepCursor   sweepCursor
	abandonedSweepCursor sweepCursor
)

// pageRuns walks every run matching scope in id order and calls visit on each.
//
// Paging is keyset rather than offset, and the distinction is load-bearing: a
// sweep deliberately leaves some rows in place (a queued run whose job is still
// pending, an overdue run whose kill could not be confirmed) and those rows stay
// in the filter. A bare LIMIT with no ordering could hand back the same skipped
// rows on every pass and never reach the rows behind them, which would leave
// exactly the wedged agents these sweeps exist to clear. Advancing the cursor
// past a skipped row guarantees forward progress.
//
// visit reports no error: one bad row must not abandon the rest of the sweep, so
// each sweep logs its own per-row failures and continues.
func pageRuns(
	ctx context.Context,
	db *gorm.DB,
	cursor *sweepCursor,
	scope func(*gorm.DB) *gorm.DB,
	visit func(*model.AgentScheduledTaskRun),
) error {
	// Resume where the last sweep stopped. A completed pass resets this to nil
	// before returning, so a healthy system always starts from the top.
	lastID := cursor.load()
	for {
		q := scope(db.WithContext(ctx)).Order("id ASC").Limit(reconcileBatchSize)
		if lastID != uuid.Nil {
			q = q.Where("id > ?", lastID)
		}
		var runs []model.AgentScheduledTaskRun
		if err := q.Find(&runs).Error; err != nil {
			// Progress is recorded per visited row below, so a page query that
			// fails on an expired context keeps whatever the sweep got through.
			return err
		}
		if len(runs) == 0 {
			cursor.store(uuid.Nil)
			return nil
		}
		for i := range runs {
			// FailOverdueRuns makes a network call per row, so honour the
			// sweep deadline instead of running past it.
			if err := ctx.Err(); err != nil {
				// Out of time. The cursor already names the last row visited,
				// so the next sweep starts past the rows that consumed this
				// one rather than retrying them forever.
				return err
			}
			visit(&runs[i])
			lastID = runs[i].ID
			// Record progress after every row rather than only on the deadline
			// check above. A sweep can run out of time on the last row of a
			// full page: the inner loop then ends without another check, and
			// the next page query fails on the dead context. Storing only there
			// lost the whole page, and because those rows stay eligible and
			// ordering is id ASC, every later sweep restarted on the same
			// prefix and never reached the runs behind it.
			cursor.store(lastID)
		}
		if len(runs) < reconcileBatchSize {
			cursor.store(uuid.Nil)
			return nil
		}
	}
}

// ReconcileRunningRuns moves every launched run whose agent message reached a
// final status to its own final status.
//
// An errored message is the one case where that is not enough on its own: the
// run is held until its sandbox process is confirmed stopped, so this sweep can
// make one kill attempt per errored run. See reconcileRunFromMessage.
func ReconcileRunningRuns(ctx context.Context, db *gorm.DB) error {
	if db == nil {
		return errors.New("db is nil")
	}
	scope := func(q *gorm.DB) *gorm.DB {
		return q.Where("status IN ? AND agent_message_log_id IS NOT NULL", activeRunStatuses)
	}
	return pageRuns(ctx, db, &reconcileSweepCursor, scope, func(run *model.AgentScheduledTaskRun) {
		if _, err := reconcileRunFromMessage(ctx, db, run); err != nil {
			log.Printf("agent scheduler: reconcile run %s: %v", run.ID, err)
		}
	})
}

// FailOverdueRuns ends a run that has been running longer than
// maxScheduledRunDuration.
//
// It kills the sandbox process before it frees the agent, and leaves the run
// active when it cannot confirm the kill. Freeing the agent first would let
// EnqueueDueRuns start a new run beside an opencode process that is still
// executing: two agents would then share one sandbox, duplicating whatever
// outbound work the task does and rewriting each other's opencode config (see
// prepareSandboxEnv). A run left active is retried on the next sweep and is
// visible in the run list; a duplicated send is neither.
//
// Setting the run terminal only after the kill also keeps
// reconcileRunFromMessage from relabelling the duration message as the generic
// stopped message, since ReconcileRunningRuns only selects runs that are not
// yet terminal.
//
// What the escalation past overdueKillGrace gives up is deliberate and settled,
// not an oversight: once the run is terminal it leaves both watchdog queries and
// the admission count, nothing retries the kill, and a sandbox that becomes
// reachable again may still host that process when the next task launches into
// it. Holding the agent forever on a sandbox that never answers is the worse
// outcome, so this is the accepted risk. Changing it means tracking the
// un-killed process past the end of its run -- quarantining the agent or
// replacing the sandbox -- which is a product decision, not a local fix.
func FailOverdueRuns(ctx context.Context, db *gorm.DB, now time.Time) error {
	if db == nil {
		return errors.New("db is nil")
	}
	scope := func(q *gorm.DB) *gorm.DB {
		return q.Where("status = ?", model.AgentScheduledTaskRunStatusRunning).
			Where("started_at IS NOT NULL AND started_at <= ?", now.Add(-maxScheduledRunDuration))
	}
	return pageRuns(ctx, db, &overdueSweepCursor, scope, func(run *model.AgentScheduledTaskRun) {
		detail := "exceeded the maximum run duration of " + maxScheduledRunDuration.String()
		finalizeCtx := ctx
		if stopped := stopOverdueRun(ctx, db, run); !stopped {
			// Keep retrying while the agent can still be held safely. Past the
			// grace window a stuck kill is treated as unrecoverable, because an
			// agent blocked forever is the worse of the two outcomes.
			if run.StartedAt != nil && now.Sub(*run.StartedAt) < maxScheduledRunDuration+overdueKillGrace {
				return
			}
			detail += ", and its sandbox process could not be confirmed stopped"
			log.Printf("agent scheduler: freeing agent %s after run %s could not be stopped for %s",
				run.AgentConfigId, run.ID, overdueKillGrace)
			// Detach the write from the sweep deadline. A kill that hangs can
			// consume the whole sweep budget, and finalizing on the exhausted
			// context would fail instantly -- which would make the very wedge
			// this escalation exists to break permanent, since the next sweep
			// would hang on the same kill again.
			escalateCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), runFinalizeTimeout)
			defer cancel()
			finalizeCtx = escalateCtx
		}
		if err := finishRun(finalizeCtx, db, run, model.AgentScheduledTaskRunStatusFailed, detail); err != nil {
			log.Printf("agent scheduler: fail overdue run %s: %v", run.ID, err)
		}
	})
}

// stopOverdueRun reports whether this run's sandbox process is confirmed gone.
//
// A run with no thread never started a process, and ErrSessionNotRunning means
// the whole sandbox is gone. Those count as confirmed. Everything else leaves a
// process possibly still executing, so the caller must keep holding the agent.
//
// Two errors are not the confirmation they look like, and both are tested
// before the success cases:
//
// ErrRunProcessUnknown means the run is still RUNNING with no process name
// recorded, so a live process may exist that nothing can identify or kill. It
// wraps ErrNoActiveRun, so it has to be matched first.
//
// ErrNoActiveRun means StopRun found no message marked RUNNING, so it selected
// nothing and killed nothing. A finalized message is not evidence the process
// stopped (see confirmRunProcessStopped), so fall through to the process this
// run actually recorded rather than assuming there is none.
func stopOverdueRun(ctx context.Context, db *gorm.DB, run *model.AgentScheduledTaskRun) bool {
	if run.ThreadId == nil {
		return true
	}
	// KillProcess retries for up to five minutes, bounded only by its context.
	killCtx, cancel := context.WithTimeout(ctx, killConfirmTimeout)
	defer cancel()

	err := agentruntime.StopRun(killCtx, db, *run.ThreadId)
	switch {
	case errors.Is(err, agentruntime.ErrRunProcessUnknown):
		log.Printf("agent scheduler: overdue run %s (thread %s) has no stored process name; cannot confirm it stopped",
			run.ID, *run.ThreadId)
		return false
	case errors.Is(err, agentruntime.ErrNoActiveRun):
		return confirmRunProcessStopped(ctx, db, run)
	case err == nil, errors.Is(err, agentruntime.ErrSessionNotRunning):
		return true
	default:
		log.Printf("agent scheduler: stop overdue run %s (thread %s): %v", run.ID, *run.ThreadId, err)
		return false
	}
}

// confirmRunProcessStopped reports whether the sandbox process recorded against
// this run is confirmed gone.
//
// Every caller is about to finalize the run, and finalizing is what frees the
// agent: EnqueueDueRuns and createThreadAndPrompt both gate on an active run
// row, so the moment the row is terminal the next scheduled task launches into
// the same sandbox. Starting one beside an opencode process that is still
// executing duplicates whatever outbound work the task does and rewrites the
// config the live process is reading (see prepareSandboxEnv). A scheduled run
// passes WithProcessTimeout(0), so sandboxd will not end that process either --
// an unconfirmed kill has to leave the run active.
//
// It kills through the process recorded on this run's own message rather than
// through StopRun, which selects the newest message still marked RUNNING. A run
// reaching here has usually had its message finalized already --
// RunOpencodeMessage's deferred finalizeParent marks it ERRORED on every error
// path, including the ones that return with opencode still running -- so StopRun
// would report ErrNoActiveRun and kill nothing.
func confirmRunProcessStopped(ctx context.Context, db *gorm.DB, run *model.AgentScheduledTaskRun) bool {
	if run.MessageId == nil {
		// No message means createThreadAndPrompt never committed, so this run
		// never started a process.
		return true
	}
	// KillProcess retries for up to five minutes, bounded only by its context.
	killCtx, cancel := context.WithTimeout(ctx, killConfirmTimeout)
	defer cancel()

	switch err := agentruntime.KillRunProcess(killCtx, db, *run.MessageId); {
	case err == nil:
		// Killed, already exited, or the agent holds no sandbox at all.
		return true
	case errors.Is(err, agentruntime.ErrRunLaunchPending):
		// Process.New still owns this name. A not-found response cannot prove
		// anything until the launcher returns and releases its advisory lock.
		return false
	case errors.Is(err, agentruntime.ErrRunProcessUnknown):
		// The process name is stored before the process starts, so an empty
		// name means opencode never started. Nothing to leak.
		return true
	case errors.Is(err, agentruntime.ErrSandboxNotFound),
		errors.Is(err, agentruntime.ErrSessionNotRunning):
		// The sandbox is gone and took any process it held with it.
		return true
	default:
		log.Printf("agent scheduler: run %s: could not confirm its sandbox process stopped: %v", run.ID, err)
		return false
	}
}

// FailAbandonedQueuedRuns ends a run that never launched because its job died.
// A worker that returns an error marks the job failed with no retry, and a job
// lost to a crash is failed outright once it falls outside the revive window
// (see queue.StopJob and queue.ReviveInterruptedJobs). Either way the run row
// stays queued, and a queued run blocks its task and its agent just as a
// running one does.
func FailAbandonedQueuedRuns(ctx context.Context, db *gorm.DB, now time.Time) error {
	if db == nil {
		return errors.New("db is nil")
	}
	scope := func(q *gorm.DB) *gorm.DB {
		return q.Where("status = ?", model.AgentScheduledTaskRunStatusQueued).
			Where("agent_message_log_id IS NULL").
			Where("created_at <= ?", now.Add(-abandonedQueuedRunGrace))
	}
	return pageRuns(ctx, db, &abandonedSweepCursor, scope, func(run *model.AgentScheduledTaskRun) {
		live, err := hasPendingJob(ctx, db, run)
		if err != nil {
			log.Printf("agent scheduler: check job for queued run %s: %v", run.ID, err)
			return
		}
		// A run still waiting on a claimable job has not been abandoned. It
		// stays in the filter, which is why pageRuns cannot use an offset.
		if live {
			return
		}
		if err := finishRun(ctx, db, run, model.AgentScheduledTaskRunStatusFailed,
			"run never started because its job is no longer pending"); err != nil {
			log.Printf("agent scheduler: fail abandoned queued run %s: %v", run.ID, err)
		}
	})
}

// hasPendingJob reports whether this run still has a job that a worker can
// claim or is already working. queue.StartJob leaves an in-flight job pending
// and only stamps started_at, so pending covers both waiting and running.
func hasPendingJob(ctx context.Context, db *gorm.DB, run *model.AgentScheduledTaskRun) (bool, error) {
	if run.JobId == nil {
		return false, nil
	}
	job := model.Job{}
	err := db.WithContext(ctx).Select("status").Where("id = ?", *run.JobId).First(&job).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return job.Status == queue.PENDING, nil
}

func reconcileRunFromMessage(ctx context.Context, db *gorm.DB, run *model.AgentScheduledTaskRun) (bool, error) {
	if run.MessageId == nil {
		return false, nil
	}
	msg := model.AgentMessageLog{}
	if err := db.WithContext(ctx).
		Where("id = ?", *run.MessageId).
		Where("org_id = ?", run.OrgId).
		First(&msg).Error; err != nil {
		return false, err
	}
	switch msg.Status {
	case model.OH_MSG_STATUS_COMPLETED:
		status, detail, err := scheduledTaskOutcomeFromTranscript(ctx, db, *run)
		if err != nil {
			return false, err
		}
		return true, finishRun(ctx, db, run, status, detail)
	case model.OH_MSG_STATUS_CANCELLED:
		// Someone stopped this run: StopRun kills the sandbox process and marks
		// the message cancelled, and finalizeExit routes a killed process the
		// same way. Report that plainly instead of falling through to the
		// generic "agent run failed" below, which told a user nothing. When
		// FailOverdueRuns is the one that killed the process, it has already set
		// this run terminal with its own detail, so reconcile never reaches here.
		//
		// CANCELLED is not proof the process is gone either. StopRun writes it
		// on ErrProcessNotFound, which is also the answer a stop gets when it
		// lands in the window before Process.New has created the process. The
		// launch kills what it started in that case (see honorStopDuringLaunch),
		// and this is the backstop for a launch-side kill that failed.
		if !confirmRunProcessStopped(ctx, db, run) {
			return false, nil
		}
		detail := msg.ErrorDetail
		if detail == "" {
			detail = "run was stopped"
		}
		return true, finishRun(ctx, db, run, model.AgentScheduledTaskRunStatusFailed, detail)
	case model.OH_MSG_STATUS_ERRORED:
		// An ERRORED message is not evidence that opencode stopped:
		// RunOpencodeMessage's deferred finalizeParent writes that status on
		// every error path, and a failure to attach to the log stream happens
		// after the process has started and returns without stopping it.
		// Finalizing on the message alone would free the agent beside a live
		// process that has no timeout, and would also drop the run out of
		// FailOverdueRuns' reach, which only looks at running rows. Leaving it
		// active is the recoverable state: this sweep retries every tick, and
		// FailOverdueRuns escalates if the kill never confirms.
		if !confirmRunProcessStopped(ctx, db, run) {
			return false, nil
		}
		detail := msg.ErrorDetail
		if detail == "" {
			childError := model.AgentMessageLog{}
			if err := db.WithContext(ctx).
				Where("parent_user_message_id = ?", msg.ID).
				Where("org_id = ?", run.OrgId).
				Where("status = ? AND error_detail <> ''", model.OH_MSG_STATUS_ERRORED).
				Order("created_at DESC").
				First(&childError).Error; err == nil {
				detail = childError.ErrorDetail
			} else if !errors.Is(err, gorm.ErrRecordNotFound) {
				return false, err
			}
		}
		if detail == "" {
			detail = "agent run failed"
		}
		return true, finishRun(ctx, db, run, model.AgentScheduledTaskRunStatusFailed, detail)
	default:
		return false, nil
	}
}

func scheduledTaskOutcomeFromTranscript(ctx context.Context, db *gorm.DB, run model.AgentScheduledTaskRun) (string, string, error) {
	if run.MessageId == nil {
		return model.AgentScheduledTaskRunStatusNeedsInput, "agent did not report a verifiable outcome", nil
	}
	lastAnswer := model.AgentMessageLog{}
	err := db.WithContext(ctx).
		Where("org_id = ?", run.OrgId).
		Where("agent_config_id = ?", run.AgentConfigId).
		Where("parent_user_message_id = ?", *run.MessageId).
		Where("kind = ?", model.OH_MSG_KIND_ASSISTANT_TEXT).
		Where("COALESCE((payload ->> 'subagent')::boolean, false) = ?", false).
		Order("created_at DESC, id DESC").
		First(&lastAnswer).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.AgentScheduledTaskRunStatusNeedsInput, "agent did not report a verifiable outcome", nil
	}
	if err != nil {
		return "", "", err
	}

	answer := strings.TrimSpace(lastAnswer.Content)
	lower := strings.ToLower(answer)
	switch {
	case strings.HasPrefix(lower, "completed:"):
		return model.AgentScheduledTaskRunStatusCompleted, "", nil
	case strings.HasPrefix(lower, "needs input:"):
		return model.AgentScheduledTaskRunStatusNeedsInput, "agent requires user input", nil
	default:
		return model.AgentScheduledTaskRunStatusNeedsInput, "agent did not report a verifiable completed outcome", nil
	}
}

func skipRun(ctx context.Context, db *gorm.DB, run *model.AgentScheduledTaskRun, detail string) error {
	return finishRun(ctx, db, run, model.AgentScheduledTaskRunStatusSkipped, detail)
}

func failRun(ctx context.Context, db *gorm.DB, run *model.AgentScheduledTaskRun, detail string) error {
	return finishRun(ctx, db, run, model.AgentScheduledTaskRunStatusFailed, detail)
}

// finishRun moves a run to a terminal status and records everything that hangs
// off that transition: the outcome message in its thread and the notification
// job.
//
// The status write is conditional on the run still being active, and it gates
// the rest of the transaction. Several parties can finalize the same run and
// they are not serialized against each other: the launch goroutine reads the
// run, spends up to killConfirmTimeout confirming the process is gone, and only
// then writes, while ReconcileRunningRuns and FailOverdueRuns can finish it in
// that window. The loser must not rewrite the winner's status, detail or
// completed_at, because the records that already went out cannot follow it --
// the outcome message id is derived from the run id (see
// scheduledTaskOutcomeMessage) and is created with DoNothing on conflict, and
// the notification may already have been delivered. An unconditional update
// left the run row disagreeing with both.
//
// Losing the race is not an error: the run is terminal, which is all any caller
// wanted. RunTaskRun hands its error straight to the queue, where it would mark
// an otherwise healthy job failed.
func finishRun(ctx context.Context, db *gorm.DB, run *model.AgentScheduledTaskRun, status, detail string) error {
	now := time.Now().UTC()
	startedAt := run.StartedAt
	if startedAt == nil && status != model.AgentScheduledTaskRunStatusQueued {
		startedAt = &now
	}
	var outcomeEvent *model.AgentMessageLog
	finalized := false
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		updates := map[string]any{
			"status":       status,
			"completed_at": now,
			"error_detail": detail,
		}
		if startedAt != nil {
			updates["started_at"] = *startedAt
		}
		// Update through a copy. GORM writes a map update's values back onto
		// the model it is handed, whether or not any row matched, so updating
		// through run itself would leave a caller that lost the race holding a
		// struct that claims a transition the database refused. The copy also
		// keeps BeforeSave's Validate on a fully populated row.
		target := *run
		res := tx.Model(&target).
			Where("org_id = ? AND status IN ?", run.OrgId, activeRunStatuses).
			Updates(updates)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			// Already terminal. Leave the recorded outcome, and its message and
			// notification, exactly as the first finalizer wrote them.
			return nil
		}
		finalized = true
		if run.ThreadId != nil && run.MessageId != nil {
			outcome := scheduledTaskOutcomeMessage(*run, status, now)
			result := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&outcome)
			if result.Error != nil {
				return result.Error
			}
			if result.RowsAffected > 0 {
				outcomeEvent = &outcome
			}
		}
		if run.Notification.Enabled {
			n := model.AgentScheduledTaskRunNotification{RunId: run.ID, OrgId: run.OrgId, UserId: run.UserId, Channel: run.Notification.Channel, Status: model.AgentScheduledTaskNotificationStatusPending}
			if err := tx.Where("run_id = ?", run.ID).FirstOrCreate(&n).Error; err != nil {
				return err
			}
			if n.Status == model.AgentScheduledTaskNotificationStatusPending {
				payload, err := json.Marshal(model.AgentScheduledTaskNotificationJob{NotificationId: n.ID, RunId: run.ID})
				if err != nil {
					return err
				}
				var count int64
				if err := tx.Model(&model.Job{}).Where("channel = ? AND data = ?", queue.AGENT_SCHEDULED_TASK_NOTIFY, payload).Count(&count).Error; err != nil {
					return err
				}
				if count == 0 {
					if err := tx.Create(&model.Job{Channel: queue.AGENT_SCHEDULED_TASK_NOTIFY, Data: payload, Status: queue.PENDING, UserId: run.UserId, OrgId: run.OrgId}).Error; err != nil {
						return err
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !finalized {
		log.Printf("agent scheduler: run %s was finalized by another path; keeping the recorded outcome", run.ID)
		return nil
	}
	// Mirror the committed row onto the caller's copy only now that the
	// transition is the one that landed.
	run.StartedAt = startedAt
	run.Status = status
	run.CompletedAt = &now
	run.ErrorDetail = detail
	if outcomeEvent != nil {
		agentruntime.PublishEvent(ctx, outcomeEvent.AgentConvoThreadId, outcomeEvent.ID)
	}
	return nil
}

func scheduledTaskOutcomeMessage(run model.AgentScheduledTaskRun, status string, now time.Time) model.AgentMessageLog {
	content := "Scheduled task finished."
	switch status {
	case model.AgentScheduledTaskRunStatusCompleted:
		content = "Scheduled task finished successfully."
	case model.AgentScheduledTaskRunStatusNeedsInput:
		content = "Scheduled task needs your input."
	case model.AgentScheduledTaskRunStatusFailed:
		content = "Scheduled task finished with an error."
	case model.AgentScheduledTaskRunStatusSkipped:
		content = "Scheduled task was skipped."
	}
	payload, _ := json.Marshal(map[string]string{"status": status})
	metadata, _ := json.Marshal(map[string]string{
		"source":                 "scheduled_task_outcome",
		"agent_scheduled_run_id": run.ID.String(),
	})
	runID := run.ID
	return model.AgentMessageLog{
		ID:                      uuid.NewSHA1(uuid.NameSpaceOID, []byte("agent-scheduled-task-outcome:"+run.ID.String())),
		OrgId:                   run.OrgId,
		UserId:                  run.UserId,
		AgentConfigId:           run.AgentConfigId,
		AgentConvoThreadId:      *run.ThreadId,
		Role:                    model.OH_MSG_ROLE_ASSISTANT,
		Kind:                    model.OH_MSG_KIND_SCHEDULED_TASK_OUTCOME,
		ParentUserMessageID:     run.MessageId,
		AgentScheduledTaskRunId: &runID,
		Content:                 content,
		Status:                  model.OH_MSG_STATUS_COMPLETED,
		RunnerUsed:              "scheduler",
		Payload:                 datatypes.JSON(payload),
		SourceMetadata:          datatypes.JSON(metadata),
		CompletedAt:             &now,
	}
}
