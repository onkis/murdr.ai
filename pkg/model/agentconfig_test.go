package model_test

import (
	"context"
	"strconv"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"
	"tiga-bot/pkg/tigaredis"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func newTestAgentConfig(t *testing.T, orgId, userId uuid.UUID, limits model.AgentCreditLimitSettings) model.AgentConfig {
	t.Helper()
	ac := model.AgentConfig{
		OrgId:        orgId,
		UserId:       userId,
		Name:         "test agent",
		CreditLimits: limits,
	}
	require.NoError(t, database.DB.Create(&ac).Error)
	return ac
}

func newTestAgentConfigWithStatus(t *testing.T, orgId, userId uuid.UUID, status int) model.AgentConfig {
	t.Helper()
	ac := model.AgentConfig{
		OrgId:  orgId,
		UserId: userId,
		Name:   "test agent",
		Status: status,
	}
	require.NoError(t, database.DB.Create(&ac).Error)
	return ac
}

func insertAgentApiUse(t *testing.T, orgId uuid.UUID, agentId uuid.UUID, creditsUsed int, createdAt time.Time) {
	t.Helper()
	use := model.ApiUse{
		OrgId:       orgId,
		AgentId:     uuid.NullUUID{UUID: agentId, Valid: true},
		CreditsUsed: creditsUsed,
	}
	require.NoError(t, database.DB.Table("api_uses").Create(&use).Error)
	require.NoError(t, database.DB.Table("api_uses").Where("id = ?", use.ID).Update("created_at", createdAt).Error)
}

func insertAgentApiUseWithFeature(t *testing.T, orgId uuid.UUID, agentId uuid.UUID, feature string, creditsUsed int, createdAt time.Time) {
	t.Helper()
	use := model.ApiUse{
		OrgId:       orgId,
		AgentId:     uuid.NullUUID{UUID: agentId, Valid: true},
		Feature:     feature,
		CreditsUsed: creditsUsed,
	}
	require.NoError(t, database.DB.Table("api_uses").Create(&use).Error)
	require.NoError(t, database.DB.Table("api_uses").Where("id = ?", use.ID).Update("created_at", createdAt).Error)
}

func TestHasAgentReachedSpendingLimit(t *testing.T) {
	ctx := context.Background()
	orgAndUser, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := orgAndUser.Org.ID
	userId := orgAndUser.Users[0].ID

	now := time.Now()

	t.Run("no usage returns false", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		reached, status, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.False(t, reached)
		require.False(t, status.IsDailyLimitExceeded)
		require.False(t, status.IsWeeklyLimitExceeded)
		require.False(t, status.IsAbsoluteLimitExceeded)
	})

	t.Run("usage under all limits returns false", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{
			DailyLimit:    1000,
			WeeklyLimit:   5000,
			AbsoluteLimit: 10000,
		})
		insertAgentApiUse(t, orgId, ac.ID, 100, now)

		reached, status, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.False(t, reached)
		require.False(t, status.Reached())
	})

	t.Run("daily limit hit trips it", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{
			DailyLimit:    500,
			WeeklyLimit:   5000,
			AbsoluteLimit: 10000,
		})
		insertAgentApiUse(t, orgId, ac.ID, 500, now)

		reached, status, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.True(t, reached)
		require.True(t, status.IsDailyLimitExceeded)
		require.False(t, status.IsWeeklyLimitExceeded)
		require.False(t, status.IsAbsoluteLimitExceeded)
	})

	t.Run("unset daily limit defaults to 35000", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		insertAgentApiUse(t, orgId, ac.ID, 30000, now)

		reached, status, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.False(t, reached, "30000 < default 35000 daily limit")
		require.False(t, status.IsDailyLimitExceeded)

		insertAgentApiUse(t, orgId, ac.ID, 5000, now)
		reached, status, err = ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.True(t, reached, "35000 >= default 35000 daily limit")
		require.True(t, status.IsDailyLimitExceeded)
	})

	t.Run("weekly limit hit trips it even when daily doesn't", func(t *testing.T) {
		// Daily/weekly are calendar windows (midnight daily, Sunday weekly) in
		// model.DefaultCreditWindowTimezone, not rolling windows — so "a
		// different day" only lands in the same calendar week once at least
		// one day has elapsed since the week started. Skip on the rare run
		// where "now" is too close to the start of the week for such a
		// timestamp to exist (e.g. shortly after Sunday midnight).
		loc, err := time.LoadLocation(model.DefaultCreditWindowTimezone)
		require.NoError(t, err)
		localNow := now.In(loc)
		dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		weekStart := dayStart.AddDate(0, 0, -int(dayStart.Weekday()))
		yesterday := dayStart.Add(-1 * time.Hour)
		if yesterday.Before(weekStart) {
			t.Skip("too close to the start of the calendar week to construct a same-week, different-day timestamp")
		}

		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{
			DailyLimit:  1000,
			WeeklyLimit: 600,
		})
		// Spread across two calendar days (but the same calendar week) so the
		// daily window doesn't trip, but the weekly window sums both.
		insertAgentApiUse(t, orgId, ac.ID, 300, yesterday)
		insertAgentApiUse(t, orgId, ac.ID, 300, now)

		reached, status, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.True(t, reached)
		require.False(t, status.IsDailyLimitExceeded)
		require.True(t, status.IsWeeklyLimitExceeded)
		require.False(t, status.IsAbsoluteLimitExceeded)
	})

	t.Run("zero weekly and absolute limits are unlimited", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{
			DailyLimit: 100000, // high enough to not trip
		})
		insertAgentApiUse(t, orgId, ac.ID, 50000, now.Add(-72*time.Hour))

		reached, status, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.False(t, reached)
		require.False(t, status.Reached())
	})

	t.Run("absolute limit is currently ignored", func(t *testing.T) {
		// Absolute-limit enforcement is disabled for now (see includeAbsolute
		// in HasAgentReachedSpendingLimit), so even usage well past the
		// configured absolute limit should not trip anything.
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{
			DailyLimit:    100000,
			WeeklyLimit:   100000,
			AbsoluteLimit: 700,
		})
		insertAgentApiUse(t, orgId, ac.ID, 400, now.Add(-30*24*time.Hour))
		insertAgentApiUse(t, orgId, ac.ID, 400, now)

		reached, status, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.False(t, reached)
		require.False(t, status.IsDailyLimitExceeded)
		require.False(t, status.IsWeeklyLimitExceeded)
		require.False(t, status.IsAbsoluteLimitExceeded, "absolute limit checking is disabled for now")
	})

	t.Run("daily limit trips even though absolute is also over (but ignored)", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{
			DailyLimit:    300,
			WeeklyLimit:   100000,
			AbsoluteLimit: 700,
		})
		insertAgentApiUse(t, orgId, ac.ID, 400, now.Add(-30*24*time.Hour))
		insertAgentApiUse(t, orgId, ac.ID, 400, now)

		reached, status, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.True(t, reached)
		require.True(t, status.IsDailyLimitExceeded, "400 today >= 300 daily limit")
		require.False(t, status.IsWeeklyLimitExceeded)
		require.False(t, status.IsAbsoluteLimitExceeded, "800 all-time >= 700 absolute limit, but absolute checking is disabled for now")
	})

	t.Run("usage from a different agent is excluded", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{DailyLimit: 100})
		otherAc := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		insertAgentApiUse(t, orgId, otherAc.ID, 1000, now)

		reached, _, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.False(t, reached)
	})

	t.Run("usage from a different org is excluded", func(t *testing.T) {
		otherOrgAndUser, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)

		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{DailyLimit: 100})
		insertAgentApiUse(t, otherOrgAndUser.Org.ID, ac.ID, 1000, now)

		reached, _, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.False(t, reached)
	})

	t.Run("one credit under the daily limit does not trip it", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{DailyLimit: 500})
		insertAgentApiUse(t, orgId, ac.ID, 499, now)

		reached, _, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.False(t, reached)
	})

	t.Run("multiple usage rows in the window are summed", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{DailyLimit: 500})
		insertAgentApiUse(t, orgId, ac.ID, 200, now)
		insertAgentApiUse(t, orgId, ac.ID, 200, now)
		insertAgentApiUse(t, orgId, ac.ID, 100, now)

		reached, status, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.True(t, reached, "200+200+100 == 500 daily limit")
		require.True(t, status.IsDailyLimitExceeded)
	})

	t.Run("validation errors", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})

		_, _, err := ac.HasAgentReachedSpendingLimit(nil, database.DB, database.REDIS)
		require.EqualError(t, err, "ctx is nil | util.go#hasAgentReachedSpendingLimit")

		_, _, err = ac.HasAgentReachedSpendingLimit(ctx, nil, database.REDIS)
		require.EqualError(t, err, "db is nil | util.go#hasAgentReachedSpendingLimit")

		_, _, err = ac.HasAgentReachedSpendingLimit(ctx, database.DB, nil)
		require.EqualError(t, err, "redisClient is nil | util.go#hasAgentReachedSpendingLimit")

		noOrg := model.AgentConfig{ID: uuid.New()}
		_, _, err = noOrg.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.EqualError(t, err, "agent orgId is nil | util.go#hasAgentReachedSpendingLimit")

		unsaved := model.AgentConfig{OrgId: orgId}
		_, _, err = unsaved.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.EqualError(t, err, "agent id is nil | util.go#hasAgentReachedSpendingLimit")
	})

	t.Run("caches under-limit flag when comfortably under both daily and weekly limits", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{
			DailyLimit:  50000,
			WeeklyLimit: 50000,
		})
		insertAgentApiUse(t, orgId, ac.ID, 100, now)

		_, _, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)

		key := tigaredis.AgentIsUnderLimit(ac.ID)
		t.Cleanup(func() { database.REDIS.Del(ctx, key) })

		val, redisErr := database.REDIS.Get(ctx, key).Result()
		require.NoError(t, redisErr)
		underLimit, parseErr := strconv.ParseBool(val)
		require.NoError(t, parseErr)
		require.True(t, underLimit)
	})

	t.Run("trusts a cached under-limit flag instead of recomputing spend", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{
			DailyLimit: 100,
		})
		// Usage that would trip the (very low) daily limit if actually summed.
		insertAgentApiUse(t, orgId, ac.ID, 1000, now)

		key := tigaredis.AgentIsUnderLimit(ac.ID)
		require.NoError(t, database.REDIS.Set(ctx, key, true, time.Minute).Err())
		t.Cleanup(func() { database.REDIS.Del(ctx, key) })

		reached, status, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)
		require.False(t, reached, "cached under-limit flag should short-circuit the spend check")
		require.False(t, status.Reached())
	})

	t.Run("falls back to querying Postgres when the cache value is corrupt", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{
			DailyLimit: 100,
		})
		insertAgentApiUse(t, orgId, ac.ID, 1000, now) // exceeds the daily limit

		key := tigaredis.AgentIsUnderLimit(ac.ID)
		require.NoError(t, database.REDIS.Set(ctx, key, "not-a-bool", time.Minute).Err())
		t.Cleanup(func() { database.REDIS.Del(ctx, key) })

		reached, status, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err, "a corrupt cache value should not surface as an error")
		require.True(t, reached, "should fall through to Postgres and find the limit exceeded")
		require.True(t, status.IsDailyLimitExceeded)
	})

	t.Run("does not cache under-limit flag when within 10,000 credits of the daily limit", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{
			DailyLimit:  15000,
			WeeklyLimit: 50000,
		})
		insertAgentApiUse(t, orgId, ac.ID, 6000, now) // 9000 remaining, <= 10,000 buffer

		_, _, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)

		key := tigaredis.AgentIsUnderLimit(ac.ID)
		_, redisErr := database.REDIS.Get(ctx, key).Result()
		require.ErrorIs(t, redisErr, redis.Nil)
	})

	t.Run("no weekly limit configured still caches when comfortably under the daily limit", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{
			DailyLimit: 50000,
		})
		insertAgentApiUse(t, orgId, ac.ID, 100, now)

		_, _, err := ac.HasAgentReachedSpendingLimit(ctx, database.DB, database.REDIS)
		require.NoError(t, err)

		key := tigaredis.AgentIsUnderLimit(ac.ID)
		t.Cleanup(func() { database.REDIS.Del(ctx, key) })

		val, redisErr := database.REDIS.Get(ctx, key).Result()
		require.NoError(t, redisErr)
		underLimit, parseErr := strconv.ParseBool(val)
		require.NoError(t, parseErr)
		require.True(t, underLimit)
	})
}

func TestCreditsSpentBreakdown(t *testing.T) {
	orgAndUser, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := orgAndUser.Org.ID
	userId := orgAndUser.Users[0].ID

	now := time.Now()

	t.Run("no usage returns zeroed rollup and empty breakdowns", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		rollup, err := ac.CreditsSpentBreakdown(database.DB)
		require.NoError(t, err)
		require.Equal(t, int64(0), rollup.Daily)
		require.Equal(t, int64(0), rollup.Weekly)
		require.Equal(t, int64(0), rollup.Absolute)
		require.Empty(t, rollup.ByFeatureDaily)
		require.Empty(t, rollup.ByFeatureWeekly)
		require.Empty(t, rollup.ByFeatureAbsolute)
	})

	t.Run("aggregate matches the sum across features and each window orders by its own credits desc", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "web_search", 100, now)
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "web_search", 50, now)
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "openhands_agent", 400, now)

		rollup, err := ac.CreditsSpentBreakdown(database.DB)
		require.NoError(t, err)
		require.Equal(t, int64(550), rollup.Daily)
		require.Equal(t, int64(550), rollup.Weekly)
		require.Equal(t, int64(550), rollup.Absolute)

		for _, byFeature := range [][]model.AgentFeatureCredit{rollup.ByFeatureDaily, rollup.ByFeatureWeekly, rollup.ByFeatureAbsolute} {
			require.Len(t, byFeature, 2)
			require.Equal(t, "openhands_agent", byFeature[0].Feature)
			require.Equal(t, int64(400), byFeature[0].Credits)
			require.Equal(t, "web_search", byFeature[1].Feature)
			require.Equal(t, int64(150), byFeature[1].Credits)
		}
	})

	t.Run("daily, weekly, and all-time breakdowns differ per feature", func(t *testing.T) {
		loc, err := time.LoadLocation(model.DefaultCreditWindowTimezone)
		require.NoError(t, err)
		localNow := now.In(loc)
		dayStart := time.Date(localNow.Year(), localNow.Month(), localNow.Day(), 0, 0, 0, 0, loc)
		weekStart := dayStart.AddDate(0, 0, -int(dayStart.Weekday()))
		yesterday := dayStart.Add(-1 * time.Hour)
		if yesterday.Before(weekStart) {
			t.Skip("too close to the start of the calendar week to construct a same-week, different-day timestamp")
		}

		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		// Same calendar week, different calendar day: counts toward weekly
		// and absolute, but not daily.
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "web_search", 200, yesterday)
		// Outside the calendar week entirely: counts toward absolute only.
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "old-feature", 300, now.Add(-30*24*time.Hour))
		// Today: counts toward all three windows.
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "web_search", 100, now)

		rollup, err := ac.CreditsSpentBreakdown(database.DB)
		require.NoError(t, err)
		require.Equal(t, int64(100), rollup.Daily)
		require.Equal(t, int64(300), rollup.Weekly)
		require.Equal(t, int64(600), rollup.Absolute)

		require.Equal(t, []model.AgentFeatureCredit{{Feature: "web_search", Credits: 100}}, rollup.ByFeatureDaily)
		require.Equal(t, []model.AgentFeatureCredit{{Feature: "web_search", Credits: 300}}, rollup.ByFeatureWeekly)
		require.ElementsMatch(t, []model.AgentFeatureCredit{
			{Feature: "web_search", Credits: 300},
			{Feature: "old-feature", Credits: 300},
		}, rollup.ByFeatureAbsolute)
	})

	t.Run("usage from a different agent is excluded", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		otherAc := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		insertAgentApiUseWithFeature(t, orgId, otherAc.ID, "web_search", 1000, now)

		rollup, err := ac.CreditsSpentBreakdown(database.DB)
		require.NoError(t, err)
		require.Equal(t, int64(0), rollup.Absolute)
		require.Empty(t, rollup.ByFeatureAbsolute)
	})

	t.Run("usage from a different org is excluded", func(t *testing.T) {
		otherOrgAndUser, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)

		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		insertAgentApiUseWithFeature(t, otherOrgAndUser.Org.ID, ac.ID, "web_search", 1000, now)

		rollup, err := ac.CreditsSpentBreakdown(database.DB)
		require.NoError(t, err)
		require.Equal(t, int64(0), rollup.Absolute)
		require.Empty(t, rollup.ByFeatureAbsolute)
	})

	t.Run("a feature with zero credits_used is excluded from the breakdown but not the total", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "zero-cost-feature", 0, now)
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "web_search", 50, now)

		rollup, err := ac.CreditsSpentBreakdown(database.DB)
		require.NoError(t, err)
		require.Equal(t, int64(50), rollup.Daily)
		require.Equal(t, []model.AgentFeatureCredit{{Feature: "web_search", Credits: 50}}, rollup.ByFeatureDaily)
	})

	t.Run("features tied on credits within a window are both included regardless of order", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "web_search", 100, now)
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "openhands_agent", 100, now)

		rollup, err := ac.CreditsSpentBreakdown(database.DB)
		require.NoError(t, err)
		require.Equal(t, int64(200), rollup.Daily)
		require.ElementsMatch(t, []model.AgentFeatureCredit{
			{Feature: "web_search", Credits: 100},
			{Feature: "openhands_agent", Credits: 100},
		}, rollup.ByFeatureDaily)
	})

	t.Run("more than two features are all listed and sorted credits-descending", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "a-feature", 10, now)
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "b-feature", 40, now)
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "c-feature", 30, now)
		insertAgentApiUseWithFeature(t, orgId, ac.ID, "d-feature", 20, now)

		rollup, err := ac.CreditsSpentBreakdown(database.DB)
		require.NoError(t, err)
		require.Equal(t, []model.AgentFeatureCredit{
			{Feature: "b-feature", Credits: 40},
			{Feature: "c-feature", Credits: 30},
			{Feature: "d-feature", Credits: 20},
			{Feature: "a-feature", Credits: 10},
		}, rollup.ByFeatureDaily)
	})
}

// TestGetAgentIdsFromBulkActionFilter covers select_all resolution directly,
// in particular the filterUserId/status params — added so a bulk action's
// "select all" can be scoped to the same owner/status filters the list view
// (ListOpenHandsAgents) applies, instead of resolving to every org agent
// matching just search_term. See pkg/handlers/openhands_test.go for the
// end-to-end coverage of these same filters through the bulk-* HTTP handlers.
func TestGetAgentIdsFromBulkActionFilter(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	org := setup.Org
	alice := setup.Users[0]
	bob := setup.Users[1]

	t.Run("selectAll false returns explicit ids verbatim, ignoring every filter", func(t *testing.T) {
		explicit := uuid.New()
		ids, err := model.GetAgentIdsFromBulkActionFilter(
			database.DB, org.ID, alice.ID, []uuid.UUID{explicit}, nil, "ignored-search-term", false, true, bob.ID, intPtrTest(model.OH_AGENT_STATUS_ERRORED),
		)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{explicit}, ids)
	})

	t.Run("selectAll false and no explicit ids returns empty, not an error", func(t *testing.T) {
		ids, err := model.GetAgentIdsFromBulkActionFilter(
			database.DB, org.ID, alice.ID, nil, nil, "", false, true, uuid.Nil, nil,
		)
		require.NoError(t, err)
		require.Empty(t, ids)
	})

	t.Run("selectAll with no filters resolves to every org agent, admin", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]
		bob := setup.Users[1]

		a := newTestAgentConfig(t, org.ID, alice.ID, model.AgentCreditLimitSettings{})
		b := newTestAgentConfig(t, org.ID, bob.ID, model.AgentCreditLimitSettings{})

		ids, err := model.GetAgentIdsFromBulkActionFilter(
			database.DB, org.ID, alice.ID, nil, nil, "", true, true, uuid.Nil, nil,
		)
		require.NoError(t, err)
		require.ElementsMatch(t, []uuid.UUID{a.ID, b.ID}, ids)
	})

	t.Run("filterUserId narrows selectAll to a single owner, org-wide admin", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]
		bob := setup.Users[1]

		aliceAgent := newTestAgentConfig(t, org.ID, alice.ID, model.AgentCreditLimitSettings{})
		newTestAgentConfig(t, org.ID, bob.ID, model.AgentCreditLimitSettings{})

		ids, err := model.GetAgentIdsFromBulkActionFilter(
			database.DB, org.ID, alice.ID, nil, nil, "", true, true, alice.ID, nil,
		)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{aliceAgent.ID}, ids)
	})

	t.Run("status narrows selectAll to matching-status agents only", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]

		running := newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_RUNNING)
		newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_ERRORED)

		ids, err := model.GetAgentIdsFromBulkActionFilter(
			database.DB, org.ID, alice.ID, nil, nil, "", true, true, uuid.Nil, intPtrTest(model.OH_AGENT_STATUS_RUNNING),
		)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{running.ID}, ids)
	})

	t.Run("status filter of 0 (notfound) is not confused with 'no filter'", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]

		notfound := newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_NOTFOUND)
		newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_RUNNING)

		ids, err := model.GetAgentIdsFromBulkActionFilter(
			database.DB, org.ID, alice.ID, nil, nil, "", true, true, uuid.Nil, intPtrTest(model.OH_AGENT_STATUS_NOTFOUND),
		)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{notfound.ID}, ids)
	})

	t.Run("filterUserId and status combine as AND", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]
		bob := setup.Users[1]

		match := newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_RUNNING)
		newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_ERRORED) // wrong status
		newTestAgentConfigWithStatus(t, org.ID, bob.ID, model.OH_AGENT_STATUS_RUNNING)   // wrong owner

		ids, err := model.GetAgentIdsFromBulkActionFilter(
			database.DB, org.ID, alice.ID, nil, nil, "", true, true, alice.ID, intPtrTest(model.OH_AGENT_STATUS_RUNNING),
		)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{match.ID}, ids)
	})

	t.Run("filterUserId/status combine with searchTerm and excludedAgentIds", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]

		match := newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_RUNNING)
		match.Name = "renamed-to-match-filter"
		require.NoError(t, database.DB.Save(&match).Error)

		wrongName := newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_RUNNING)
		excluded := newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_RUNNING)
		excluded.Name = "renamed-to-match-filter-excluded"
		require.NoError(t, database.DB.Save(&excluded).Error)

		ids, err := model.GetAgentIdsFromBulkActionFilter(
			database.DB, org.ID, alice.ID, nil, []uuid.UUID{excluded.ID}, "renamed-to-match-filter", true, true, alice.ID, intPtrTest(model.OH_AGENT_STATUS_RUNNING),
		)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{match.ID}, ids)
		require.NotContains(t, ids, wrongName.ID)
		require.NotContains(t, ids, excluded.ID)
	})

	t.Run("soft-deleted agents are excluded even when they match the filter", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]

		kept := newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_RUNNING)
		deleted := newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_RUNNING)
		require.NoError(t, database.DB.Delete(&deleted).Error)

		ids, err := model.GetAgentIdsFromBulkActionFilter(
			database.DB, org.ID, alice.ID, nil, nil, "", true, true, uuid.Nil, intPtrTest(model.OH_AGENT_STATUS_RUNNING),
		)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{kept.ID}, ids)
	})

	t.Run("non-admin caller scoping still applies on top of filterUserId/status", func(t *testing.T) {
		setup, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		org := setup.Org
		alice := setup.Users[0]
		bob := setup.Users[1]

		aliceAgent := newTestAgentConfigWithStatus(t, org.ID, alice.ID, model.OH_AGENT_STATUS_RUNNING)
		newTestAgentConfigWithStatus(t, org.ID, bob.ID, model.OH_AGENT_STATUS_RUNNING)

		// Non-admin (isAgentAdmin=false): the caller's own userId scoping and
		// the filterUserId scoping both apply and AND together. Requesting a
		// filterUserId that happens to equal the caller's own id still works.
		ids, err := model.GetAgentIdsFromBulkActionFilter(
			database.DB, org.ID, alice.ID, nil, nil, "", true, false, alice.ID, nil,
		)
		require.NoError(t, err)
		require.Equal(t, []uuid.UUID{aliceAgent.ID}, ids)

		// Requesting a filterUserId that differs from the caller's own id is
		// self-contradictory scoping — the caller-id and filterUserId Where
		// clauses AND together and can never both match, so this must resolve
		// to nothing rather than leaking another owner's agents.
		ids, err = model.GetAgentIdsFromBulkActionFilter(
			database.DB, org.ID, alice.ID, nil, nil, "", true, false, bob.ID, nil,
		)
		require.NoError(t, err)
		require.Empty(t, ids, "a non-admin's caller-id scoping must never be widened by filterUserId")
	})
}

func intPtrTest(n int) *int { return &n }
