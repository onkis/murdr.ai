package model

import (
	"time"

	"github.com/google/uuid"
)

// AgentContextToAgentConfig joins an AgentContext (a global skill /
// system_prompt content block) to the AgentConfig(s) it has been attached
// to. Global table, no org scoping — mirrors how AgentConfig itself is a
// single fixed table rather than a per-org dynamic one.
type AgentContextToAgentConfig struct {
	AgentContextId uuid.UUID `gorm:"type:uuid;primaryKey" json:"agent_context_id"`
	AgentConfigId  uuid.UUID `gorm:"type:uuid;primaryKey" json:"agent_config_id"`

	CreatedAt time.Time `gorm:"autoCreateTime;" json:"created_at"`
}
