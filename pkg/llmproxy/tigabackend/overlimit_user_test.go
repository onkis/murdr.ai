package tigabackend

import (
	"context"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/llmproxy"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func TestOverLimitChecksAgentOwnerLimit(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	ownerId := setup.Users[0].ID

	agent := model.AgentConfig{OrgId: orgId, UserId: ownerId, Name: "proxy limit agent"}
	require.NoError(t, database.DB.Create(&agent).Error)
	ac := llmproxy.AgentCtx{AgentID: agent.ID, OrgID: orgId, UserID: ownerId}

	over, err := New().OverLimit(context.Background(), ac)
	require.NoError(t, err)
	require.False(t, over, "unlimited owner, idle agent")

	require.NoError(t, database.DB.Model(&model.Role{}).
		Where("user_id = ? AND org_id = ?", ownerId, orgId).
		Update("credit_limits", model.UserCreditLimitSettings{DailyLimit: 10, DailyLimitEnabled: true}).Error)
	use := model.ApiUse{OrgId: orgId, UserId: uuid.NullUUID{UUID: ownerId, Valid: true}, CreditsUsed: 20}
	require.NoError(t, database.DB.Create(&use).Error)

	over, err = New().OverLimit(context.Background(), ac)
	require.NoError(t, err)
	require.True(t, over, "owner over their personal limit")
}
