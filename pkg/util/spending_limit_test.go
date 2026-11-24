package util_test

import (
	"context"
	"log"
	"os"
	"testing"
	"time"

	"tiga-bot/pkg/ai"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"
	"tiga-bot/pkg/util"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	util.LoadEnvByPath("../../.env")
	if _, err := testhelper.InitializeTestDatabase(); err != nil {
		log.Fatalf("failed to initialize test database: %v", err)
	}
	os.Exit(m.Run())
}

// trackCredits records spend through ai.TrackTokenUse, as production does.
func trackCredits(t *testing.T, ctx context.Context, orgId uuid.UUID, credits int) {
	t.Helper()
	require.NoError(t, ai.TrackTokenUse(ctx, database.DB, model.TokenUseTrack{
		OrgId:       orgId,
		Feature:     ai.OTHER,
		Model:       "gpt-4o",
		CreditsUsed: credits,
	}))
}

func TestHasOrgReachedSpendingLimit_Validation(t *testing.T) {
	ctx := context.Background()

	t.Run("nil ctx", func(t *testing.T) {
		reached, err := util.HasOrgReachedSpendingLimit(nil, database.DB, database.REDIS, uuid.New()) //nolint:staticcheck
		assert.EqualError(t, err, "ctx is nil")
		assert.False(t, reached)
	})

	t.Run("nil redis client", func(t *testing.T) {
		reached, err := util.HasOrgReachedSpendingLimit(ctx, database.DB, nil, uuid.New())
		assert.EqualError(t, err, "redisClient is nil")
		assert.False(t, reached)
	})

	t.Run("nil org id", func(t *testing.T) {
		reached, err := util.HasOrgReachedSpendingLimit(ctx, database.DB, database.REDIS, uuid.Nil)
		assert.EqualError(t, err, "orgId is nil")
		assert.False(t, reached)
	})
}

// A Redis hit is returned as-is: a nil db proves Postgres is never read.
func TestHasOrgReachedSpendingLimit_RedisHitSkipsDB(t *testing.T) {
	ctx := context.Background()
	orgId := uuid.New()
	key := util.OrgSpendingLimitRedisKey(orgId)
	t.Cleanup(func() { database.REDIS.Del(ctx, key) })

	t.Run("cached true", func(t *testing.T) {
		require.NoError(t, database.REDIS.Set(ctx, key, true, 0).Err())
		reached, err := util.HasOrgReachedSpendingLimit(ctx, nil, database.REDIS, orgId)
		require.NoError(t, err)
		assert.True(t, reached)
	})

	t.Run("cached false", func(t *testing.T) {
		require.NoError(t, database.REDIS.Set(ctx, key, false, 0).Err())
		reached, err := util.HasOrgReachedSpendingLimit(ctx, nil, database.REDIS, orgId)
		require.NoError(t, err)
		assert.False(t, reached)
	})
}

func TestHasOrgReachedSpendingLimit_NilDBOnRedisMissDefaultsToFalse(t *testing.T) {
	ctx := context.Background()
	orgId := uuid.New()
	key := util.OrgSpendingLimitRedisKey(orgId)
	require.NoError(t, database.REDIS.Del(ctx, key).Err())
	t.Cleanup(func() { database.REDIS.Del(ctx, key) })

	reached, err := util.HasOrgReachedSpendingLimit(ctx, nil, database.REDIS, orgId)
	require.NoError(t, err)
	assert.False(t, reached)
}

// The cached answer expires, so a stale value written by a refresh that raced
// a budget change (whose DEL ran first) heals itself instead of lasting forever.
func TestRefreshOrgSpendingLimitCache_SetsTTL(t *testing.T) {
	ctx := context.Background()
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	key := util.OrgSpendingLimitRedisKey(setup.Org.ID)
	t.Cleanup(func() { database.REDIS.Del(ctx, key) })

	_, err = util.RefreshOrgSpendingLimitCache(ctx, database.DB, database.REDIS, setup.Org.ID)
	require.NoError(t, err)

	ttl, err := database.REDIS.TTL(ctx, key).Result()
	require.NoError(t, err)
	assert.Greater(t, ttl, time.Duration(0), "the cached budget answer must expire")
	assert.LessOrEqual(t, ttl, util.OrgSpendingLimitCacheTTL)
}
