package blaxelagent

import (
	"context"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// A service worker creates default-image sandboxes for the warm sandbox pool.
// The worker adds a kv_store row after the sandbox is running.
// Agent creation claims a sandbox with an atomic row delete. The agent starts
// RUNNING immediately and does not wait for a container to start.
//
// A service restart during a fill can leave one created sandbox outside the pool,
// and an expired pool row leaves its sandbox behind. SandboxReaperWorker deletes both.
const (
	// sandboxPoolKeyPrefix identifies pool rows in kv_store. The rest of the key and the value contain the sandbox name.
	sandboxPoolKeyPrefix = "sandbox_pool:"

	// poolEntryTTL is how long a warm sandbox waits for a claim. CheckExpire deletes
	// the row, and SandboxReaperWorker then deletes the unreferenced sandbox.
	poolEntryTTL = 6 * 24 * time.Hour

	// poolFillTick sets the interval between pool size checks.
	poolFillTick = 30 * time.Second

	// poolDeployPollTick and poolDeployTimeout control the wait for a new sandbox to be running.
	poolDeployPollTick = 3 * time.Second
	poolDeployTimeout  = 10 * time.Minute

	// poolClaimCandidates limits the pool rows that one claim attempt gets.
	// The attempt uses each row in sequence because concurrent claims can get earlier rows.
	poolClaimCandidates = 5
)

// poolSizeEnvVar contains the target pool size. An unset value or a value <= 0 disables the pool.
// The worker stops, and claims find an empty pool.
const poolSizeEnvVar = "SANDBOX_POOL_SIZE"

// resolveImageDigest returns the engine's current ID ("sha256:<hex>") for the
// image reference. A pool sandbox records the ID it was created from; when the
// reference later points at a newer image (a rebuild or a pull), the digest
// sync sees the difference and replaces the sandbox.
func resolveImageDigest(ctx context.Context, image string) (string, error) {
	bx, err := sandboxClient()
	if err != nil {
		return "", err
	}
	return bx.imageID(ctx, image)
}

// poolRowValue formats the value of a pool row. It returns only the sandbox name when the image digest is unknown.
// Legacy rows and resolution failures have an unknown digest. Otherwise, poolRowValue returns "<name>:<digest>", for example, "oh-…:sha256:<hex>".
// Sandbox names do not contain colons. Thus, the first colon separates the name from the digest.
func poolRowValue(name, digest string) string {
	if digest == "" {
		return name
	}
	return name + ":" + digest
}

// claimPoolEntry atomically claims and returns one pool row.
// It returns a zero KVStore when the pool is empty or concurrent callers claim all candidates first.
// The row delete is the claim. Only the caller that deletes the row owns the sandbox.
func claimPoolEntry(db *gorm.DB) model.KVStore {
	entries, err := model.KVEntriesByPrefix(db, sandboxPoolKeyPrefix, poolClaimCandidates)
	if err != nil {
		log.Printf("sandbox pool: list entries: %v", err)
		return model.KVStore{}
	}
	for _, entry := range entries {
		won, derr := model.KVTryDelete(db, entry.Key)
		if derr != nil {
			log.Printf("sandbox pool: claim %s: %v", entry.Key, derr)
			return model.KVStore{}
		}
		if won {
			return entry
		}
	}
	return model.KVStore{}
}

// poolLiveStatus gets live status during a claim. This package variable lets tests control claim decisions without a Blaxel client.
var poolLiveStatus = LiveStatus

// claimWarmSandbox claims pool entries until it finds a RUNNING sandbox. It returns the sandbox name or "" if no usable entry exists.
// The function discards a sandbox that is no longer active, for example, after the Blaxel idle TTL deletes it.
// The function tries to delete the discarded sandbox. statusUnknown indicates a temporary status error, not a stopped sandbox.
// A Blaxel error or caller cancellation can cause statusUnknown. The function restores the entry and stops the claim.
// Thus, an API error cannot empty the pool. A fixed limit stops the loop.
func claimWarmSandbox(ctx context.Context, db *gorm.DB) string {
	for range poolClaimCandidates {
		entry := claimPoolEntry(db)
		if entry.Key == "" {
			return ""
		}
		name := strings.TrimPrefix(entry.Key, sandboxPoolKeyPrefix)
		switch status := poolLiveStatus(ctx, name); status {
		case model.OH_AGENT_STATUS_RUNNING:
			if _, digest, ok := strings.Cut(entry.Value, ":"); ok {
				log.Printf("sandbox pool: claimed %s (build %s)", name, digest)
			}
			return name
		case statusUnknown:
			expireAt := time.Now().Add(poolEntryTTL)
			// Keep entry.Value unchanged so that the digest remains after the function restores the entry to the pool.
			if err := model.KVSet(db, entry.Key, entry.Value, &expireAt); err != nil {
				log.Printf("sandbox pool: restore %s after transient status error: %v", name, err)
			}
			return ""
		default:
			log.Printf("sandbox pool: claimed %s but it is not running (status %d); discarding", name, status)
			// Use context.Background(), not ctx. A canceled request must not stop deletion of the inactive sandbox.
			if derr := DeleteSandbox(context.Background(), name); derr != nil {
				log.Printf("sandbox pool: delete stale %s: %v (continuing)", name, derr)
			}
		}
	}
	return ""
}

// PoolFillerWorker keeps SANDBOX_POOL_SIZE sandboxes in the warm pool.
// Run this blocking function as a goroutine from cmd/service.
// The worker creates sandboxes in sequence. It adds each sandbox once it is running.
// Thus, each pool row identifies a sandbox that is ready for a claim.
// The worker stops immediately when the pool is disabled or sandboxes are turned off.
// An unset environment variable or a value <= 0 disables the pool.
func PoolFillerWorker(db *gorm.DB) {
	target, _ := strconv.Atoi(os.Getenv(poolSizeEnvVar))
	if target <= 0 {
		log.Printf("sandbox pool: %s not set; pool disabled", poolSizeEnvVar)
		return
	}
	if _, err := sandboxClient(); err != nil {
		log.Printf("sandbox pool: sandboxes are off; pool disabled: %v", err)
		return
	}
	if DefaultSandboxImage() == "" {
		log.Printf("sandbox pool: %v; pool disabled", errNoAgentImage)
		return
	}
	log.Printf("sandbox pool: filler running, target size %d", target)

	for {
		fillPool(context.Background(), db, target)
		time.Sleep(poolFillTick)
	}
}

// fillPool adds one sandbox at a time until the pool reaches target. It logs an error and waits for the next tick.
func fillPool(ctx context.Context, db *gorm.DB, target int) {
	count, err := model.KVCountByPrefix(db, sandboxPoolKeyPrefix)
	if err != nil {
		log.Printf("sandbox pool: count entries: %v", err)
		return
	}
	for i := count; i < int64(target); i++ {
		if err := provisionPoolSandbox(ctx, db); err != nil {
			log.Printf("sandbox pool: fill: %v", err)
			return
		}
	}
}

// poolResolveDigest resolves an image reference to its ID for the pool worker. This package variable lets tests avoid the engine.
var poolResolveDigest = resolveImageDigest

// provisionPoolSandbox creates one default-image sandbox and waits for it to be running. Then it adds the pool row.
// If creation fails or times out, the function tries to delete the sandbox and returns an error. The fill tick stops and retries later.
func provisionPoolSandbox(ctx context.Context, db *gorm.DB) error {
	bx, err := sandboxClient()
	if err != nil {
		return err
	}
	image := DefaultSandboxImage()
	if image == "" {
		return errNoAgentImage
	}
	// Resolve the digest before CreateSandbox so that the row records the tag value at creation time.
	// A failed lookup creates a row without a digest and does not stop the fill; the digest sync treats such a row as stale.
	digest, derr := poolResolveDigest(ctx, image)
	if derr != nil {
		log.Printf("sandbox pool: resolve image digest: %v (pooling without digest)", derr)
	}
	name := "oh-" + uuid.NewString()
	if err := bx.CreateSandbox(ctx, name, image, provisionMemoryMB); err != nil {
		return err
	}

	deadline := time.Now().Add(poolDeployTimeout)
	for {
		switch LiveStatus(ctx, name) {
		case model.OH_AGENT_STATUS_RUNNING:
			expireAt := time.Now().Add(poolEntryTTL)
			if err := model.KVSet(db, sandboxPoolKeyPrefix+name, poolRowValue(name, digest), &expireAt); err != nil {
				discardPoolSandbox(ctx, name, "pool row insert failed")
				return err
			}
			log.Printf("sandbox pool: %s deployed and pooled", name)
			return nil
		case model.OH_AGENT_STATUS_ERRORED:
			discardPoolSandbox(ctx, name, "container exited")
			return fmt.Errorf("sandbox %s exited after start", name)
		}
		if time.Now().After(deadline) {
			discardPoolSandbox(ctx, name, "timed out waiting to be running")
			return fmt.Errorf("sandbox %s timed out waiting to be running", name)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(poolDeployPollTick):
		}
	}
}

// discardPoolSandbox tries to delete a sandbox that did not enter the pool.
func discardPoolSandbox(ctx context.Context, name, reason string) {
	log.Printf("sandbox pool: discarding %s: %s", name, reason)
	if err := DeleteSandbox(ctx, name); err != nil {
		log.Printf("sandbox pool: delete %s: %v (continuing)", name, err)
	}
}
