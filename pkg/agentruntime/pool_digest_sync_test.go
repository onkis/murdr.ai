package agentruntime

import (
	"context"
	"errors"
	"slices"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"

	"github.com/google/uuid"
)

const (
	digestCurrent = "sha256:84ab49a7d89917794b929f10dce978d415a8febe5408be652d935a12e5ba0ac9"
	digestStale   = "sha256:0000000000000000000000000000000000000000000000000000000000000000"
)

// stubPoolResolveDigest fixes the tag-to-digest lookup during the test.
func stubPoolResolveDigest(t *testing.T, digest string, err error) {
	t.Helper()
	t.Setenv(agentImageEnvVar, "docker.io/example/agent:latest")
	prev := poolResolveDigest
	poolResolveDigest = func(ctx context.Context, image string) (string, error) { return digest, err }
	t.Cleanup(func() { poolResolveDigest = prev })
}

// stubPoolDeleteSandbox records sandbox deletions instead of calling the sandbox. Each call returns retErr.
func stubPoolDeleteSandbox(t *testing.T, retErr error) *[]string {
	t.Helper()
	deleted := &[]string{}
	prev := poolDeleteSandbox
	poolDeleteSandbox = func(ctx context.Context, name string) error {
		*deleted = append(*deleted, name)
		return retErr
	}
	t.Cleanup(func() { poolDeleteSandbox = prev })
	return deleted
}

// TestPoolDigestSyncKeepsMatchingRow checks a row that has the current digest for the tag.
// The sync does not change this row. The assertions only examine this row because the shared test database can contain other pool rows.
func TestPoolDigestSyncKeepsMatchingRow(t *testing.T) {
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntryValue(t, name, name+":"+digestCurrent)
	t.Cleanup(func() { model.KVDel(database.DB, sandboxPoolKeyPrefix+name) })
	stubPoolResolveDigest(t, digestCurrent, nil)
	deleted := stubPoolDeleteSandbox(t, nil)

	if err := poolDigestSync(database.DB); err != nil {
		t.Fatalf("poolDigestSync: %v", err)
	}
	if !poolEntryExists(t, name) {
		t.Fatal("matching row must be kept")
	}
	if slices.Contains(*deleted, name) {
		t.Fatalf("matching sandbox %s must not be deleted", name)
	}
}

// TestPoolDigestSyncDiscardsMismatchedRow checks a row with a stale digest.
// The sync removes the row from the pool and deletes its sandbox. The filler replaces it.
func TestPoolDigestSyncDiscardsMismatchedRow(t *testing.T) {
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntryValue(t, name, name+":"+digestStale)
	t.Cleanup(func() { model.KVDel(database.DB, sandboxPoolKeyPrefix+name) })
	stubPoolResolveDigest(t, digestCurrent, nil)
	deleted := stubPoolDeleteSandbox(t, nil)

	if err := poolDigestSync(database.DB); err != nil {
		t.Fatalf("poolDigestSync: %v", err)
	}
	if poolEntryExists(t, name) {
		t.Fatal("mismatched row must be removed from the pool")
	}
	if !slices.Contains(*deleted, name) {
		t.Fatalf("stale sandbox %s must be deleted, got deletions %v", name, *deleted)
	}
}

// TestPoolDigestSyncDiscardsDigestlessRow checks a legacy row without a digest.
// Its build is unknown, so the sync treats the row as stale and discards it.
func TestPoolDigestSyncDiscardsDigestlessRow(t *testing.T) {
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntry(t, name)
	t.Cleanup(func() { model.KVDel(database.DB, sandboxPoolKeyPrefix+name) })
	stubPoolResolveDigest(t, digestCurrent, nil)
	deleted := stubPoolDeleteSandbox(t, nil)

	if err := poolDigestSync(database.DB); err != nil {
		t.Fatalf("poolDigestSync: %v", err)
	}
	if poolEntryExists(t, name) {
		t.Fatal("digest-less row must be removed from the pool")
	}
	if !slices.Contains(*deleted, name) {
		t.Fatalf("digest-less sandbox %s must be deleted, got deletions %v", name, *deleted)
	}
}

// TestPoolDigestSyncResolveFailureAborts checks a registry failure.
// The sync returns the error and does not change the pool.
func TestPoolDigestSyncResolveFailureAborts(t *testing.T) {
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntryValue(t, name, name+":"+digestStale)
	t.Cleanup(func() { model.KVDel(database.DB, sandboxPoolKeyPrefix+name) })
	stubPoolResolveDigest(t, "", errors.New("registry down"))
	deleted := stubPoolDeleteSandbox(t, nil)

	if err := poolDigestSync(database.DB); err == nil {
		t.Fatal("resolve failure must surface as an error")
	}
	if !poolEntryExists(t, name) {
		t.Fatal("resolve failure must not remove pool rows")
	}
	if slices.Contains(*deleted, name) {
		t.Fatalf("resolve failure must not delete sandboxes, got %v", *deleted)
	}
}

// TestPoolDigestSyncDeleteFailureStillRemovesRow checks a sandbox deletion failure.
// Sandbox deletion is not required because the reaper deletes sandboxes that nothing names.
// A deletion error must not restore the row or cause the sync to fail.
func TestPoolDigestSyncDeleteFailureStillRemovesRow(t *testing.T) {
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntryValue(t, name, name+":"+digestStale)
	t.Cleanup(func() { model.KVDel(database.DB, sandboxPoolKeyPrefix+name) })
	stubPoolResolveDigest(t, digestCurrent, nil)
	stubPoolDeleteSandbox(t, errors.New("engine unavailable"))

	if err := poolDigestSync(database.DB); err != nil {
		t.Fatalf("delete failure must not fail the sync: %v", err)
	}
	if poolEntryExists(t, name) {
		t.Fatal("row must stay removed even when sandbox delete fails")
	}
}

// TestPushPoolDigestSyncJobDedup checks two push operations while a job is pending.
// The operations create exactly one pending job row. This guard matches ja4.PushJa4SyncJob.
func TestPushPoolDigestSyncJobDedup(t *testing.T) {
	db := database.DB
	countPending := func() int64 {
		var n int64
		if err := db.Table("jobs").
			Where("channel = ?", queue.SANDBOX_POOL_DIGEST_SYNC).
			Where("status = ?", queue.PENDING).
			Where("started_at IS NULL").
			Where("stopped_at IS NULL").
			Count(&n).Error; err != nil {
			t.Fatalf("count jobs: %v", err)
		}
		return n
	}
	t.Cleanup(func() {
		db.Exec("DELETE FROM jobs WHERE channel = ?", queue.SANDBOX_POOL_DIGEST_SYNC)
	})

	PushPoolDigestSyncJob()
	if n := countPending(); n != 1 {
		t.Fatalf("after first push: %d pending jobs, want 1", n)
	}
	PushPoolDigestSyncJob()
	if n := countPending(); n != 1 {
		t.Fatalf("after second push: %d pending jobs, want 1 (dedup)", n)
	}
}

// TestPoolDigestSyncNeedsAgentImage checks that the sync refuses to run without
// AGENT_IMAGE instead of resolving an empty image name.
func TestPoolDigestSyncNeedsAgentImage(t *testing.T) {
	t.Setenv(agentImageEnvVar, "  ")
	called := false
	prev := poolResolveDigest
	poolResolveDigest = func(ctx context.Context, image string) (string, error) { called = true; return digestCurrent, nil }
	t.Cleanup(func() { poolResolveDigest = prev })

	if err := poolDigestSync(database.DB); !errors.Is(err, errNoAgentImage) {
		t.Fatalf("poolDigestSync: got %v, want errNoAgentImage", err)
	}
	if called {
		t.Fatal("poolDigestSync resolved a digest without an image")
	}
}

func TestDefaultSandboxImageReadsAgentImage(t *testing.T) {
	t.Setenv(agentImageEnvVar, " docker.io/example/agent:v1 ")
	if got := DefaultSandboxImage(); got != "docker.io/example/agent:v1" {
		t.Fatalf("DefaultSandboxImage: got %q", got)
	}
}
