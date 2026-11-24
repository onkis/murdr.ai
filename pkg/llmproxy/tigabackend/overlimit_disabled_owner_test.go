package tigabackend

import (
	"context"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/llmproxy"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/stretchr/testify/require"
)

// The proxy rejects model calls from an agent whose owner was disabled
// (no live role in the agent's org).
func TestOverLimitRejectsDisabledOwner(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	ownerId := setup.Users[1].ID

	agent := model.AgentConfig{OrgId: orgId, UserId: ownerId, Name: "disabled owner agent"}
	require.NoError(t, database.DB.Create(&agent).Error)
	ac := llmproxy.AgentCtx{AgentID: agent.ID, OrgID: orgId, UserID: ownerId}

	over, err := New().OverLimit(context.Background(), ac)
	require.NoError(t, err)
	require.False(t, over, "live owner")

	// What DisableUser does: soft-delete the role and drop its cache entry.
	require.NoError(t, database.DB.Delete(&model.Role{}, "user_id = ? AND org_id = ?", ownerId, orgId).Error)
	model.ClearLiveRoleCache(context.Background(), database.REDIS, orgId, ownerId)

	over, err = New().OverLimit(context.Background(), ac)
	require.NoError(t, err)
	require.True(t, over, "disabled owner")
}
