package agentscheduler

import (
	"context"
	"sync"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// These cover two fixes that are only reachable from inside the package:
// admitScheduledRun counting under its mutex, and pageRuns carrying its
// position across a sweep that runs out of time.

func validTestSchedule() model.AgentTaskSchedule {
	return model.AgentTaskSchedule{
		Frequency: model.AgentScheduleFrequencyDaily,
		Interval:  1,
		Timezone:  "UTC",
		StartsAt:  time.Date(2025, 1, 1, 9, 0, 0, 0, time.UTC),
		EndType:   model.AgentScheduleEndNever,
	}
}

func seedRunningRun(t *testing.T, orgID, userID, agentID, taskID uuid.UUID) model.AgentScheduledTaskRun {
	t.Helper()
	started := time.Now().UTC()
	run := model.AgentScheduledTaskRun{
		AgentScheduledTaskId: taskID,
		OrgId:                orgID,
		UserId:               userID,
		AgentConfigId:        agentID,
		Trigger:              model.AgentScheduledTaskRunTriggerScheduled,
		Status:               model.AgentScheduledTaskRunStatusRunning,
		ScheduledFor:         started,
		StartedAt:            &started,
	}
	require.NoError(t, database.DB.Create(&run).Error)
	t.Cleanup(func() {
		database.DB.Unscoped().Delete(&model.AgentScheduledTaskRun{}, "id = ?", run.ID)
	})
	return run
}

// Two workers must not both admit a run when only one slot is left.
//
// The old code counted before taking the mutex, so both could read
// active = cap-1. The first committed its running row and released its
// reservation, and the second then admitted on a count that predated that
// commit — a row invisible to both halves of its check.
//
// The interleaving is forced rather than raced: a query callback holds the
// first COUNT until the second arrives. With the count inside the mutex the
// second cannot start, the barrier times out, and the admissions serialize —
// which is the fix. With the count outside, both proceed and the cap breaks.
func TestAdmitScheduledRunCountsUnderTheLock(t *testing.T) {
	t.Setenv(ScheduledRunLimitEnv, "2")

	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]

	cfg := model.AgentConfig{
		OrgId: org.ID, UserId: user.ID, Name: "cap-agent",
		Status: model.OH_AGENT_STATUS_RUNNING,
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	task := model.AgentScheduledTask{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		Name: "cap task", Prompt: "go", NextRunAt: time.Now().UTC(),
		Schedule: validTestSchedule(),
	}
	require.NoError(t, database.DB.Create(&task).Error)

	// One slot of two already taken.
	seedRunningRun(t, org.ID, user.ID, cfg.ID, task.ID)

	scheduledRunMu.Lock()
	scheduledRunReservations = 0
	scheduledRunMu.Unlock()

	// Force the exact interleaving the bug needs, rather than hoping a race
	// lands:
	//
	//   A counts (cap-1) -> B counts (cap-1) -> A reserves, commits, releases
	//   -> B takes the lock holding a count that predates A's row.
	//
	// Both counts must happen before either worker commits, so the first
	// counter waits inside its after-query callback until the second has
	// counted too. The second then waits for the first to finish, so it
	// reaches the mutex with a count that is now stale.
	//
	// Against the fixed code the second count cannot run at all while the
	// first holds the mutex, so bothCounted never fires, the wait times out,
	// and the two admissions serialize. Every wait is bounded, so the test
	// terminates either way.
	var (
		barrierMu    sync.Mutex
		arrived      int
		bothCounted  = make(chan struct{})
		firstDone    = make(chan struct{})
		countedOnce  sync.Once
		finishedOnce sync.Once
	)
	markBothCounted := func() { countedOnce.Do(func() { close(bothCounted) }) }
	markFirstDone := func() { finishedOnce.Do(func() { close(firstDone) }) }

	tx := database.DB.Session(&gorm.Session{NewDB: true})
	require.NoError(t, tx.Callback().Query().After("gorm:query").
		Register("test:admission_barrier", func(d *gorm.DB) {
			if d.Statement == nil || d.Statement.Table != "agent_scheduled_task_runs" {
				return
			}
			barrierMu.Lock()
			arrived++
			nth := arrived
			barrierMu.Unlock()

			switch nth {
			case 1:
				// Hold the first worker until the second has also counted, so
				// neither commit can be visible to the other's count.
				select {
				case <-bothCounted:
				case <-time.After(750 * time.Millisecond):
				}
			case 2:
				markBothCounted()
				// Let the first worker commit and release before this one
				// reaches the mutex.
				select {
				case <-firstDone:
				case <-time.After(750 * time.Millisecond):
				}
			}
		}))
	t.Cleanup(func() { tx.Callback().Query().Remove("test:admission_barrier") })

	var (
		admitsMu sync.Mutex
		admits   int
	)
	admit := func(first bool) {
		if first {
			defer markFirstDone()
		}
		ok, admitErr := admitScheduledRun(context.Background(), tx)
		if admitErr != nil || !ok {
			return
		}
		admitsMu.Lock()
		admits++
		admitsMu.Unlock()
		// Commit the running row the reservation stood in for, then drop the
		// reservation — the sequence that left the other worker's count stale.
		seedRunningRun(t, org.ID, user.ID, cfg.ID, task.ID)
		releaseScheduledRun()
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); admit(true) }()
	// A short head start only decides which worker counts first; the barrier,
	// not the sleep, enforces the ordering that matters.
	time.Sleep(20 * time.Millisecond)
	go func() { defer wg.Done(); admit(false) }()
	wg.Wait()

	var running int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRun{}).
		Where("status = ? AND agent_config_id = ?",
			model.AgentScheduledTaskRunStatusRunning, cfg.ID).
		Count(&running).Error)

	require.LessOrEqual(t, int(running), 2,
		"admitted past the cap: both workers counted before either reserved")
	require.LessOrEqual(t, admits, 1, "only one slot was free")
}

// A sweep cut short by its deadline must resume past the rows it already
// visited, not restart at the lowest id.
//
// Four unreachable sandboxes are enough to exhaust a sweep (30s per kill
// against a 2m budget). Because those rows stay eligible and ordering is
// id ASC, restarting meant every sweep retried the same prefix and the rows
// behind them were never reached.
func TestPageRunsResumesAfterATimedOutSweep(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]

	cfg := model.AgentConfig{
		OrgId: org.ID, UserId: user.ID, Name: "sweep-agent",
		Status: model.OH_AGENT_STATUS_RUNNING,
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	task := model.AgentScheduledTask{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		Name: "sweep task", Prompt: "go", NextRunAt: time.Now().UTC(),
		Schedule: validTestSchedule(),
	}
	require.NoError(t, database.DB.Create(&task).Error)

	const total = 5
	for range total {
		seedRunningRun(t, org.ID, user.ID, cfg.ID, task.ID)
	}

	scope := func(q *gorm.DB) *gorm.DB {
		return q.Where("status = ? AND agent_config_id = ?",
			model.AgentScheduledTaskRunStatusRunning, cfg.ID)
	}

	var cursor sweepCursor

	// First sweep: cancel after two rows, as a kill budget running out would.
	firstCtx, cancelFirst := context.WithCancel(context.Background())
	var first []uuid.UUID
	err = pageRuns(firstCtx, database.DB, &cursor, scope, func(run *model.AgentScheduledTaskRun) {
		first = append(first, run.ID)
		if len(first) == 2 {
			cancelFirst()
		}
	})
	cancelFirst()
	require.Error(t, err, "a cancelled sweep reports its deadline")
	require.Len(t, first, 2)

	// Second sweep: must continue, not start over.
	var second []uuid.UUID
	require.NoError(t, pageRuns(context.Background(), database.DB, &cursor, scope,
		func(run *model.AgentScheduledTaskRun) {
			second = append(second, run.ID)
		}))

	for _, id := range first {
		require.NotContains(t, second, id,
			"second sweep retried a row the first had already visited")
	}
	require.Len(t, second, total-2, "second sweep should cover the remaining rows")

	// A completed pass rewinds, so a healthy system starts from the top again.
	require.Equal(t, uuid.Nil, cursor.load())
}

// Running out of time on the last row of a full page is the case the deadline
// check inside the loop cannot catch: the loop ends without reaching it, and
// the query for the next page is what fails on the dead context. Returning from
// there used to leave the whole page's progress unrecorded, so -- because those
// rows stay eligible and ordering is id ASC -- every later sweep restarted on
// the same hundred rows and never reached the runs behind them.
func TestPageRunsKeepsProgressWhenTheNextPageQueryFails(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]

	cfg := model.AgentConfig{
		OrgId: org.ID, UserId: user.ID, Name: "last-row-agent",
		Status: model.OH_AGENT_STATUS_RUNNING,
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	task := model.AgentScheduledTask{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		Name: "last-row task", Prompt: "go", NextRunAt: time.Now().UTC(),
		Schedule: validTestSchedule(),
	}
	require.NoError(t, database.DB.Create(&task).Error)

	// A full page, plus rows behind it that only a resumed sweep can reach.
	const total = reconcileBatchSize + 1
	for range total {
		seedRunningRun(t, org.ID, user.ID, cfg.ID, task.ID)
	}

	scope := func(q *gorm.DB) *gorm.DB {
		return q.Where("status = ? AND agent_config_id = ?",
			model.AgentScheduledTaskRunStatusRunning, cfg.ID)
	}

	var cursor sweepCursor

	firstCtx, cancelFirst := context.WithCancel(context.Background())
	defer cancelFirst()
	var first []uuid.UUID
	err = pageRuns(firstCtx, database.DB, &cursor, scope, func(run *model.AgentScheduledTaskRun) {
		first = append(first, run.ID)
		// Out of budget on the final row of the page, as one slow kill too many
		// would be.
		if len(first) == reconcileBatchSize {
			cancelFirst()
		}
	})
	require.Error(t, err, "the next page query reports the expired context")
	require.Len(t, first, reconcileBatchSize)
	require.Equal(t, first[len(first)-1], cursor.load(),
		"the cursor must name the last row the sweep visited")

	// Second sweep: must pick up behind the page the first one finished.
	var second []uuid.UUID
	require.NoError(t, pageRuns(context.Background(), database.DB, &cursor, scope,
		func(run *model.AgentScheduledTaskRun) {
			second = append(second, run.ID)
		}))
	require.Len(t, second, total-reconcileBatchSize)
	for _, id := range first {
		require.NotContains(t, second, id,
			"second sweep revisited a row the first had already handled")
	}
	require.Equal(t, uuid.Nil, cursor.load(), "a completed pass rewinds")
}

// The launch goroutine reads its run, then spends up to killConfirmTimeout
// confirming the sandbox process is gone before it records a failure. A
// watchdog sweep can finalize the same run inside that window, and the
// goroutine then wrote its own status and detail over records that had already
// gone out: the outcome message id is derived from the run id and is created
// with DoNothing on conflict, and the notification may already be delivered, so
// neither can follow the run row. The first finalizer has to win outright.
func TestFinishRunKeepsTheOutcomeOfWhicheverPathFinalizedFirst(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org, user := setup.Org, setup.Users[0]

	cfg := model.AgentConfig{
		OrgId: org.ID, UserId: user.ID, Name: "race-agent",
		Status: model.OH_AGENT_STATUS_RUNNING,
	}
	require.NoError(t, database.DB.Create(&cfg).Error)
	task := model.AgentScheduledTask{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		Name: "race task", Prompt: "go", NextRunAt: time.Now().UTC(),
		Schedule: validTestSchedule(),
	}
	require.NoError(t, database.DB.Create(&task).Error)
	run := seedRunningRun(t, org.ID, user.ID, cfg.ID, task.ID)

	// The turn the agent actually finished, which is what the watchdog reads.
	thread := model.AgentConvoThread{AgentConfigId: cfg.ID, Title: "Scheduled: race task"}
	require.NoError(t, database.DB.Create(&thread).Error)
	parent := model.AgentMessageLog{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_USER,
		Kind: model.OH_MSG_KIND_USER_PROMPT, Content: task.Prompt,
		Status: model.OH_MSG_STATUS_COMPLETED,
	}
	require.NoError(t, database.DB.Create(&parent).Error)
	answer := model.AgentMessageLog{
		OrgId: org.ID, UserId: user.ID, AgentConfigId: cfg.ID,
		AgentConvoThreadId: thread.ID, Role: model.OH_MSG_ROLE_ASSISTANT,
		Kind: model.OH_MSG_KIND_ASSISTANT_TEXT, ParentUserMessageID: &parent.ID,
		Content: "Completed: scanned 12 accounts", Status: model.OH_MSG_STATUS_COMPLETED,
	}
	require.NoError(t, database.DB.Create(&answer).Error)
	require.NoError(t, database.DB.Model(&run).Updates(map[string]any{
		"agent_convo_thread_id": thread.ID,
		"agent_message_log_id":  parent.ID,
		"notification": model.AgentScheduledTaskNotificationConfig{
			Enabled: true, Channel: model.AgentScheduledTaskNotificationChannelEmail, EmailAddress: "owner@example.com",
		},
	}).Error)

	loadRun := func() model.AgentScheduledTaskRun {
		t.Helper()
		var row model.AgentScheduledTaskRun
		require.NoError(t, database.DB.Where("id = ?", run.ID).First(&row).Error)
		return row
	}

	// The goroutine's copy, read while the run was still active.
	stale := loadRun()
	require.False(t, stale.IsTerminal())

	// The watchdog finalizes while the goroutine is still confirming its kill.
	// Start from the top so a sibling test's cursor cannot skip this row.
	reconcileSweepCursor.store(uuid.Nil)
	require.NoError(t, ReconcileRunningRuns(ctx, database.DB))
	won := loadRun()
	require.Equal(t, model.AgentScheduledTaskRunStatusCompleted, won.Status)
	require.NotNil(t, won.CompletedAt)

	// The goroutine resumes and tries to record its own failure.
	require.NoError(t, failRun(ctx, database.DB, &stale, "stream logs: connection reset"))

	after := loadRun()
	require.Equal(t, model.AgentScheduledTaskRunStatusCompleted, after.Status)
	require.Empty(t, after.ErrorDetail)
	require.WithinDuration(t, *won.CompletedAt, *after.CompletedAt, time.Millisecond)
	// The copy that lost must not describe a transition that never happened.
	require.Equal(t, model.AgentScheduledTaskRunStatusRunning, stale.Status)
	require.Nil(t, stale.CompletedAt)

	// One outcome message, still the one the thread was told about.
	var outcomes []model.AgentMessageLog
	require.NoError(t, database.DB.
		Where("agent_scheduled_task_run_id = ?", run.ID).
		Find(&outcomes).Error)
	require.Len(t, outcomes, 1)
	require.Equal(t, "Scheduled task finished successfully.", outcomes[0].Content)
	require.JSONEq(t, `{"status":"completed"}`, string(outcomes[0].Payload))

	// And one notification, for that same outcome.
	var notifications int64
	require.NoError(t, database.DB.Model(&model.AgentScheduledTaskRunNotification{}).
		Where("run_id = ?", run.ID).
		Count(&notifications).Error)
	require.Equal(t, int64(1), notifications)
}
