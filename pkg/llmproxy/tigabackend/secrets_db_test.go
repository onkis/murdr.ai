package tigabackend

import (
	"context"
	"errors"
	"strings"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/llmproxy"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

const testTokenValue = "tgp_live_abc-_.def"

// TestLoadSecrets_CrossOrgTigaKeyNotLoaded is the regression test for the org
// scoping in Backend.LoadSecrets: an agent config whose TigaApiKeyId points at
// another organization's api_keys row must not have that key loaded as a
// secret. The proxy only ever restores placeholders for secrets it loaded
// (see pkg/llmproxy secrets_test.go), so a key that is never loaded can never
// be restored into a provider reply.
func TestLoadSecrets_CrossOrgTigaKeyNotLoaded(t *testing.T) {
	ctx := context.Background()
	db := database.DB
	b := New()

	orgA, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	orgB, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)

	/* Org B owns the key. */
	foreign := model.ApiKey{OrgId: orgB.Org.ID, UserId: orgB.Users[0].ID}
	require.NoError(t, db.Create(&foreign).Error)
	foreignKey := foreign.Key
	_, scrubbable := llmproxy.NewSecret("TIGA_API_KEY", foreignKey)
	require.True(t, scrubbable, "fixture key must be scrubbable so a leak would be visible")

	/* Org A's agent is (mis)configured to point at org B's key. */
	cfg := model.AgentConfig{
		OrgId:  orgA.Org.ID,
		UserId: orgA.Users[0].ID,
		Name:   "cross-org secrets test",
	}
	require.NoError(t, db.Create(&cfg).Error)
	cfg.Settings.TigaApiKeyId = foreign.ID.String()
	require.NoError(t, db.Model(&cfg).Update("settings", cfg.Settings).Error)

	ac := llmproxy.AgentCtx{AgentID: cfg.ID, OrgID: orgA.Org.ID, UserID: orgA.Users[0].ID}

	t.Run("key from a different org is not loaded", func(t *testing.T) {
		secrets, err := b.LoadSecrets(ctx, ac, testTokenValue)
		require.NoError(t, err, "a key the org does not own is treated as missing, not as a failure")
		require.Len(t, secrets, 1)
		require.Equal(t, "PROXY_TOKEN", secrets[0].Name)
		for _, s := range secrets {
			require.NotEqual(t, "TIGA_API_KEY", s.Name)
			require.NotEqual(t, foreignKey, s.Value)
		}
	})

	t.Run("agent config from a different org is not found", func(t *testing.T) {
		_, err := b.LoadSecrets(ctx, llmproxy.AgentCtx{AgentID: cfg.ID, OrgID: orgB.Org.ID}, testTokenValue)
		require.Error(t, err)
		require.True(t, errors.Is(err, gorm.ErrRecordNotFound), "got %v", err)
		require.True(t, strings.HasPrefix(err.Error(), "load agent:"), "got %v", err)
	})

	t.Run("key from the same org still loads", func(t *testing.T) {
		own := model.ApiKey{OrgId: orgA.Org.ID, UserId: orgA.Users[0].ID, AgentId: cfg.ID}
		require.NoError(t, db.Create(&own).Error)
		cfg.Settings.TigaApiKeyId = own.ID.String()
		require.NoError(t, db.Model(&cfg).Update("settings", cfg.Settings).Error)

		secrets, err := b.LoadSecrets(ctx, ac, testTokenValue)
		require.NoError(t, err)
		require.Len(t, secrets, 2)
		var got string
		for _, s := range secrets {
			if s.Name == "TIGA_API_KEY" {
				got = s.Value
			}
		}
		require.Equal(t, own.Key, got)
	})
}

// TestLoadSecrets_UserSecrets checks that the user secrets of the agent
// (Customize > Secrets) are scrubbed under a USER_ placeholder, and that a
// secret that cannot be decrypted fails closed.
func TestLoadSecrets_UserSecrets(t *testing.T) {
	t.Setenv("AES_SECRET", "tigabackend-test-aes-secret")
	ctx := context.Background()
	db := database.DB
	b := New()

	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	cfg := model.AgentConfig{OrgId: setup.Org.ID, UserId: setup.Users[0].ID, Name: "user secrets test"}
	require.NoError(t, db.Create(&cfg).Error)
	value := "pat-na1-user-secret-123456"
	require.NoError(t, cfg.Settings.SetSecret("GITHUB_TOKEN", "", &value))
	require.NoError(t, db.Model(&cfg).Update("settings", cfg.Settings).Error)
	ac := llmproxy.AgentCtx{AgentID: cfg.ID, OrgID: setup.Org.ID, UserID: setup.Users[0].ID}

	secrets, err := b.LoadSecrets(ctx, ac, testTokenValue)
	require.NoError(t, err)
	var found *llmproxy.Secret
	for i := range secrets {
		if secrets[i].Name == "USER_GITHUB_TOKEN" {
			found = &secrets[i]
		}
	}
	require.NotNil(t, found, "user secret not loaded: %+v", secrets)
	require.Equal(t, value, found.Value)
	require.Equal(t, "TIGABOT_SECRET_USER_GITHUB_TOKEN", found.Placeholder)

	cfg.Settings.Secrets = append(cfg.Settings.Secrets, model.AgentSecret{Name: "BROKEN", ValueEnc: "enc:not-base64!"})
	require.NoError(t, db.Model(&cfg).Update("settings", cfg.Settings).Error)
	_, err = b.LoadSecrets(ctx, ac, testTokenValue)
	require.Error(t, err)
	require.Contains(t, err.Error(), "BROKEN")

	// A value the proxy cannot scrub fails closed instead of being skipped.
	cfg.Settings.Secrets = nil
	multiline := "line-one-abc\nline-two-def"
	require.NoError(t, cfg.Settings.SetSecret("PEM_KEY", "", &multiline))
	require.NoError(t, db.Model(&cfg).Update("settings", cfg.Settings).Error)
	_, err = b.LoadSecrets(ctx, ac, testTokenValue)
	require.Error(t, err)
	require.Contains(t, err.Error(), "PEM_KEY")
}
