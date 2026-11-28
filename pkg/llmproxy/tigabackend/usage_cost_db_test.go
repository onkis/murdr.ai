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

func recordedUse(t *testing.T, agentID uuid.UUID) model.ApiUse {
	t.Helper()
	use := model.ApiUse{}
	require.NoError(t, database.DB.Where("agent_id = ?", agentID).First(&use).Error)
	return use
}

// A request whose provider reported its own dollar cost (OpenRouter) is
// charged from that cost: 1 USD is 1000 credits. There is no price table for
// those models.
func TestRecordUsage_ChargesFromTheProvidersCost(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	agentID := uuid.New()

	New().RecordUsage(context.Background(), llmproxy.AgentCtx{AgentID: agentID, OrgID: setup.Org.ID}, llmproxy.Usage{
		Model: "openrouter/google/gemini-2.5-pro", PromptTokens: 12000, CompletionTokens: 3000, TotalTokens: 15000, CostUSD: 0.0456,
	})

	use := recordedUse(t, agentID)
	require.Equal(t, 46, use.CreditsUsed)
	require.Equal(t, "openrouter/google/gemini-2.5-pro", use.Model)
	require.Equal(t, 12000, use.PromptTokens)
}

// Without a reported cost the token price table is used, as before.
func TestRecordUsage_WithoutACostUsesTheTokenPrices(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	agentID := uuid.New()

	// An OpenRouter reply that carried no cost has no price row either: it
	// is charged the 1-credit minimum.
	New().RecordUsage(context.Background(), llmproxy.AgentCtx{AgentID: agentID, OrgID: setup.Org.ID}, llmproxy.Usage{
		Model: "openrouter/google/gemini-2.5-pro", PromptTokens: 12000, CompletionTokens: 3000, TotalTokens: 15000,
	})
	require.Equal(t, 1, recordedUse(t, agentID).CreditsUsed)
}
