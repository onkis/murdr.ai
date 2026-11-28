package agentruntime

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"
)

const (
	// sandboxReapTick is the interval between reaper passes.
	sandboxReapTick = time.Hour
	// sandboxOrphanAge is how old an unreferenced sandbox must be before the
	// reaper deletes it. A sandbox exists for a moment before its agent config
	// or pool row is stored; the margin keeps the reaper away from those.
	sandboxOrphanAge = time.Hour
)

// SandboxReaperWorker deletes sandboxes that nothing refers to any more.
// Run this blocking function as a goroutine from cmd/service.
//
// Nothing else removes these: a pool row that expired unclaimed, a pool fill
// that a restart interrupted, and an agent whose delete could not reach the
// engine each leave a container and a network behind.
func SandboxReaperWorker(db *gorm.DB) {
	if _, err := sandboxClient(); err != nil {
		return
	}
	for {
		if n, err := reapOrphanSandboxes(context.Background(), time.Now()); err != nil {
			log.Printf("sandbox reaper: %v", err)
		} else if n > 0 {
			log.Printf("sandbox reaper: deleted %d unreferenced sandbox(es)", n)
		}
		time.Sleep(sandboxReapTick)
	}
}

// reaperReferenced lists the sandbox names in use: every agent's sandbox and
// every warm-pool row. This package variable lets tests supply the list.
var reaperReferenced = sandboxMaintenanceTargets

// reapOrphanSandboxes deletes this instance's sandboxes that are older than
// sandboxOrphanAge and that no agent config or pool row names. If the list of
// names in use cannot be read, it deletes nothing.
func reapOrphanSandboxes(ctx context.Context, now time.Time) (int, error) {
	bx, err := sandboxClient()
	if err != nil {
		return 0, nil
	}
	return bx.reapOrphans(ctx, now)
}

func (b *SandboxClient) reapOrphans(ctx context.Context, now time.Time) (int, error) {
	inUse, err := reaperReferenced()
	if err != nil {
		return 0, err
	}
	referenced := make(map[string]bool, len(inUse))
	for _, name := range inUse {
		referenced[name] = true
	}
	sandboxes, err := b.listEngineSandboxes(ctx)
	if err != nil {
		return 0, err
	}
	deleted := 0
	for _, sb := range sandboxes {
		if referenced[sb.Name] || now.Sub(sb.Created) < sandboxOrphanAge {
			continue
		}
		if err := b.DeleteSandbox(ctx, sb.Name); err != nil {
			log.Printf("sandbox reaper: delete %s: %v (continuing)", sb.Name, err)
			continue
		}
		log.Printf("sandbox reaper: deleted %s (created %s, not referenced)", sb.Name, sb.Created.Format(time.RFC3339))
		deleted++
	}
	return deleted, nil
}
