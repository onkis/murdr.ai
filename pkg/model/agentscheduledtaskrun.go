package model

import (
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	AgentScheduledTaskRunTriggerScheduled = "scheduled"
	AgentScheduledTaskRunTriggerManual    = "manual"

	AgentScheduledTaskRunStatusQueued     = "queued"
	AgentScheduledTaskRunStatusRunning    = "running"
	AgentScheduledTaskRunStatusCompleted  = "completed"
	AgentScheduledTaskRunStatusNeedsInput = "needs_input"
	AgentScheduledTaskRunStatusFailed     = "failed"
	AgentScheduledTaskRunStatusSkipped    = "skipped"
)

var terminalAgentScheduledTaskRunStatuses = map[string]bool{
	AgentScheduledTaskRunStatusCompleted:  true,
	AgentScheduledTaskRunStatusNeedsInput: true,
	AgentScheduledTaskRunStatusFailed:     true,
	AgentScheduledTaskRunStatusSkipped:    true,
}

type AgentScheduledTaskRun struct {
	ID                   uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	AgentScheduledTaskId uuid.UUID `gorm:"type:uuid;index;index:idx_agent_scheduled_task_runs_active,priority:1" json:"agent_scheduled_task_id"`
	OrgId                uuid.UUID `gorm:"type:uuid;index" json:"org_id"`
	UserId               uuid.UUID `gorm:"type:uuid;index" json:"user_id"`
	AgentConfigId        uuid.UUID `gorm:"type:uuid;index;index:idx_agent_scheduled_task_runs_agent_active,priority:1" json:"agent_config_id"`

	Trigger string `gorm:"type:varchar(32);index" json:"trigger"`
	Status  string `gorm:"type:varchar(32);index;index:idx_agent_scheduled_task_runs_active,priority:2;index:idx_agent_scheduled_task_runs_agent_active,priority:2" json:"status"`

	ScheduledFor time.Time  `gorm:"index" json:"scheduled_for"`
	JobId        *uuid.UUID `gorm:"type:uuid;index" json:"job_id,omitempty"`
	ThreadId     *uuid.UUID `gorm:"column:agent_convo_thread_id;type:uuid;index" json:"agent_convo_thread_id,omitempty"`
	MessageId    *uuid.UUID `gorm:"column:agent_message_log_id;type:uuid;index" json:"agent_message_log_id,omitempty"`

	StartedAt    *time.Time                           `json:"started_at,omitempty"`
	CompletedAt  *time.Time                           `json:"completed_at,omitempty"`
	ErrorDetail  string                               `gorm:"type:text" json:"error_detail,omitempty"`
	Notification AgentScheduledTaskNotificationConfig `gorm:"type:jsonb;default:'{}';not null" json:"notification"`

	CreatedAt time.Time `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt time.Time `gorm:"autoUpdateTime" json:"updated_at"`
}

func (r *AgentScheduledTaskRun) BeforeCreate(tx *gorm.DB) (err error) {
	if r.ID == uuid.Nil {
		r.ID = uuid.New()
	}
	return r.Validate()
}

func (r *AgentScheduledTaskRun) BeforeSave(tx *gorm.DB) (err error) {
	return r.Validate()
}

func (r AgentScheduledTaskRun) Validate() error {
	if r.Trigger != AgentScheduledTaskRunTriggerScheduled && r.Trigger != AgentScheduledTaskRunTriggerManual {
		return errors.New("invalid scheduled task run trigger")
	}
	switch r.Status {
	case AgentScheduledTaskRunStatusQueued,
		AgentScheduledTaskRunStatusRunning,
		AgentScheduledTaskRunStatusCompleted,
		AgentScheduledTaskRunStatusNeedsInput,
		AgentScheduledTaskRunStatusFailed,
		AgentScheduledTaskRunStatusSkipped:
		return nil
	default:
		return errors.New("invalid scheduled task run status")
	}
}

func (r AgentScheduledTaskRun) IsTerminal() bool {
	return terminalAgentScheduledTaskRunStatuses[r.Status]
}

type AgentScheduledTaskJob struct {
	RunId uuid.UUID `json:"run_id"`
}
