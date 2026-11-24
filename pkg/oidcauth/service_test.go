package oidcauth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type memoryTransactionStore struct {
	mu           sync.Mutex
	transactions map[string]Transaction
}

func newMemoryTransactionStore() *memoryTransactionStore {
	return &memoryTransactionStore{transactions: make(map[string]Transaction)}
}

func (store *memoryTransactionStore) Put(_ context.Context, state string, transaction Transaction, _ time.Duration) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if _, exists := store.transactions[state]; exists {
		return ErrStateAlreadyExists
	}
	store.transactions[state] = transaction
	return nil
}

func (store *memoryTransactionStore) Take(_ context.Context, state string) (Transaction, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	transaction, exists := store.transactions[state]
	if !exists {
		return Transaction{}, ErrInvalidState
	}
	delete(store.transactions, state)
	return transaction, nil
}

type oidcTestIssuer struct {
	server                *httptest.Server
	privateKey            *rsa.PrivateKey
	signingKey            *rsa.PrivateKey
	provider              Provider
	clientID              string
	claims                map[string]any
	expectedCodeChallenge string
	tokenRequests         int
}

func newOIDCTestIssuer(t *testing.T, provider Provider) *oidcTestIssuer {
	t.Helper()
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	issuer := &oidcTestIssuer{
		privateKey: privateKey,
		signingKey: privateKey,
		provider:   provider,
		clientID:   "test-client-id",
		claims:     make(map[string]any),
	}
	issuer.server = httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/keys":
			response.Header().Set("Content-Type", "application/json")
			response.Header().Set("Cache-Control", "public, max-age=300")
			key := map[string]any{
				"kid": "test-key",
				"kty": "RSA",
				"use": "sig",
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(privateKey.PublicKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString([]byte{1, 0, 1}),
			}
			_ = json.NewEncoder(response).Encode(map[string]any{"keys": []map[string]any{key}})
		case "/token":
			issuer.tokenRequests++
			require.NoError(t, request.ParseForm())
			require.Equal(t, "authorization_code", request.Form.Get("grant_type"))
			require.Equal(t, "test-code", request.Form.Get("code"))
			challenge := sha256.Sum256([]byte(request.Form.Get("code_verifier")))
			require.Equal(t, issuer.expectedCodeChallenge, base64.RawURLEncoding.EncodeToString(challenge[:]))

			claims := jwt.MapClaims{
				"aud":   issuer.clientID,
				"azp":   issuer.clientID,
				"exp":   time.Now().Add(time.Hour).Unix(),
				"iat":   time.Now().Add(-time.Minute).Unix(),
				"nonce": request.Form.Get("test_nonce"),
				"sub":   "stable-subject",
			}
			for key, value := range issuer.claims {
				claims[key] = value
			}
			token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
			token.Header["kid"] = "test-key"
			signed, err := token.SignedString(issuer.signingKey)
			require.NoError(t, err)
			response.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(response).Encode(map[string]any{
				"access_token": "must-be-discarded",
				"token_type":   "Bearer",
				"expires_in":   3600,
				"id_token":     signed,
			})
		default:
			http.NotFound(response, request)
		}
	}))
	t.Cleanup(issuer.server.Close)
	return issuer
}

func (issuer *oidcTestIssuer) service(t *testing.T) (*Service, *memoryTransactionStore) {
	t.Helper()
	store := newMemoryTransactionStore()
	config := ProviderConfig{
		Provider:              issuer.provider,
		ClientID:              issuer.clientID,
		ClientSecret:          "test-secret",
		RedirectURL:           "https://app.example.test/auth/oidc/" + string(issuer.provider) + "/callback",
		AuthorizationEndpoint: issuer.server.URL + "/authorize",
		TokenEndpoint:         issuer.server.URL + "/token",
		JWKSURL:               issuer.server.URL + "/keys",
	}
	service, err := NewService(store, issuer.server.Client(), config)
	require.NoError(t, err)
	return service, store
}

func (issuer *oidcTestIssuer) begin(t *testing.T, service *Service, intent Intent, binding string) AuthorizationRequest {
	t.Helper()
	request, err := service.Begin(context.Background(), issuer.provider, intent, binding)
	require.NoError(t, err)
	parsed, err := url.Parse(request.URL)
	require.NoError(t, err)
	issuer.expectedCodeChallenge = parsed.Query().Get("code_challenge")
	issuer.claims["nonce"] = parsed.Query().Get("nonce")
	return request
}

func TestBeginUsesIdentityOnlyScopesAndPKCE(t *testing.T) {
	issuer := newOIDCTestIssuer(t, ProviderGoogle)
	service, store := issuer.service(t)
	binding, err := GenerateBrowserBinding()
	require.NoError(t, err)

	request := issuer.begin(t, service, IntentSignup, binding)
	parsed, err := url.Parse(request.URL)
	require.NoError(t, err)
	query := parsed.Query()

	scopes := strings.Fields(query.Get("scope"))
	sort.Strings(scopes)
	assert.Equal(t, []string{"email", "openid", "profile"}, scopes)
	assert.Equal(t, "code", query.Get("response_type"))
	assert.Equal(t, "S256", query.Get("code_challenge_method"))
	assert.NotEmpty(t, query.Get("code_challenge"))
	assert.NotEmpty(t, query.Get("nonce"))
	assert.Equal(t, "select_account", query.Get("prompt"))
	assert.Equal(t, "*", query.Get("hd"))
	assert.NotContains(t, request.URL, "offline_access")
	assert.NotContains(t, request.URL, "gmail")

	transaction := store.transactions[request.State]
	challenge := sha256.Sum256([]byte(transaction.PKCEVerifier))
	assert.Equal(t, query.Get("code_challenge"), base64.RawURLEncoding.EncodeToString(challenge[:]))
	assert.Equal(t, query.Get("nonce"), transaction.Nonce)
	assert.NotEqual(t, request.State, transaction.Nonce)
	assert.NotEqual(t, binding, transaction.BrowserBindingHash)
}

func TestCompleteGoogleWorkspaceIdentityIsOneTime(t *testing.T) {
	issuer := newOIDCTestIssuer(t, ProviderGoogle)
	issuer.claims = map[string]any{
		"iss":            googleIssuer,
		"email":          "Ada@Example.com",
		"email_verified": true,
		"given_name":     "Ada",
		"family_name":    "Lovelace",
		"name":           "Ada Lovelace",
		"hd":             "Example.com",
	}
	service, _ := issuer.service(t)
	binding, err := GenerateBrowserBinding()
	require.NoError(t, err)
	request := issuer.begin(t, service, IntentSignup, binding)

	result, err := service.Complete(context.Background(), ProviderGoogle, AuthorizationResponse{
		State: request.State,
		Code:  "test-code",
	}, binding)
	require.NoError(t, err)
	assert.Equal(t, IntentSignup, result.Intent)
	assert.Equal(t, VerifiedIdentity{
		Provider:      ProviderGoogle,
		Issuer:        googleIssuer,
		Subject:       "stable-subject",
		Email:         "ada@example.com",
		EmailVerified: true,
		FirstName:     "Ada",
		LastName:      "Lovelace",
		DisplayName:   "Ada Lovelace",
		HostedDomain:  "example.com",
	}, result.Identity)
	assert.Equal(t, 1, issuer.tokenRequests)

	_, err = service.Complete(context.Background(), ProviderGoogle, AuthorizationResponse{
		State: request.State,
		Code:  "test-code",
	}, binding)
	assert.ErrorIs(t, err, ErrInvalidState)
	assert.Equal(t, 1, issuer.tokenRequests)
}

func TestCompleteConsumesStateOnBrowserBindingMismatch(t *testing.T) {
	issuer := newOIDCTestIssuer(t, ProviderGoogle)
	service, _ := issuer.service(t)
	binding, err := GenerateBrowserBinding()
	require.NoError(t, err)
	wrongBinding, err := GenerateBrowserBinding()
	require.NoError(t, err)
	request := issuer.begin(t, service, IntentLogin, binding)

	result, err := service.Complete(context.Background(), ProviderGoogle, AuthorizationResponse{
		State: request.State,
		Code:  "test-code",
	}, wrongBinding)
	assert.Equal(t, IntentLogin, result.Intent)
	assert.ErrorIs(t, err, ErrInvalidBrowserBinding)
	_, err = service.Complete(context.Background(), ProviderGoogle, AuthorizationResponse{
		State: request.State,
		Code:  "test-code",
	}, binding)
	assert.ErrorIs(t, err, ErrInvalidState)
	assert.Zero(t, issuer.tokenRequests)
}

func TestCompleteRejectsGooglePersonalAccount(t *testing.T) {
	issuer := newOIDCTestIssuer(t, ProviderGoogle)
	issuer.claims = map[string]any{
		"iss":            googleIssuer,
		"email":          "person@gmail.com",
		"email_verified": true,
	}
	service, _ := issuer.service(t)
	binding, err := GenerateBrowserBinding()
	require.NoError(t, err)
	request := issuer.begin(t, service, IntentSignup, binding)

	_, err = service.Complete(context.Background(), ProviderGoogle, AuthorizationResponse{State: request.State, Code: "test-code"}, binding)
	assert.ErrorIs(t, err, ErrPersonalAccount)
}

func TestCompleteRejectsInvalidSignatureNonceAudienceIssuerAndExpiry(t *testing.T) {
	tests := []struct {
		name             string
		claims           map[string]any
		invalidSignature bool
	}{
		{name: "signature", invalidSignature: true},
		{name: "nonce", claims: map[string]any{"nonce": "attacker-nonce"}},
		{name: "audience", claims: map[string]any{"aud": "another-client"}},
		{name: "issuer", claims: map[string]any{"iss": "https://attacker.example"}},
		{name: "expiry", claims: map[string]any{"exp": time.Now().Add(-time.Hour).Unix()}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			issuer := newOIDCTestIssuer(t, ProviderGoogle)
			issuer.claims = map[string]any{
				"iss":            googleIssuer,
				"email":          "ada@example.com",
				"email_verified": true,
				"hd":             "example.com",
			}
			for key, value := range test.claims {
				issuer.claims[key] = value
			}
			if test.invalidSignature {
				alternateSigningKey, keyErr := rsa.GenerateKey(rand.Reader, 2048)
				require.NoError(t, keyErr)
				issuer.signingKey = alternateSigningKey
			}
			service, _ := issuer.service(t)
			binding, err := GenerateBrowserBinding()
			require.NoError(t, err)
			request := issuer.begin(t, service, IntentLogin, binding)

			// begin writes the correct nonce; restore the test override when
			// this case is specifically exercising nonce validation.
			if test.name == "nonce" {
				issuer.claims["nonce"] = "attacker-nonce"
			}
			_, err = service.Complete(context.Background(), ProviderGoogle, AuthorizationResponse{State: request.State, Code: "test-code"}, binding)
			assert.ErrorIs(t, err, ErrIDTokenInvalid)
		})
	}
}

func TestCompleteMicrosoftOrganizationsIdentity(t *testing.T) {
	tenantID := "f1a1ac89-4054-4a73-9d21-792d426996b8"
	objectID := "1fc9a0b8-cba7-4e8e-a435-d1e94b125a30"
	issuer := newOIDCTestIssuer(t, ProviderMicrosoft)
	issuer.claims = map[string]any{
		"iss":                fmt.Sprintf("https://login.microsoftonline.com/%s/v2.0", tenantID),
		"preferred_username": "Grace@Example.com",
		"given_name":         "Grace",
		"family_name":        "Hopper",
		"name":               "Grace Hopper",
		"tid":                tenantID,
		"oid":                objectID,
		"idp":                fmt.Sprintf("https://sts.windows.net/%s/", tenantID),
	}
	service, _ := issuer.service(t)
	binding, err := GenerateBrowserBinding()
	require.NoError(t, err)
	request := issuer.begin(t, service, IntentLogin, binding)

	result, err := service.Complete(context.Background(), ProviderMicrosoft, AuthorizationResponse{State: request.State, Code: "test-code"}, binding)
	require.NoError(t, err)
	assert.Equal(t, IntentLogin, result.Intent)
	assert.Equal(t, ProviderMicrosoft, result.Identity.Provider)
	assert.Equal(t, "grace@example.com", result.Identity.Email)
	assert.False(t, result.Identity.EmailVerified)
	assert.Equal(t, tenantID, result.Identity.TenantID)
	assert.Equal(t, objectID, result.Identity.ObjectID)
}

func TestCompleteMicrosoftIdentityWithoutEmailHint(t *testing.T) {
	tenantID := "f1a1ac89-4054-4a73-9d21-792d426996b8"
	objectID := "1fc9a0b8-cba7-4e8e-a435-d1e94b125a30"
	issuer := newOIDCTestIssuer(t, ProviderMicrosoft)
	issuer.claims = map[string]any{
		"iss": fmt.Sprintf("https://login.microsoftonline.com/%s/v2.0", tenantID),
		"tid": tenantID,
		"oid": objectID,
		"idp": fmt.Sprintf("https://sts.windows.net/%s/", tenantID),
	}
	service, _ := issuer.service(t)
	binding, err := GenerateBrowserBinding()
	require.NoError(t, err)
	request := issuer.begin(t, service, IntentLogin, binding)

	result, err := service.Complete(
		context.Background(),
		ProviderMicrosoft,
		AuthorizationResponse{State: request.State, Code: "test-code"},
		binding,
	)
	require.NoError(t, err)
	assert.Equal(t, ProviderMicrosoft, result.Identity.Provider)
	assert.Equal(t, "stable-subject", result.Identity.Subject)
	assert.Empty(t, result.Identity.Email)
	assert.False(t, result.Identity.EmailVerified)
	assert.Equal(t, tenantID, result.Identity.TenantID)
	assert.Equal(t, objectID, result.Identity.ObjectID)
}

// A signature-valid token whose iss names a different tenant than its tid must
// be rejected: the issuer is derived from tid and compared to the iss claim.
func TestCompleteRejectsMicrosoftIssuerTenantMismatch(t *testing.T) {
	tenantID := "f1a1ac89-4054-4a73-9d21-792d426996b8"
	otherTenantID := "d12289aa-dce3-4321-87ae-75073d0c8927"
	issuer := newOIDCTestIssuer(t, ProviderMicrosoft)
	issuer.claims = map[string]any{
		"iss":                fmt.Sprintf("https://login.microsoftonline.com/%s/v2.0", otherTenantID),
		"preferred_username": "grace@example.com",
		"tid":                tenantID,
		"oid":                "1fc9a0b8-cba7-4e8e-a435-d1e94b125a30",
		"idp":                fmt.Sprintf("https://sts.windows.net/%s/", tenantID),
	}
	service, _ := issuer.service(t)
	binding, err := GenerateBrowserBinding()
	require.NoError(t, err)
	request := issuer.begin(t, service, IntentLogin, binding)

	_, err = service.Complete(
		context.Background(),
		ProviderMicrosoft,
		AuthorizationResponse{State: request.State, Code: "test-code"},
		binding,
	)
	assert.ErrorIs(t, err, ErrIDTokenInvalid)
}

func TestCompleteRejectsMicrosoftPersonalAccounts(t *testing.T) {
	tests := []struct {
		name string
		tid  string
		idp  string
	}{
		{"consumer tenant", consumerTenantID, ""},
		{"personal guest identity", "f1a1ac89-4054-4a73-9d21-792d426996b8", "live.com"},
		{"personal guest STS identity", "f1a1ac89-4054-4a73-9d21-792d426996b8", "https://sts.windows.net/9188040d-6c67-4c5b-b112-36a304b66dad/"},
		{"personal guest mixed-case STS identity", "f1a1ac89-4054-4a73-9d21-792d426996b8", " HTTPS://STS.WINDOWS.NET/9188040D-6C67-4C5B-B112-36A304B66DAD/ "},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			issuer := newOIDCTestIssuer(t, ProviderMicrosoft)
			issuer.claims = map[string]any{
				"iss":                fmt.Sprintf("https://login.microsoftonline.com/%s/v2.0", test.tid),
				"preferred_username": "person@example.com",
				"tid":                test.tid,
				"oid":                "1fc9a0b8-cba7-4e8e-a435-d1e94b125a30",
				"idp":                test.idp,
			}
			service, _ := issuer.service(t)
			binding, err := GenerateBrowserBinding()
			require.NoError(t, err)
			request := issuer.begin(t, service, IntentLogin, binding)

			_, err = service.Complete(context.Background(), ProviderMicrosoft, AuthorizationResponse{State: request.State, Code: "test-code"}, binding)
			assert.ErrorIs(t, err, ErrPersonalAccount)
		})
	}
}

func TestAuthorizationDenialConsumesStateWithoutTokenExchange(t *testing.T) {
	issuer := newOIDCTestIssuer(t, ProviderGoogle)
	service, _ := issuer.service(t)
	binding, err := GenerateBrowserBinding()
	require.NoError(t, err)
	request := issuer.begin(t, service, IntentSignup, binding)

	result, err := service.Complete(context.Background(), ProviderGoogle, AuthorizationResponse{
		State: request.State,
		Error: "access_denied",
	}, binding)
	assert.Equal(t, IntentSignup, result.Intent)
	assert.ErrorIs(t, err, ErrAuthorizationDenied)
	assert.Zero(t, issuer.tokenRequests)
	_, err = service.Complete(context.Background(), ProviderGoogle, AuthorizationResponse{State: request.State, Code: "test-code"}, binding)
	assert.True(t, errors.Is(err, ErrInvalidState))
}
