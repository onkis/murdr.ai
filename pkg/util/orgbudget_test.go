package util_test

import (
	"context"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"
	"tiga-bot/pkg/util"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newBudgetOrg creates a fresh org with the given max credit budget and no
// cached spending-limit state.
func newBudgetOrg(t *testing.T, budget int64) uuid.UUID {
	t.Helper()
	setupResult, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setupResult.Org.ID
	require.NoError(t, database.DB.Model(&model.Org{}).Where("id = ?", orgId).
		Update("max_credit_budget", budget).Error)
	ctx := context.Background()
	key := util.OrgSpendingLimitRedisKey(orgId)
	require.NoError(t, database.REDIS.Del(ctx, key).Err())
	t.Cleanup(func() { database.REDIS.Del(ctx, key) })
	return orgId
}

func TestOrgBudget_ZeroIsUnlimited(t *testing.T) {
	ctx := context.Background()
	orgId := newBudgetOrg(t, 0)
	trackCredits(t, ctx, orgId, 10_000)

	reached, err := util.HasOrgReachedSpendingLimit(ctx, database.DB, database.REDIS, orgId)
	require.NoError(t, err)
	assert.False(t, reached, "a zero budget means no org cap")
}

func TestOrgBudget_Reached(t *testing.T) {
	ctx := context.Background()
	orgId := newBudgetOrg(t, 100)
	trackCredits(t, ctx, orgId, 90)

	reached, err := util.HasOrgReachedSpendingLimit(ctx, database.DB, database.REDIS, orgId)
	require.NoError(t, err)
	assert.False(t, reached, "90 of 100 spent")

	trackCredits(t, ctx, orgId, 20)
	// The usage-accounting cron refreshes the cache for orgs with new usage.
	reached, err = util.RefreshOrgSpendingLimitCache(ctx, database.DB, database.REDIS, orgId)
	require.NoError(t, err)
	assert.True(t, reached, "110 of 100 spent")

	reached, err = util.HasOrgReachedSpendingLimit(ctx, database.DB, database.REDIS, orgId)
	require.NoError(t, err)
	assert.True(t, reached, "cached state now says reached")
}

func TestOrgBudget_ExactlyAtBudgetIsReached(t *testing.T) {
	ctx := context.Background()
	orgId := newBudgetOrg(t, 100)
	trackCredits(t, ctx, orgId, 100)

	reached, err := util.HasOrgReachedSpendingLimit(ctx, database.DB, database.REDIS, orgId)
	require.NoError(t, err)
	assert.True(t, reached)
}

func TestOrgCreditsSpent_IsAllTimeAndPerOrg(t *testing.T) {
	ctx := context.Background()
	orgId := newBudgetOrg(t, 0)
	otherOrgId := newBudgetOrg(t, 0)

	trackCredits(t, ctx, orgId, 30)
	trackCredits(t, ctx, otherOrgId, 999)
	old := model.ApiUse{OrgId: orgId, CreditsUsed: 12}
	require.NoError(t, database.DB.Create(&old).Error)
	require.NoError(t, database.DB.Model(&model.ApiUse{}).Where("id = ?", old.ID).
		Update("created_at", time.Now().AddDate(-3, 0, 0)).Error)

	spent, err := util.OrgCreditsSpent(database.DB, orgId)
	require.NoError(t, err)
	assert.EqualValues(t, 42, spent)

	none, err := util.OrgCreditsSpent(database.DB, uuid.New())
	require.NoError(t, err)
	assert.EqualValues(t, 0, none)
}
