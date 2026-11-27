package agentruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"

	"github.com/google/uuid"
)

// The SANDBOX_MAINTENANCE channel carries each admin-started operation over all
// sandboxes. The worker runs one job at a time, so two such operations never overlap.
const (
	// opencodeUpdateTask installs the S3 opencode binary in each sandbox (updateOpencodeAll).
	opencodeUpdateTask = "opencode-update"
	// softwareUpdateTask upgrades the system and language packages of each sandbox (updateSoftwareAll).
	softwareUpdateTask = "software-update"
)

// sandboxMaintenanceJob is the payload of a SANDBOX_MAINTENANCE job.
type sandboxMaintenanceJob struct {
	Task string `json:"task"`
}

// sandboxMaintenanceOps maps each task to its fleet operation. Tests replace it.
var sandboxMaintenanceOps = map[string]func(context.Context) error{
	opencodeUpdateTask: updateOpencodeAll,
	softwareUpdateTask: updateSoftwareAll,
}

// SandboxMaintenanceWorker processes SANDBOX_MAINTENANCE jobs: the opencode update
// that POST /api/admin/update-opencode queues and the package upgrade that
// POST /api/admin/update-sandbox-software queues.
// cmd/service starts it once; queue.Worker runs the polling loop in its own goroutine.
func SandboxMaintenanceWorker() {
	queue.Worker(queue.SANDBOX_MAINTENANCE, 15*time.Second, 1, processSandboxMaintenanceJob)
}

func processSandboxMaintenanceJob(job *model.Job) error {
	task, err := sandboxMaintenanceTask(job.Data)
	if err != nil {
		return err
	}
	return sandboxMaintenanceOps[task](context.Background())
}

// sandboxMaintenanceTask reads and validates the Task of a job payload.
// An unknown or absent task fails the job instead of a guess, because each
// operation is expensive.
func sandboxMaintenanceTask(data []byte) (string, error) {
	payload := sandboxMaintenanceJob{}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &payload); err != nil {
			return "", fmt.Errorf("bad job payload %q | sandbox_maintenance.go#sandboxMaintenanceTask: %w", data, err)
		}
	}
	if _, ok := sandboxMaintenanceOps[payload.Task]; !ok {
		return "", fmt.Errorf("unknown sandbox maintenance task %q | sandbox_maintenance.go#sandboxMaintenanceTask", payload.Task)
	}
	return payload.Task, nil
}

// PushOpencodeUpdateJob adds one global opencode update job. An admin starts it.
//
// It does not look for a pending job. A repeat costs little, because
// UpdateSandboxOpencode skips a sandbox whose checksum already agrees and does no transfer.
func PushOpencodeUpdateJob() (model.Job, error) {
	return queue.PushJobWithRet(queue.SANDBOX_MAINTENANCE, uuid.Nil, uuid.Nil,
		sandboxMaintenanceJob{Task: opencodeUpdateTask}, 0)
}

// PushSoftwareUpdateJob adds one global package upgrade job. An admin starts it.
// apt and pip are idempotent, so a repeat only costs time.
func PushSoftwareUpdateJob() (model.Job, error) {
	return queue.PushJobWithRet(queue.SANDBOX_MAINTENANCE, uuid.Nil, uuid.Nil,
		sandboxMaintenanceJob{Task: softwareUpdateTask}, 0)
}
