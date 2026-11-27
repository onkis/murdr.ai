package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type AgentConvoThread struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`

	AgentConfigId uuid.UUID `gorm:"type:uuid;index" json:"agent_config_id"`
	// Title is a human-readable label, auto-derived from the first user
	// message when a thread is created implicitly. Empty until the thread
	// has at least one message.
	Title string `gorm:"type:text" json:"title"`
	// ExternalThreadId is the opencode session id for this thread, captured
	// from the run's event stream on the thread's first run and passed back
	// via `opencode run -s` on later runs so the conversation is remembered
	// and only the newest message is sent. Cleared and re-minted when the
	// sandbox loses its session storage ("Session not found").
	//
	// A thread that runs on pi holds "pi:<session id>" instead, where the
	// session id is the thread's own ID. The prefix is how a run knows which
	// runner holds the thread's history (pkg/agentruntime/harness.go).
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
