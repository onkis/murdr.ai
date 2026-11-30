package handlers

import (
	"errors"
	"strings"
	"time"

	"tiga-bot/pkg/agentscheduler"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type openHandsScheduledTaskRequest struct {
	Name         *string                                     `json:"name"`
	Prompt       *string                                     `json:"prompt"`
	Enabled      *bool                                       `json:"enabled"`
	Schedule     *openHandsScheduleRequest                   `json:"schedule"`
	Notification *model.AgentScheduledTaskNotificationConfig `json:"notification"`
}

type openHandsScheduledTaskResponse struct {
	model.AgentScheduledTask
	LastRunAt    *time.Time `json:"last_run_at,omitempty"`
	LastRunId    *uuid.UUID `json:"last_run_id,omitempty"`
	LastThreadId *uuid.UUID `json:"last_thread_id,omitempty"`
	LastStatus   string     `json:"last_status,omitempty"`
	LastError    string     `json:"last_error,omitempty"`
}

type openHandsScheduleRequest struct {
	Frequency       string `json:"frequency"`
	Interval        int    `json:"interval"`
	StartAt         string `json:"starts_at"`
	DaysOfWeek      []int  `json:"days_of_week,omitempty"`
	MonthlyMode     string `json:"monthly_mode,omitempty"`
	DayOfMonth      int    `json:"day_of_month,omitempty"`
	MonthlyWeekday  int    `json:"monthly_weekday,omitempty"`
	MonthlyOrdinal  int    `json:"monthly_ordinal,omitempty"`
	EndType         string `json:"end_type"`
	EndDate         string `json:"end_date,omitempty"`
	OccurrenceLimit int    `json:"occurrence_limit,omitempty"`
}

func (s openHandsScheduleRequest) schedule(timezone string) (model.AgentTaskSchedule, error) {
	startsAt, err := model.ParseAgentScheduleLocalTime(s.StartAt, timezone)
	if err != nil {
		return model.AgentTaskSchedule{}, err
	}
	return model.AgentTaskSchedule{
		Frequency:       s.Frequency,
		Interval:        s.Interval,
		Timezone:        timezone,
		StartsAt:        startsAt,
		DaysOfWeek:      s.DaysOfWeek,
		MonthlyMode:     s.MonthlyMode,
		DayOfMonth:      s.DayOfMonth,
		MonthlyWeekday:  s.MonthlyWeekday,
		MonthlyOrdinal:  s.MonthlyOrdinal,
		EndType:         s.EndType,
		EndDate:         s.EndDate,
		OccurrenceLimit: s.OccurrenceLimit,
	}, nil
}

// ListOpenHandsScheduledTasks returns all non-deleted scheduled tasks for an
// agent, scoped through the same owner/admin rules as the parent OpenHands
// agent handlers.
func ListOpenHandsScheduledTasks(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	return listScheduledTasks(c, cfg)
}

// ApiListAgentScheduledTasks lists schedules belonging to the agent bound to
// the caller's API key.
func ApiListAgentScheduledTasks(c fiber.Ctx) error {
	cfg, err := loadAPIKeyAgent(c)
	if err != nil {
		return err
	}
	return listScheduledTasks(c, cfg)
}

func listScheduledTasks(c fiber.Ctx, cfg *model.AgentConfig) error {
	var tasks []model.AgentScheduledTask
	if err := database.DB.
		Where("agent_config_id = ? AND org_id = ?", cfg.ID, cfg.OrgId).
		Order("created_at DESC").
		Find(&tasks).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to list scheduled tasks")
	}
	taskIDs := make([]uuid.UUID, len(tasks))
	for i := range tasks {
		taskIDs[i] = tasks[i].ID
	}
	latestRuns := map[uuid.UUID]model.AgentScheduledTaskRun{}
	latestThreads := map[uuid.UUID]uuid.UUID{}
	if len(taskIDs) > 0 {
		var runs []model.AgentScheduledTaskRun
		if err := database.DB.Raw(`
			SELECT * FROM (
				SELECT *, ROW_NUMBER() OVER (
					PARTITION BY agent_scheduled_task_id ORDER BY created_at DESC, id DESC
				) AS rn
				FROM agent_scheduled_task_runs
				WHERE agent_scheduled_task_id IN ?
			) WHERE rn = 1
		`, taskIDs).Scan(&runs).Error; err != nil {
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to load latest scheduled task runs")
		}
		for i := range runs {
			latestRuns[runs[i].AgentScheduledTaskId] = runs[i]
		}

		var threadedRuns []model.AgentScheduledTaskRun
		if err := database.DB.Raw(`
			SELECT * FROM (
				SELECT *, ROW_NUMBER() OVER (
					PARTITION BY agent_scheduled_task_id ORDER BY created_at DESC, id DESC
				) AS rn
				FROM agent_scheduled_task_runs
				WHERE agent_scheduled_task_id IN ?
				  AND agent_convo_thread_id IS NOT NULL
			) WHERE rn = 1
		`, taskIDs).Scan(&threadedRuns).Error; err != nil {
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to load latest scheduled task threads")
		}
		for i := range threadedRuns {
			latestThreads[threadedRuns[i].AgentScheduledTaskId] = *threadedRuns[i].ThreadId
		}
	}
	response := make([]openHandsScheduledTaskResponse, len(tasks))
	for i := range tasks {
		response[i].AgentScheduledTask = tasks[i]
		if run, ok := latestRuns[tasks[i].ID]; ok {
			response[i].LastRunId = &run.ID
			response[i].LastRunAt = run.CompletedAt
			response[i].LastStatus = run.Status
			response[i].LastError = run.ErrorDetail
		}
		if threadID, ok := latestThreads[tasks[i].ID]; ok {
			response[i].LastThreadId = &threadID
		}
	}
	return c.JSON(response)
}

// CreateOpenHandsScheduledTask creates a user-defined recurring task for an
// OpenHands agent. The agent never infers schedules in v1; the UI posts the
// full schedule object.
func CreateOpenHandsScheduledTask(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	return createScheduledTask(c, cfg)
}

// ApiCreateAgentScheduledTask creates a schedule for the agent bound to the
// caller's API key. Idempotency-Key makes retried POSTs return the first task.
func ApiCreateAgentScheduledTask(c fiber.Ctx) error {
	cfg, err := loadAPIKeyAgent(c)
	if err != nil {
		return err
	}
	return createScheduledTask(c, cfg)
}

func createScheduledTask(c fiber.Ctx, cfg *model.AgentConfig) error {
	req := openHandsScheduledTaskRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if req.Name == nil {
		return c.Status(fiber.StatusBadRequest).SendString("name is required")
	}
	if req.Prompt == nil {
		return c.Status(fiber.StatusBadRequest).SendString("prompt is required")
	}
	if req.Schedule == nil {
		return c.Status(fiber.StatusBadRequest).SendString("schedule is required")
	}
	requestKey := strings.TrimSpace(c.Get("Idempotency-Key"))
	if len(requestKey) > 200 {
		return c.Status(fiber.StatusBadRequest).SendString("Idempotency-Key must be 200 characters or fewer")
	}
	if requestKey != "" {
		existing := model.AgentScheduledTask{}
		err := database.DB.
			Where("agent_config_id = ? AND org_id = ? AND client_request_key = ?", cfg.ID, cfg.OrgId, requestKey).
			First(&existing).Error
		if err == nil {
			return c.JSON(existing)
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to check scheduled task request")
		}
	}

	enabled := true
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	now := time.Now().UTC()
	timezone, err := scheduledTaskTimezone(cfg.UserId)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to load user timezone")
	}
	schedule, err := req.Schedule.schedule(timezone)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).SendString(err.Error())
	}
	task := model.AgentScheduledTask{
		OrgId:         cfg.OrgId,
		UserId:        cfg.UserId,
		AgentConfigId: cfg.ID,
		Name:          strings.TrimSpace(*req.Name),
		Prompt:        strings.TrimSpace(*req.Prompt),
		Enabled:       enabled,
		Schedule:      schedule,
		CreatedAt:     now,
	}
	if requestKey != "" {
		task.ClientRequestKey = &requestKey
	}
	if req.Notification != nil {
		task.Notification = *req.Notification
	}
	if err := task.PrepareSchedule(now); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString(err.Error())
	}
	if err := database.DB.Create(&task).Error; err != nil {
		if requestKey != "" {
			existing := model.AgentScheduledTask{}
			if findErr := database.DB.
				Where("agent_config_id = ? AND org_id = ? AND client_request_key = ?", cfg.ID, cfg.OrgId, requestKey).
				First(&existing).Error; findErr == nil {
				return c.JSON(existing)
			}
		}
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to create scheduled task")
	}
	return c.JSON(task)
}

// UpdateOpenHandsScheduledTask updates a scheduled task and recomputes the
// next future occurrence using the task's timezone and anchor.
func UpdateOpenHandsScheduledTask(c fiber.Ctx) error {
	cfg, task, err := loadOwnedScheduledTask(c)
	if err != nil {
		return err
	}
	return updateScheduledTask(c, cfg, task)
}

func ApiUpdateAgentScheduledTask(c fiber.Ctx) error {
	cfg, task, err := loadAPIKeyScheduledTask(c)
	if err != nil {
		return err
	}
	return updateScheduledTask(c, cfg, task)
}

func updateScheduledTask(c fiber.Ctx, cfg *model.AgentConfig, task *model.AgentScheduledTask) error {
	req := openHandsScheduledTaskRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if req.Name != nil {
		task.Name = strings.TrimSpace(*req.Name)
	}
	if req.Prompt != nil {
		task.Prompt = strings.TrimSpace(*req.Prompt)
	}
	if req.Enabled != nil {
		task.Enabled = *req.Enabled
	}
	if req.Schedule != nil {
		timezone, timezoneErr := scheduledTaskTimezone(cfg.UserId)
		if timezoneErr != nil {
			return c.Status(fiber.StatusInternalServerError).SendString("Failed to load user timezone")
		}
		schedule, scheduleErr := req.Schedule.schedule(timezone)
		if scheduleErr != nil {
			return c.Status(fiber.StatusBadRequest).SendString(scheduleErr.Error())
		}
		task.Schedule = schedule
	}
	if req.Notification != nil {
		task.Notification = *req.Notification
	}
	now := time.Now().UTC()
	if err := task.PrepareSchedule(now); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString(err.Error())
	}
	if err := database.DB.Save(task).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to update scheduled task")
	}
	return c.JSON(task)
}

func scheduledTaskTimezone(userID uuid.UUID) (string, error) {
	user := model.User{}
	if err := database.DB.Select("timezone").Where("id = ?", userID).First(&user).Error; err != nil {
		return "", err
	}
	timezone := strings.TrimSpace(user.Timezone)
	if timezone == "" {
		timezone = model.DefaultCreditWindowTimezone
	}
	return timezone, nil
}

// DeleteOpenHandsScheduledTask soft-deletes a scheduled task so due scanning
// and the active task list ignore it while historical run rows remain intact.
func DeleteOpenHandsScheduledTask(c fiber.Ctx) error {
	_, task, err := loadOwnedScheduledTask(c)
	if err != nil {
		return err
	}
	return deleteScheduledTask(c, task)
}

func ApiDeleteAgentScheduledTask(c fiber.Ctx) error {
	_, task, err := loadAPIKeyScheduledTask(c)
	if err != nil {
		return err
	}
	return deleteScheduledTask(c, task)
}

func deleteScheduledTask(c fiber.Ctx, task *model.AgentScheduledTask) error {
	if err := database.DB.Delete(task).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to delete scheduled task")
	}
	return c.JSON(fiber.Map{"status": "deleted"})
}

// RunOpenHandsScheduledTaskNow enqueues one manual run for a scheduled task.
// Manual runs are allowed even when the recurring task is disabled.
func RunOpenHandsScheduledTaskNow(c fiber.Ctx) error {
	_, task, err := loadOwnedScheduledTask(c)
	if err != nil {
		return err
	}
	return runScheduledTaskNow(c, task)
}

func ApiRunAgentScheduledTaskNow(c fiber.Ctx) error {
	_, task, err := loadAPIKeyScheduledTask(c)
	if err != nil {
		return err
	}
	return runScheduledTaskNow(c, task)
}

func runScheduledTaskNow(c fiber.Ctx, task *model.AgentScheduledTask) error {
	run, err := agentscheduler.EnqueueManualRun(c.RequestCtx(), database.DB, *task, time.Now().UTC())
	if errors.Is(err, agentscheduler.ErrAgentBusy) {
		return c.Status(fiber.StatusConflict).SendString("Wait for the current run to finish or stop it first")
	}
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to run scheduled task")
	}
	return c.JSON(run)
}

// ListOpenHandsScheduledTaskRuns returns recent run diagnostics for one task.
func ListOpenHandsScheduledTaskRuns(c fiber.Ctx) error {
	_, task, err := loadOwnedScheduledTask(c)
	if err != nil {
		return err
	}
	return listScheduledTaskRuns(c, task)
}

func ApiListAgentScheduledTaskRuns(c fiber.Ctx) error {
	_, task, err := loadAPIKeyScheduledTask(c)
	if err != nil {
		return err
	}
	return listScheduledTaskRuns(c, task)
}

func listScheduledTaskRuns(c fiber.Ctx, task *model.AgentScheduledTask) error {
	limit := fiber.Query[int](c, "limit", 25)
	if limit < 1 {
		limit = 25
	}
	if limit > 100 {
		limit = 100
	}
	var runs []model.AgentScheduledTaskRun
	if err := database.DB.
		Where("agent_scheduled_task_id = ? AND agent_config_id = ? AND org_id = ?", task.ID, task.AgentConfigId, task.OrgId).
		Order("created_at DESC").
		Limit(limit).
		Find(&runs).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to list scheduled task runs")
	}
	return c.JSON(runs)
}

func loadOwnedScheduledTask(c fiber.Ctx) (*model.AgentConfig, *model.AgentScheduledTask, error) {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return nil, nil, err
	}
	taskID, err := uuid.Parse(c.Params("task_id"))
	if err != nil {
		return nil, nil, fiber.NewError(fiber.StatusBadRequest, "Invalid scheduled task ID")
	}
	task := &model.AgentScheduledTask{}
	err = database.DB.
		Where("id = ? AND agent_config_id = ? AND org_id = ?", taskID, cfg.ID, cfg.OrgId).
		First(task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, fiber.NewError(fiber.StatusNotFound, "Scheduled task not found")
	}
	if err != nil {
		return nil, nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to load scheduled task")
	}
	return cfg, task, nil
}

func loadAPIKeyAgent(c fiber.Ctx) (*model.AgentConfig, error) {
	agentID := middleware.GetAgentIdFromSession(c)
	if agentID == uuid.Nil {
		return nil, fiber.NewError(fiber.StatusForbidden, "an agent-bound API key is required")
	}
	orgID := middleware.GetOrgIdFromSessionAsUUID(c)
	userID := middleware.GetUserIdFromSessionAsUUID(c)
	cfg := &model.AgentConfig{}
	err := database.DB.
		Where("id = ? AND org_id = ? AND user_id = ?", agentID, orgID, userID).
		First(cfg).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fiber.NewError(fiber.StatusForbidden, "agent-bound API key is invalid")
	}
	if err != nil {
		return nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to load agent")
	}
	return cfg, nil
}

func loadAPIKeyScheduledTask(c fiber.Ctx) (*model.AgentConfig, *model.AgentScheduledTask, error) {
	cfg, err := loadAPIKeyAgent(c)
	if err != nil {
		return nil, nil, err
	}
	taskID, err := uuid.Parse(c.Params("task_id"))
	if err != nil {
		return nil, nil, fiber.NewError(fiber.StatusBadRequest, "Invalid scheduled task ID")
	}
	task := &model.AgentScheduledTask{}
	err = database.DB.
		Where("id = ? AND agent_config_id = ? AND org_id = ? AND user_id = ?", taskID, cfg.ID, cfg.OrgId, cfg.UserId).
		First(task).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, fiber.NewError(fiber.StatusNotFound, "Scheduled task not found")
	}
	if err != nil {
		return nil, nil, fiber.NewError(fiber.StatusInternalServerError, "Failed to load scheduled task")
	}
	return cfg, task, nil
}
