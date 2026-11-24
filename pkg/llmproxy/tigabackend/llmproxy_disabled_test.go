package tigabackend

import (
	"context"
	"strings"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/stretchr/testify/require"
)

// Org.LLMProxyDisabled is the org-level kill switch: a valid agent token is
// accepted until the flag is set, then rejected.
func TestAuthenticate_OrgLLMProxyDisabledRejects(t *testing.T) {
	t.Setenv("LLM_PROXY_TOKEN_SECRET", strings.Repeat("k", 32))
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID

	agent := model.AgentConfig{OrgId: orgId, UserId: setup.Users[0].ID, Name: "kill switch agent"}
	require.NoError(t, database.DB.Create(&agent).Error)
	token, err := EnsureAgentToken(&agent)
	require.NoError(t, err)

	ctx := context.Background()
	ac, err := New().Authenticate(ctx, token)
	require.NoError(t, err)
	require.Equal(t, agent.ID, ac.AgentID)

	// Drop the cached positive result so the next call re-reads the org.
	require.NoError(t, database.REDIS.Del(ctx, authCachePrefix+token[:min(len(token), 48)]).Err())
	require.NoError(t, database.DB.Model(&model.Org{}).Where("id = ?", orgId).
		Update("llm_proxy_disabled", true).Error)

	_, err = New().Authenticate(ctx, token)
	require.EqualError(t, err, "llm_proxy_disabled")
}
