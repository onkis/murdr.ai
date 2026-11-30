package cronjobs

import (
	"context"
	"log"
	"runtime/debug"
	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/agentscheduler"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"
	"tiga-bot/pkg/util"
	"time"

	"github.com/google/uuid"
	"github.com/robfig/cron/v3"
)

// safely runs one job and contains a panic in it. The jobs run in the same
// process as the web server, so a panic here must not end the process; the
// job runs again at its next tick.
func safely(name string, job func()) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("🚨 cron job %q panicked: %v\n%s", name, r, debug.Stack())
		}
	}()
	job()
}

// Start all cron jobs
func TimeBasedJobProducer() {
	location, txErr := time.LoadLocation("America/New_York")
	if txErr != nil {
		log.Println("Error loading timezone | cronjobs.go#TimeBasedJobProducer", txErr)
	}

	c := cron.New(cron.WithLocation(location))

	// Register which functions to run and when with c.AddFunc()
	// ⏰ - Sandbox Pool Digest Sync
	sandboxPoolDigestSyncTime := "0 * * * *" // hourly
	_, spdErr := c.AddFunc(sandboxPoolDigestSyncTime, func() { safely("pool digest sync", agentruntime.PushPoolDigestSyncJob) })
	if spdErr != nil {
		log.Println("Timer Job Failed - problem adding agentruntime.PushPoolDigestSyncJob to cron scheduler")
	}

	// ⏰ - Sandbox /tmp Clean
	sandboxTmpCleanTime := "0 2 * * *" // every day at 2am
	_, stcErr := c.AddFunc(sandboxTmpCleanTime, func() { safely("sandbox tmp clean", agentruntime.PushTmpCleanJob) })
	if stcErr != nil {
		log.Println("Timer Job Failed - problem adding agentruntime.PushTmpCleanJob to cron scheduler")
	}

	// ⏰ - Clean Up Old Jobs
	cleanupOldJobsWorkerTime := "0 0 * * *" // every day at 12am
	_, cleanupErr := c.AddFunc(cleanupOldJobsWorkerTime, func() { safely("clean up old jobs", queue.CleanUpOldJobs) })
	if cleanupErr != nil {
		log.Println("Timer Job Failed - problem cleaning up old jobs")
	}

	c.Start()
}

func IntervalBasedJobProducer() context.CancelFunc {
	// ⏰ - Write API usage to the database

	ctx, cancel := context.WithCancel(context.Background())
	go agentscheduler.PushDueScheduledTaskRuns(ctx)
	go agentscheduler.ReconcileRunningRunsInterval(ctx)
	go agentruntime.DelegationTimeoutLoop(ctx)
	go reconcileAPIUseAccountingInterval(ctx)
	return cancel
}

// ================ CRON FUNCTIONS ================
// reconcileAPIUseAccounting refreshes the cached max-credit-budget state for
// every org with usage in the last 15s, so an org that just crossed its
// budget is blocked on its next request.
func reconcileAPIUseAccounting(ctx context.Context) {
	db := database.DB

	var recentOrgIds []uuid.UUID
	if err := db.Table(model.API_USE_TABLE).
		Select("DISTINCT org_id").
		Where("created_at > ?", time.Now().Add(-15*time.Second)).
		Pluck("org_id", &recentOrgIds).Error; err != nil {
		log.Println("problem listing orgs with recent api use", err)
		return
	}

	for _, orgId := range recentOrgIds {
		if _, err := util.RefreshOrgSpendingLimitCache(ctx, db, orgId); err != nil {
			log.Println("problem refreshing org spending limit cache", orgId, err)
		}
	}
}

// ================ INTERVAL FUNCTIONS ================
func reconcileAPIUseAccountingInterval(ctx context.Context) error {
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			log.Println("Context cancelled, stopping API use accounting interval")
			return ctx.Err()

		case <-ticker.C:
			safely("api use accounting", func() { reconcileAPIUseAccounting(ctx) })
		}
	}
}
