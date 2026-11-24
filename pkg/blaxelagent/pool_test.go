package blaxelagent

import (
	"context"
	"os"
	"strings"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
)

// skipIfSandboxEnv skips tests for behavior with sandboxes turned off when the shell has SANDBOX_RUNTIME set.
// It is the inverse of the guard in the sandbox integration test.
func skipIfSandboxEnv(t *testing.T) {
	t.Helper()
	if os.Getenv(sandboxRuntimeEnvVar) != "" {
		t.Skip("SANDBOX_RUNTIME set; skipping no-client behavior test")
	}
}

// seedPoolEntry inserts a pool row for the specified sandbox name.
func seedPoolEntry(t *testing.T, name string) {
	t.Helper()
	seedPoolEntryValue(t, name, name)
}

// seedPoolEntryValue inserts a pool row with an explicit value, such as "<name>:sha256:<hex>" with a digest.
func seedPoolEntryValue(t *testing.T, name, value string) {
	t.Helper()
	if err := model.KVSet(database.DB, sandboxPoolKeyPrefix+name, value, nil); err != nil {
		t.Fatalf("seed pool entry %s: %v", name, err)
	}
}

// poolEntryValue gets the current value of the pool row for name.
func poolEntryValue(t *testing.T, name string) string {
	t.Helper()
	rec, err := model.KVGet(database.DB, sandboxPoolKeyPrefix+name)
	if err != nil {
		t.Fatalf("get pool entry %s: %v", name, err)
	}
	return rec.Value
}

// poolEntryExists reports whether the pool row for name exists.
func poolEntryExists(t *testing.T, name string) bool {
	t.Helper()
	_, err := model.KVGet(database.DB, sandboxPoolKeyPrefix+name)
	return err == nil
}

func TestClaimPoolEntry(t *testing.T) {
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntry(t, name)
	t.Cleanup(func() { model.KVDel(database.DB, sandboxPoolKeyPrefix+name) })

	entry := claimPoolEntry(database.DB)
	if entry.Key == "" {
		t.Fatal("expected to claim the seeded pool entry, got empty")
	}
	// The claim can get any pool row because the tests share a database.
	// Therefore, get the name from the claimed key. The value always starts with this name.
	claimed := strings.TrimPrefix(entry.Key, sandboxPoolKeyPrefix)
	if !strings.HasPrefix(entry.Value, claimed) {
		t.Fatalf("claimed entry value = %q, want it to lead with %q", entry.Value, claimed)
	}
	if poolEntryExists(t, claimed) {
		t.Fatalf("claimed entry %s should have been deleted from kv_store", claimed)
	}
}

// stubPoolLiveStatus replaces the live-status lookup in the claim path during the test.
func stubPoolLiveStatus(t *testing.T, status int) {
	t.Helper()
	prev := poolLiveStatus
	poolLiveStatus = func(ctx context.Context, name string) int { return status }
	t.Cleanup(func() { poolLiveStatus = prev })
}

// TestClaimWarmSandboxReturnsRunning checks a claimed entry with a RUNNING status.
// The claim adopts the sandbox, and the row stays deleted.
func TestClaimWarmSandboxReturnsRunning(t *testing.T) {
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntry(t, name)
	t.Cleanup(func() { model.KVDel(database.DB, sandboxPoolKeyPrefix+name) })
	stubPoolLiveStatus(t, model.OH_AGENT_STATUS_RUNNING)

	claimed := claimWarmSandbox(context.Background(), database.DB)
	if claimed == "" {
		t.Fatal("expected a warm sandbox, got empty")
	}
	if poolEntryExists(t, claimed) {
		t.Fatalf("adopted entry %s must stay deleted from the pool", claimed)
	}
}

// TestClaimWarmSandboxTransientErrorRestoresEntry prevents a recurrence of the pool-drain error.
// A transient status lookup failure (statusUnknown) must not indicate a dead sandbox.
// The claim returns the entry to the pool. The caller provisions a sandbox instead of processing all pool rows.
func TestClaimWarmSandboxTransientErrorRestoresEntry(t *testing.T) {
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntry(t, name)
	t.Cleanup(func() { model.KVDel(database.DB, sandboxPoolKeyPrefix+name) })
	stubPoolLiveStatus(t, statusUnknown)

	claimed := claimWarmSandbox(context.Background(), database.DB)
	if claimed != "" {
		t.Fatalf("transient status error must not adopt a sandbox, got %q", claimed)
	}
	if !poolEntryExists(t, name) {
		t.Fatal("transient status error must restore the claimed entry to the pool")
	}
}

// TestPoolRowValue fixes the pool row value format.
// The value is a bare name when no digest is known because of legacy data or a resolution failure.
// Otherwise, the value is "<name>:<digest>".
func TestPoolRowValue(t *testing.T) {
	if got := poolRowValue("oh-x", ""); got != "oh-x" {
		t.Fatalf("no-digest value = %q, want %q", got, "oh-x")
	}
	want := "oh-x:sha256:84ab49a7d89917794b929f10dce978d415a8febe5408be652d935a12e5ba0ac9"
	if got := poolRowValue("oh-x", "sha256:84ab49a7d89917794b929f10dce978d415a8febe5408be652d935a12e5ba0ac9"); got != want {
		t.Fatalf("digest value = %q, want %q", got, want)
	}
}

// TestClaimWarmSandboxDigestRowReturnsName checks a claim for a row with a digest.
// The claim must return the bare sandbox name from the key, not the composite value.
func TestClaimWarmSandboxDigestRowReturnsName(t *testing.T) {
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntryValue(t, name, name+":sha256:"+uuid.NewString())
	t.Cleanup(func() { model.KVDel(database.DB, sandboxPoolKeyPrefix+name) })
	stubPoolLiveStatus(t, model.OH_AGENT_STATUS_RUNNING)

	claimed := claimWarmSandbox(context.Background(), database.DB)
	if claimed != name {
		t.Fatalf("claimed = %q, want bare name %q", claimed, name)
	}
}

// TestClaimWarmSandboxRestorePreservesDigest checks restoration after a transient status error.
// The restored value must keep the digest without changes. It must not change to the bare name.
func TestClaimWarmSandboxRestorePreservesDigest(t *testing.T) {
	name := "oh-pool-" + uuid.NewString()[:8]
	value := name + ":sha256:84ab49a7d89917794b929f10dce978d415a8febe5408be652d935a12e5ba0ac9"
	seedPoolEntryValue(t, name, value)
	t.Cleanup(func() { model.KVDel(database.DB, sandboxPoolKeyPrefix+name) })
	stubPoolLiveStatus(t, statusUnknown)

	if claimed := claimWarmSandbox(context.Background(), database.DB); claimed != "" {
		t.Fatalf("transient status error must not adopt a sandbox, got %q", claimed)
	}
	if got := poolEntryValue(t, name); got != value {
		t.Fatalf("restored value = %q, want original %q", got, value)
	}
}

// TestClaimWarmSandboxDiscardsDead checks a sandbox that cannot run.
// The claim discards a NOTFOUND sandbox, such as one that the Blaxel idle TTL deleted. The claim does not adopt the sandbox.
// Its row stays deleted.
func TestClaimWarmSandboxDiscardsDead(t *testing.T) {
	skipIfSandboxEnv(t) // The discard branch calls DeleteSandbox.
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntry(t, name)
	t.Cleanup(func() { model.KVDel(database.DB, sandboxPoolKeyPrefix+name) })
	stubPoolLiveStatus(t, model.OH_AGENT_STATUS_NOTFOUND)

	claimed := claimWarmSandbox(context.Background(), database.DB)
	if claimed != "" {
		t.Fatalf("dead sandbox must not be adopted, got %q", claimed)
	}
	if poolEntryExists(t, name) {
		t.Fatal("dead entry must not be restored to the pool")
	}
}

// TestStartSandboxCustomImageBypassesPool checks that agents with a custom ContainerImage do not consume pool entries.
// The seeded row must remain.
// The test has no sandbox engine, so StartSandbox creates nothing. The call returns a cold result without a sandbox name.
func TestStartSandboxCustomImageBypassesPool(t *testing.T) {
	skipIfSandboxEnv(t)
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntry(t, name)
	defer model.KVDel(database.DB, sandboxPoolKeyPrefix+name)

	cfg := &model.AgentConfig{ID: uuid.New()}
	cfg.Settings.ContainerImage = "docker.io/custom/image:latest"

	warm, pending, err := StartSandbox(context.Background(), database.DB, cfg, nil)
	if err != nil {
		t.Fatalf("StartSandbox: %v", err)
	}
	if pending {
		t.Fatal("no sandbox engine: nothing can be pending")
	}
	if warm {
		t.Fatal("custom-image agent must not be reported warm")
	}
	if !poolEntryExists(t, name) {
		t.Fatal("custom-image agent must not consume a pool entry")
	}
}

// TestStartSandboxNoClient checks local development behavior with sandboxes turned off.
// StartSandbox does nothing. The result has no error, warm or pending status, or sandbox name.
// The pool does not change.
func TestStartSandboxNoClient(t *testing.T) {
	skipIfSandboxEnv(t)
	name := "oh-pool-" + uuid.NewString()[:8]
	seedPoolEntry(t, name)
	defer model.KVDel(database.DB, sandboxPoolKeyPrefix+name)

	cfg := &model.AgentConfig{ID: uuid.New()}

	warm, pending, err := StartSandbox(context.Background(), database.DB, cfg, nil)
	if err != nil {
		t.Fatalf("StartSandbox: %v", err)
	}
	if pending {
		t.Fatal("no sandbox engine: nothing can be pending")
	}
	if warm {
		t.Fatal("no-client path must not be reported warm")
	}
	if cfg.Settings.SandboxName != "" {
		t.Fatalf("no-client path must not set a sandbox name, got %q", cfg.Settings.SandboxName)
	}
	if !poolEntryExists(t, name) {
		t.Fatal("no-client path must not consume a pool entry")
	}
}
