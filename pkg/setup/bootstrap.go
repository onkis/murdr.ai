// Package setup creates the first org and admin of a fresh tiga-bot instance.
package setup

import (
	"errors"
	"fmt"
	"log"
	"os"
	"strings"

	"tiga-bot/pkg/model"

	"gorm.io/gorm"
)

var ErrAlreadyBootstrapped = errors.New("instance already bootstrapped")

// bootstrapLockKey serializes concurrent bootstraps (server start-up and the
// admin CLI) so two of them cannot both see zero orgs.
const bootstrapLockKey = 7_102_026

// defaultOrgName is used when BOOTSTRAP_ORG_NAME is unset.
const defaultOrgName = "My Team"

// Bootstrap creates the instance's org, its first user and an admin role
// (IsAdmin + IsAgentAdmin). It fails with ErrAlreadyBootstrapped if any org
// exists. The email is lowercased and trimmed.
func Bootstrap(db *gorm.DB, email, name, orgName string) (model.User, model.Org, error) {
	email = model.NormalizeEmail(email)
	name = strings.TrimSpace(name)
	orgName = strings.TrimSpace(orgName)
	if email == "" {
		return model.User{}, model.Org{}, errors.New("bootstrap: email is required")
	}
	if name == "" {
		return model.User{}, model.Org{}, errors.New("bootstrap: name is required")
	}
	if orgName == "" {
		orgName = defaultOrgName
	}

	var user model.User
	var org model.Org
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Exec("SELECT pg_advisory_xact_lock(?)", bootstrapLockKey).Error; err != nil {
			return fmt.Errorf("bootstrap: lock: %w", err)
		}

		var orgCount int64
		if err := tx.Model(&model.Org{}).Count(&orgCount).Error; err != nil {
			return fmt.Errorf("bootstrap: count orgs: %w", err)
		}
		if orgCount > 0 {
			return ErrAlreadyBootstrapped
		}

		var err error
		org, err = model.CreateOrg(tx, orgName)
		if err != nil {
			return fmt.Errorf("bootstrap: create org: %w", err)
		}

		user, err = model.FindUserByEmail(tx, email)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			user = model.User{Email: email, Name: name, IsEmailVerified: true}
			err = tx.Create(&user).Error
		}
		if err != nil {
			return fmt.Errorf("bootstrap: create user: %w", err)
		}

		role := model.Role{
			UserId:      user.ID,
			OrgId:       org.ID,
			IsAdmin:     true,
			Permissions: model.Permissions{IsAgentAdmin: true},
		}
		if err := tx.Create(&role).Error; err != nil {
			return fmt.Errorf("bootstrap: create role: %w", err)
		}
		return nil
	})
	if err != nil {
		return model.User{}, model.Org{}, err
	}
	return user, org, nil
}

// BootstrapFromEnv bootstraps from BOOTSTRAP_ADMIN_EMAIL, BOOTSTRAP_ADMIN_NAME
// (default: the email's local part) and BOOTSTRAP_ORG_NAME (default
// "My Team"). It does nothing when the email is unset, and an
// already-bootstrapped instance is not an error, so it is safe to run on
// every server start.
func BootstrapFromEnv(db *gorm.DB) error {
	email := strings.TrimSpace(os.Getenv("BOOTSTRAP_ADMIN_EMAIL"))
	if email == "" {
		return nil
	}
	name := strings.TrimSpace(os.Getenv("BOOTSTRAP_ADMIN_NAME"))
	if name == "" {
		// The name is only a display label; fall back to the email's local part.
		name, _, _ = strings.Cut(email, "@")
	}
	user, org, err := Bootstrap(db, email, name, os.Getenv("BOOTSTRAP_ORG_NAME"))
	if errors.Is(err, ErrAlreadyBootstrapped) {
		return nil
	}
	if err != nil {
		return err
	}
	log.Printf("bootstrap: created org %q with admin %s", org.Name, user.Email)
	return nil
}
