package model

import (
	"tiga-bot/pkg/util"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type ApiKey struct {
	ID      uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	Key     string    `gorm:"type:text;" json:"key"`
	UserId  uuid.UUID `gorm:"type:uuid;" json:"user_id"` /* UUID */
	OrgId   uuid.UUID `gorm:"type:uuid;" json:"org_id"`  /* UUID */
	AgentId uuid.UUID `gorm:"type:uuid;" json:"agent_id"`

	DeletedAt gorm.DeletedAt `json:"deleted_at"`
	CreatedAt time.Time      `gorm:"autoCreateTime;" json:"created_at"`
}

// BeforeCreate - Set role.ID => UUID
func (k *ApiKey) BeforeCreate(tx *gorm.DB) (err error) {
	k.ID = uuid.New()
	k.Key = util.RandomString(48)
	vErr := k.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

func (k *ApiKey) AfterSave(tx *gorm.DB) (err error) {
	vErr := k.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

// VALIDATE
func (k ApiKey) Validate() error {
	v := validator.New()
	return v.Struct(k)
}
