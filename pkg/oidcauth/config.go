package oidcauth

import (
	"fmt"
	"os"
	"strings"
)

const (
	googleIssuer                = "https://accounts.google.com"
	googleAuthorizationEndpoint = "https://accounts.google.com/o/oauth2/v2/auth"
	googleTokenEndpoint         = "https://oauth2.googleapis.com/token"
	googleJWKSURL               = "https://www.googleapis.com/oauth2/v3/certs"

	microsoftOrganizationsAuthorizationEndpoint = "https://login.microsoftonline.com/organizations/oauth2/v2.0/authorize"
	microsoftOrganizationsTokenEndpoint         = "https://login.microsoftonline.com/organizations/oauth2/v2.0/token"
	microsoftOrganizationsJWKSURL               = "https://login.microsoftonline.com/organizations/discovery/v2.0/keys"
)

type ProviderConfig struct {
	Provider              Provider
	ClientID              string
	ClientSecret          string
	RedirectURL           string
	AuthorizationEndpoint string
	TokenEndpoint         string
	JWKSURL               string
}

func GoogleProviderConfig(clientID, clientSecret, redirectURL string) ProviderConfig {
	return ProviderConfig{
		Provider:              ProviderGoogle,
		ClientID:              clientID,
		ClientSecret:          clientSecret,
		RedirectURL:           redirectURL,
		AuthorizationEndpoint: googleAuthorizationEndpoint,
		TokenEndpoint:         googleTokenEndpoint,
		JWKSURL:               googleJWKSURL,
	}
}

func MicrosoftOrganizationsProviderConfig(clientID, clientSecret, redirectURL string) ProviderConfig {
	return ProviderConfig{
		Provider:              ProviderMicrosoft,
		ClientID:              clientID,
		ClientSecret:          clientSecret,
		RedirectURL:           redirectURL,
		AuthorizationEndpoint: microsoftOrganizationsAuthorizationEndpoint,
		TokenEndpoint:         microsoftOrganizationsTokenEndpoint,
		JWKSURL:               microsoftOrganizationsJWKSURL,
	}
}

// ProviderConfigsFromEnvironment reads credentials dedicated to sign-in. It
// never falls back to the mailbox OAuth credentials, preventing accidental use
// of the broader-consent applications.
func ProviderConfigsFromEnvironment() ([]ProviderConfig, error) {
	definitions := []struct {
		provider Provider
		prefix   string
		build    func(string, string, string) ProviderConfig
	}{
		{ProviderGoogle, "GOOGLE_SIGNIN", GoogleProviderConfig},
		{ProviderMicrosoft, "MICROSOFT_SIGNIN", MicrosoftOrganizationsProviderConfig},
	}

	configs := make([]ProviderConfig, 0, len(definitions))
	for _, definition := range definitions {
		clientID := strings.TrimSpace(os.Getenv(definition.prefix + "_CLIENT_ID"))
		clientSecret := strings.TrimSpace(os.Getenv(definition.prefix + "_CLIENT_SECRET"))
		redirectURL := strings.TrimSpace(os.Getenv(definition.prefix + "_REDIRECT_URI"))
		configuredValues := 0
		for _, value := range []string{clientID, clientSecret, redirectURL} {
			if value != "" {
				configuredValues++
			}
		}

		if configuredValues == 0 {
			continue
		}
		if configuredValues != 3 {
			return nil, fmt.Errorf("%w: %s sign-in client configuration is incomplete", ErrInvalidConfiguration, definition.provider)
		}
		configs = append(configs, definition.build(clientID, clientSecret, redirectURL))
	}
	return configs, nil
}

// ProviderConfigured is a read-only presentation helper. It returns true only
// when all three dedicated sign-in settings for a known provider are present.
// A partially configured provider remains hidden and will be reported as a
// startup/request configuration error by ProviderConfigsFromEnvironment.
func ProviderConfigured(provider string) bool {
	parsed, err := ParseProvider(provider)
	if err != nil {
		return false
	}
	prefix := "GOOGLE_SIGNIN"
	if parsed == ProviderMicrosoft {
		prefix = "MICROSOFT_SIGNIN"
	}
	return strings.TrimSpace(os.Getenv(prefix+"_CLIENT_ID")) != "" &&
		strings.TrimSpace(os.Getenv(prefix+"_CLIENT_SECRET")) != "" &&
		strings.TrimSpace(os.Getenv(prefix+"_REDIRECT_URI")) != ""
}
