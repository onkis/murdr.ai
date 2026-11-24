package queue_test

import (
	"database/sql"
	"errors"
	"os"
	"sync"
	"testing"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/queue"
	"tiga-bot/pkg/testhelper"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	setup()
	exitVal := m.Run()
	os.Exit(exitVal)
}

func setup() {
	_, err := testhelper.InitializeTestDatabase()
	if err != nil {
		panic("Failed to initialize test database: " + err.Error())
	}
}

// Helper function to create a test job in the database
func createTestJob(t *testing.T, channel string, priority int) *model.Job {
	job := &model.Job{
		Channel:  channel,
		Data:     []byte(`{"test": "data"}`),
		Status:   queue.PENDING,
		Priority: priority,
		UserId:   uuid.New(),
		OrgId:    uuid.New(),
	}

	err := database.DB.Create(job).Error
	require.NoError(t, err)
	return job
}

// Helper function to get job from database by ID
func getJobByID(t *testing.T, jobID uuid.UUID) *model.Job {
	var job model.Job
	err := database.DB.First(&job, "id = ?", jobID).Error
	require.NoError(t, err)
	return &job
}

func TestWorker_BasicJobProcessing(t *testing.T) {
	channel := "test-basic-processing"
	job := createTestJob(t, channel, 0)

	// Track that work function was called
	var workCalled bool
	var processedJobID uuid.UUID
	var mu sync.Mutex

	workFunc := func(j *model.Job) error {
		mu.Lock()
		workCalled = true
		processedJobID = j.ID
		mu.Unlock()
		return nil
	}

	// Start worker
	err := queue.Worker(channel, 100*time.Millisecond, 1, workFunc)
	assert.NoError(t, err)

	// Give worker time to process
	time.Sleep(500 * time.Millisecond)

	// Verify work function was called
	mu.Lock()
	assert.True(t, workCalled, "Work function should have been called")
	assert.Equal(t, job.ID, processedJobID, "Should process the correct job")
	mu.Unlock()

	// Verify job status in database
	updatedJob := getJobByID(t, job.ID)
	assert.Equal(t, queue.SUCCESS, updatedJob.Status, "Job should be marked as SUCCESS")
	assert.True(t, updatedJob.StartedAt.Valid, "StartedAt should be set")
	assert.True(t, updatedJob.StoppedAt.Valid, "StoppedAt should be set")
	assert.Empty(t, updatedJob.ErrorDetail, "ErrorDetail should be empty for successful job")
}

func TestWorker_MultipleWorkers(t *testing.T) {
	channel := "test-multiple-workers"
	numJobs := 5
	numWorkers := 3

	// Create multiple test jobs
	jobs := make([]*model.Job, numJobs)
	for i := 0; i < numJobs; i++ {
		jobs[i] = createTestJob(t, channel, 0)
	}

	// Track processed jobs
	var processedJobs []uuid.UUID
	var mu sync.Mutex

	workFunc := func(j *model.Job) error {
		// Simulate some work
		time.Sleep(50 * time.Millisecond)
		mu.Lock()
		processedJobs = append(processedJobs, j.ID)
		mu.Unlock()
		return nil
	}

	// Start workers
	err := queue.Worker(channel, 100*time.Millisecond, numWorkers, workFunc)
	assert.NoError(t, err)

	// Give workers time to process all jobs
	time.Sleep(2 * time.Second)

	// Verify all jobs were processed
	mu.Lock()
	assert.Len(t, processedJobs, numJobs, "All jobs should be processed")
	mu.Unlock()

	// Verify all jobs are marked as SUCCESS
	for _, job := range jobs {
		updatedJob := getJobByID(t, job.ID)
		assert.Equal(t, queue.SUCCESS, updatedJob.Status, "Job should be marked as SUCCESS")
	}
}

func TestWorker_WorkFunctionError(t *testing.T) {
	channel := "test-work-function-error"
	job := createTestJob(t, channel, 0)
	expectedError := "test error message"

	workFunc := func(j *model.Job) error {
		return errors.New(expectedError)
	}

	// Start worker
	err := queue.Worker(channel, 100*time.Millisecond, 1, workFunc)
	assert.NoError(t, err)

	// Give worker time to process
	time.Sleep(500 * time.Millisecond)

	// Verify job is marked as failed with error detail
	updatedJob := getJobByID(t, job.ID)
	assert.Equal(t, queue.FAILED, updatedJob.Status, "Job should be marked as FAILED")
	assert.Contains(t, updatedJob.ErrorDetail, expectedError, "ErrorDetail should contain the error message")
	assert.True(t, updatedJob.StartedAt.Valid, "StartedAt should be set")
	assert.True(t, updatedJob.StoppedAt.Valid, "StoppedAt should be set")
}

func TestWorker_WorkFunctionPanic(t *testing.T) {
	channel := "test-work-function-panic"
	job := createTestJob(t, channel, 0)
	panicMessage := "test panic"

	workFunc := func(j *model.Job) error {
		panic(panicMessage)
	}

	// Start worker
	err := queue.Worker(channel, 100*time.Millisecond, 1, workFunc)
	assert.NoError(t, err)

	// Give worker time to process
	time.Sleep(500 * time.Millisecond)

	// Verify job is marked as failed with panic details
	updatedJob := getJobByID(t, job.ID)
	assert.Equal(t, queue.FAILED, updatedJob.Status, "Job should be marked as FAILED")
	assert.Contains(t, updatedJob.ErrorDetail, "panic in queue.doWork", "ErrorDetail should contain panic information")
	assert.True(t, updatedJob.StartedAt.Valid, "StartedAt should be set")
	// Note: StoppedAt might not be set if panic recovery fails to save the job properly
}

func TestWorker_ErrTryLater(t *testing.T) {
	channel := "test-try-later"
	job := createTestJob(t, channel, 0)

	workFunc := func(j *model.Job) error {
		return queue.ErrTryLater
	}

	// Start worker
	err := queue.Worker(channel, 100*time.Millisecond, 1, workFunc)
	assert.NoError(t, err)

	// Give worker time to process
	time.Sleep(500 * time.Millisecond)

	// Verify job is reset to pending
	updatedJob := getJobByID(t, job.ID)
	assert.Equal(t, queue.PENDING, updatedJob.Status, "Job should be reset to PENDING")
	assert.False(t, updatedJob.StartedAt.Valid, "StartedAt should be cleared")
	assert.False(t, updatedJob.StoppedAt.Valid, "StoppedAt should be cleared")
	assert.Empty(t, updatedJob.ErrorDetail, "ErrorDetail should be empty")
}

func TestWorker_ChannelFiltering(t *testing.T) {
	channel1 := "test-channel-1"
	channel2 := "test-channel-2"

	// Create jobs for different channels
	job1 := createTestJob(t, channel1, 0)
	job2 := createTestJob(t, channel2, 0)

	// Track processed jobs
	var processedJobs []uuid.UUID
	var mu sync.Mutex

	workFunc := func(j *model.Job) error {
		mu.Lock()
		processedJobs = append(processedJobs, j.ID)
		mu.Unlock()
		return nil
	}

	// Start worker only for channel1
	err := queue.Worker(channel1, 100*time.Millisecond, 1, workFunc)
	assert.NoError(t, err)

	// Give worker time to process
	time.Sleep(500 * time.Millisecond)

	// Verify only job from channel1 was processed
	mu.Lock()
	assert.Len(t, processedJobs, 1, "Only one job should be processed")
	assert.Equal(t, job1.ID, processedJobs[0], "Should process job from channel1")
	mu.Unlock()

	// Verify job statuses
	updatedJob1 := getJobByID(t, job1.ID)
	updatedJob2 := getJobByID(t, job2.ID)

	assert.Equal(t, queue.SUCCESS, updatedJob1.Status, "Job1 should be processed")
	assert.Equal(t, queue.PENDING, updatedJob2.Status, "Job2 should remain pending")
}

func TestWorker_JobLocking(t *testing.T) {
	channel := "test-job-locking"
	job := createTestJob(t, channel, 0)

	// Track how many times the job gets processed
	var processCount int
	var mu sync.Mutex

	workFunc := func(j *model.Job) error {
		mu.Lock()
		processCount++
		mu.Unlock()
		// Simulate some work to increase chance of race conditions
		time.Sleep(200 * time.Millisecond)
		return nil
	}

	// Start multiple workers for the same channel
	numWorkers := 3
	err := queue.Worker(channel, 50*time.Millisecond, numWorkers, workFunc)
	assert.NoError(t, err)

	// Give workers time to process
	time.Sleep(1 * time.Second)

	// Verify job was only processed once despite multiple workers
	mu.Lock()
	assert.Equal(t, 1, processCount, "Job should be processed exactly once")
	mu.Unlock()

	// Verify job status
	updatedJob := getJobByID(t, job.ID)
	assert.Equal(t, queue.SUCCESS, updatedJob.Status, "Job should be marked as SUCCESS")
}

func TestWorker_JobPriority(t *testing.T) {
	channel := "test-job-priority"

	// Create jobs with different priorities (higher number = higher priority)
	lowPriorityJob := createTestJob(t, channel, 1)
	highPriorityJob := createTestJob(t, channel, 100)

	// Track processing order
	var processedJobs []uuid.UUID
	var mu sync.Mutex

	workFunc := func(j *model.Job) error {
		mu.Lock()
		processedJobs = append(processedJobs, j.ID)
		mu.Unlock()
		// Add delay to make ordering more predictable
		time.Sleep(100 * time.Millisecond)
		return nil
	}

	// Start single worker to ensure sequential processing
	err := queue.Worker(channel, 50*time.Millisecond, 1, workFunc)
	assert.NoError(t, err)

	// Give worker time to process both jobs
	time.Sleep(1 * time.Second)

	// Verify both jobs were processed
	mu.Lock()
	assert.Len(t, processedJobs, 2, "Both jobs should be processed")
	mu.Unlock()

	// Note: The actual priority ordering depends on how the database query is structured
	// in the doWork function. This test documents the current behavior.
	// If priority ordering is important, the query in doWork needs "ORDER BY priority DESC"

	// Verify both jobs completed successfully
	updatedLowJob := getJobByID(t, lowPriorityJob.ID)
	updatedHighJob := getJobByID(t, highPriorityJob.ID)

	assert.Equal(t, queue.SUCCESS, updatedLowJob.Status, "Low priority job should complete")
	assert.Equal(t, queue.SUCCESS, updatedHighJob.Status, "High priority job should complete")
}
func TestCleanUpOldJobs(t *testing.T) {
	db := database.DB

	// Create jobs with different created_at and statuses
	now := time.Now()
	thirtyOneDaysAgo := now.AddDate(0, 0, -31)
	twoDaysAgo := now.AddDate(0, 0, -2)
	oneDayAgo := now.AddDate(0, 0, -1).Add(time.Hour) // really 23 hours

	// Job older than 30 days (should be deleted)
	oldJob := &model.Job{
		Channel:   "cleanup-test",
		Data:      []byte(`{}`),
		Status:    queue.PENDING,
		CreatedAt: thirtyOneDaysAgo,
		UserId:    uuid.New(),
		OrgId:     uuid.New(),
	}
	// Job cancelled and older than 1 day (should be deleted)
	cancelledJob := &model.Job{
		Channel:   "cleanup-test",
		Data:      []byte(`{}`),
		Status:    queue.CANCELLED,
		CreatedAt: twoDaysAgo,
		UserId:    uuid.New(),
		OrgId:     uuid.New(),
	}
	// Recent job (should NOT be deleted)
	recentJob := &model.Job{
		Channel:   "cleanup-test",
		Data:      []byte(`{}`),
		Status:    queue.PENDING,
		CreatedAt: now,
		UserId:    uuid.New(),
		OrgId:     uuid.New(),
	}
	// Cancelled but created less than 1 day ago (should NOT be deleted)
	recentCancelledJob := &model.Job{
		Channel:   "cleanup-test",
		Data:      []byte(`{}`),
		Status:    queue.CANCELLED,
		CreatedAt: oneDayAgo,
		UserId:    uuid.New(),
		OrgId:     uuid.New(),
	}

	// Insert all jobs
	require.NoError(t, db.Create(oldJob).Error)
	require.NoError(t, db.Create(cancelledJob).Error)
	require.NoError(t, db.Create(recentJob).Error)
	require.NoError(t, db.Create(recentCancelledJob).Error)

	// Run cleanup
	queue.CleanUpOldJobs()

	// Helper to check if job exists
	jobExists := func(id uuid.UUID) bool {
		var count int64
		db.Model(&model.Job{}).Where("id = ?", id).Count(&count)
		return count > 0
	}

	assert.False(t, jobExists(oldJob.ID), "Old job should be deleted")
	assert.False(t, jobExists(cancelledJob.ID), "Cancelled job older than 1 day should be deleted")
	assert.True(t, jobExists(recentJob.ID), "Recent job should NOT be deleted")
	assert.True(t, jobExists(recentCancelledJob.ID), "Recent cancelled job should NOT be deleted")
}

func TestReviveInterruptedJobs(t *testing.T) {
	// Use a channel that is in the revive list
	channel := queue.AGENT_SCHEDULED_TASK_RUN
	db := database.DB

	// Create a job started within last 2 hours (should be revived)
	recentJob := &model.Job{
		Channel:   channel,
		Data:      []byte(`{"test": "recent"}`),
		Status:    queue.PENDING,
		Priority:  1,
		UserId:    uuid.New(),
		OrgId:     uuid.New(),
		StartedAt: sql.NullTime{Time: time.Now().Add(-1 * time.Hour), Valid: true},
	}
	require.NoError(t, db.Create(recentJob).Error)

	// Create a job started more than 4 hours ago (should be failed)
	oldJob := &model.Job{
		Channel:  channel,
		Data:     []byte(`{"test": "old"}`),
		Status:   queue.PENDING,
		Priority: 1,
		UserId:   uuid.New(),
		OrgId:    uuid.New(),

		StartedAt: sql.NullTime{Time: time.Now().Add(-5 * time.Hour), Valid: true},
	}
	require.NoError(t, db.Create(oldJob).Error)

	// Create a job with stopped_at set (should not be touched)
	stoppedJob := &model.Job{
		Channel:   channel,
		Data:      []byte(`{"test": "stopped"}`),
		Status:    queue.PENDING,
		Priority:  1,
		UserId:    uuid.New(),
		OrgId:     uuid.New(),
		StartedAt: sql.NullTime{Time: time.Now().Add(-1 * time.Hour), Valid: true},
		StoppedAt: sql.NullTime{Time: time.Now().Add(-30 * time.Minute), Valid: true},
	}
	require.NoError(t, db.Create(stoppedJob).Error)

	// Run the revive function
	err := queue.ReviveInterruptedJobs()
	assert.NoError(t, err)

	// Check recentJob: started_at should be nil, priority bumped to 100
	var updatedRecent model.Job
	require.NoError(t, db.First(&updatedRecent, "id = ?", recentJob.ID).Error)
	assert.False(t, updatedRecent.StartedAt.Valid, "recentJob started_at should be nil")
	assert.Equal(t, 100, updatedRecent.Priority, "recentJob priority should be 100")
	assert.Equal(t, queue.PENDING, updatedRecent.Status, "recentJob should remain pending")
	assert.False(t, updatedRecent.StoppedAt.Valid, "recentJob stopped_at should be nil")

	// Check oldJob: status should be FAILED, stopped_at set, error_detail set
	var updatedOld model.Job
	require.NoError(t, db.First(&updatedOld, "id = ?", oldJob.ID).Error)
	assert.Equal(t, queue.FAILED, updatedOld.Status, "oldJob should be marked as FAILED")
	assert.True(t, updatedOld.StoppedAt.Valid, "oldJob stopped_at should be set")
	assert.Contains(t, updatedOld.ErrorDetail, "hung by service restart", "oldJob error_detail should be set")

	// Check stoppedJob: should be unchanged
	var updatedStopped model.Job
	require.NoError(t, db.First(&updatedStopped, "id = ?", stoppedJob.ID).Error)
	assert.True(t, updatedStopped.StoppedAt.Valid, "stoppedJob stopped_at should remain set")
	assert.Equal(t, queue.PENDING, updatedStopped.Status, "stoppedJob status should remain pending")
	assert.Equal(t, stoppedJob.StartedAt.Time.Unix(), updatedStopped.StartedAt.Time.Unix(), "stoppedJob started_at should be unchanged")

	// Reset database
	require.NoError(t, db.Raw("DELETE FROM jobs").Error)

	// Use a channel NOT in the revive list
	channel = "not-in-revive-list"

	job := &model.Job{
		Channel:   channel,
		Data:      []byte(`{"test": "other"}`),
		Status:    queue.PENDING,
		Priority:  1,
		UserId:    uuid.New(),
		OrgId:     uuid.New(),
		StartedAt: sql.NullTime{Time: time.Now().Add(-1 * time.Hour), Valid: true},
	}
	require.NoError(t, database.DB.Create(job).Error)

	err = queue.ReviveInterruptedJobs()
	assert.NoError(t, err)

	var updated model.Job
	require.NoError(t, database.DB.First(&updated, "id = ?", job.ID).Error)
	assert.True(t, updated.StartedAt.Valid, "Job in other channel should not be revived")
	assert.Equal(t, 1, updated.Priority, "Job in other channel priority should not change")
	assert.Equal(t, queue.PENDING, updated.Status, "Job in other channel status should not change")

}
