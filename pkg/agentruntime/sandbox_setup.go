package agentruntime

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Creating a sandbox takes a few seconds, and minutes when the engine must first
// download the agent image. StartSandbox therefore creates it in the background
// and records which step it is in, so the agent page can show progress while the
// agent is STARTING instead of a create request that appears to hang.
//
// The record lives in this process's memory. It is progress for the UI, not
// state: a server restart loses it, and the agent's status then comes from the
// engine again (see GetOpenHandsAgent).

// Setup stages, in order. The UI shows these strings as they are.
const (
	SetupStagePreparing = "Preparing"
	SetupStageImage     = "Downloading the container image (several GB; this can take a few minutes the first time)"
	SetupStageContainer = "Creating the container"
	SetupStageRuntime   = "Starting the agent runtime"
)

const (
	// sandboxSetupTimeout bounds one background create, image download included.
	sandboxSetupTimeout = 30 * time.Minute
	// sandboxSetupErrorTTL is how long a failed setup's error stays readable.
	sandboxSetupErrorTTL = time.Hour
)

// SandboxSetup is the progress of one agent's background sandbox create.
type SandboxSetup struct {
	// Active is true while the create is running.
	Active bool
	// Stage is the current step while Active.
	Stage string
	// Error is why the create failed. Empty while Active.
	Error     string
	StartedAt time.Time
	endedAt   time.Time
}

var (
	sandboxSetupMu sync.Mutex
	sandboxSetups  = map[uuid.UUID]SandboxSetup{}
)

// SandboxSetupStatus returns the agent's setup record: a create in progress, or
// one that failed within the last hour. A finished create has no record.
func SandboxSetupStatus(agentID uuid.UUID) (SandboxSetup, bool) {
	sandboxSetupMu.Lock()
	defer sandboxSetupMu.Unlock()
	s, ok := sandboxSetups[agentID]
	if ok && !s.Active && time.Since(s.endedAt) > sandboxSetupErrorTTL {
		delete(sandboxSetups, agentID)
		return SandboxSetup{}, false
	}
	return s, ok
}

func setSandboxSetupStage(agentID uuid.UUID, stage string) {
	sandboxSetupMu.Lock()
	defer sandboxSetupMu.Unlock()
	s, ok := sandboxSetups[agentID]
	if !ok {
		s = SandboxSetup{StartedAt: time.Now()}
	}
	s.Active, s.Stage, s.Error = true, stage, ""
	sandboxSetups[agentID] = s
}

func endSandboxSetup(agentID uuid.UUID, err error) {
	sandboxSetupMu.Lock()
	defer sandboxSetupMu.Unlock()
	if err == nil {
		delete(sandboxSetups, agentID)
		return
	}
	s := sandboxSetups[agentID]
	s.Active, s.Stage, s.Error, s.endedAt = false, "", err.Error(), time.Now()
	sandboxSetups[agentID] = s
	// Drop old failures here too, so the map cannot grow without bound.
	for id, other := range sandboxSetups {
		if !other.Active && time.Since(other.endedAt) > sandboxSetupErrorTTL {
			delete(sandboxSetups, id)
		}
	}
}

type setupStageKey struct{}

// withSetupStages returns a context through which CreateSandbox reports its steps.
func withSetupStages(ctx context.Context, report func(stage string)) context.Context {
	return context.WithValue(ctx, setupStageKey{}, report)
}

// reportSetupStage tells the context's listener, if any, which step a create is in.
func reportSetupStage(ctx context.Context, stage string) {
	if report, ok := ctx.Value(setupStageKey{}).(func(string)); ok {
		report(stage)
	}
}

// StartSandbox gets a sandbox for cfg without waiting for a new one to come up.
// It stores the sandbox name in cfg.Settings.SandboxName; the caller saves cfg.
//
//   - Sandboxes turned off: it does nothing and returns pending=false with no name.
//   - A warm pool sandbox was claimed: warm=true; the sandbox is already running.
//   - Otherwise: pending=true. The create runs in the background, its progress is
//     readable through SandboxSetupStatus(cfg.ID), and done is called with its
//     result when it ends. On failure the half-made sandbox is deleted first.
//
// done runs on another goroutine and can run as soon as StartSandbox returns,
// so it must not assume the caller has saved cfg yet.
func StartSandbox(ctx context.Context, db *gorm.DB, cfg *model.AgentConfig, done func(err error)) (warm, pending bool, err error) {
	if db == nil {
		return false, false, errors.New("db is nil | sandbox_setup.go#StartSandbox")
	}
	if cfg == nil {
		return false, false, errors.New("cfg is nil | sandbox_setup.go#StartSandbox")
	}
	bx, cerr := sandboxClient()
	if cerr != nil {
		log.Printf("sandbox: provision skipped for %s: %v", cfg.ID, cerr)
		return false, false, nil
	}
	image := cfg.Settings.ContainerImage
	if image == "" {
		// Pool sandboxes are made from the default image only.
		if name := claimWarmSandbox(ctx, db); name != "" {
			cfg.Settings.SandboxName = name
			return true, false, nil
		}
		image = DefaultSandboxImage()
	}
	if image == "" {
		return false, false, errNoAgentImage
	}
	if cfg.Settings.SandboxName == "" {
		cfg.Settings.SandboxName = "oh-" + uuid.NewString()
	}
	startSandboxSetup(bx, cfg.ID, cfg.Settings.SandboxName, image, done)
	return false, true, nil
}

// startSandboxSetup runs the create in the background and keeps the setup record.
func startSandboxSetup(bx *SandboxClient, agentID uuid.UUID, name, image string, done func(err error)) {
	setSandboxSetupStage(agentID, SetupStagePreparing)
	go func() {
		// Not the request's context: the request ends long before the create does.
		ctx, cancel := context.WithTimeout(context.Background(), sandboxSetupTimeout)
		defer cancel()
		ctx = withSetupStages(ctx, func(stage string) { setSandboxSetupStage(agentID, stage) })

		err := bx.CreateSandbox(ctx, name, image, provisionMemoryMB)
		if err != nil {
			log.Printf("sandbox setup for agent %s failed: %v", agentID, err)
			// Leave nothing behind: a container that failed to come up would
			// otherwise keep restarting until the reaper finds it.
			dctx, dcancel := context.WithTimeout(context.Background(), time.Minute)
			if derr := bx.DeleteSandbox(dctx, name); derr != nil {
				log.Printf("sandbox setup for agent %s: delete %s: %v (continuing)", agentID, name, derr)
			}
			dcancel()
		}
		// Tell the caller before the record changes, so a reader never sees
		// "no setup in progress" while the agent row still says STARTING.
		if done != nil {
			done(err)
		}
		endSandboxSetup(agentID, err)
	}()
}
