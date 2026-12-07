// Command server is the whole tiga-bot instance in one process: the web
// server, the LLM proxy, the agent workers, the scheduled-task runner and the
// cron jobs.
//
//	server                       run the instance
//	server admin bootstrap ...   instance administration (see admin.go)
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"
	"time"

	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/agentscheduler"
	"tiga-bot/pkg/cronjobs"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"
	"tiga-bot/pkg/router"
	"tiga-bot/pkg/setup"
	"tiga-bot/pkg/util"
	"tiga-bot/pkg/views"

	"github.com/gofiber/fiber/v3"
)

// version is stamped at build time via -ldflags "-X main.version=...".
var version = "dev"

// shutdownTimeout bounds how long open requests get to finish. Event streams
// and terminals never finish on their own, so they are cut off after it.
const shutdownTimeout = 30 * time.Second

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "admin":
			os.Exit(runAdmin(os.Args[2:]))
		case "version", "--version", "-v":
			fmt.Println(version)
			return
		}
	}

	util.LoadENV()

	// Pug pages, and the HTML emails the workers send.
	pugEngine := views.Initialize()

	// The database comes first: sandboxes are labelled with the instance id
	// stored in it.
	database.ConnectDB()

	if err := model.AutoMigrate(database.DB); err != nil {
		log.Fatalln("database migration failed:", err)
	}

	// Agents run in containers on a Docker engine. A configured runtime that
	// the engine cannot provide is a broken install, so stop. No runtime at
	// all is the documented way to work on the app without sandboxes.
	engineCtx, engineCancel := context.WithTimeout(context.Background(), 30*time.Second)
	if agentruntime.SandboxesOff() {
		log.Printf("⚠️ agent sandboxes are off: SANDBOX_RUNTIME is not set, so agents cannot run")
	} else if err := agentruntime.CheckSandboxEngine(engineCtx); err != nil {
		log.Fatalf("agent sandboxes cannot run: %v", err)
	}
	// `docker compose up` replaces this container, and a new container starts
	// outside every sandbox network. Rejoin them so sandboxes can call the
	// server and the server can reach them.
	agentruntime.ReconcileSandboxNetworks(engineCtx)
	engineCancel()

	// Every agent run fails while this does; warn now rather than at the first run.
	if err := agentruntime.ValidateSandboxCallbacks(true); err != nil {
		log.Printf("⚠️ agent runs will fail: %v", err)
	}
	if agentruntime.DefaultSandboxImage() == "" {
		log.Printf("⚠️ agent sandboxes cannot be created: AGENT_IMAGE is not set (see `make build-agent-image`)")
	}

	// First run: create the org and admin from BOOTSTRAP_ADMIN_EMAIL (no-op
	// when unset or already bootstrapped).
	if err := setup.BootstrapFromEnv(database.DB); err != nil {
		log.Fatalln("bootstrap from env failed:", err)
	}

	middleware.InitSession(database.DB)

	if err := queue.ReviveInterruptedJobs(); err != nil {
		log.Println("🚨 problem reviving interrupted jobs", err)
	}

	// Run goroutines die with the process, but the sandbox-side pi
	// processes keep executing. Recover them before starting any producers,
	// workers or HTTP routes that can launch a new process; otherwise recovery
	// can observe a freshly published process name before Process.New has
	// finished and mistake the healthy launch for an orphan that failed to
	// start.
	agentruntime.RecoverStuckRuns(database.DB)

	// A sandbox keeps the image it was created from. Replace the ones whose
	// image has no sandboxd; the server cannot talk to them.
	agentruntime.RecreateLegacySandboxes(database.DB)

	// Jobs pushed at a time of day.
	cronjobs.TimeBasedJobProducer()

	// Jobs pushed at an interval.
	stopIntervalJobs := cronjobs.IntervalBasedJobProducer()
	defer stopIntervalJobs()

	// Expire kv_stores rows and sessions.
	go model.CheckExpire(database.DB)

	go agentscheduler.Worker()

	// Sandbox pool digest sync
	go agentruntime.PoolDigestSyncWorker()

	// Sync AgentContext content (skills / system-prompt sections) to sandboxes
	go agentruntime.AgentContextSyncWorker()

	// Nightly sandbox /tmp clean
	go agentruntime.TmpCleanWorker()

	// Admin-started package updates across all sandboxes
	go agentruntime.SandboxMaintenanceWorker()

	// Keep a pool of warm sandboxes ready for instant agent creation.
	// Disabled unless SANDBOX_POOL_SIZE is set.
	go agentruntime.PoolFillerWorker(database.DB)

	// Delete sandboxes that no agent and no pool row refers to any more.
	go agentruntime.SandboxReaperWorker(database.DB)

	app := fiber.New(fiber.Config{
		Views:             pugEngine,
		ReadBufferSize:    1024 * 16,        /**16kb */
		BodyLimit:         10 * 1024 * 1024, /* 10mb */
		PassLocalsToViews: true,
		ErrorHandler: func(c fiber.Ctx, err error) error {
			// Status code defaults to 500
			code := fiber.StatusInternalServerError

			// Retrieve the custom status code if it's a *fiber.Error
			var e *fiber.Error
			if errors.As(err, &e) {
				code = e.Code
			}

			// Set Content-Type: text/plain; charset=utf-8
			c.Set(fiber.HeaderContentType, fiber.MIMETextPlainCharsetUTF8)
			log.Printf("Server Crasher code: %d Route That caused crash: %s %s OrgId: %s User Id: %s Server Error Object: %s Stack: %s",
				code, c.Method(), c.OriginalURL(), c.Locals("org_id"), c.Locals("user_id"), err, debug.Stack())
			// Return status code with error message
			return c.Status(code).SendString(err.Error())
		},
	})

	router.Initialize(app)

	signalCtx, stopSignals := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stopSignals()

	listenErr := make(chan error, 1)
	go func() {
		log.Printf("tiga-bot-server %s starting up...", version)
		listenErr <- app.Listen(os.Getenv("PORT"))
	}()

	select {
	case err := <-listenErr:
		if err != nil {
			log.Fatalf("server: http listen: %v", err)
		}
	case <-signalCtx.Done():
		log.Println("server: shutdown signal received")
		shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancelShutdown()
		if err := app.ShutdownWithContext(shutdownCtx); err != nil {
			log.Println("server: shutdown:", err)
		}
	}

	// Closing the pool folds the write-ahead log back into the database file.
	if err := database.Close(); err != nil {
		log.Println("server: close database:", err)
	}
}
