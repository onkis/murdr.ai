package agentruntime

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type stopFixture struct {
	threadID uuid.UUID
	parentID uuid.UUID
}

func newStopFixture(t *testing.T, procName string) stopFixture {
	t.Helper()
	cfg := model.AgentConfig{
		OrgId:  uuid.New(),
		UserId: uuid.New(),
		Name:   "stop-test",
		Status: model.OH_AGENT_STATUS_RUNNING,
		Settings: model.AgentSettings{
			SandboxName: "sandbox-" + uuid.NewString()[:8],
		},
	}
	require.NoError(t, database.DB.Create(&cfg).Error)

	threadID := uuid.New()
	parent := model.AgentMessageLog{
		OrgId:              cfg.OrgId,
		UserId:             cfg.UserId,
		AgentConfigId:      cfg.ID,
		AgentConvoThreadId: threadID,
		Role:               model.OH_MSG_ROLE_USER,
		Kind:               model.OH_MSG_KIND_USER_PROMPT,
		Content:            "work",
		Status:             model.OH_MSG_STATUS_RUNNING,
		RunnerProcName:     procName,
	}
	require.NoError(t, database.DB.Create(&parent).Error)
	return stopFixture{threadID: threadID, parentID: parent.ID}
}

func stubStopKill(t *testing.T, killErr error) *int {
	t.Helper()
	calls := new(int)
	original := killRunProcess
	killRunProcess = func(context.Context, string, string) error {
		*calls++
		return killErr
	}
	t.Cleanup(func() { killRunProcess = original })
	return calls
}

func loadStopRow(t *testing.T, id uuid.UUID) model.AgentMessageLog {
	t.Helper()
	var row model.AgentMessageLog
	require.NoError(t, database.DB.Where("id = ?", id).First(&row).Error)
	return row
}

func TestStopRunKillsCurrentRunAndLeavesQueue(t *testing.T) {
	f := newStopFixture(t, "scratch-opencode-deadbeef")
	parent := loadStopRow(t, f.parentID)
	queued := model.AgentMessageLog{
		OrgId:              parent.OrgId,
		UserId:             parent.UserId,
		AgentConfigId:      parent.AgentConfigId,
		AgentConvoThreadId: f.threadID,
		Role:               model.OH_MSG_ROLE_USER,
		Kind:               model.OH_MSG_KIND_USER_PROMPT,
		Content:            "next",
		Status:             model.OH_MSG_STATUS_PENDING,
	}
	require.NoError(t, database.DB.Create(&queued).Error)
	calls := stubStopKill(t, nil)

	require.NoError(t, StopRun(context.Background(), database.DB, f.threadID))

	require.Equal(t, 1, *calls)
	stopped := loadStopRow(t, f.parentID)
	require.Equal(t, model.OH_MSG_STATUS_CANCELLED, stopped.Status)
	require.NotNil(t, stopped.CompletedAt)
	require.Equal(t, model.OH_MSG_STATUS_PENDING, loadStopRow(t, queued.ID).Status)
}

func TestStopRunRequiresStartedProcess(t *testing.T) {
	f := newStopFixture(t, "")
	calls := stubStopKill(t, nil)

	err := StopRun(context.Background(), database.DB, f.threadID)

	require.ErrorIs(t, err, ErrNoActiveRun)
	require.ErrorIs(t, err, ErrRunProcessUnknown, "callers that free the agent must see the process as unknown, not gone")
	require.Zero(t, *calls)
	require.Equal(t, model.OH_MSG_STATUS_RUNNING, loadStopRow(t, f.parentID).Status)
}

func TestStopRunLeavesRunActiveWhenKillFails(t *testing.T) {
	f := newStopFixture(t, "scratch-opencode-failed")
	killErr := errors.New("kill failed")
	stubStopKill(t, killErr)

	err := StopRun(context.Background(), database.DB, f.threadID)

	require.ErrorIs(t, err, killErr)
	require.Equal(t, model.OH_MSG_STATUS_RUNNING, loadStopRow(t, f.parentID).Status)
}

func TestStopRunReconcilesWhenProcessAlreadyGone(t *testing.T) {
	f := newStopFixture(t, "scratch-opencode-gone")
	stubStopKill(t, ErrProcessNotFound)

	err := StopRun(context.Background(), database.DB, f.threadID)

	require.NoError(t, err)
	stopped := loadStopRow(t, f.parentID)
	require.Equal(t, model.OH_MSG_STATUS_CANCELLED, stopped.Status)
	require.NotNil(t, stopped.CompletedAt)
}

func TestFinalizeParentPreservesCancelledStatus(t *testing.T) {
	f := newStopFixture(t, "scratch-opencode-stopped")
	require.NoError(t, markRunCancelled(context.Background(), database.DB, f.threadID, f.parentID))

	finalizeParent(context.Background(), database.DB, f.threadID, f.parentID, false)

	require.Equal(t, model.OH_MSG_STATUS_CANCELLED, loadStopRow(t, f.parentID).Status)
}

// A stop that lands between the runner_proc_name write and Process.New is
// answered on a process that does not exist yet: sandboxd reports
// ErrProcessNotFound, StopRun reads that as already stopped, and the message
// goes CANCELLED. Then the process appears. The launch is the only party that
// knows it exists, so it has to kill it -- otherwise it runs with no timeout
// inside the sandbox the next scheduled task reuses, while the scheduler
// finalizes the run off the CANCELLED message.
//
// The sequence is driven through the real StopRun rather than by setting the
// status directly. Pausing inside Process.New itself is not reachable from a
// test: the SDK call has no seam, which is why the launch-side decision lives
// in honorStopDuringLaunch.
func TestHonorStopDuringLaunchKillsAProcessStartedWhileStopping(t *testing.T) {
	const procName = "scratch-opencode-racing"
	f := newStopFixture(t, procName)

	// The stop arrives while the process is still being created.
	stubStopKill(t, ErrProcessNotFound)
	require.NoError(t, StopRun(context.Background(), database.DB, f.threadID))
	require.Equal(t, model.OH_MSG_STATUS_CANCELLED, loadStopRow(t, f.parentID).Status)

	// Process.New returns now, so the process the stop could not find is live.
	var killed []string
	original := killRunProcess
	killRunProcess = func(_ context.Context, _, proc string) error {
		killed = append(killed, proc)
		return nil
	}
	t.Cleanup(func() { killRunProcess = original })

	abandon, err := honorStopDuringLaunch(context.Background(), database.DB, f.parentID, "sandbox-racing", procName)

	require.NoError(t, err)
	require.True(t, abandon, "a stopped run must not go on to stream")
	require.Equal(t, []string{procName}, killed)
	// The stop stays reported as a stop.
	require.Equal(t, model.OH_MSG_STATUS_CANCELLED, loadStopRow(t, f.parentID).Status)
}

// The check runs on every launch, so a run nobody stopped must reach its stream
// untouched.
func TestHonorStopDuringLaunchLeavesARunningLaunchAlone(t *testing.T) {
	const procName = "scratch-opencode-healthy"
	f := newStopFixture(t, procName)
	calls := stubStopKill(t, nil)

	abandon, err := honorStopDuringLaunch(context.Background(), database.DB, f.parentID, "sandbox-healthy", procName)

	require.NoError(t, err)
	require.False(t, abandon)
	require.Zero(t, *calls)
	require.Equal(t, model.OH_MSG_STATUS_RUNNING, loadStopRow(t, f.parentID).Status)
}

// A kill that fails has to surface: the caller turns it into a failed run,
// which is what keeps the scheduler holding the agent until the process is
// confirmed gone. Reporting success here would free the agent beside it.
func TestHonorStopDuringLaunchReportsAFailedKill(t *testing.T) {
	const procName = "scratch-opencode-unkillable"
	f := newStopFixture(t, procName)
	require.NoError(t, markRunCancelled(context.Background(), database.DB, f.threadID, f.parentID))
	killErr := errors.New("sandbox unreachable")
	stubStopKill(t, killErr)

	abandon, err := honorStopDuringLaunch(context.Background(), database.DB, f.parentID, "sandbox-unkillable", procName)

	require.ErrorIs(t, err, killErr)
	require.True(t, abandon)
}

// An already-gone process is the normal case for a stop that was answered after
// Process.New: StopRun killed it, so the launch has nothing left to do and must
// not report a failure.
func TestHonorStopDuringLaunchTreatsAMissingProcessAsDone(t *testing.T) {
	const procName = "scratch-opencode-already-killed"
	f := newStopFixture(t, procName)
	require.NoError(t, markRunCancelled(context.Background(), database.DB, f.threadID, f.parentID))
	stubStopKill(t, ErrProcessNotFound)

	abandon, err := honorStopDuringLaunch(context.Background(), database.DB, f.parentID, "sandbox-already-killed", procName)

	require.NoError(t, err)
	require.True(t, abandon)
}

// A missing process is not a confirmed stop while Process.New is still in
// flight. The launch lock keeps both StopRun and reconciliation from reporting
// success until the process exists and one of them has killed it.
func TestLaunchProcessKeepsStopUnconfirmedUntilCleanup(t *testing.T) {
	const procName = "scratch-opencode-paused"
	f := newStopFixture(t, "")
	launchEntered := make(chan struct{})
	continueLaunch := make(chan struct{})
	var continueOnce sync.Once
	continueProcessLaunch := func() { continueOnce.Do(func() { close(continueLaunch) }) }
	t.Cleanup(continueProcessLaunch)

	var processExists atomic.Bool
	var killCalls atomic.Int32
	originalKill := killRunProcess
	killRunProcess = func(context.Context, string, string) error {
		killCalls.Add(1)
		if processExists.CompareAndSwap(true, false) {
			return nil
		}
		return ErrProcessNotFound
	}
	t.Cleanup(func() { killRunProcess = originalKill })

	type launchResult struct {
		abandon bool
		err     error
	}
	result := make(chan launchResult, 1)
	go func() {
		abandon, err := launchOpencodeProcess(context.Background(), database.DB,
			f.parentID, "sandbox-paused", procName, func() error {
				close(launchEntered)
				<-continueLaunch
				processExists.Store(true)
				return nil
			})
		result <- launchResult{abandon: abandon, err: err}
	}()

	select {
	case <-launchEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("process launch did not reach the pause")
	}
	launching := loadStopRow(t, f.parentID)
	require.Equal(t, procName, launching.RunnerProcName)

	stopDone := make(chan error, 1)
	go func() { stopDone <- StopRun(context.Background(), database.DB, f.threadID) }()
	select {
	case err := <-stopDone:
		t.Fatalf("stop returned before process creation completed: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	// This is the confirmation call used by scheduled-run reconciliation. It
	// must not make its own process check while the launch closure can still
	// create that process.
	err := KillRunProcess(context.Background(), database.DB, f.parentID)
	require.ErrorIs(t, err, ErrRunLaunchPending)
	require.Zero(t, killCalls.Load(), "neither stop path may race the pending launch")

	continueProcessLaunch()
	select {
	case got := <-result:
		require.NoError(t, got.err)
		require.False(t, got.abandon)
	case <-time.After(2 * time.Second):
		t.Fatal("process launch did not finish")
	}
	select {
	case err := <-stopDone:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not finish after process creation completed")
	}
	require.False(t, processExists.Load())
	require.Equal(t, model.OH_MSG_STATUS_CANCELLED, loadStopRow(t, f.parentID).Status)
	require.Equal(t, int32(1), killCalls.Load(), "stop must clean up the created process before returning")

	// Once launch and cleanup are acknowledged, ProcessNotFound is conclusive.
	require.NoError(t, KillRunProcess(context.Background(), database.DB, f.parentID))
}

// pausedLaunch starts launchOpencodeProcess in a goroutine and holds it inside
// start, with the launch lock held, until release is called.
type pausedLaunch struct {
	release func()
	result  chan launchOutcome
}

type launchOutcome struct {
	abandon bool
	err     error
}

func startPausedLaunch(t *testing.T, parentID uuid.UUID, procName string) pausedLaunch {
	t.Helper()
	entered := make(chan struct{})
	cont := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(cont) }) }
	t.Cleanup(release)

	result := make(chan launchOutcome, 1)
	go func() {
		abandon, err := launchOpencodeProcess(context.Background(), database.DB,
			parentID, "sandbox-paused", procName, func() error {
				close(entered)
				<-cont
				return nil
			})
		result <- launchOutcome{abandon: abandon, err: err}
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("process launch did not reach the pause")
	}
	return pausedLaunch{release: release, result: result}
}

func (p pausedLaunch) wait(t *testing.T) launchOutcome {
	t.Helper()
	p.release()
	select {
	case got := <-p.result:
		return got
	case <-time.After(2 * time.Second):
		t.Fatal("process launch did not finish")
		return launchOutcome{}
	}
}

// The path every web run takes: nobody stopped it, so it must go on
// to stream, and the lock must be gone so reconciliation can act on it later.
func TestLaunchProcessHealthyRunProceeds(t *testing.T) {
	const procName = "scratch-opencode-healthy-launch"
	f := newStopFixture(t, "")
	calls := stubStopKill(t, nil)
	started := 0

	abandon, err := launchOpencodeProcess(context.Background(), database.DB,
		f.parentID, "sandbox-healthy", procName, func() error { started++; return nil })

	require.NoError(t, err)
	require.False(t, abandon)
	require.Equal(t, 1, started)
	require.Zero(t, *calls)
	row := loadStopRow(t, f.parentID)
	require.Equal(t, procName, row.RunnerProcName)
	require.Equal(t, model.OH_MSG_STATUS_RUNNING, row.Status)

	require.NoError(t, KillRunProcess(context.Background(), database.DB, f.parentID),
		"the launch lock must be released once the launch returns")
}

// Process.New failed. The name is stored but nothing exists under it, and the
// lock must be released so a later kill can confirm the process is gone.
func TestLaunchProcessStartFailureReleasesLock(t *testing.T) {
	const procName = "scratch-opencode-start-fails"
	f := newStopFixture(t, "")
	calls := stubStopKill(t, ErrProcessNotFound)
	startErr := errors.New("sandboxd 503")

	abandon, err := launchOpencodeProcess(context.Background(), database.DB,
		f.parentID, "sandbox-start-fails", procName, func() error { return startErr })

	require.ErrorIs(t, err, startErr)
	require.ErrorContains(t, err, "start opencode process")
	require.False(t, abandon)
	require.Zero(t, *calls, "a failed start has nothing to kill")
	require.Equal(t, procName, loadStopRow(t, f.parentID).RunnerProcName)

	require.NoError(t, KillRunProcess(context.Background(), database.DB, f.parentID),
		"after a failed start, ProcessNotFound is a confirmed stop, not a pending launch")
}

// If the lock cannot be taken, the name is never published and the process is
// never started. An empty runner_proc_name keeps meaning "never started".
func TestLaunchProcessDoesNotStartWithoutLock(t *testing.T) {
	f := newStopFixture(t, "")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := false

	_, err := launchOpencodeProcess(ctx, database.DB, f.parentID,
		"sandbox-nolock", "scratch-opencode-nolock", func() error { started = true; return nil })

	require.Error(t, err)
	require.False(t, started)
	require.Empty(t, loadStopRow(t, f.parentID).RunnerProcName)
}

// The name write is the only handle on the process. If it fails, starting
// anyway would leave a live process nothing can find or kill.
func TestLaunchProcessDoesNotStartWhenNameWriteFails(t *testing.T) {
	f := newStopFixture(t, "")

	// A separate *gorm.DB so the failing callback does not touch database.DB.
	failing, err := gorm.Open(database.DB.Dialector, &gorm.Config{})
	require.NoError(t, err)
	writeErr := errors.New("update rejected")
	require.NoError(t, failing.Callback().Update().Before("gorm:update").
		Register("test:fail_updates", func(tx *gorm.DB) { tx.AddError(writeErr) }))
	started := false

	_, err = launchOpencodeProcess(context.Background(), failing, f.parentID,
		"sandbox-nowrite", "scratch-opencode-nowrite", func() error { started = true; return nil })

	require.ErrorIs(t, err, writeErr)
	require.ErrorContains(t, err, "persist runner_proc_name")
	require.False(t, started, "the process must not start under an unrecorded name")
	require.Empty(t, loadStopRow(t, f.parentID).RunnerProcName)
}

// Some lifecycle path other than StopRun recorded CANCELLED while Process.New
// was in flight. The launch is the first party to know the process exists, so
// it kills it and abandons the attempt without reporting a failure.
func TestLaunchProcessKillsProcessCancelledDuringStart(t *testing.T) {
	const procName = "scratch-opencode-cancelled-mid-start"
	f := newStopFixture(t, "")
	var killed []string
	original := killRunProcess
	killRunProcess = func(_ context.Context, _, proc string) error {
		killed = append(killed, proc)
		return nil
	}
	t.Cleanup(func() { killRunProcess = original })

	abandon, err := launchOpencodeProcess(context.Background(), database.DB,
		f.parentID, "sandbox-cancelled", procName, func() error {
			return markRunCancelled(context.Background(), database.DB, f.threadID, f.parentID)
		})

	require.NoError(t, err)
	require.True(t, abandon)
	require.Equal(t, []string{procName}, killed)
	require.Equal(t, model.OH_MSG_STATUS_CANCELLED, loadStopRow(t, f.parentID).Status)
}

// The advisory lock key is per run. A slow launch on one run must not block a
// stop on another.
func TestLaunchLockIsPerRun(t *testing.T) {
	a := newStopFixture(t, "")
	b := newStopFixture(t, "scratch-opencode-other-run")
	stubStopKill(t, nil)

	launch := startPausedLaunch(t, a.parentID, "scratch-opencode-slow")

	done := make(chan error, 1)
	go func() { done <- StopRun(context.Background(), database.DB, b.threadID) }()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(2 * time.Second):
		t.Fatal("stop on run B waited on the launch of run A")
	}
	require.Equal(t, model.OH_MSG_STATUS_CANCELLED, loadStopRow(t, b.parentID).Status)

	got := launch.wait(t)
	require.NoError(t, got.err)
	require.False(t, got.abandon)
}

// StopRun selected the run while it was RUNNING, then waited on the launch
// lock. By the time it gets the lock the run has finished. It must reload and
// report nothing to stop instead of killing by a stale view of the row.
func TestStopRunRechecksStatusAfterWaitingForLaunch(t *testing.T) {
	f := newStopFixture(t, "")
	calls := stubStopKill(t, nil)

	launch := startPausedLaunch(t, f.parentID, "scratch-opencode-finishes")

	stopDone := make(chan error, 1)
	go func() { stopDone <- StopRun(context.Background(), database.DB, f.threadID) }()
	select {
	case err := <-stopDone:
		t.Fatalf("stop returned before the launch released its lock: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	// The run ends while StopRun is still waiting on the lock.
	require.NoError(t, database.DB.Model(&model.AgentMessageLog{}).
		Where("id = ?", f.parentID).
		Update("status", model.OH_MSG_STATUS_ERRORED).Error)

	got := launch.wait(t)
	require.NoError(t, got.err)
	require.False(t, got.abandon, "an errored run was not stopped, so the launch does not abandon")

	select {
	case err := <-stopDone:
		require.ErrorIs(t, err, ErrNoActiveRun)
		require.NotErrorIs(t, err, ErrRunProcessUnknown)
	case <-time.After(2 * time.Second):
		t.Fatal("stop did not finish after the launch released its lock")
	}
	require.Zero(t, *calls)
	require.Equal(t, model.OH_MSG_STATUS_ERRORED, loadStopRow(t, f.parentID).Status)
}
