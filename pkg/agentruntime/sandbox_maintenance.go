package agentruntime

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"

	"github.com/google/uuid"
)

// The SANDBOX_MAINTENANCE channel carries each admin-started operation over all
// sandboxes. The worker runs one job at a time, so two such operations never overlap.
const (
	// softwareUpdateTask upgrades the system and language packages of each sandbox (updateSoftwareAll).
	softwareUpdateTask = "software-update"
)

// sandboxMaintenanceJob is the payload of a SANDBOX_MAINTENANCE job.
type sandboxMaintenanceJob struct {
	Task string `json:"task"`
}

// sandboxMaintenanceOps maps each task to its fleet operation. Tests replace it.
var sandboxMaintenanceOps = map[string]func(context.Context) error{
	softwareUpdateTask: updateSoftwareAll,
}

// retiredSandboxMaintenanceTasks are tasks that earlier versions queued and
// that no longer exist. A job for one of them can still be in the queue after
// an upgrade; it is dropped, because failing it would only make the queue
// retry work nothing can do.
var retiredSandboxMaintenanceTasks = map[string]bool{
	"opencode-update": true,
}

// SandboxMaintenanceWorker processes SANDBOX_MAINTENANCE jobs: the package
// upgrade that POST /api/admin/update-sandbox-software queues.
// cmd/service starts it once; queue.Worker runs the polling loop in its own goroutine.
func SandboxMaintenanceWorker() {
	queue.Worker(queue.SANDBOX_MAINTENANCE, 15*time.Second, 1, processSandboxMaintenanceJob)
}

func processSandboxMaintenanceJob(job *model.Job) error {
	task, err := sandboxMaintenanceTask(job.Data)
	if err != nil {
		return err
	}
	if retiredSandboxMaintenanceTasks[task] {
		log.Printf("sandbox maintenance: dropping a job for the retired task %q", task)
		return nil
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
	if retiredSandboxMaintenanceTasks[payload.Task] {
		return payload.Task, nil
	}
	if _, ok := sandboxMaintenanceOps[payload.Task]; !ok {
		return "", fmt.Errorf("unknown sandbox maintenance task %q | sandbox_maintenance.go#sandboxMaintenanceTask", payload.Task)
	}
	return payload.Task, nil
}

// PushSoftwareUpdateJob adds one global package upgrade job. An admin starts it.
// apt and pip are idempotent, so a repeat only costs time.
func PushSoftwareUpdateJob() (model.Job, error) {
	return queue.PushJobWithRet(queue.SANDBOX_MAINTENANCE, uuid.Nil, uuid.Nil,
		sandboxMaintenanceJob{Task: softwareUpdateTask}, 0)
}

// maintenancePoolScanLimit limits the pool rows that one listing reads. The pool holds a small number of sandboxes.
const maintenancePoolScanLimit = 500

// sandboxMaintenanceTargets returns the sandbox names in use, sorted and without repeats.
// It collects two sets:
//   - The sandbox of each agent, from agent_configs.settings->>'sandbox_name'.
//   - The warm pool, from the kv_store rows with the sandboxPoolKeyPrefix prefix.
//
// The fleet operations run over this list, and the reaper treats it as the
// set of sandboxes that must not be deleted.
func sandboxMaintenanceTargets() ([]string, error) {
	db := database.DB

	var agentNames []string
	if err := db.Model(&model.AgentConfig{}).
		Where("COALESCE(settings->>'sandbox_name', '') <> ''").
		Distinct().
		Pluck("settings->>'sandbox_name'", &agentNames).Error; err != nil {
		return nil, fmt.Errorf("list agent sandboxes: %w", err)
	}

	poolRows, err := model.KVEntriesByPrefix(db, sandboxPoolKeyPrefix, maintenancePoolScanLimit)
	if err != nil {
		return nil, fmt.Errorf("list pool sandboxes: %w", err)
	}

	seen := map[string]bool{}
	targets := make([]string, 0, len(agentNames)+len(poolRows))
	add := func(name string) {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			return
		}
		seen[name] = true
		targets = append(targets, name)
	}
	for _, name := range agentNames {
		add(name)
	}
	for _, row := range poolRows {
		// The key holds the sandbox name. The value can add a ":sha256:<digest>" suffix, so the key is the reliable source.
		add(strings.TrimPrefix(row.Key, sandboxPoolKeyPrefix))
	}

	sort.Strings(targets)
	return targets, nil
}

// runSandboxCmd runs one bash command in a sandbox with the given timeout and returns its exit code.
// A nonzero exit code is not an error: the returned error covers only a transport failure, so a
// caller can tell "the command failed" from "the sandbox did not answer".
func runSandboxCmd(ctx context.Context, bx *SandboxClient, sandbox, procName, cmd string, timeout time.Duration) (int, error) {
	if err := bx.ExecProcess(ctx, sandbox, procName,
		"bash -c "+shellSingleQuote(cmd), nil, timeout, ""); err != nil {
		return 0, fmt.Errorf("start %s: %w", procName, err)
	}
	status, err := bx.WaitProcess(ctx, sandbox, procName, timeout)
	if err != nil {
		logSandboxProcessOutput(ctx, bx, sandbox, procName)
		return 0, fmt.Errorf("wait %s: %w", procName, err)
	}
	return status.ExitCode, nil
}

// shortSandboxID returns a process-name-safe fragment of a sandbox name.
// A sandbox name has the form "oh-<uuid>", so the fragment identifies the sandbox in a log line.
func shortSandboxID(sandbox string) string {
	s := strings.TrimPrefix(sandbox, "oh-")
	if len(s) > 8 {
		s = s[:8]
	}
	return s
}
