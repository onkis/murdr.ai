package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// AuthIdentity associates a Tiga user with the stable subject issued by an
// OpenID Connect provider. Provider tokens are intentionally not persisted on
// this record; the identity is keyed by the issuer and subject claims.
type AuthIdentity struct {
	ID uuid.UUID `gorm:"type:text;primaryKey" json:"id"`

	UserID   uuid.UUID `gorm:"type:text;not null;index:idx_auth_identity_user_id" json:"user_id"`
	Provider string    `gorm:"type:varchar(32);not null;uniqueIndex:idx_auth_identity_provider_issuer_subject,priority:1" json:"provider"`
	Issuer   string    `gorm:"type:text;not null;uniqueIndex:idx_auth_identity_provider_issuer_subject,priority:2" json:"issuer"`
	Subject  string    `gorm:"type:text;not null;uniqueIndex:idx_auth_identity_provider_issuer_subject,priority:3" json:"subject"`

	TenantID    *string `gorm:"type:varchar(255)" json:"tenant_id,omitempty"`
	EmailAtLink string  `gorm:"type:varchar(255);not null" json:"email_at_link"`

	CreatedAt   time.Time `gorm:"autoCreateTime" json:"created_at"`
	LastLoginAt time.Time `gorm:"autoCreateTime" json:"last_login_at"`
}

// BeforeCreate assigns the identity its UUID primary key.
func (identity *AuthIdentity) BeforeCreate(_ *gorm.DB) error {
	identity.ID = uuid.New()
	return nil
}
