package model

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// User is a person who signs in. OIDC sign-ins link to it through
// AuthIdentity (AuthIdentity.UserID); org membership lives on Role.
type User struct {
	ID              uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	Name            string    `gorm:"type:string;size:255;" validate:"max=255" json:"name"`
	Email           string    `gorm:"type:string;size:255;" json:"email" validate:"required,email,min=6,max=255"`
	IsEmailVerified bool      `gorm:"type:boolean;default:false;not null" json:"is_email_verified"`
	// Timezone is the IANA zone a user's agents schedule tasks in by default.
	Timezone  string    `gorm:"type:string;size:255;default:'US/Eastern'" json:"timezone" validate:"max=255"`
	CreatedAt time.Time `gorm:"autoCreateTime"`
	UpdatedAt time.Time `gorm:"autoUpdateTime"`
}

// BeforeSave lowercases the email before any save (create or update)
func (user *User) BeforeSave(tx *gorm.DB) (err error) {
	user.Email = strings.ToLower(user.Email)

	vErr := user.Validate()
	if vErr != nil {
		return vErr
	}

	return
}

// BeforeCreate will set a UUID
func (user *User) BeforeCreate(tx *gorm.DB) (err error) {
	user.ID = uuid.New()
	user.Email = strings.ToLower(user.Email)

	vErr := user.Validate()
	if vErr != nil {
		return vErr
	}

	return
}

func (user *User) AfterSave(tx *gorm.DB) (err error) {
	vErr := user.Validate()
	if vErr != nil {
		return vErr
	}
	return
}

func (l User) Validate() error {
	v := validator.New()
	return v.Struct(l)
}

// NormalizeEmail returns the canonical form used for lookups and storage
// (User hooks lowercase on save, so stored emails are always lowercase).
func NormalizeEmail(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// FindUserByEmail matches email case-insensitively.
// Returns gorm.ErrRecordNotFound when no user matches.
func FindUserByEmail(db *gorm.DB, email string) (User, error) {
	user := User{}
	normalized := NormalizeEmail(email)
	if normalized == "" {
		return user, gorm.ErrRecordNotFound
	}

	err := db.Where("LOWER(email) = ?", normalized).First(&user).Error
	return user, err
}

// CreateOrgUser finds or creates the user for email and adds them to the org
// as a member. The email is treated as verified: whoever adds the user vouches
// for the address. Fails with "role conflict" if they are already a member.
func CreateOrgUser(
	db *gorm.DB,
	orgId uuid.UUID,
	name string,
	email string,
) (User, error) {
	/* 💂 Validation(s) */
	email = NormalizeEmail(email)
	if orgId == uuid.Nil {
		return User{}, errors.New("orgId is nil")
	}
	if name == "" {
		return User{}, errors.New("name is empty")
	}
	if email == "" {
		return User{}, errors.New("email is empty")
	}

	user, findErr := FindUserByEmail(db, email)
	if findErr != nil && errors.Is(findErr, gorm.ErrRecordNotFound) {
		/* Good! Now Create a new user */
		user = User{
			Name:            name,
			Email:           email,
			IsEmailVerified: true,
		}

		createErr := db.Create(&user).Error
		if createErr != nil {
			// Handle validation errors
			_, ok := createErr.(validator.ValidationErrors)
			if ok {
				return User{}, errors.New("failed validation")
			}
			return User{}, createErr
		}
	} else if findErr != nil {
		return User{}, findErr
	}
	if !user.IsEmailVerified {
		if updateErr := db.Model(&user).UpdateColumn("is_email_verified", true).Error; updateErr != nil {
			return User{}, fmt.Errorf("problem marking user email verified: %w", updateErr)
		}
		user.IsEmailVerified = true
	}

	existingRole := Role{}
	existingFindErr := db.Model(&existingRole).
		Where("org_id = ?", orgId).
		Where("user_id = ?", user.ID).
		Where("deleted_at IS NULL").
		First(&existingRole).Error

	if existingFindErr != nil && !errors.Is(existingFindErr, gorm.ErrRecordNotFound) {
		return User{}, fmt.Errorf("problem finding existing role | %w", existingFindErr)
	} else if existingRole.ID != uuid.Nil {
		return User{}, errors.New("role conflict")
	}

	// create role for user
	role := Role{
		OrgId:       orgId,
		UserId:      user.ID,
		IsAdmin:     false,
		Permissions: Permissions{},
	}
	roleCreateErr := db.Model(&role).Save(&role).Error
	if roleCreateErr != nil {
		return User{}, fmt.Errorf("problem creating roles for user %w", roleCreateErr)
	}

	return user, nil
}
