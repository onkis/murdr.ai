package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type AgentConvoThread struct {
	ID uuid.UUID `gorm:"type:text;primaryKey" json:"id"`

	AgentConfigId uuid.UUID `gorm:"type:text;index" json:"agent_config_id"`
	// Title is a human-readable label, auto-derived from the first user
	// message when a thread is created implicitly. Empty until the thread
	// has at least one message.
	Title string `gorm:"type:text" json:"title"`
	// Deprecated: no longer read or written. It held the opencode session id
	// of the thread. pi names its session after the thread's own ID, so
	// nothing needs storing. Old values stay in the column.
	ExternalThreadId string    `gorm:"type:text;" json:"external_thread_id"`
	CreatedAt        time.Time `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt        time.Time `gorm:"autoUpdateTime" json:"updated_at"`
}

func (t *AgentConvoThread) BeforeCreate(tx *gorm.DB) (err error) {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}
	return nil
}
