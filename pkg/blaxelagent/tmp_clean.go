package blaxelagent

// This file clears /tmp in each agent sandbox one time each night.
//
// Agent runs write scratch data to /tmp, and a sandbox keeps its disk for its full life.
// Without a cleaner, a busy sandbox fills its disk over weeks. The cron scheduler pushes
// one SANDBOX_TMP_CLEAN job at 2am, and a single worker wipes the fleet in series.
//
// The fleet comes from agent configs whose agent produced assistant output in the last
// 24 hours. The warm pool is not a target, because a pool sandbox is new and has an
// empty /tmp. The Blaxel List API is also not a source: a nightly wake resets the Blaxel
// idle TTL, and waking an inactive or orphan sandbox each night would keep it alive.
//
// A wipe wakes a standby sandbox. This idle-TTL reset for agent sandboxes is an
// accepted trade-off for the disk space.

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// tmpCleanCmd removes each direct entry of /tmp, including dot files.
// -mindepth 1 keeps /tmp itself. find does not follow symbolic links, so the command
// cannot reach a path outside /tmp. -- protects a name with a leading dash.
// -ignore_readdir_race accepts an entry that another process deletes during the scan.
const tmpCleanCmd = `find /tmp -mindepth 1 -maxdepth 1 -ignore_readdir_race -exec rm -rf -- {} +`

// tmpCleanSandboxTimeout bounds one sandbox operation. The wake of a standby sandbox
// occurs inside the 5-minute withWorkloadRetry budget before the 2-minute process wait
// of runSandboxProcess starts. The 5-minute timeout of the plugin operations is too
// tight for that sequence.
const tmpCleanSandboxTimeout = 8 * time.Minute

// runTmpCleanProcess runs the wipe in one sandbox. This package variable lets tests
// observe calls without a Blaxel client.
var runTmpCleanProcess = runSandboxProcess

// tmpCleanSleep separates two sandbox operations. Tests set it to zero.
var tmpCleanSleep = time.Second

// TmpCleanWorker processes SANDBOX_TMP_CLEAN jobs.
// Run this blocking function as a goroutine from cmd/service.
func TmpCleanWorker() {
	queue.Worker(queue.SANDBOX_TMP_CLEAN, 15*time.Second, 1, func(job *model.Job) error {
		// Without a Blaxel client in local, development, and test environments, the job does nothing.
		if _, err := sandboxClient(); err != nil {
			return nil
		}
		return tmpCleanAll()
	})
}

// PushTmpCleanJob adds one clean job unless another clean is pending.
// The cron scheduler calls it each night, and an admin can call it through POST /api/admin/clean-sandbox-tmp.
func PushTmpCleanJob() {
	db := database.DB

	job := model.Job{}
	findJobErr := db.Table("jobs").
		Select("id").
		Where("channel = ?", queue.SANDBOX_TMP_CLEAN).
		Where("status = ?", queue.PENDING).
		Where("started_at IS NULL").
		Where("stopped_at IS NULL").
		First(&job).Error
	if findJobErr == nil {
		// Another clean already waits.
		return
	} else if !errors.Is(findJobErr, gorm.ErrRecordNotFound) {
		log.Println("Failed to check for previous jobs | tmp_clean.go#PushTmpCleanJob", findJobErr)
		return
	}

	err := queue.PushJobForOrg(uuid.Nil, queue.SANDBOX_TMP_CLEAN, nil)
	if err != nil {
		log.Println("failed to push job for sandbox tmp clean | tmp_clean.go#PushTmpCleanJob", err)
	}
}

// tmpCleanAll clears /tmp in each agent sandbox. It returns an error if any sandbox failed.
func tmpCleanAll() error {
	targets, err := tmpCleanTargets()
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		log.Print("tmp clean: no agent sandboxes")
		return nil
	}
	return tmpCleanSandboxes(database.DB, targets)
}

// tmpCleanTargets returns the sandbox names for agents that produced assistant output
// in the last 24 hours, without duplicates and in a stable order.
func tmpCleanTargets() ([]string, error) {
	var agentNames []string
	if err := database.DB.Model(&model.AgentConfig{}).
		Where("COALESCE(settings->>'sandbox_name', '') <> ''").
		Where(`EXISTS (
			SELECT 1 FROM agent_message_logs
			WHERE agent_message_logs.agent_config_id = agent_configs.id
			AND agent_message_logs.role = ?
			AND agent_message_logs.created_at >= ?
		)`, model.OH_MSG_ROLE_ASSISTANT, time.Now().Add(-24*time.Hour)).
		Distinct().
		Pluck("settings->>'sandbox_name'", &agentNames).Error; err != nil {
		return nil, fmt.Errorf("list agent sandboxes | tmp_clean.go#tmpCleanTargets: %w", err)
	}

	seen := map[string]bool{}
	targets := make([]string, 0, len(agentNames))
	for _, name := range agentNames {
		name = strings.TrimSpace(name)
		if name == "" || seen[name] {
			continue
		}
		seen[name] = true
		targets = append(targets, name)
	}
	sort.Strings(targets)
	return targets, nil
}

// sandboxBusy reports whether an agent run is active in the sandbox.
// The join covers each config with the sandbox, because the DISTINCT enumeration of
// tmpCleanTargets drops the config identity. The predicate matches StopRun and RecoverStuckRuns.
func sandboxBusy(db *gorm.DB, sandbox string) (bool, error) {
	var n int64
	err := db.Model(&model.AgentMessageLog{}).
		Joins("JOIN agent_configs ON agent_configs.id = agent_message_logs.agent_config_id").
		Where("agent_configs.settings->>'sandbox_name' = ?", sandbox).
		Where("agent_message_logs.kind = ?", model.OH_MSG_KIND_USER_PROMPT).
		Where("agent_message_logs.status = ?", model.OH_MSG_STATUS_RUNNING).
		Count(&n).Error
	return n > 0, err
}

// tmpCleanSandboxes clears /tmp in each sandbox of targets. It logs and continues after
// a sandbox failure, so one faulty sandbox cannot stop the fleet.
//
// The busy check runs immediately before each wipe for a fresh snapshot. After a check
// error, the sandbox counts as a failure, because a wipe must not run on an unknown state.
// A wipe wakes a standby sandbox. A sandbox that no longer exists is not a failure:
// the Blaxel idle TTL deletes a sandbox after 21 days, and its config can remain.
func tmpCleanSandboxes(db *gorm.DB, targets []string) error {
	var cleaned, busy, gone int
	var failures []string
	for i, name := range targets {
		if i > 0 {
			time.Sleep(tmpCleanSleep)
		}

		isBusy, busyErr := sandboxBusy(db, name)
		if busyErr != nil {
			failures = append(failures, name)
			log.Printf("tmp clean: %s busy check FAILED: %v", name, busyErr)
			continue
		}
		if isBusy {
			busy++
			log.Printf("tmp clean: %s skipped (agent run active)", name)
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), tmpCleanSandboxTimeout)
		err := runTmpCleanProcess(ctx, name, "tmp-clean-"+shortSandboxID(name), tmpCleanCmd)
		cancel()
		switch {
		case errors.Is(err, ErrSandboxNotFound):
			gone++
			log.Printf("tmp clean: %s skipped (sandbox no longer exists)", name)
		case err != nil:
			failures = append(failures, name)
			log.Printf("tmp clean: %s FAILED: %v", name, err)
		default:
			cleaned++
			log.Printf("tmp clean: %s cleaned", name)
		}
	}

	log.Printf("tmp clean: done — %d cleaned, %d busy, %d gone, %d failed",
		cleaned, busy, gone, len(failures))

	if len(failures) > 0 {
		return fmt.Errorf("%d sandbox(es) failed: %s", len(failures), strings.Join(failures, ", "))
	}
	return nil
}
