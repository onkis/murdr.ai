package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	AgentScheduledTaskNotificationStatusPending   = "pending"
	AgentScheduledTaskNotificationStatusDelivered = "delivered"
	AgentScheduledTaskNotificationStatusFailed    = "failed"
)

type AgentScheduledTaskRunNotification struct {
	ID     uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	RunId  uuid.UUID `gorm:"type:uuid;uniqueIndex" json:"run_id"`
	OrgId  uuid.UUID `gorm:"type:uuid;index" json:"org_id"`
	UserId uuid.UUID `gorm:"type:uuid;index" json:"user_id"`

	Channel     string         `gorm:"type:varchar(32)" json:"channel"`
	Status      string         `gorm:"type:varchar(32);index" json:"status"`
	Subject     string         `gorm:"type:text" json:"subject,omitempty"`
	Body        string         `gorm:"type:text" json:"body,omitempty"`
	Summary     datatypes.JSON `gorm:"type:jsonb;default:'{}';not null" json:"summary,omitempty"`
	Attempts    int            `json:"attempts"`
	LastError   string         `gorm:"type:text" json:"last_error,omitempty"`
	DeliveredAt *time.Time     `json:"delivered_at,omitempty"`
	CreatedAt   time.Time      `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt   time.Time      `gorm:"autoUpdateTime" json:"updated_at"`
}

func (n *AgentScheduledTaskRunNotification) BeforeCreate(tx *gorm.DB) error {
	if n.ID == uuid.Nil {
		n.ID = uuid.New()
	}
	return nil
}

type AgentScheduledTaskNotificationJob struct {
	NotificationId uuid.UUID `json:"notification_id"`
	RunId          uuid.UUID `json:"run_id,omitempty"`
}
