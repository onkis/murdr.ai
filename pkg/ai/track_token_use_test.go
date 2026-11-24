package ai_test

import (
	"context"
	"testing"

	"tiga-bot/pkg/ai"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTrackTokenUse(t *testing.T) {
	ctx := context.Background()

	orgAndUser, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := orgAndUser.Org.ID

	t.Run("nil db returns error", func(t *testing.T) {
		err := ai.TrackTokenUse(ctx, nil, model.TokenUseTrack{OrgId: orgId})
		assert.EqualError(t, err, "db is nil")
	})

	t.Run("empty feature defaults to other", func(t *testing.T) {
		track := model.TokenUseTrack{
			OrgId:   orgId,
			Feature: "",
			Model:   "gpt-4o",
		}
		require.NoError(t, ai.TrackTokenUse(ctx, database.DB, track))

		var record model.ApiUse
		database.DB.Where("org_id = ? AND feature = ?", orgId, ai.OTHER).Order("created_at DESC").First(&record)
		assert.Equal(t, ai.OTHER, record.Feature)
	})

	t.Run("proxy request uses fixed completion cost and no prompt cost", func(t *testing.T) {
		track := model.TokenUseTrack{
			OrgId:   orgId,
			Feature: ai.PROXY_REQUEST,
		}
		require.NoError(t, ai.TrackTokenUse(ctx, database.DB, track))

		var record model.ApiUse
		database.DB.Where("org_id = ? AND feature = ?", orgId, ai.PROXY_REQUEST).Order("created_at DESC").First(&record)
		assert.InDelta(t, float32(ai.PROXY_REQUEST_COST), record.CompletionCost, 0.000001)
		assert.Equal(t, float32(0), record.PromptCost)
	})

	t.Run("known model maps to model cost", func(t *testing.T) {
		track := model.TokenUseTrack{
			OrgId:            orgId,
			Feature:          ai.AI_FEATURE_OPENHANDS_AGENT,
			Model:            "gpt-4o",
			PromptTokens:     100,
			CompletionTokens: 50,
			TotalTokens:      150,
			CreditsUsed:      5,
		}
		require.NoError(t, ai.TrackTokenUse(ctx, database.DB, track))

		var record model.ApiUse
		database.DB.Where("org_id = ? AND feature = ?", orgId, ai.AI_FEATURE_OPENHANDS_AGENT).Order("created_at DESC").First(&record)
		assert.Equal(t, ai.ModelCost["gpt-4o-prompt"], record.PromptCost)
		assert.Equal(t, ai.ModelCost["gpt-4o-complete"], record.CompletionCost)
		assert.Equal(t, "gpt-4o", record.Model)
		assert.Equal(t, 1, record.CallsMade)
		assert.Equal(t, 100, record.PromptTokens)
		assert.Equal(t, 50, record.CompletionTokens)
		assert.Equal(t, 150, record.TotalTokens)
		assert.Equal(t, 5, record.CreditsUsed)
	})

	t.Run("long-context model over threshold records long rates", func(t *testing.T) {
		track := model.TokenUseTrack{
			OrgId:            orgId,
			Feature:          ai.AI_FEATURE_OPENHANDS_AGENT,
			Model:            "claude-haiku-5-5",
			PromptTokens:     150_000,
			CompletionTokens: 100,
		}
		require.NoError(t, ai.TrackTokenUse(ctx, database.DB, track))

		var record model.ApiUse
		database.DB.Where("org_id = ? AND feature = ?", orgId, ai.AI_FEATURE_OPENHANDS_AGENT).Order("created_at DESC").First(&record)
		assert.Equal(t, ai.LongContextModelCost["claude-haiku-5-5"].Prompt, record.PromptCost)
		assert.Equal(t, ai.LongContextModelCost["claude-haiku-5-5"].Complete, record.CompletionCost)
	})

	t.Run("unknown model gets zero cost from missing map key", func(t *testing.T) {
		track := model.TokenUseTrack{
			OrgId:   orgId,
			Feature: ai.OTHER,
			Model:   "unknown-model-xyz",
		}
		require.NoError(t, ai.TrackTokenUse(ctx, database.DB, track))

		var record model.ApiUse
		database.DB.Where("org_id = ? AND model = ?", orgId, "unknown-model-xyz").Order("created_at DESC").First(&record)
		assert.Equal(t, float32(0), record.PromptCost)
		assert.Equal(t, float32(0), record.CompletionCost)
	})
}
