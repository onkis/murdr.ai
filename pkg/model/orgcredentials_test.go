package model_test

import (
	"encoding/json"
	"strings"
	"testing"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/testhelper"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testAWSKeyID  = "AKIAIOSFODNN7EXAMPLE"
	testAWSSecret = "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"
	testOpenAIKey = "sk-proj-abcdefghijklmnop1234"

	testScrapingBeeKey = "SBKEYABCDEFGHIJKLMNOP5678"
)

func TestOrgProviderCredentialsSetAWS(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")

	t.Run("stores the secret encrypted and decrypts it again", func(t *testing.T) {
		var c model.OrgProviderCredentials
		require.NoError(t, c.SetAWS(" "+testAWSKeyID+" ", testAWSSecret))

		assert.Equal(t, testAWSKeyID, c.AWSAccessKeyID)
		assert.True(t, strings.HasPrefix(c.AWSSecretAccessKeyEnc, "enc:"))
		raw, err := json.Marshal(c)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), testAWSSecret, "plaintext must never be serialized")

		id, secret, ok, err := c.DecryptedAWS()
		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, testAWSKeyID, id)
		assert.Equal(t, testAWSSecret, secret)
	})

	t.Run("requires both parts", func(t *testing.T) {
		var c model.OrgProviderCredentials
		assert.Error(t, c.SetAWS("", testAWSSecret))
		assert.Error(t, c.SetAWS(testAWSKeyID, ""))
		assert.Empty(t, c.AWSAccessKeyID)
	})

	t.Run("rejects values that cannot be keys", func(t *testing.T) {
		var c model.OrgProviderCredentials
		assert.Error(t, c.SetAWS("AKIA WITH SPACE", testAWSSecret))
		assert.Error(t, c.SetAWS(testAWSKeyID, "two\nlines"))
		assert.Error(t, c.SetAWS(testAWSKeyID, "enc:looks-like-ciphertext"))
		assert.Error(t, c.SetAWS(testAWSKeyID, strings.Repeat("a", model.MaxProviderCredentialBytes+1)))
	})

	t.Run("clear removes every AWS field", func(t *testing.T) {
		var c model.OrgProviderCredentials
		require.NoError(t, c.SetAWS(testAWSKeyID, testAWSSecret))
		require.NoError(t, c.SetOpenAI(testOpenAIKey))
		c.ClearAWS()

		_, _, ok, err := c.DecryptedAWS()
		require.NoError(t, err)
		assert.False(t, ok)
		assert.False(t, c.View().AWS.Configured)
		assert.True(t, c.View().OpenAI.Configured, "clearing AWS must leave OpenAI alone")
	})
}

func TestOrgProviderCredentialsSetOpenAI(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")

	var c model.OrgProviderCredentials
	key, ok, err := c.DecryptedOpenAIKey()
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Empty(t, key)

	assert.Error(t, c.SetOpenAI(""))
	assert.Error(t, c.SetOpenAI("sk with space"))
	require.NoError(t, c.SetOpenAI(testOpenAIKey))
	assert.True(t, strings.HasPrefix(c.OpenAIAPIKeyEnc, "enc:"))

	key, ok, err = c.DecryptedOpenAIKey()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, testOpenAIKey, key)

	c.ClearOpenAI()
	_, ok, err = c.DecryptedOpenAIKey()
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestOrgProviderCredentialsDecryptFailsOnBadStoredValue(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")

	// Plaintext in the encrypted field means it was stored some other way.
	c := model.OrgProviderCredentials{AWSAccessKeyID: testAWSKeyID, AWSSecretAccessKeyEnc: testAWSSecret, OpenAIAPIKeyEnc: testOpenAIKey}
	_, _, _, err := c.DecryptedAWS()
	assert.Error(t, err)
	_, _, err = c.DecryptedOpenAIKey()
	assert.Error(t, err)
}

func TestOrgProviderCredentialsViewHasNoSecrets(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")

	var c model.OrgProviderCredentials
	empty := c.View()
	assert.False(t, empty.AWS.Configured)
	assert.False(t, empty.OpenAI.Configured)
	assert.False(t, empty.ScrapingBee.Configured)

	require.NoError(t, c.SetAWS(testAWSKeyID, testAWSSecret))
	require.NoError(t, c.SetOpenAI(testOpenAIKey))
	require.NoError(t, c.SetScrapingBee(testScrapingBeeKey))
	v := c.View()
	assert.True(t, v.ScrapingBee.Configured)
	assert.Equal(t, "5678", v.ScrapingBee.Last4)
	assert.True(t, v.AWS.Configured)
	assert.Equal(t, "MPLE", v.AWS.AccessKeyIDLast4)
	assert.Equal(t, "EKEY", v.AWS.SecretLast4)
	assert.NotNil(t, v.AWS.UpdatedAt)
	assert.True(t, v.OpenAI.Configured)
	assert.Equal(t, "1234", v.OpenAI.Last4)
	assert.NotNil(t, v.OpenAI.UpdatedAt)

	raw, err := json.Marshal(v)
	require.NoError(t, err)
	for _, secret := range []string{testAWSKeyID, testAWSSecret, testOpenAIKey, testScrapingBeeKey, "enc:"} {
		assert.NotContains(t, string(raw), secret)
	}
}

func TestOrgProviderCredentialsRoundTripThroughDB(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	setup, err := testhelper.SetupOrgAndUsersForTesting()
	require.NoError(t, err)

	// A new org has none.
	got, err := model.LoadOrgProviderCredentials(database.DB, setup.Org.ID)
	require.NoError(t, err)
	assert.False(t, got.View().AWS.Configured)

	var c model.OrgProviderCredentials
	require.NoError(t, c.SetAWS(testAWSKeyID, testAWSSecret))
	require.NoError(t, c.SetScrapingBee(testScrapingBeeKey))
	require.NoError(t, model.SaveOrgProviderCredentials(database.DB, setup.Org.ID, c))

	got, err = model.LoadOrgProviderCredentials(database.DB, setup.Org.ID)
	require.NoError(t, err)
	id, secret, ok, err := got.DecryptedAWS()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, testAWSKeyID, id)
	assert.Equal(t, testAWSSecret, secret)
	sbKey, ok, err := got.DecryptedScrapingBeeKey()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, testScrapingBeeKey, sbKey)

	// The org JSON the API returns never carries them.
	org := model.Org{}
	require.NoError(t, database.DB.Where("id = ?", setup.Org.ID).First(&org).Error)
	raw, err := json.Marshal(org)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "provider_credentials")
	assert.NotContains(t, string(raw), testAWSKeyID)

	_, err = model.LoadOrgProviderCredentials(database.DB, uuid.New())
	assert.Error(t, err, "an unknown org is an error, not empty credentials")
}

func TestOrgProviderCredentialsSetOpenRouter(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	const key = "sk-or-v1-abcdefghijklmnop9876"

	var c model.OrgProviderCredentials
	_, ok, err := c.DecryptedOpenRouterKey()
	require.NoError(t, err)
	assert.False(t, ok)
	assert.False(t, c.View().OpenRouter.Configured)

	assert.Error(t, c.SetOpenRouter(""))
	assert.Error(t, c.SetOpenRouter("sk or space"))
	require.NoError(t, c.SetOpenAI(testOpenAIKey))
	require.NoError(t, c.SetOpenRouter(key))
	assert.True(t, strings.HasPrefix(c.OpenRouterAPIKeyEnc, "enc:"))

	got, ok, err := c.DecryptedOpenRouterKey()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, key, got)

	v := c.View()
	assert.True(t, v.OpenRouter.Configured)
	assert.Equal(t, "9876", v.OpenRouter.Last4)
	assert.NotNil(t, v.OpenRouter.UpdatedAt)
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), key)

	c.ClearOpenRouter()
	_, ok, err = c.DecryptedOpenRouterKey()
	require.NoError(t, err)
	assert.False(t, ok)
	assert.True(t, c.View().OpenAI.Configured, "clearing the OpenRouter key must leave the OpenAI key")
}

func TestOrgProviderCredentialsSetScrapingBee(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")
	const key = "SBKEYABCDEFGHIJKLMNOP9876"

	var c model.OrgProviderCredentials
	_, ok, err := c.DecryptedScrapingBeeKey()
	require.NoError(t, err)
	assert.False(t, ok)
	assert.False(t, c.View().ScrapingBee.Configured)

	assert.Error(t, c.SetScrapingBee(""))
	assert.Error(t, c.SetScrapingBee("sb or space"))
	require.NoError(t, c.SetOpenAI(testOpenAIKey))
	require.NoError(t, c.SetScrapingBee(key))
	assert.True(t, strings.HasPrefix(c.ScrapingBeeAPIKeyEnc, "enc:"))

	got, ok, err := c.DecryptedScrapingBeeKey()
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, key, got)

	v := c.View()
	assert.True(t, v.ScrapingBee.Configured)
	assert.Equal(t, "9876", v.ScrapingBee.Last4)
	assert.NotNil(t, v.ScrapingBee.UpdatedAt)
	raw, err := json.Marshal(v)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), key)

	c.ClearScrapingBee()
	_, ok, err = c.DecryptedScrapingBeeKey()
	require.NoError(t, err)
	assert.False(t, ok)
	assert.True(t, c.View().OpenAI.Configured, "clearing the ScrapingBee key must leave the OpenAI key")
}
