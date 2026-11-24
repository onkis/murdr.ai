package model_test

import (
	"context"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"
	"tiga-bot/pkg/tigaredis"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func insertUserApiUse(t *testing.T, orgId, userId uuid.UUID, creditsUsed int, createdAt time.Time) {
	t.Helper()
	use := model.ApiUse{
		OrgId:       orgId,
		UserId:      uuid.NullUUID{UUID: userId, Valid: true},
		CreditsUsed: creditsUsed,
	}
	require.NoError(t, database.DB.Create(&use).Error)
	require.NoError(t, database.DB.Table("api_uses").Where("id = ?", use.ID).Update("created_at", createdAt).Error)
}

// freshUser returns a user/org pair with no spend, so subtests don't share totals.
func freshUser(t *testing.T) (orgId, userId uuid.UUID) {
	t.Helper()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	return setup.Org.ID, setup.Users[0].ID
}

func TestHasUserReachedSpendingLimit(t *testing.T) {
	ctx := context.Background()
	now := time.Now()

	t.Run("unlimited user is never over", func(t *testing.T) {
		orgId, userId := freshUser(t)
		insertUserApiUse(t, orgId, userId, 1_000_000, now)
		reached, status, err := model.HasUserReachedSpendingLimit(ctx, database.DB, database.REDIS, userId, orgId)
		require.NoError(t, err)
		require.False(t, reached)
		require.False(t, status.Reached())
	})

	t.Run("daily limit trips at the cap", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, model.UserCreditLimitSettings{DailyLimit: 100, DailyLimitEnabled: true})
		insertUserApiUse(t, orgId, userId, 99, now)

		reached, _, err := model.HasUserReachedSpendingLimit(ctx, database.DB, database.REDIS, userId, orgId)
		require.NoError(t, err)
		require.False(t, reached)

		insertUserApiUse(t, orgId, userId, 1, now)
		reached, status, err := model.HasUserReachedSpendingLimit(ctx, database.DB, database.REDIS, userId, orgId)
		require.NoError(t, err)
		require.True(t, reached)
		require.True(t, status.IsDailyLimitExceeded)
		require.False(t, status.IsWeeklyLimitExceeded)
	})

	t.Run("weekly limit trips independently", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, model.UserCreditLimitSettings{WeeklyLimit: 50, WeeklyLimitEnabled: true})
		insertUserApiUse(t, orgId, userId, 60, now)
		reached, status, err := model.HasUserReachedSpendingLimit(ctx, database.DB, database.REDIS, userId, orgId)
		require.NoError(t, err)
		require.True(t, reached)
		require.True(t, status.IsWeeklyLimitExceeded)
		require.False(t, status.IsDailyLimitExceeded)
	})

	t.Run("disabled limit ignores its number", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, model.UserCreditLimitSettings{DailyLimit: 1, WeeklyLimit: 1})
		insertUserApiUse(t, orgId, userId, 10, now)
		reached, _, err := model.HasUserReachedSpendingLimit(ctx, database.DB, database.REDIS, userId, orgId)
		require.NoError(t, err)
		require.False(t, reached)
	})

	t.Run("spend in another org does not count", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, model.UserCreditLimitSettings{DailyLimit: 50, DailyLimitEnabled: true})
		insertUserApiUse(t, uuid.New(), userId, 500, now)
		reached, _, err := model.HasUserReachedSpendingLimit(ctx, database.DB, database.REDIS, userId, orgId)
		require.NoError(t, err)
		require.False(t, reached)
	})

	t.Run("spend before today does not count toward daily", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, model.UserCreditLimitSettings{DailyLimit: 50, DailyLimitEnabled: true})
		insertUserApiUse(t, orgId, userId, 500, now.AddDate(0, 0, -2))
		reached, _, err := model.HasUserReachedSpendingLimit(ctx, database.DB, database.REDIS, userId, orgId)
		require.NoError(t, err)
		require.False(t, reached)
	})

	t.Run("spend by an owned agent counts", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, model.UserCreditLimitSettings{DailyLimit: 50, DailyLimitEnabled: true})
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		insertAgentApiUse(t, orgId, ac.ID, 60, now)
		reached, _, err := model.HasUserReachedSpendingLimit(ctx, database.DB, database.REDIS, userId, orgId)
		require.NoError(t, err)
		require.True(t, reached)
	})

	t.Run("plenty of headroom is cached and clearable", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, model.UserCreditLimitSettings{DailyLimit: 10_000, DailyLimitEnabled: true})
		key := tigaredis.UserIsUnderLimit(orgId, userId)

		_, _, err := model.HasUserReachedSpendingLimit(ctx, database.DB, database.REDIS, userId, orgId)
		require.NoError(t, err)
		require.Equal(t, int64(1), database.REDIS.Exists(ctx, key).Val())

		model.ClearUserUnderLimitCache(ctx, database.REDIS, orgId, userId)
		require.Equal(t, int64(0), database.REDIS.Exists(ctx, key).Val())
	})

	t.Run("little headroom is not cached", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, model.UserCreditLimitSettings{DailyLimit: 1_000, DailyLimitEnabled: true})
		insertUserApiUse(t, orgId, userId, 950, now)
		_, _, err := model.HasUserReachedSpendingLimit(ctx, database.DB, database.REDIS, userId, orgId)
		require.NoError(t, err)
		require.Equal(t, int64(0), database.REDIS.Exists(ctx, tigaredis.UserIsUnderLimit(orgId, userId)).Val())
	})
}

func TestUserCreditsSpentByOrg(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	now := time.Now()

	insertUserApiUse(t, orgId, setup.Users[0].ID, 42, now)
	insertUserApiUse(t, orgId, setup.Users[0].ID, 8, now)
	insertUserApiUse(t, orgId, setup.Users[1].ID, 5, now)

	spent, err := model.UserCreditsSpentByOrg(database.DB, orgId)
	require.NoError(t, err)
	require.Equal(t, int64(50), spent[setup.Users[0].ID].Daily)
	require.Equal(t, int64(50), spent[setup.Users[0].ID].Weekly)
	require.Equal(t, int64(5), spent[setup.Users[1].ID].Daily)
	require.Zero(t, spent[setup.Users[2].ID].Daily)
}

func TestCreditWindowResets(t *testing.T) {
	ny, err := time.LoadLocation(model.DefaultCreditWindowTimezone)
	require.NoError(t, err)

	wednesday := time.Date(2026, 10, 7, 15, 0, 0, 0, ny)
	daily, weekly := model.CreditWindowResets(wednesday)
	require.True(t, daily.Equal(time.Date(2026, 10, 8, 0, 0, 0, 0, ny)))
	require.True(t, weekly.Equal(time.Date(2026, 10, 11, 0, 0, 0, 0, ny)))

	sunday := time.Date(2026, 10, 11, 10, 0, 0, 0, ny)
	_, weekly = model.CreditWindowResets(sunday)
	require.True(t, weekly.Equal(time.Date(2026, 10, 18, 0, 0, 0, 0, ny)))
}
