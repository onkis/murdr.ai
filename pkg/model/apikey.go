package model

import (
	"crypto/rand"
	"encoding/base64"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type ApiKey struct {
	ID      uuid.UUID `gorm:"type:text;primaryKey" json:"id"`
	Key     string    `gorm:"type:text;" json:"key"`
	UserId  uuid.UUID `gorm:"type:text;" json:"user_id"` /* UUID */
	OrgId   uuid.UUID `gorm:"type:text;" json:"org_id"`  /* UUID */
	AgentId uuid.UUID `gorm:"type:text;" json:"agent_id"`

	DeletedAt gorm.DeletedAt `json:"deleted_at"`
	CreatedAt time.Time      `gorm:"autoCreateTime;" json:"created_at"`
}

// NewAPIKeyValue returns a fresh 48-character bearer key for creation or rotation.
func NewAPIKeyValue() string {
	var raw [36]byte
	rand.Read(raw[:])
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func (k *ApiKey) BeforeCreate(tx *gorm.DB) (err error) {
	k.ID = uuid.New()
	k.Key = NewAPIKeyValue()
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
