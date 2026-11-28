package agentscheduler

import (
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/stretchr/testify/require"
)

// The run summary is written with the org's own OpenAI key. A key in the
// server's environment is not used.
func TestSummaryOpenAIKeyIsTheOrgsKey(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	t.Setenv("OPENAI_API_KEY", "sk-from-env")
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)

	_, err = summaryOpenAIKey(database.DB, setup.Org.ID)
	require.ErrorContains(t, err, "OpenAI API key is not set")

	var creds model.OrgProviderCredentials
	require.NoError(t, creds.SetOpenAI("sk-org-key-0123456789"))
	require.NoError(t, model.SaveOrgProviderCredentials(database.DB, setup.Org.ID, creds))

	key, err := summaryOpenAIKey(database.DB, setup.Org.ID)
	require.NoError(t, err)
	require.Equal(t, "sk-org-key-0123456789", key)
}
