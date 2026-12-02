package model

import (
	"time"

	"github.com/google/uuid"
)

// AgentContextFile is one file of a skill other than its SKILL.md, which is
// AgentContext.Content: a playbook, a reference, a script. Together they are
// the skill's folder as the server found it in the sandbox of the agent that
// installed the skill (agentruntime.ReconcileAgentSkills), and what it writes
// next to SKILL.md in every sandbox the skill is attached to.
//
// Rows are only ever replaced as a set, by the server. No request names a Path.
type AgentContextFile struct {
	AgentContextId uuid.UUID `gorm:"type:text;primaryKey" json:"agent_context_id"`
	// Path is relative to the skill's folder, with forward slashes: "scripts/run.sh".
	Path string `gorm:"type:text;primaryKey" json:"path"`

	// OrgId repeats the context's org, so that a query on this table is
	// scoped like every other.
	OrgId uuid.UUID `gorm:"type:text;index" json:"org_id"`

	Content []byte `gorm:"type:blob" json:"-"`
	Size    int64  `json:"size"`
	// Mode is the permission bits in octal, for example "0755" for a script.
	Mode string `gorm:"type:text;" json:"mode"`

	CreatedAt time.Time `gorm:"autoCreateTime;" json:"created_at"`
}
