package model_test

import (
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"
)

func createApiUse(t *testing.T, use model.ApiUse) model.ApiUse {
	t.Helper()
	require.NoError(t, database.DB.Create(&use).Error)
	got := model.ApiUse{}
	require.NoError(t, database.DB.Where("id = ?", use.ID).First(&got).Error)
	return got
}

func TestApiUseOwnerStamping(t *testing.T) {
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgId := setup.Org.ID
	owner := setup.Users[0].ID
	other := setup.Users[1].ID

	t.Run("agent row gets the owner", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, owner, model.AgentCreditLimitSettings{})
		got := createApiUse(t, model.ApiUse{OrgId: orgId, AgentId: uuid.NullUUID{UUID: ac.ID, Valid: true}, CreditsUsed: 1})
		require.True(t, got.UserId.Valid)
		require.Equal(t, owner, got.UserId.UUID)
	})

	t.Run("explicit user is kept", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, owner, model.AgentCreditLimitSettings{})
		got := createApiUse(t, model.ApiUse{
			OrgId:   orgId,
			AgentId: uuid.NullUUID{UUID: ac.ID, Valid: true},
			UserId:  uuid.NullUUID{UUID: other, Valid: true},
		})
		require.Equal(t, other, got.UserId.UUID)
	})

	t.Run("row without agent is untouched", func(t *testing.T) {
		got := createApiUse(t, model.ApiUse{OrgId: orgId, CreditsUsed: 1})
		require.False(t, got.UserId.Valid)
	})

	t.Run("unknown agent still inserts", func(t *testing.T) {
		got := createApiUse(t, model.ApiUse{OrgId: orgId, AgentId: uuid.NullUUID{UUID: uuid.New(), Valid: true}})
		require.False(t, got.UserId.Valid)
	})

	t.Run("soft-deleted agent still resolves", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, owner, model.AgentCreditLimitSettings{})
		require.NoError(t, database.DB.Delete(&ac).Error)
		got := createApiUse(t, model.ApiUse{OrgId: orgId, AgentId: uuid.NullUUID{UUID: ac.ID, Valid: true}})
		require.Equal(t, owner, got.UserId.UUID)
	})

	t.Run("owner is cached until invalidated", func(t *testing.T) {
		ac := newTestAgentConfig(t, orgId, owner, model.AgentCreditLimitSettings{})
		createApiUse(t, model.ApiUse{OrgId: orgId, AgentId: uuid.NullUUID{UUID: ac.ID, Valid: true}})

		require.NoError(t, database.DB.Table("agent_configs").Where("id = ?", ac.ID).Update("user_id", other).Error)
		cached := createApiUse(t, model.ApiUse{OrgId: orgId, AgentId: uuid.NullUUID{UUID: ac.ID, Valid: true}})
		require.Equal(t, owner, cached.UserId.UUID)

		model.InvalidateAgentOwnerCache(orgId, ac.ID)
		fresh := createApiUse(t, model.ApiUse{OrgId: orgId, AgentId: uuid.NullUUID{UUID: ac.ID, Valid: true}})
		require.Equal(t, other, fresh.UserId.UUID)
	})

	t.Run("agent from another org cannot supply attribution", func(t *testing.T) {
		other, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		foreignAgent := newTestAgentConfig(t, other.Org.ID, other.Users[0].ID, model.AgentCreditLimitSettings{})

		got := createApiUse(t, model.ApiUse{OrgId: orgId, AgentId: uuid.NullUUID{UUID: foreignAgent.ID, Valid: true}})
		require.False(t, got.UserId.Valid, "another org's agent owner must not be stamped")
	})

	t.Run("cache does not leak across orgs", func(t *testing.T) {
		other, err := testhelper.SetupOrgAndUsersForTesting()
		require.NoError(t, err)
		foreignOwner := other.Users[0].ID
		foreignAgent := newTestAgentConfig(t, other.Org.ID, foreignOwner, model.AgentCreditLimitSettings{})

		// Correct row first, which caches the owner for this agent.
		inOrg := createApiUse(t, model.ApiUse{OrgId: other.Org.ID, AgentId: uuid.NullUUID{UUID: foreignAgent.ID, Valid: true}})
		require.Equal(t, foreignOwner, inOrg.UserId.UUID)

		mismatched := createApiUse(t, model.ApiUse{OrgId: orgId, AgentId: uuid.NullUUID{UUID: foreignAgent.ID, Valid: true}})
		require.False(t, mismatched.UserId.Valid, "a cached owner must not cross orgs")
	})
}
