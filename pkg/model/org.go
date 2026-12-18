package model

import (
	"strings"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Org struct {
	ID   uuid.UUID `gorm:"type:text;primaryKey" json:"id"`
	Name string    `gorm:"type:text;size:255;" validate:"max=255" json:"name"`
	// MaxCreditBudget caps the org's total credit spend to date; 0 means no
	// org cap. Admins raise it to keep going (see util.HasOrgReachedSpendingLimit).
	MaxCreditBudget int64 `gorm:"not null;default:0" json:"max_credit_budget"`
	// LLMProxyDisabled is the org-level kill switch for the LLM proxy: when
	// set, the proxy rejects every agent token in the org (see
	// llmproxy/murdrbackend.Backend.Authenticate).
	LLMProxyDisabled bool `gorm:"column:llm_proxy_disabled;not null;default:false" json:"llm_proxy_disabled"`
	// ProviderCredentials are the org's provider keys: AWS (Bedrock), OpenAI,
	// OpenRouter and ScrapingBee (web search). They
	// are never part of the org JSON; see handlers.GetOrgProviderCredentials.
	ProviderCredentials OrgProviderCredentials `gorm:"type:text;not null;default:'{}'" json:"-"`
	CreatedAt           time.Time              `gorm:"autoCreateTime" json:"created_at"`
	UpdatedAt           time.Time              `gorm:"autoUpdateTime" json:"updated_at"`
}

// BeforeCreate - Set org.ID => UUID
func (org *Org) BeforeCreate(tx *gorm.DB) (err error) {
	org.ID = uuid.New()

	vErr := org.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

func (org *Org) AfterSave(tx *gorm.DB) (err error) {
	vErr := org.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

// VALIDATE
func (org Org) Validate() error {
	v := validator.New()
	return v.Struct(org)
}

func CreateOrg(db *gorm.DB, orgName string) (Org, error) {
	if strings.TrimSpace(orgName) == "" {
		orgName = "New Org"
	}

	org := Org{Name: orgName}

	createErr := db.Save(&org).Error
	if createErr != nil {
		return org, createErr
	}

	return org, nil
}
