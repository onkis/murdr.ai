package model

import (
	"database/sql/driver"
	"encoding/json"
	"errors"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Role struct {
	ID          uuid.UUID   `gorm:"type:uuid;primaryKey" json:"id"`
	UserId      uuid.UUID   `gorm:"type:uuid;" json:"user_id"` /* UUID */
	OrgId       uuid.UUID   `gorm:"type:uuid;" json:"org_id"`  /* UUID */
	IsAdmin     bool        `gorm:"type:boolean;" json:"is_admin"`
	Permissions Permissions `gorm:"type:jsonb;" json:"permissions"`
	// CreditLimits caps this user's credit spend in this org. Defaults to
	// '{}', which is unlimited. Only org admins edit it (UpdateRoleCreditLimits).
	CreditLimits UserCreditLimitSettings `gorm:"type:jsonb;default:'{}'" json:"credit_limits"`
	DeletedAt    gorm.DeletedAt
	CreatedAt    time.Time `gorm:"autoCreateTime"`
	UpdatedAt    time.Time `gorm:"autoUpdateTime"`
}

// Permissions holds the per-role grants beyond Role.IsAdmin (the org admin
// flag). IsAgentAdmin lets a member manage every agent in the org.
type Permissions struct {
	IsAgentAdmin bool `json:"is_agent_admin"`
}

// BeforeCreate - Set role.ID => UUID
func (role *Role) BeforeCreate(tx *gorm.DB) (err error) {
	role.ID = uuid.New()

	vErr := role.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

func (role *Role) AfterSave(tx *gorm.DB) (err error) {
	vErr := role.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

// VALIDATE
func (role Role) Validate() error {
	v := validator.New()
	return v.Struct(role)
}

// Custom Scanner and Valuer implementations for Permissions
func (p *Permissions) Scan(value interface{}) error {
	b, ok := value.([]byte)
	if !ok {
		return errors.New("type assertion to []byte failed role scan permissions")
	}

	return json.Unmarshal(b, &p)
}

func (p Permissions) Value() (driver.Value, error) {
	return json.Marshal(p)
}
