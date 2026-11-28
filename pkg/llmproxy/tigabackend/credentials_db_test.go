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

// The proxy uses the keys the caller's own org saved, and nothing else: not
// another org's keys and not keys in the server's environment.
func TestProviderCredentials_ComeFromTheCallersOrg(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	t.Setenv("RUN_ENV", "DEV")
	t.Setenv("OPENAI_API_KEY", "sk-from-env")
	t.Setenv("LLM_PROXY_OPENAI_KEY", "sk-from-env")
	t.Setenv("OPENROUTER_API_KEY", "sk-or-from-env")
	t.Setenv("LLM_PROXY_OPENROUTER_KEY", "sk-or-from-env")
	t.Setenv("AWS_ACCESS_KEY_ID", "AKIAFROMENV")
	t.Setenv("AWS_SECRET_ACCESS_KEY", "secret-from-env")
	ctx := context.Background()
	b := New()

	withKeys, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)
	withoutKeys, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)

	var saved model.OrgProviderCredentials
	require.NoError(t, saved.SetAWS("AKIAORGKEY0000000000", "org-aws-secret-value"))
	require.NoError(t, saved.SetOpenAI("sk-org-key-0123456789"))
	require.NoError(t, saved.SetOpenRouter("sk-or-org-key-0123456789"))
	require.NoError(t, model.SaveOrgProviderCredentials(database.DB, withKeys.Org.ID, saved))

	t.Run("an org with keys gets its own", func(t *testing.T) {
		creds, err := b.ProviderCredentials(ctx, llmproxy.AgentCtx{OrgID: withKeys.Org.ID})
		require.NoError(t, err)
		require.Equal(t, "sk-org-key-0123456789", creds.OpenAIKey)
		require.Equal(t, "sk-or-org-key-0123456789", creds.OpenRouterKey)
		require.NotNil(t, creds.AWS)
		aws, err := creds.AWS.Retrieve(ctx)
		require.NoError(t, err)
		require.Equal(t, "AKIAORGKEY0000000000", aws.AccessKeyID)
		require.Equal(t, "org-aws-secret-value", aws.SecretAccessKey)
	})

	t.Run("an org without keys gets none", func(t *testing.T) {
		creds, err := b.ProviderCredentials(ctx, llmproxy.AgentCtx{OrgID: withoutKeys.Org.ID})
		require.NoError(t, err)
		require.Empty(t, creds.OpenAIKey)
		require.Empty(t, creds.OpenRouterKey)
		require.Nil(t, creds.AWS)
	})

	t.Run("a changed key applies on the next request", func(t *testing.T) {
		require.NoError(t, saved.SetOpenAI("sk-org-key-rotated-999"))
		require.NoError(t, model.SaveOrgProviderCredentials(database.DB, withKeys.Org.ID, saved))
		creds, err := b.ProviderCredentials(ctx, llmproxy.AgentCtx{OrgID: withKeys.Org.ID})
		require.NoError(t, err)
		require.Equal(t, "sk-org-key-rotated-999", creds.OpenAIKey)
	})

	t.Run("a key that cannot be decrypted is an error", func(t *testing.T) {
		t.Setenv("AES_SECRET", "a-different-aes-secret")
		_, err := b.ProviderCredentials(ctx, llmproxy.AgentCtx{OrgID: withKeys.Org.ID})
		require.Error(t, err)
		require.NotContains(t, err.Error(), "sk-org-key")
	})

	t.Run("an unknown org is an error", func(t *testing.T) {
		_, err := b.ProviderCredentials(ctx, llmproxy.AgentCtx{OrgID: uuid.New()})
		require.Error(t, err)
	})
}
