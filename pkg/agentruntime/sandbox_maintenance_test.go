package agentruntime

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSandboxMaintenanceTask covers the payload dispatch of the SANDBOX_MAINTENANCE channel.
func TestSandboxMaintenanceTask(t *testing.T) {
	cases := []struct {
		name string
		data []byte
		want string
	}{
		// A task that no longer exists is accepted here so that the worker can drop it.
		{"retired opencode update", []byte(`{"task":"opencode-update"}`), "opencode-update"},
		{"software update", []byte(`{"task":"software-update"}`), softwareUpdateTask},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := sandboxMaintenanceTask(tc.data)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
	for _, bad := range [][]byte{nil, []byte(`{}`), []byte(`{"task":"reinstall"}`), []byte(`[1,2,3]`)} {
		_, err := sandboxMaintenanceTask(bad)
		assert.Error(t, err, "payload %s must be rejected", bad)
	}
}

// stubMaintenanceOps replaces the fleet operations of the maintenance worker and
// records the calls. After the test, the worker goroutine keeps polling, so the
// cleanup installs failing operations rather than the real ones: a stray job
// can never reach a real sandbox from the test binary.
func stubMaintenanceOps(t *testing.T) func() []string {
	t.Helper()
	var mu sync.Mutex
	var calls []string
	record := func(name string) func(context.Context) error {
		return func(context.Context) error {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, name)
			return nil
		}
	}
	sandboxMaintenanceOps = map[string]func(context.Context) error{
		softwareUpdateTask: record(softwareUpdateTask),
	}
	t.Cleanup(func() {
		stale := func(context.Context) error { return errors.New("maintenance op called after its test") }
		sandboxMaintenanceOps = map[string]func(context.Context) error{
			softwareUpdateTask: stale,
		}
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), calls...)
	}
}

func clearMaintenanceJobs(t *testing.T) {
	t.Helper()
	require.NoError(t, database.DB.Exec("DELETE FROM jobs WHERE channel = ?", queue.SANDBOX_MAINTENANCE).Error)
	t.Cleanup(func() { database.DB.Exec("DELETE FROM jobs WHERE channel = ?", queue.SANDBOX_MAINTENANCE) })
}

// TestSandboxMaintenanceWorker_ConsumesSoftwareUpdateJob proves that the job that
// POST /api/admin/update-sandbox-software queues is picked up by the worker that
// cmd/service registers, and that it runs the package upgrade.
func TestSandboxMaintenanceWorker_ConsumesSoftwareUpdateJob(t *testing.T) {
	clearMaintenanceJobs(t)
	calls := stubMaintenanceOps(t)

	job, err := PushSoftwareUpdateJob()
	require.NoError(t, err)
	assert.Equal(t, queue.SANDBOX_MAINTENANCE, job.Channel)

	SandboxMaintenanceWorker()

	require.Eventually(t, func() bool {
		var got model.Job
		if database.DB.Where("id = ?", job.ID).First(&got).Error != nil {
			return false
		}
		return got.Status == queue.SUCCESS
	}, 10*time.Second, 50*time.Millisecond, "the software update job was not consumed")
	assert.Equal(t, []string{softwareUpdateTask}, calls())
}

// An opencode-update job queued before an upgrade must leave the queue quietly:
// failing it would make the queue retry something no version can do.
func TestProcessSandboxMaintenanceJob_DropsRetiredTask(t *testing.T) {
	calls := stubMaintenanceOps(t)
	require.NoError(t, processSandboxMaintenanceJob(&model.Job{Data: []byte(`{"task":"opencode-update"}`)}))
	assert.Empty(t, calls(), "a retired task runs nothing")
}

// TestPushSoftwareUpdateJob checks the payload of the software update job.
func TestPushSoftwareUpdateJob(t *testing.T) {
	clearMaintenanceJobs(t)
	job, err := PushSoftwareUpdateJob()
	require.NoError(t, err)
	assert.Equal(t, queue.SANDBOX_MAINTENANCE, job.Channel)
	payload := sandboxMaintenanceJob{}
	require.NoError(t, json.Unmarshal(job.Data, &payload))
	assert.Equal(t, softwareUpdateTask, payload.Task)
}

// TestProcessSandboxMaintenanceJob_SoftwareUpdate checks that a software update job
// runs only the package upgrade.
func TestProcessSandboxMaintenanceJob_SoftwareUpdate(t *testing.T) {
	calls := stubMaintenanceOps(t)
	require.NoError(t, processSandboxMaintenanceJob(&model.Job{Data: []byte(`{"task":"software-update"}`)}))
	assert.Equal(t, []string{softwareUpdateTask}, calls())
	assert.Error(t, processSandboxMaintenanceJob(&model.Job{Data: []byte(`{"task":"bogus"}`)}))
}
