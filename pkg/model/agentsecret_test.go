package model_test

import (
	"encoding/json"
	"strings"
	"testing"

	"murdr/pkg/model"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateAgentSecretName(t *testing.T) {
	for _, ok := range []string{"GITHUB_TOKEN", "A", "X1_2", strings.Repeat("A", 64)} {
		assert.NoError(t, model.ValidateAgentSecretName(ok), ok)
	}
	for _, bad := range []string{
		"", "lower", "1ABC", "_ABC", "HAS-DASH", "HAS SPACE", strings.Repeat("A", 65),
		"PATH", "HOME", "AGENT_PROMPT", "PROXY_TOKEN", "MURDR_API_KEY", "TIGA_API_KEY",
		"MURDR_ANYTHING", "TIGA_ANYTHING", "OPENCODE_X", "BL_WORKSPACE", "MURDR_SECRET_X", "TIGABOT_SECRET_X",
	} {
		assert.Error(t, model.ValidateAgentSecretName(bad), bad)
	}
}

func TestAgentSettingsSetSecret(t *testing.T) {
	t.Setenv("AES_SECRET", "test-aes-secret")

	t.Run("create encrypts the value and sets last4", func(t *testing.T) {
		var s model.AgentSettings
		require.NoError(t, s.SetSecret("GITHUB_TOKEN", " GitHub token ", strPtr("github_pat_abcdef123456")))
		require.Len(t, s.Secrets, 1)
		sec := s.Secrets[0]
		assert.Equal(t, "GitHub token", sec.Description)
		assert.Equal(t, "3456", sec.Last4)
		assert.True(t, strings.HasPrefix(sec.ValueEnc, "enc:"))
		assert.NotContains(t, sec.ValueEnc, "abcdef")
		assert.False(t, sec.UpdatedAt.IsZero())

		raw, err := json.Marshal(s)
		require.NoError(t, err)
		assert.NotContains(t, string(raw), "github_pat_abcdef123456", "plaintext must never be serialized")

		values, failed := s.DecryptedSecrets()
		assert.Empty(t, failed)
		assert.Equal(t, map[string]string{"GITHUB_TOKEN": "github_pat_abcdef123456"}, values)
	})

	t.Run("a short value gets no last4 hint", func(t *testing.T) {
		var s model.AgentSettings
		require.NoError(t, s.SetSecret("PIN", "", strPtr("12345678")))
		assert.Empty(t, s.Secrets[0].Last4)
	})

	t.Run("create requires a value", func(t *testing.T) {
		var s model.AgentSettings
		assert.ErrorIs(t, s.SetSecret("NEW_KEY", "d", nil), model.ErrAgentSecretValue)
		assert.ErrorIs(t, s.SetSecret("NEW_KEY", "d", strPtr("")), model.ErrAgentSecretValue)
	})

	t.Run("replace and description-only update", func(t *testing.T) {
		var s model.AgentSettings
		require.NoError(t, s.SetSecret("K", "first", strPtr("value-one-1111")))
		encBefore := s.Secrets[0].ValueEnc

		require.NoError(t, s.SetSecret("K", "second", nil))
		require.Len(t, s.Secrets, 1)
		assert.Equal(t, "second", s.Secrets[0].Description)
		assert.Equal(t, encBefore, s.Secrets[0].ValueEnc, "a nil value keeps the stored value")

		require.NoError(t, s.SetSecret("K", "second", strPtr("value-two-2222")))
		values, _ := s.DecryptedSecrets()
		assert.Equal(t, "value-two-2222", values["K"])
		assert.Equal(t, "2222", s.Secrets[0].Last4)
	})

	t.Run("limits", func(t *testing.T) {
		var s model.AgentSettings
		assert.Error(t, s.SetSecret("K", strings.Repeat("d", model.MaxAgentSecretDescriptionLen+1), strPtr("v")))
		assert.Error(t, s.SetSecret("K", "two\nlines", strPtr("v")))
		assert.Error(t, s.SetSecret("K", "", strPtr(strings.Repeat("v", model.MaxAgentSecretValueBytes+1))))
		assert.Error(t, s.SetSecret("K", "", strPtr("enc:looks-encrypted")))
		for i := 0; i < model.MaxAgentSecrets; i++ {
			require.NoError(t, s.SetSecret("K_"+strings.Repeat("A", i+1), "", strPtr("v")))
		}
		assert.Error(t, s.SetSecret("ONE_TOO_MANY", "", strPtr("v")))
		// Replacing an existing secret still works at the limit.
		assert.NoError(t, s.SetSecret("K_A", "", strPtr("v2")))
	})

	t.Run("delete and views", func(t *testing.T) {
		var s model.AgentSettings
		require.NoError(t, s.SetSecret("A_KEY", "a", strPtr("aaaa-aaaa-aaaa")))
		require.NoError(t, s.SetSecret("B_KEY", "b", strPtr("bbbb-bbbb-bbbb")))
		views := s.SecretViews()
		require.Len(t, views, 2)
		raw, _ := json.Marshal(views)
		assert.NotContains(t, string(raw), "value")
		assert.NotContains(t, string(raw), "enc:")

		assert.True(t, s.DeleteSecret("A_KEY"))
		assert.False(t, s.DeleteSecret("A_KEY"))
		require.Len(t, s.Secrets, 1)
		assert.Equal(t, "B_KEY", s.Secrets[0].Name)
	})

	t.Run("a value that cannot be decrypted is reported by name", func(t *testing.T) {
		var s model.AgentSettings
		require.NoError(t, s.SetSecret("GOOD", "", strPtr("good-value-1234")))
		s.Secrets = append(s.Secrets, model.AgentSecret{Name: "BROKEN", ValueEnc: "enc:not-base64!"})
		values, failed := s.DecryptedSecrets()
		assert.Equal(t, []string{"BROKEN"}, failed)
		assert.Equal(t, "good-value-1234", values["GOOD"])
	})

	t.Run("a plaintext value is reported, not returned", func(t *testing.T) {
		s := model.AgentSettings{Secrets: []model.AgentSecret{{Name: "PLAIN", ValueEnc: "plain-value-1234"}}}
		values, failed := s.DecryptedSecrets()
		assert.Equal(t, []string{"PLAIN"}, failed)
		assert.Empty(t, values)
	})
}
