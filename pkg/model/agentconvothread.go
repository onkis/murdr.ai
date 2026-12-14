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
	ExternalThreadId string `gorm:"type:text;" json:"external_thread_id"`
	// ImportSource and ImportKey are set on a thread that was imported from
	// another product: which one (ThreadImportSourceClaude), and the
	// conversation's id there. Together with the agent they are unique, so
	// importing the same conversation again adds nothing.
	ImportSource string `gorm:"type:text;not null;default:''" json:"import_source"`
	ImportKey    string `gorm:"type:text;not null;default:''" json:"-"`
	// ImportContextPending is true until the agent has been given the
	// imported messages: the runner keeps its own record of a thread and has
	// none for an imported one, so the first run in the thread carries them
	// (agentruntime.importedTranscriptPrompt).
	ImportContextPending bool      `gorm:"not null;default:false" json:"import_context_pending"`
	CreatedAt            time.Time `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt            time.Time `gorm:"autoUpdateTime" json:"updated_at"`
}

func (t *AgentConvoThread) BeforeCreate(tx *gorm.DB) (err error) {
	if t.ID == uuid.Nil {
		t.ID = uuid.New()
	}
	return nil
}
