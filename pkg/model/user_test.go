package model_test

import (
	"strings"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestUserEmailLowercasedOnSave(t *testing.T) {
	email := "Mixed.Case-" + uuid.NewString() + "@Example.com"
	user := model.User{Name: "Mixed", Email: email}
	require.NoError(t, database.DB.Create(&user).Error)

	stored := model.User{}
	require.NoError(t, database.DB.Where("id = ?", user.ID).First(&stored).Error)
	require.Equal(t, strings.ToLower(email), stored.Email)
}

func TestFindUserByEmailIsCaseInsensitive(t *testing.T) {
	email := "finder-" + uuid.NewString() + "@example.com"
	user := model.User{Name: "Finder", Email: email}
	require.NoError(t, database.DB.Create(&user).Error)

	found, err := model.FindUserByEmail(database.DB, "  "+strings.ToUpper(email)+" ")
	require.NoError(t, err)
	require.Equal(t, user.ID, found.ID)

	_, err = model.FindUserByEmail(database.DB, "")
	require.Error(t, err)
}

func TestCreateOrgUserAddsVerifiedMember(t *testing.T) {
	org, err := model.CreateOrg(database.DB, "Create Org User")
	require.NoError(t, err)

	email := "member-" + uuid.NewString() + "@example.com"
	user, err := model.CreateOrgUser(database.DB, org.ID, "Member", email)
	require.NoError(t, err)
	require.True(t, user.IsEmailVerified)

	role := model.Role{}
	require.NoError(t, database.DB.Where("org_id = ? AND user_id = ?", org.ID, user.ID).First(&role).Error)
	require.False(t, role.IsAdmin)
	require.False(t, role.Permissions.IsAgentAdmin)

	_, err = model.CreateOrgUser(database.DB, org.ID, "Member", strings.ToUpper(email))
	require.EqualError(t, err, "role conflict")
}
