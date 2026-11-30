package model

import (
	"database/sql"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type Job struct {
	ID          uuid.UUID      `gorm:"type:text;primaryKey" json:"id"`
	Channel     string         `gorm:"type:text;size:255;index:channel_status_started_at_stopped_at,priority:1;index:org_id_channel,priority:2;index:user_id_channel,priority:2;" json:"channel"`
	Data        datatypes.JSON `gorm:"type:text;default:'{}';not null" json:"data"`
	Priority    int            `gorm:"type:integer" json:"priority"`
	UserId      uuid.UUID      `gorm:"type:text;index:user_id_channel,priority:1;" json:"user_id"` //orgId and userId are mutually exclusive props
	OrgId       uuid.UUID      `gorm:"type:text;index:org_id_channel,priority:1;" json:"org_id"`
	Status      string         `gorm:"type:text;size:10;index:channel_status_started_at_stopped_at,priority:2" json:"status"`
	LogBufferID uuid.NullUUID  `gorm:"type:text;default:null;index:log_buffer_id_stopped_at,priority:1"`
	ErrorDetail string         `gorm:"type:text" json:"error_detail"`

	StartedAt sql.NullTime `gorm:"index:channel_status_started_at_stopped_at,priority:3" json:"started_at"`
	StoppedAt sql.NullTime `gorm:"index:channel_status_started_at_stopped_at,priority:4;index:log_buffer_id_stopped_at,priority:2" json:"stopped_at"`

	CreatedAt time.Time `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt time.Time `gorm:"autoUpdateTime" json:"updated_at"`
}

// BeforeCreate - Set Job.ID => UUID
func (job *Job) BeforeCreate(tx *gorm.DB) (err error) {
	job.ID = uuid.New()

	vErr := job.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

func (job *Job) AfterSave(tx *gorm.DB) (err error) {
	vErr := job.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

// VALIDATE
func (job Job) Validate() error {
	v := validator.New()
	return v.Struct(job)
}

/**
 * Some types for Agents...
 */
type AgentAsyncJob struct {
	OrgId              uuid.UUID `json:"org_id"`
	AgentId            uuid.UUID `json:"agent_id"`
	Model              string    `json:"model"`
	UserId             uuid.UUID `json:"user_id"`
	ContactDescription string    `json:"contact_description"`
}

type ChatCompletionMessage struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
}

type ToolCall struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`
	Function Function `json:"function"`
}

type Function struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}
type ToolAssets []ToolAsset

type ToolAsset struct {
	ID    uuid.UUID `json:"id"`
	Label string    `json:"label"`
	Type  string    `json:"type"`
	Link  string    `json:"link"`
}
