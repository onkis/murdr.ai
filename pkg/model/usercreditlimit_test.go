package model_test

import (
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func setUserCreditLimits(t *testing.T, userId, orgId uuid.UUID, limits model.UserCreditLimitSettings) {
	t.Helper()
	require.NoError(t, database.DB.Model(&model.Role{}).
		Where("user_id = ? AND org_id = ?", userId, orgId).
		Update("credit_limits", limits).Error)
}

func TestUserCreditLimitSettings_IsUnlimited(t *testing.T) {
	cases := []struct {
		name      string
		settings  model.UserCreditLimitSettings
		unlimited bool
	}{
		{"zero value", model.UserCreditLimitSettings{}, true},
		{"enabled with zero limit", model.UserCreditLimitSettings{DailyLimitEnabled: true, WeeklyLimitEnabled: true}, true},
		{"disabled with numbers", model.UserCreditLimitSettings{DailyLimit: 10, WeeklyLimit: 20}, true},
		{"daily enforced", model.UserCreditLimitSettings{DailyLimit: 10, DailyLimitEnabled: true}, false},
		{"weekly enforced", model.UserCreditLimitSettings{WeeklyLimit: 20, WeeklyLimitEnabled: true}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			require.Equal(t, c.unlimited, c.settings.IsUnlimited())
		})
	}
}

func TestUserCreditLimitSettings_Scan(t *testing.T) {
	var s model.UserCreditLimitSettings
	require.NoError(t, s.Scan([]byte("{}")))
	require.True(t, s.IsUnlimited())

	s = model.UserCreditLimitSettings{DailyLimit: 3}
	require.NoError(t, s.Scan(nil))
	require.Equal(t, model.UserCreditLimitSettings{}, s)

	require.NoError(t, s.Scan(`{"daily_limit":5,"daily_limit_enabled":true,"weekly_limit":9,"weekly_limit_enabled":false}`))
	require.Equal(t, model.UserCreditLimitSettings{DailyLimit: 5, DailyLimitEnabled: true, WeeklyLimit: 9}, s)
}

func TestLoadUserCreditLimits(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	userId := setup.Users[0].ID

	t.Run("new user defaults to unlimited", func(t *testing.T) {
		limits, err := model.LoadUserCreditLimits(database.DB, setup.Users[1].ID, orgId)
		require.NoError(t, err)
		require.True(t, limits.IsUnlimited())
	})

	t.Run("returns stored limits", func(t *testing.T) {
		want := model.UserCreditLimitSettings{DailyLimit: 5, DailyLimitEnabled: true}
		setUserCreditLimits(t, userId, orgId, want)
		limits, err := model.LoadUserCreditLimits(database.DB, userId, orgId)
		require.NoError(t, err)
		require.Equal(t, want, limits)
	})

	t.Run("other org is unlimited", func(t *testing.T) {
		limits, err := model.LoadUserCreditLimits(database.DB, userId, uuid.New())
		require.NoError(t, err)
		require.True(t, limits.IsUnlimited())
	})

	t.Run("soft-deleted role is unlimited", func(t *testing.T) {
		deletedUser := setup.Users[2].ID
		setUserCreditLimits(t, deletedUser, orgId, model.UserCreditLimitSettings{DailyLimit: 5, DailyLimitEnabled: true})
		require.NoError(t, database.DB.Where("user_id = ? AND org_id = ?", deletedUser, orgId).Delete(&model.Role{}).Error)
		limits, err := model.LoadUserCreditLimits(database.DB, deletedUser, orgId)
		require.NoError(t, err)
		require.True(t, limits.IsUnlimited())
	})
}
