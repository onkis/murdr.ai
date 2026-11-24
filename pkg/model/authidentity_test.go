package model_test

import (
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestAuthIdentityMigrationCreatesIndexes(t *testing.T) {
	require.True(t, database.DB.Migrator().HasTable(&model.AuthIdentity{}))
	require.True(t, database.DB.Migrator().HasIndex(
		&model.AuthIdentity{},
		"idx_auth_identity_provider_issuer_subject",
	))
	require.True(t, database.DB.Migrator().HasIndex(
		&model.AuthIdentity{},
		"idx_auth_identity_user_id",
	))
}

func TestAuthIdentityPersistsProviderSubjectAndOptionalTenant(t *testing.T) {
	user := model.User{Email: "auth-identity-" + uuid.NewString() + "@example.com"}
	require.NoError(t, database.DB.Create(&user).Error)

	tenantID := uuid.NewString()
	identity := model.AuthIdentity{
		UserID:      user.ID,
		Provider:    "microsoft",
		Issuer:      "https://login.microsoftonline.com/" + tenantID + "/v2.0",
		Subject:     uuid.NewString(),
		TenantID:    &tenantID,
		EmailAtLink: user.Email,
	}
	require.NoError(t, database.DB.Create(&identity).Error)
	t.Cleanup(func() {
		database.DB.Where("id = ?", identity.ID).Delete(&model.AuthIdentity{})
		database.DB.Where("id = ?", user.ID).Delete(&model.User{})
	})

	require.NotEqual(t, uuid.Nil, identity.ID)
	require.False(t, identity.CreatedAt.IsZero())
	require.False(t, identity.LastLoginAt.IsZero())

	var persisted model.AuthIdentity
	require.NoError(t, database.DB.First(&persisted, "id = ?", identity.ID).Error)
	require.Equal(t, user.ID, persisted.UserID)
	require.Equal(t, "microsoft", persisted.Provider)
	require.Equal(t, identity.Issuer, persisted.Issuer)
	require.Equal(t, identity.Subject, persisted.Subject)
	require.NotNil(t, persisted.TenantID)
	require.Equal(t, tenantID, *persisted.TenantID)
	require.Equal(t, user.Email, persisted.EmailAtLink)
}

func TestAuthIdentityProviderIssuerSubjectIsUnique(t *testing.T) {
	user := model.User{Email: "auth-identity-unique-" + uuid.NewString() + "@example.com"}
	require.NoError(t, database.DB.Create(&user).Error)

	issuer := "https://accounts.google.com"
	subject := uuid.NewString()
	identity := model.AuthIdentity{
		UserID:      user.ID,
		Provider:    "google",
		Issuer:      issuer,
		Subject:     subject,
		EmailAtLink: user.Email,
	}
	require.NoError(t, database.DB.Create(&identity).Error)
	t.Cleanup(func() {
		database.DB.Where("user_id = ?", user.ID).Delete(&model.AuthIdentity{})
		database.DB.Where("id = ?", user.ID).Delete(&model.User{})
	})

	duplicate := model.AuthIdentity{
		UserID:      user.ID,
		Provider:    identity.Provider,
		Issuer:      issuer,
		Subject:     subject,
		EmailAtLink: user.Email,
	}
	require.Error(t, database.DB.Create(&duplicate).Error)

	otherProvider := model.AuthIdentity{
		UserID:      user.ID,
		Provider:    "microsoft",
		Issuer:      issuer,
		Subject:     subject,
		EmailAtLink: user.Email,
	}
	require.NoError(t, database.DB.Create(&otherProvider).Error)
}

func TestAuthIdentityTenantIsOptional(t *testing.T) {
	user := model.User{Email: "auth-identity-tenant-" + uuid.NewString() + "@example.com"}
	require.NoError(t, database.DB.Create(&user).Error)

	identity := model.AuthIdentity{
		UserID:      user.ID,
		Provider:    "google",
		Issuer:      "https://accounts.google.com",
		Subject:     uuid.NewString(),
		EmailAtLink: user.Email,
	}
	require.NoError(t, database.DB.Create(&identity).Error)
	t.Cleanup(func() {
		database.DB.Where("id = ?", identity.ID).Delete(&model.AuthIdentity{})
		database.DB.Where("id = ?", user.ID).Delete(&model.User{})
	})

	var persisted model.AuthIdentity
	require.NoError(t, database.DB.First(&persisted, "id = ?", identity.ID).Error)
	require.Nil(t, persisted.TenantID)
}
