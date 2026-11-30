package queue

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"runtime/debug"
	"strings"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/util"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	PENDING   = "pending"
	SUCCESS   = "success"
	FAILED    = "failed"
	CANCELLED = "cancelled"

	AGENT_CONTEXT_SYNC          = "agent-context-sync"
	AGENT_SCHEDULED_TASK_RUN    = "agent-scheduled-task-run"
	AGENT_SCHEDULED_TASK_NOTIFY = "agent-scheduled-task-notify"
	SANDBOX_POOL_DIGEST_SYNC    = "sandbox-pool-digest-sync"
	SANDBOX_TMP_CLEAN           = "sandbox-tmp-clean"
	SANDBOX_MAINTENANCE         = "sandbox-maintenance"
)

var ErrTryLater = errors.New("try job again later")

func CleanUpOldJobs() {
	log.Println("Running Job cleanup")
	db := database.DB
	thirtyDaysAgo := time.Now().AddDate(0, 0, -30)
	oneDaysAgo := time.Now().AddDate(0, 0, -1)
	delErr := db.
		Where("created_at < ?", thirtyDaysAgo).
		Or("created_at < ? AND status = ?", oneDaysAgo, CANCELLED).
		Delete(&model.Job{}).Error
	if delErr != nil {
		log.Println("Problem cleaning up old work jobs", delErr)
	}

	// Refreshes the query planner's statistics where SQLite thinks it is worth it.
	optimizeErr := db.Exec("PRAGMA optimize").Error
	if optimizeErr != nil {
		log.Println("Problem optimizing the database", optimizeErr)
	}

	log.Println("Finished Running Job cleanup. Sleeping for 24 hours...")
}

func PushJobForOrg(
	orgId uuid.UUID,
	channelName string,
	job interface{},
) error {
	_, err := _pushJob(channelName, uuid.Nil, orgId, job, 0)
	return err
}

func PushJobWithRet(
	channelName string,
	userId uuid.UUID,
	orgId uuid.UUID,
	job any,
	priority int,
) (model.Job, error) {
	return _pushJob(channelName, userId, orgId, job, priority)
}

func _pushJob(
	channelName string,
	userId uuid.UUID,
	orgId uuid.UUID,
	job interface{},
	priority int,
) (model.Job, error) {
	/* 💂 Validation(s) */
	if channelName == "" {
		return model.Job{}, errors.New("channel is empty")
	}

	jobJSON, marshalErr := json.Marshal(job)
	if marshalErr != nil {
		log.Println("problem marshalling job | queue.go#PushJobForOrg", marshalErr)
		return model.Job{}, marshalErr
	}

	newRec := model.Job{
		Channel:  channelName,
		Data:     jobJSON,
		Status:   PENDING,
		Priority: priority,
		UserId:   userId,
		OrgId:    orgId,
	}
	err := database.DB.Save(&newRec).Error

	return newRec, err
}

/**
 * This takes a channelname string, wait time in seconds, and a job func
 * if it returns nil it will mark the job as successful
 */
func Worker(channelName string, waitTime time.Duration, numWorkers int, workFunc func(job *model.Job) error) error {
	log.Println("running worker for ", channelName)

	for range numWorkers {
		go func() {
			workErr := doWork(channelName, waitTime, workFunc)

			if workErr != nil {
				log.Println("Worker for", channelName, " encountered an error....stopping more jobs")
				log.Println(workErr)
				return
			}
		}()
	}
	return nil
}
func doWork(channelName string, waitTime time.Duration, workFunc func(job *model.Job) error) error {
	/* 💂 Validation(s) */
	if strings.TrimSpace(channelName) == "" {
		return errors.New("channelName is empty | queue.go#doWork")
	}

	var isFirstRun = true

	for {
		/* 🧑🏻‍💻 if its the first time we run... we set a random wait time */
		if isFirstRun && os.Getenv("RUN_ENV") == "PRODUCTION" {
			firstTimeWait := util.RandomDuration(1*time.Second, 20*time.Second)
			time.Sleep(firstTimeWait)
			isFirstRun = false
		}

		// One statement claims a job: SQLite runs a write statement alone, so
		// two workers on a channel can never claim the same row.
		job := model.Job{}
		claimedAt := time.Now().UTC()
		jobErr := database.DB.Raw(`
			UPDATE jobs SET
			started_at = ?,
			updated_at = ?
			WHERE id IN(
				SELECT id FROM jobs
				WHERE channel = ?
				AND status = ?
				AND started_at is NULL
				AND stopped_at is NULL
				ORDER BY priority DESC
				LIMIT 1
			)
			RETURNING id, channel, data, priority, user_id, status, error_detail, started_at, stopped_at, created_at, updated_at, org_id, log_buffer_id
	`, claimedAt, claimedAt, channelName, PENDING).Scan(&job).Error

		if jobErr != nil {
			return jobErr
		} else if job.ID != uuid.Nil {
			err := startJobAndDoWork(&job, workFunc)
			if err != nil {
				log.Println("queue.doWork error from startJobAndDoWork", err)
			}
		}

		time.Sleep(waitTime)
	}
}

func startJobAndDoWork(job *model.Job, workFunc func(job *model.Job) error) error {
	db := database.DB
	startErr := StartJob(db, job)

	if startErr != nil {
		return startErr
	}

	var jobErr error
	defer func() {
		if err := recover(); err != nil {
			log.Println("Panic in queue.doWork", err)
			jobErr = fmt.Errorf("panic in queue.doWork: %s, %s", err, string(debug.Stack()))

			job.Status = FAILED
			job.ErrorDetail = fmt.Sprint(jobErr)

			stopErr := db.Save(job).Error
			if stopErr != nil {
				log.Println("recursive errors. Couldn't save error job to db", stopErr)
			}
		}
	}()

	jobErr = workFunc(job)

	stopErr := StopJob(db, job, jobErr)
	if stopErr != nil {
		return stopErr
	}

	return nil
}

func StartJob(db *gorm.DB, job *model.Job) error {
	if job == nil {
		return errors.New("must have a job to start")
	}
	job.StartedAt = sql.NullTime{Time: time.Now(), Valid: true}
	//Start the job
	startErr := db.Save(job).Error

	if startErr != nil {
		return startErr
	}
	return nil
}

func StopJob(db *gorm.DB, job *model.Job, jobErr error) error {
	if job == nil {
		return errors.New("must have a job to stop")
	}
	job.StoppedAt = sql.NullTime{Time: time.Now(), Valid: true}

	if errors.Is(jobErr, ErrTryLater) {
		job.Status = PENDING
		job.StartedAt = sql.NullTime{}
		job.StoppedAt = sql.NullTime{}
	} else if jobErr != nil {
		job.Status = FAILED
		job.ErrorDetail = fmt.Sprint(jobErr)
	} else {
		job.Status = SUCCESS
	}
	stopErr := db.Save(job).Error

	if stopErr != nil {
		return stopErr
	}
	return nil
}

/*
 * 🚨 DANGER - This function is should only be called before the worker has started
 *
 * This function revives interrupted jobs for a given channel.
 * It sets the started_at to nil and bumps the priority to 100.
 * This is to ensure that the jobs are picked up by the worker as soon as possible.
 *
 * @return error
 */
func ReviveInterruptedJobs() error {

	/*
	 * 🔄 Channels to Revive
	 *
	 * 🧑🏻‍💻 If you want to revive jobs for a specific channel, add it to the list below.
	 */
	channelsToRevive := []string{
		AGENT_SCHEDULED_TASK_RUN,
		AGENT_SCHEDULED_TASK_NOTIFY,
	}

	/* 🔄 Revive Interrupted Jobs */
	jobStartedWithinLast4Hours := time.Now().Add(-4 * time.Hour)
	db := database.DB

	result := db.Model(&model.Job{}).
		Where("channel IN ?", channelsToRevive).
		Where("status = ?", PENDING).
		Where("started_at > ?", jobStartedWithinLast4Hours).
		Where("stopped_at IS NULL").
		Updates(map[string]interface{}{
			"started_at": nil, /* SET TO NULL */
			"priority":   100, /* BUMP TO TOP OF QUEUE */
		})
	if result.Error != nil {
		return result.Error
	}
	log.Println("💀 Revived", result.RowsAffected, "interrupted jobs")

	/* 🧑🏻‍💻 Fail Jobs */
	failedResult := db.Model(&model.Job{}).
		Where("status = ?", PENDING).
		Where("started_at <= ?", jobStartedWithinLast4Hours).
		Where("stopped_at IS NULL").
		Updates(map[string]interface{}{
			"stopped_at":   time.Now(),
			"status":       FAILED,
			"error_detail": "hung by service restart",
		})
	if failedResult.Error != nil {
		return failedResult.Error
	}
	log.Println("💀 Failed", failedResult.RowsAffected, "jobs")

	timeNow := time.Now().UTC()
	log.Printf(`TIME NOW UTC: %s OR %s`, timeNow.Format(time.RFC3339), timeNow.Format("2006-01-02 03:04 PM"))

	return nil
}
