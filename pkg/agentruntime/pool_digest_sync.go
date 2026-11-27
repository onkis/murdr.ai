package agentruntime

import (
	"context"
	"errors"
	"log"
	"os"
	"strings"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// The digest sync keeps the warm pool consistent with Docker Hub.
// A cronjob adds a queue job that resolves the current DefaultSandboxImage tag.
// The job deletes pool rows and sandboxes with a different image digest.
// PoolFillerWorker adds sandboxes with the new image during the next fill tick. The sync does not wait for each entry TTL.

// poolDigestSyncScanLimit limits one pool scan. It is much larger than a normal SANDBOX_POOL_SIZE and only stops an uncontrolled scan.
const poolDigestSyncScanLimit = 1000

// poolDeleteSandbox deletes a sandbox during a sync. This package variable lets tests observe deletions without a sandbox client.
var poolDeleteSandbox = DeleteSandbox

// PoolDigestSyncWorker processes SANDBOX_POOL_DIGEST_SYNC jobs.
// Run this blocking function as a goroutine from cmd/service.
func PoolDigestSyncWorker() {
	var duration time.Duration
	if os.Getenv("RUN_ENV") == "PRODUCTION" {
		duration = time.Minute * 10
	} else {
		duration = time.Second * 3
	}

	queue.Worker(queue.SANDBOX_POOL_DIGEST_SYNC, duration, 1, func(job *model.Job) error {
		// The pool is disabled without a sandbox client in local, development, and test environments. The sync cannot delete stale sandboxes.
		if _, err := sandboxClient(); err != nil {
			return nil
		}
		return poolDigestSync(database.DB)
	})
}

// PushPoolDigestSyncJob adds one digest sync unless another sync is pending. The cron scheduler calls it each hour.
func PushPoolDigestSyncJob() {
	db := database.DB

	job := model.Job{}
	findJobErr := db.Table("jobs").
		Select("id").
		Where("channel = ?", queue.SANDBOX_POOL_DIGEST_SYNC).
		Where("status = ?", queue.PENDING).
		Where("started_at IS NULL").
		Where("stopped_at IS NULL").
		First(&job).Error
	if findJobErr == nil {
		// Another job already runs.
		return
	} else if !errors.Is(findJobErr, gorm.ErrRecordNotFound) {
		log.Println("Failed to check for previous jobs | pool_digest_sync.go#PushPoolDigestSyncJob", findJobErr)
		return
	}

	err := queue.PushJobForOrg(uuid.Nil, queue.SANDBOX_POOL_DIGEST_SYNC, nil)
	if err != nil {
		log.Println("failed to push job for pool digest sync | pool_digest_sync.go#PushPoolDigestSyncJob", err)
	}
}

// poolDigestSync discards pool entries when the stored digest differs from the current image tag digest.
// A legacy row without a digest has an unknown build and is stale.
// A resolution error stops the sync before it changes the pool. Thus, a registry error cannot empty the pool.
// Row deletion uses the same KVTryDelete claim as agent creation. Therefore, a concurrent claim safely gets the row first.
func poolDigestSync(db *gorm.DB) error {
	image := DefaultSandboxImage()
	if image == "" {
		return errNoAgentImage
	}
	current, err := poolResolveDigest(context.Background(), image)
	if err != nil {
		return err
	}

	entries, err := model.KVEntriesByPrefix(db, sandboxPoolKeyPrefix, poolDigestSyncScanLimit)
	if err != nil {
		return err
	}

	discarded := 0
	for _, entry := range entries {
		_, digest, _ := strings.Cut(entry.Value, ":")
		if digest == current {
			continue
		}
		won, derr := model.KVTryDelete(db, entry.Key)
		if derr != nil {
			log.Printf("pool digest sync: remove row %s: %v", entry.Key, derr)
			continue
		}
		if !won {
			// A concurrent agent creation claimed the row.
			continue
		}
		name := strings.TrimPrefix(entry.Key, sandboxPoolKeyPrefix)
		log.Printf("pool digest sync: discarding %s (build %q != current %s)", name, digest, current)
		if delErr := poolDeleteSandbox(context.Background(), name); delErr != nil {
			log.Printf("pool digest sync: delete sandbox %s: %v (continuing)", name, delErr)
		}
		discarded++
	}

	log.Printf("pool digest sync: checked %d entries, discarded %d", len(entries), discarded)
	return nil
}
