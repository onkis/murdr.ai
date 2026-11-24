// Package oidcauth implements the identity-only OpenID Connect flows used for
// signup and login. It is deliberately separate from the Google Workspace and
// Microsoft 365 authorization packages, which request access to mailbox data.
package oidcauth

import (
	"errors"
	"fmt"
	"strings"
)

type Provider string

const (
	ProviderGoogle    Provider = "google"
	ProviderMicrosoft Provider = "microsoft"
)

func ParseProvider(value string) (Provider, error) {
	provider := Provider(strings.ToLower(strings.TrimSpace(value)))
	switch provider {
	case ProviderGoogle, ProviderMicrosoft:
		return provider, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidProvider, value)
	}
}

type Intent string

const (
	IntentSignup Intent = "signup"
	IntentLogin  Intent = "login"
)

func ParseIntent(value string) (Intent, error) {
	intent := Intent(strings.ToLower(strings.TrimSpace(value)))
	switch intent {
	case IntentSignup, IntentLogin:
		return intent, nil
	default:
		return "", fmt.Errorf("%w: %q", ErrInvalidIntent, value)
	}
}

// VerifiedIdentity contains only identity claims. Access and refresh tokens are
// intentionally absent so callers cannot accidentally persist them.
type VerifiedIdentity struct {
	Provider      Provider
	Issuer        string
	Subject       string
	Email         string
	EmailVerified bool
	FirstName     string
	LastName      string
	DisplayName   string
	HostedDomain  string
	TenantID      string
	ObjectID      string
}

// AuthorizationResult is returned after a one-time transaction has been
// consumed. Intent can be present even when completion returns an error, which
// allows the HTTP layer to return the user to the appropriate screen.
type AuthorizationResult struct {
	Intent   Intent
	Identity VerifiedIdentity
}

type AuthorizationRequest struct {
	URL   string
	State string
}

type AuthorizationResponse struct {
	State            string
	Code             string
	Error            string
	ErrorDescription string
}

var (
	ErrInvalidProvider       = errors.New("unsupported OIDC provider")
	ErrInvalidIntent         = errors.New("invalid OIDC intent")
	ErrProviderDisabled      = errors.New("OIDC provider is not configured")
	ErrInvalidConfiguration  = errors.New("invalid OIDC configuration")
	ErrInvalidBrowserBinding = errors.New("invalid OIDC browser binding")
	ErrInvalidState          = errors.New("invalid or expired OIDC state")
	ErrStateAlreadyExists    = errors.New("OIDC state already exists")
	ErrAuthorizationDenied   = errors.New("OIDC authorization was denied")
	ErrTokenExchange         = errors.New("OIDC token exchange failed")
	ErrIDTokenMissing        = errors.New("OIDC response did not include an ID token")
	ErrIDTokenInvalid        = errors.New("OIDC ID token is invalid")
	ErrPersonalAccount       = errors.New("personal accounts are not supported")
	ErrEmailMissing          = errors.New("OIDC provider did not return a usable email address")
)
