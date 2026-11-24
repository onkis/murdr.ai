package oidcauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
)

const (
	defaultTransactionTTL = 10 * time.Minute
	consumerTenantID      = "9188040d-6c67-4c5b-b112-36a304b66dad"
)

var identityScopes = []string{"openid", "email", "profile"}

type Service struct {
	store          TransactionStore
	httpClient     *http.Client
	transactionTTL time.Duration
	providers      map[Provider]*configuredProvider
}

type configuredProvider struct {
	config   ProviderConfig
	oauth    *oauth2.Config
	verifier *oidc.IDTokenVerifier
}

type idTokenClaims struct {
	Issuer            string `json:"iss"`
	Subject           string `json:"sub"`
	Nonce             string `json:"nonce"`
	AuthorizedParty   string `json:"azp"`
	Email             string `json:"email"`
	EmailVerified     bool   `json:"email_verified"`
	PreferredUsername string `json:"preferred_username"`
	GivenName         string `json:"given_name"`
	FamilyName        string `json:"family_name"`
	Name              string `json:"name"`
	HostedDomain      string `json:"hd"`
	TenantID          string `json:"tid"`
	ObjectID          string `json:"oid"`
	IdentityProvider  string `json:"idp"`
}

func NewService(store TransactionStore, httpClient *http.Client, configs ...ProviderConfig) (*Service, error) {
	if store == nil {
		return nil, fmt.Errorf("%w: transaction store is nil", ErrInvalidConfiguration)
	}
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 10 * time.Second}
	}

	service := &Service{
		store:          store,
		httpClient:     httpClient,
		transactionTTL: defaultTransactionTTL,
		providers:      make(map[Provider]*configuredProvider, len(configs)),
	}
	for _, config := range configs {
		if err := validateProviderConfig(config); err != nil {
			return nil, err
		}
		if _, exists := service.providers[config.Provider]; exists {
			return nil, fmt.Errorf("%w: duplicate %s provider", ErrInvalidConfiguration, config.Provider)
		}
		service.providers[config.Provider] = &configuredProvider{
			config: config,
			oauth: &oauth2.Config{
				ClientID:     config.ClientID,
				ClientSecret: config.ClientSecret,
				RedirectURL:  config.RedirectURL,
				Scopes:       append([]string(nil), identityScopes...),
				Endpoint: oauth2.Endpoint{
					AuthURL:  config.AuthorizationEndpoint,
					TokenURL: config.TokenEndpoint,
				},
			},
			// go-oidc handles JWKS fetching and caching, signing-key rotation,
			// signature verification and standard claim checks. Issuer
			// validation is deferred to verifiedGoogleIdentity /
			// verifiedMicrosoftIdentity: Microsoft's organizations endpoint
			// mints a per-tenant issuer that one static verifier can't match.
			verifier: oidc.NewVerifier(
				string(config.Provider),
				oidc.NewRemoteKeySet(oidc.ClientContext(context.Background(), httpClient), config.JWKSURL),
				&oidc.Config{
					ClientID:             config.ClientID,
					SupportedSigningAlgs: []string{oidc.RS256},
					SkipIssuerCheck:      true,
				},
			),
		}
	}
	return service, nil
}

func NewServiceFromEnvironment(redisClient *redis.Client) (*Service, error) {
	store, err := NewRedisTransactionStore(redisClient)
	if err != nil {
		return nil, err
	}
	configs, err := ProviderConfigsFromEnvironment()
	if err != nil {
		return nil, err
	}
	return NewService(store, nil, configs...)
}

func (service *Service) Begin(ctx context.Context, provider Provider, intent Intent, browserBinding string) (AuthorizationRequest, error) {
	var request AuthorizationRequest
	configured, err := service.provider(provider)
	if err != nil {
		return request, err
	}
	if _, err := ParseIntent(string(intent)); err != nil {
		return request, err
	}
	if !ValidBrowserBinding(browserBinding) {
		return request, ErrInvalidBrowserBinding
	}

	for attempt := 0; attempt < 3; attempt++ {
		state, err := randomValue(32)
		if err != nil {
			return request, err
		}
		nonce, err := randomValue(32)
		if err != nil {
			return request, err
		}
		verifier, err := randomValue(32)
		if err != nil {
			return request, err
		}

		transaction := Transaction{
			Provider:           provider,
			Intent:             intent,
			Nonce:              nonce,
			PKCEVerifier:       verifier,
			BrowserBindingHash: hashBrowserBinding(browserBinding),
			CreatedAt:          time.Now().Unix(),
		}
		if err := service.store.Put(ctx, state, transaction, service.transactionTTL); err != nil {
			if errors.Is(err, ErrStateAlreadyExists) {
				continue
			}
			return request, err
		}

		challengeDigest := sha256.Sum256([]byte(verifier))
		options := []oauth2.AuthCodeOption{
			oauth2.SetAuthURLParam("nonce", nonce),
			oauth2.SetAuthURLParam("code_challenge", base64.RawURLEncoding.EncodeToString(challengeDigest[:])),
			oauth2.SetAuthURLParam("code_challenge_method", "S256"),
			oauth2.SetAuthURLParam("prompt", "select_account"),
		}
		if provider == ProviderGoogle {
			// hd is only a UI hint. The callback independently requires and
			// validates the hosted-domain claim.
			options = append(options, oauth2.SetAuthURLParam("hd", "*"))
		}
		request.URL = configured.oauth.AuthCodeURL(state, options...)
		request.State = state
		return request, nil
	}
	return request, errors.New("could not allocate a unique OIDC state")
}

func (service *Service) Complete(ctx context.Context, provider Provider, response AuthorizationResponse, browserBinding string) (AuthorizationResult, error) {
	var result AuthorizationResult
	configured, err := service.provider(provider)
	if err != nil {
		return result, err
	}
	if !ValidBrowserBinding(response.State) {
		return result, ErrInvalidState
	}

	transaction, err := service.store.Take(ctx, response.State)
	if err != nil {
		return result, err
	}
	result.Intent = transaction.Intent
	if transaction.Provider != provider {
		return result, ErrInvalidState
	}
	if _, err := ParseIntent(string(transaction.Intent)); err != nil {
		return result, ErrInvalidState
	}
	createdAt := time.Unix(transaction.CreatedAt, 0)
	if createdAt.After(time.Now().Add(30*time.Second)) || time.Since(createdAt) > service.transactionTTL {
		return result, ErrInvalidState
	}
	if !ValidBrowserBinding(browserBinding) || subtle.ConstantTimeCompare(
		[]byte(transaction.BrowserBindingHash),
		[]byte(hashBrowserBinding(browserBinding)),
	) != 1 {
		return result, ErrInvalidBrowserBinding
	}
	if response.Error != "" {
		return result, ErrAuthorizationDenied
	}
	if strings.TrimSpace(response.Code) == "" {
		return result, fmt.Errorf("%w: authorization code is missing", ErrTokenExchange)
	}

	exchangeContext := context.WithValue(ctx, oauth2.HTTPClient, service.httpClient)
	token, err := configured.oauth.Exchange(
		exchangeContext,
		response.Code,
		oauth2.VerifierOption(transaction.PKCEVerifier),
	)
	if err != nil {
		return result, fmt.Errorf("%w: %v", ErrTokenExchange, err)
	}
	idToken, ok := token.Extra("id_token").(string)
	if !ok || strings.TrimSpace(idToken) == "" {
		return result, ErrIDTokenMissing
	}

	identity, err := service.verifyIDToken(ctx, configured, idToken, transaction.Nonce)
	if err != nil {
		return result, err
	}
	result.Identity = identity
	return result, nil
}

func (service *Service) provider(provider Provider) (*configuredProvider, error) {
	if _, err := ParseProvider(string(provider)); err != nil {
		return nil, err
	}
	configured := service.providers[provider]
	if configured == nil {
		return nil, fmt.Errorf("%w: %s", ErrProviderDisabled, provider)
	}
	return configured, nil
}

func (service *Service) verifyIDToken(ctx context.Context, provider *configuredProvider, rawToken, expectedNonce string) (VerifiedIdentity, error) {
	idToken, err := provider.verifier.Verify(oidc.ClientContext(ctx, service.httpClient), rawToken)
	if err != nil {
		return VerifiedIdentity{}, fmt.Errorf("%w: %v", ErrIDTokenInvalid, err)
	}

	var claims idTokenClaims
	if err := idToken.Claims(&claims); err != nil {
		return VerifiedIdentity{}, fmt.Errorf("%w: %v", ErrIDTokenInvalid, err)
	}
	if claims.Subject == "" {
		return VerifiedIdentity{}, fmt.Errorf("%w: subject is missing", ErrIDTokenInvalid)
	}
	if subtle.ConstantTimeCompare([]byte(claims.Nonce), []byte(expectedNonce)) != 1 {
		return VerifiedIdentity{}, fmt.Errorf("%w: nonce mismatch", ErrIDTokenInvalid)
	}
	if claims.AuthorizedParty != "" && claims.AuthorizedParty != provider.config.ClientID {
		return VerifiedIdentity{}, fmt.Errorf("%w: authorized party mismatch", ErrIDTokenInvalid)
	}
	if len(idToken.Audience) > 1 && claims.AuthorizedParty != provider.config.ClientID {
		return VerifiedIdentity{}, fmt.Errorf("%w: authorized party is required for multiple audiences", ErrIDTokenInvalid)
	}

	switch provider.config.Provider {
	case ProviderGoogle:
		return verifiedGoogleIdentity(claims)
	case ProviderMicrosoft:
		return verifiedMicrosoftIdentity(claims)
	default:
		return VerifiedIdentity{}, ErrInvalidProvider
	}
}

func verifiedGoogleIdentity(claims idTokenClaims) (VerifiedIdentity, error) {
	if claims.Issuer != googleIssuer && claims.Issuer != "accounts.google.com" {
		return VerifiedIdentity{}, fmt.Errorf("%w: Google issuer mismatch", ErrIDTokenInvalid)
	}
	if strings.TrimSpace(claims.HostedDomain) == "" {
		return VerifiedIdentity{}, ErrPersonalAccount
	}
	if !claims.EmailVerified {
		return VerifiedIdentity{}, fmt.Errorf("%w: Google email is not verified", ErrIDTokenInvalid)
	}
	email, err := normalizedEmail(claims.Email)
	if err != nil {
		return VerifiedIdentity{}, err
	}
	return VerifiedIdentity{
		Provider:      ProviderGoogle,
		Issuer:        googleIssuer,
		Subject:       claims.Subject,
		Email:         email,
		EmailVerified: true,
		FirstName:     strings.TrimSpace(claims.GivenName),
		LastName:      strings.TrimSpace(claims.FamilyName),
		DisplayName:   strings.TrimSpace(claims.Name),
		HostedDomain:  strings.ToLower(strings.TrimSpace(claims.HostedDomain)),
	}, nil
}

func verifiedMicrosoftIdentity(claims idTokenClaims) (VerifiedIdentity, error) {
	tenantID := strings.ToLower(strings.TrimSpace(claims.TenantID))
	if tenantID == "" || strings.EqualFold(tenantID, consumerTenantID) || isMicrosoftPersonalIdentityProvider(claims.IdentityProvider) {
		return VerifiedIdentity{}, ErrPersonalAccount
	}
	if _, err := uuid.Parse(tenantID); err != nil {
		return VerifiedIdentity{}, fmt.Errorf("%w: invalid Microsoft tenant", ErrIDTokenInvalid)
	}
	expectedIssuer := "https://login.microsoftonline.com/" + tenantID + "/v2.0"
	if !strings.EqualFold(claims.Issuer, expectedIssuer) {
		return VerifiedIdentity{}, fmt.Errorf("%w: Microsoft issuer mismatch", ErrIDTokenInvalid)
	}
	objectID := strings.ToLower(strings.TrimSpace(claims.ObjectID))
	if _, err := uuid.Parse(objectID); err != nil {
		return VerifiedIdentity{}, fmt.Errorf("%w: invalid Microsoft object ID", ErrIDTokenInvalid)
	}
	emailClaim := claims.Email
	if strings.TrimSpace(emailClaim) == "" {
		emailClaim = claims.PreferredUsername
	}
	email := ""
	if strings.TrimSpace(emailClaim) != "" {
		// These Microsoft claims are optional, mutable display hints. Keep a
		// usable value for first-time email verification, but do not make an
		// already-linked stable subject depend on the hint remaining present.
		if normalized, err := normalizedEmail(emailClaim); err == nil {
			email = normalized
		}
	}
	return VerifiedIdentity{
		Provider: ProviderMicrosoft,
		Issuer:   expectedIssuer,
		Subject:  claims.Subject,
		Email:    email,
		// Microsoft documents email and preferred_username as mutable display
		// claims, not proof that the user controls the address. Preserve that
		// distinction even when application policy accepts the organizational
		// identity as sufficient for sign-in.
		EmailVerified: false,
		FirstName:     strings.TrimSpace(claims.GivenName),
		LastName:      strings.TrimSpace(claims.FamilyName),
		DisplayName:   strings.TrimSpace(claims.Name),
		TenantID:      tenantID,
		ObjectID:      objectID,
	}, nil
}

func isMicrosoftPersonalIdentityProvider(value string) bool {
	normalized := strings.ToLower(strings.TrimSpace(value))
	return normalized == "live.com" || strings.Contains(normalized, consumerTenantID)
}

func normalizedEmail(value string) (string, error) {
	normalized := strings.ToLower(strings.TrimSpace(value))
	address, err := mail.ParseAddress(normalized)
	if err != nil || address.Address != normalized || !strings.Contains(normalized, "@") {
		return "", ErrEmailMissing
	}
	return normalized, nil
}

func GenerateBrowserBinding() (string, error) {
	return randomValue(32)
}

func ValidBrowserBinding(value string) bool {
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	return err == nil && len(decoded) == 32
}

func randomValue(byteCount int) (string, error) {
	value := make([]byte, byteCount)
	if _, err := rand.Read(value); err != nil {
		return "", fmt.Errorf("generate OIDC random value: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(value), nil
}

func hashBrowserBinding(value string) string {
	digest := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(digest[:])
}

func validateProviderConfig(config ProviderConfig) error {
	if _, err := ParseProvider(string(config.Provider)); err != nil {
		return err
	}
	for name, value := range map[string]string{
		"client ID":              config.ClientID,
		"client secret":          config.ClientSecret,
		"redirect URL":           config.RedirectURL,
		"authorization endpoint": config.AuthorizationEndpoint,
		"token endpoint":         config.TokenEndpoint,
		"JWKS URL":               config.JWKSURL,
	} {
		if strings.TrimSpace(value) == "" {
			return fmt.Errorf("%w: %s %s is empty", ErrInvalidConfiguration, config.Provider, name)
		}
	}
	for name, value := range map[string]string{
		"redirect URL":           config.RedirectURL,
		"authorization endpoint": config.AuthorizationEndpoint,
		"token endpoint":         config.TokenEndpoint,
		"JWKS URL":               config.JWKSURL,
	} {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			return fmt.Errorf("%w: %s %s is not an absolute URL", ErrInvalidConfiguration, config.Provider, name)
		}
	}
	return nil
}
