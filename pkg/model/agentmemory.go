package model

import (
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type AgentMemory struct {
	ID uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`

	UserId  uuid.UUID `gorm:"type:uuid;" json:"user_id"` /* UUID */
	OrgId   uuid.UUID `gorm:"type:uuid;" json:"org_id"`  /* UUID */
	AgentId uuid.UUID `gorm:"type:uuid;" json:"agent_id"`

	IsEnabled bool `gorm:"type:boolean;" json:"is_enabled"`

	Name string `gorm:"type:text;" json:"name"` //this is the name of the file stored in the blaxel container. since this can be nested it can include a / "outreach/messages.md"

	Data string `gorm:"type:text;" json:"data"` //the contents of the .md memory file

	DeletedAt gorm.DeletedAt `json:"deleted_at"`
	CreatedAt time.Time      `gorm:"autoCreateTime;" json:"created_at"`
}

// BeforeCreate - Set role.ID => UUID
func (k *AgentMemory) BeforeCreate(tx *gorm.DB) (err error) {
	k.ID = uuid.New()
	vErr := k.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

func (k *AgentMemory) AfterSave(tx *gorm.DB) (err error) {
	vErr := k.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

// VALIDATE
func (k AgentMemory) Validate() error {
	v := validator.New()
	return v.Struct(k)
}
