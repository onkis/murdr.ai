package model

import (
	"log"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"github.com/sashabaranov/go-openai"
	"gorm.io/gorm"
)

const (
	API_USE_TABLE = "api_uses"
)

type ApiUse struct {
	ID               uint          `gorm:"type:bigint;primaryKey;autoIncrement;" json:"id"`
	OrgId            uuid.UUID     `gorm:"type:uuid;index:org_id_created_at,priority:1;index:agent_id_org_id_created_at,priority:2;index:user_id_org_id_created_at,priority:2;" json:"org_id"`
	UserId           uuid.NullUUID `gorm:"type:uuid;index:user_id_org_id_created_at,priority:1;" json:"user_id,omitempty"`
	AgentId          uuid.NullUUID `gorm:"type:uuid;index:agent_id_org_id_created_at,priority:1" json:"agent_id,omitempty"`
	CallsMade        int           `gorm:"type:integer;" json:"calls_made"`
	PromptTokens     int           `gorm:"type:integer;" json:"prompt_tokens"`
	CompletionTokens int           `gorm:"type:integer;" json:"completion_tokens"`
	TotalTokens      int           `gorm:"type:integer;" json:"total_tokens"`
	Model            string        `gorm:"type:text;" json:"model"`
	Feature          string        `gorm:"type:text;" json:"feature"`
	PromptCost       float32       `gorm:"type:float8;" json:"prompt_cost"`
	CompletionCost   float32       `gorm:"type:float8;" json:"completion_cost"`
	CreditsUsed      int           `gorm:"type:integer; default:0" json:"credits_used"`
	CreatedAt        time.Time     `gorm:"autoCreateTime;index:org_id_created_at,priority:2;index:agent_id_org_id_created_at,priority:3;index:user_id_org_id_created_at,priority:3" json:"created_at"`
}

type TokenUseTrack struct {
	OrgId            uuid.UUID             `json:"org_id"`
	UserId           uuid.NullUUID         `json:"user_id,omitempty"`
	AgentId          uuid.NullUUID         `json:"agent_id,omitempty"`
	Model            string                `json:"model"`
	EmbeddingModel   openai.EmbeddingModel `json:"embedding_model"`
	Feature          string                `json:"feature"`
	PromptTokens     int                   `json:"prompt_tokens"`
	CompletionTokens int                   `json:"completion_tokens"`
	TotalTokens      int                   `json:"total_tokens"`
	CreditsUsed      int                   `json:"credits_used"`
}

// BeforeCreate stamps agent spend with the agent's owner so a user's credit
// total covers every agent they own (see HasUserReachedSpendingLimit). The
// lookup never fails the insert: losing attribution beats losing usage.
func (use *ApiUse) BeforeCreate(tx *gorm.DB) (err error) {
	if use.AgentId.Valid && !use.UserId.Valid {
		ownerId, ownerErr := AgentOwnerId(tx.Session(&gorm.Session{NewDB: true}), use.OrgId, use.AgentId.UUID)
		if ownerErr != nil {
			log.Println("agent owner lookup failed | apiuse.go#BeforeCreate", use.AgentId.UUID, ownerErr)
		} else if ownerId != uuid.Nil {
			use.UserId = uuid.NullUUID{UUID: ownerId, Valid: true}
		}
	}

	vErr := use.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

func (use *ApiUse) AfterSave(tx *gorm.DB) (err error) {
	vErr := use.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

// VALIDATE
func (use ApiUse) Validate() error {
	v := validator.New()
	return v.Struct(use)
}
