package main

import (
	"context"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/agentscheduler"
	"tiga-bot/pkg/cronjobs"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/queue"
	"time"

	"tiga-bot/pkg/model"

	"tiga-bot/pkg/util"
	"tiga-bot/pkg/views"
)

func main() {
	util.LoadENV()

	// Agents run in containers on a Docker engine; without one this service has nothing to do.
	engineCtx, engineCancel := context.WithTimeout(context.Background(), 30*time.Second)
	if err := agentruntime.CheckSandboxEngine(engineCtx); err != nil {
		log.Fatalf("agent sandboxes cannot run: %v", err)
	}
	// `docker compose up` replaces this container; rejoin the sandbox networks.
	agentruntime.ReconcileSandboxNetworks(engineCtx)
	engineCancel()

	// Every agent run fails while this does; warn now rather than at the first run.
	if err := agentruntime.ValidateSandboxCallbacks(true); err != nil {
		log.Printf("⚠️ agent runs will fail: %v", err)
	}
	if agentruntime.DefaultSandboxImage() == "" {
		log.Printf("⚠️ agent sandboxes cannot be created: AGENT_IMAGE is not set (see `make build-agent-image`)")
	}

	// This is needed for HTML emails
	views.Initialize()

	// Setup the database connection
	database.ConnectDB()

	// Need to restart service

	// Auto Migrate
	model.AutoMigrate(database.DB)

	// Revive interrupted jobs
	reviveErr := queue.ReviveInterruptedJobs()
	if reviveErr != nil {
		log.Println("🚨 problem reviving interrupted jobs", reviveErr)
	}

	// Run goroutines die with the process, but the sandbox-side opencode
	// processes keep executing. Recover them before starting any producers or
	// workers that can launch a new process; otherwise recovery can observe a
	// freshly published process name before Process.New has finished and mistake
	// the healthy launch for an orphan that failed to start.
	agentruntime.RecoverStuckRuns(database.DB)

	// A sandbox keeps the image it was created from. Replace the ones whose
	// image has no sandboxd; the server cannot talk to them.
	agentruntime.RecreateLegacySandboxes(database.DB)

	// For when you need to push jobs at a specific time, use this function
	cronjobs.TimeBasedJobProducer()

	// For when you need to push jobs at a specific interval, use this function
	cancel := cronjobs.IntervalBasedJobProducer()
	defer cancel()

	go model.CheckExpire(database.DB)

	go agentscheduler.Worker()

	// Sandbox pool digest sync
	go agentruntime.PoolDigestSyncWorker()

	// Sync AgentContext content (skills / system-prompt sections) to sandboxes
	go agentruntime.AgentContextSyncWorker()

	// Nightly sandbox /tmp clean
	go agentruntime.TmpCleanWorker()

	// Admin-started opencode and package updates across all sandboxes
	go agentruntime.SandboxMaintenanceWorker()

	// Keep a pool of warm sandboxes ready for instant agent creation.
	// Disabled unless SANDBOX_POOL_SIZE is set.
	go agentruntime.PoolFillerWorker(database.DB)

	// Delete sandboxes that no agent and no pool row refers to any more.
	go agentruntime.SandboxReaperWorker(database.DB)

	http.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		// Check if everything is okay.
		// - Ping databases
		// - Ping message brokers
		// - etc.

		// If everything is okay...
		io.WriteString(w, "OK")
	})
	srv := &http.Server{Addr: os.Getenv("SERVICE_PORT")}
	go func() {
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("service: http listen: %v", err)
		}
	}()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	<-ctx.Done()
	log.Println("service: shutdown signal received")

	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancelShutdown()
	_ = srv.Shutdown(shutdownCtx)
}
