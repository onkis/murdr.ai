package tigabackend

import (
	"context"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/llmproxy"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"
	"tiga-bot/pkg/util"

	"github.com/stretchr/testify/require"
)

// An org at its max credit budget is rejected by the proxy's OverLimit gate,
// the same path the old plan-tier org limit went through.
func TestOrgBudget_LLMProxyRejects(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	ownerId := setup.Users[0].ID
	ctx := context.Background()
	key := util.OrgSpendingLimitRedisKey(orgId)
	require.NoError(t, database.REDIS.Del(ctx, key).Err())
	t.Cleanup(func() { database.REDIS.Del(ctx, key) })

	require.NoError(t, database.DB.Model(&model.Org{}).Where("id = ?", orgId).
		Update("max_credit_budget", 100).Error)
	agent := model.AgentConfig{OrgId: orgId, UserId: ownerId, Name: "budget agent"}
	require.NoError(t, database.DB.Create(&agent).Error)
	ac := llmproxy.AgentCtx{AgentID: agent.ID, OrgID: orgId, UserID: ownerId}

	over, err := New().OverLimit(ctx, ac)
	require.NoError(t, err)
	require.False(t, over, "nothing spent yet")

	require.NoError(t, database.DB.Create(&model.ApiUse{OrgId: orgId, CreditsUsed: 100}).Error)
	_, err = util.RefreshOrgSpendingLimitCache(ctx, database.DB, database.REDIS, orgId)
	require.NoError(t, err)

	over, err = New().OverLimit(ctx, ac)
	require.NoError(t, err)
	require.True(t, over, "org at its budget")
}
