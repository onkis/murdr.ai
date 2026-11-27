package agentruntime

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/docker/docker/api/types/container"
	"gorm.io/gorm"

	"tiga-bot/pkg/model"
)

// A sandbox keeps the image it was created from, so a sandbox made before
// tiga-bot had its own daemon still runs the daemon this server can no longer
// talk to. The service replaces those at start.

// RecreateLegacySandboxes starts the replacement of this instance's sandboxes
// that do not run sandboxd, in the background. It does nothing while sandboxes
// are turned off or when every sandbox is current.
func RecreateLegacySandboxes(db *gorm.DB) {
	bx, err := sandboxClient()
	if err != nil {
		return
	}
	go bx.recreateLegacySandboxes(context.Background(), db)
}

// legacySandboxes returns the names of this instance's sandboxes whose image
// lacks sandboxd with this server's API.
func (b *SandboxClient) legacySandboxes(ctx context.Context) ([]string, error) {
	cs, err := b.eng.ContainerList(ctx, container.ListOptions{All: true, Filters: b.ownSandboxes()})
	if err != nil {
		return nil, err
	}
	var names []string
	for _, c := range cs {
		if name := c.Labels[sandboxLabel]; name != "" && !runsSandboxd(c.Labels) {
			names = append(names, name)
		}
	}
	return names, nil
}

// recreateLegacySandboxes replaces each legacy sandbox, one at a time:
//
//   - An agent's sandbox is deleted and created again under the same name from
//     the agent's image, so the agent row needs no change. The files in the old
//     sandbox are lost. If the image itself has no sandboxd, the old sandbox is
//     left in place: replacing it would gain nothing.
//   - A warm-pool sandbox is deleted with its pool row; the pool refills itself.
//   - A sandbox that nothing names is left to the reaper.
func (b *SandboxClient) recreateLegacySandboxes(ctx context.Context, db *gorm.DB) {
	names, err := b.legacySandboxes(ctx)
	if err != nil {
		log.Printf("legacy sandboxes: list: %v", err)
		return
	}
	if len(names) == 0 {
		return
	}
	log.Printf("legacy sandboxes: %d sandbox(es) run a daemon from before sandboxd and will be replaced", len(names))
	for _, name := range names {
		b.recreateLegacySandbox(ctx, db, name)
	}
}

func (b *SandboxClient) recreateLegacySandbox(ctx context.Context, db *gorm.DB, name string) {
	var cfg model.AgentConfig
	err := db.
		Where("settings->>'sandbox_name' = ?", name).
		First(&cfg).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Only the winner of the row may delete a pool sandbox: an agent
		// creation can claim the row at the same moment.
		won, kerr := model.KVTryDelete(db, sandboxPoolKeyPrefix+name)
		if kerr != nil || !won {
			log.Printf("legacy sandboxes: %s belongs to no agent and no pool row; leaving it to the reaper", name)
			return
		}
		if derr := b.DeleteSandbox(ctx, name); derr != nil {
			log.Printf("legacy sandboxes: delete pool sandbox %s: %v", name, derr)
			return
		}
		log.Printf("legacy sandboxes: removed warm-pool sandbox %s", name)
		return
	}
	if err != nil {
		log.Printf("legacy sandboxes: look up the agent of %s: %v", name, err)
		return
	}

	image := cfg.Settings.ContainerImage
	if image == "" {
		image = DefaultSandboxImage()
	}
	if image == "" {
		log.Printf("⚠️ legacy sandboxes: %s (agent %s) cannot be replaced: %v", name, cfg.ID, errNoAgentImage)
		return
	}
	cctx, cancel := context.WithTimeout(ctx, sandboxSetupTimeout)
	defer cancel()
	// Check the image before the old sandbox goes, so a missing or outdated
	// image does not leave the agent with nothing.
	if err := b.ensureImage(cctx, image); err != nil {
		log.Printf("⚠️ legacy sandboxes: %s (agent %s) is left as it is and its runs will fail: %v", name, cfg.ID, err)
		return
	}
	start := time.Now()
	if err := b.DeleteSandbox(cctx, name); err != nil {
		log.Printf("legacy sandboxes: delete %s (agent %s): %v", name, cfg.ID, err)
		return
	}
	if err := b.CreateSandbox(cctx, name, image, provisionMemoryMB); err != nil {
		log.Printf("⚠️ legacy sandboxes: recreate %s (agent %s): %v", name, cfg.ID, err)
		// Leave nothing half-made behind; see startSandboxSetup.
		dctx, dcancel := context.WithTimeout(context.Background(), time.Minute)
		defer dcancel()
		if derr := b.DeleteSandbox(dctx, name); derr != nil {
			log.Printf("legacy sandboxes: delete %s after the failed create: %v", name, derr)
		}
		return
	}
	log.Printf("legacy sandboxes: replaced %s (agent %s) with a new sandbox from %s in %s; the files of the old one are gone",
		name, cfg.ID, image, time.Since(start).Round(time.Millisecond))
}
