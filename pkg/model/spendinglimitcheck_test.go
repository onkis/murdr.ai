package model_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"tiga-bot/pkg/creditusage"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestCheckAgentAndUserSpendingLimit(t *testing.T) {
	now := time.Now()
	overDaily := model.UserCreditLimitSettings{DailyLimit: 10, DailyLimitEnabled: true}

	t.Run("agent under its limit but owner over theirs", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, overDaily)
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{})
		insertAgentApiUse(t, orgId, ac.ID, 20, now)

		err := model.CheckAgentAndUserSpendingLimit(context.Background(), database.DB, database.REDIS, orgId, ac.ID, "")
		require.ErrorIs(t, err, creditusage.ErrUserHasReachedCreditLimit)
	})

	t.Run("agent over its own limit keeps today's error", func(t *testing.T) {
		orgId, userId := freshUser(t)
		ac := newTestAgentConfig(t, orgId, userId, model.AgentCreditLimitSettings{DailyLimit: 5, DailyLimitEnabled: true})
		insertAgentApiUse(t, orgId, ac.ID, 20, now)

		err := model.CheckAgentAndUserSpendingLimit(context.Background(), database.DB, database.REDIS, orgId, ac.ID, "")
		require.ErrorIs(t, err, creditusage.ErrOrgHasReachedCreditLimit)
		require.ErrorIs(t, err, creditusage.ErrAgentHasReachedCreditLimit)
		require.False(t, errors.Is(err, creditusage.ErrUserHasReachedCreditLimit))
	})

	t.Run("no agent, user from ctx over the limit", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, overDaily)
		insertUserApiUse(t, orgId, userId, 20, now)

		ctx := creditusage.WithUserId(context.Background(), userId)
		err := model.CheckAgentAndUserSpendingLimit(ctx, database.DB, database.REDIS, orgId, uuid.Nil, "")
		require.ErrorIs(t, err, creditusage.ErrUserHasReachedCreditLimit)
	})

	t.Run("email reply is exempt", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, overDaily)
		insertUserApiUse(t, orgId, userId, 20, now)

		ctx := creditusage.WithUserId(context.Background(), userId)
		err := model.CheckAgentAndUserSpendingLimit(ctx, database.DB, database.REDIS, orgId, uuid.Nil, creditusage.FeatureEmailReply)
		require.NoError(t, err)
	})

	t.Run("no agent and no user is allowed", func(t *testing.T) {
		orgId, _ := freshUser(t)
		err := model.CheckAgentAndUserSpendingLimit(context.Background(), database.DB, database.REDIS, orgId, uuid.Nil, "test_feature")
		require.NoError(t, err)
	})

	t.Run("unlimited user is allowed", func(t *testing.T) {
		orgId, userId := freshUser(t)
		insertUserApiUse(t, orgId, userId, 1_000_000, now)
		ctx := creditusage.WithUserId(context.Background(), userId)
		err := model.CheckAgentAndUserSpendingLimit(ctx, database.DB, database.REDIS, orgId, uuid.Nil, "")
		require.NoError(t, err)
	})

	t.Run("owner check for an already-loaded agent", func(t *testing.T) {
		orgId, userId := freshUser(t)
		setUserCreditLimits(t, userId, orgId, overDaily)
		insertUserApiUse(t, orgId, userId, 20, now)
		err := model.CheckUserSpendingLimitForOwner(context.Background(), database.DB, database.REDIS, orgId, userId, "")
		require.ErrorIs(t, err, creditusage.ErrUserHasReachedCreditLimit)
	})
}
