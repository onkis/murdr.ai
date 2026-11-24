package oidcauth

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProviderConfiguredRequiresDedicatedCompleteCredentials(t *testing.T) {
	for _, name := range []string{
		"GOOGLE_SIGNIN_CLIENT_ID",
		"GOOGLE_SIGNIN_CLIENT_SECRET",
		"GOOGLE_SIGNIN_REDIRECT_URI",
		"MICROSOFT_SIGNIN_CLIENT_ID",
		"MICROSOFT_SIGNIN_CLIENT_SECRET",
		"MICROSOFT_SIGNIN_REDIRECT_URI",
	} {
		t.Setenv(name, "")
	}

	assert.False(t, ProviderConfigured("google"))
	t.Setenv("GOOGLE_SIGNIN_CLIENT_ID", "identity-client")
	t.Setenv("GOOGLE_SIGNIN_CLIENT_SECRET", "identity-secret")
	assert.False(t, ProviderConfigured("google"))
	t.Setenv("GOOGLE_SIGNIN_REDIRECT_URI", "https://app.example.test/auth/oidc/google/callback")
	assert.True(t, ProviderConfigured("google"))
	assert.False(t, ProviderConfigured("unknown"))
}

func TestProviderConfigsNeverFallBackToMailboxOAuthCredentials(t *testing.T) {
	for _, name := range []string{
		"GOOGLE_SIGNIN_CLIENT_ID",
		"GOOGLE_SIGNIN_CLIENT_SECRET",
		"GOOGLE_SIGNIN_REDIRECT_URI",
		"MICROSOFT_SIGNIN_CLIENT_ID",
		"MICROSOFT_SIGNIN_CLIENT_SECRET",
		"MICROSOFT_SIGNIN_REDIRECT_URI",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("GOOGLE_CLIENT_ID", "mailbox-client")
	t.Setenv("GOOGLE_CLIENT_SECRET", "mailbox-secret")
	t.Setenv("GOOGLE_AUTH_REDIRECT_URI", "https://app.example.test/google/token")

	configs, err := ProviderConfigsFromEnvironment()
	require.NoError(t, err)
	assert.Empty(t, configs)
}

func TestProviderConfigsRejectPartialConfiguration(t *testing.T) {
	for _, name := range []string{
		"GOOGLE_SIGNIN_CLIENT_ID",
		"GOOGLE_SIGNIN_CLIENT_SECRET",
		"GOOGLE_SIGNIN_REDIRECT_URI",
		"MICROSOFT_SIGNIN_CLIENT_ID",
		"MICROSOFT_SIGNIN_CLIENT_SECRET",
		"MICROSOFT_SIGNIN_REDIRECT_URI",
	} {
		t.Setenv(name, "")
	}
	t.Setenv("MICROSOFT_SIGNIN_CLIENT_ID", "identity-client")

	_, err := ProviderConfigsFromEnvironment()
	assert.ErrorIs(t, err, ErrInvalidConfiguration)
}
