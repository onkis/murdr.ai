package handlers

import (
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/oidcauth"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/extractors"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOIDCEmailMatchLinksAndAuthenticatesCompletedAccountWithoutCode(t *testing.T) {
	for _, provider := range []oidcauth.Provider{oidcauth.ProviderGoogle, oidcauth.ProviderMicrosoft} {
		t.Run(string(provider), func(t *testing.T) {
			resetOIDCTestSessions()

			identity := uniqueOIDCTestIdentity(provider)
			if provider == oidcauth.ProviderMicrosoft {
				identity.EmailVerified = false
			}
			user := createOIDCTestUser(t, identity.Email, true)
			role := createOIDCTestRole(t, user.ID)

			app := fiber.New(fiber.Config{Views: oidcTestViews{}})
			app.Get("/oidc/callback", func(c fiber.Ctx) error {
				return handleVerifiedOIDCIdentity(c, oidcauth.AuthorizationResult{
					Intent:   oidcauth.IntentLogin,
					Identity: identity,
				})
			})
			app.Get("/strict-session", func(c fiber.Ctx) error {
				sess, sessErr := middleware.GetSession(c)
				if sessErr != nil {
					return sessErr
				}
				return c.JSON(fiber.Map{
					"user_id": sess.Get("user_id"),
					"org_id":  sess.Get("org_id"),
				})
			})

			response := oidcTestRequest(t, app, http.MethodGet, "/oidc/callback", nil, nil)
			defer response.Body.Close()
			requireOIDCHandoffTo(t, response, "/agent")
			require.Len(t, response.Cookies(), 2)

			linked := model.AuthIdentity{}
			require.NoError(t, database.DB.
				Where("provider = ? AND issuer = ? AND subject = ?", identity.Provider, identity.Issuer, identity.Subject).
				First(&linked).Error)
			assert.Equal(t, user.ID, linked.UserID)

			var loginCodeCount int64
			require.NoError(t, database.DB.Model(&model.KVStore{}).
				Where("value = ? AND key LIKE ?", user.ID.String(), "LOGIN_CODE:%").
				Count(&loginCodeCount).Error)
			assert.Zero(t, loginCodeCount, "an established account must not receive a login code")

			sessionResponse := oidcTestRequest(t, app, http.MethodGet, "/strict-session", nil, response.Cookies()...)
			defer sessionResponse.Body.Close()
			var sessionState struct {
				UserID string `json:"user_id"`
				OrgID  string `json:"org_id"`
			}
			require.NoError(t, json.NewDecoder(sessionResponse.Body).Decode(&sessionState))
			assert.Equal(t, user.ID.String(), sessionState.UserID)
			assert.Equal(t, role.OrgId.String(), sessionState.OrgID)
		})
	}
}

func TestOIDCEmailMatchAuthenticatesWhenAddressMatchesMultipleUsers(t *testing.T) {
	resetOIDCTestSessions()

	identity := uniqueOIDCTestIdentity(oidcauth.ProviderGoogle)
	primary := createOIDCTestUser(t, identity.Email, true)
	createOIDCTestRole(t, primary.ID)

	// A second established account has the same address (nothing enforces
	// uniqueness on users.email), the shape that produced account_conflict in
	// production. The email-code login path takes the first match; provider
	// login must do the same instead of refusing.
	other := createOIDCTestUser(t, identity.Email, true)
	createOIDCTestRole(t, other.ID)

	app := fiber.New(fiber.Config{Views: oidcTestViews{}})
	app.Get("/oidc/callback", func(c fiber.Ctx) error {
		return handleVerifiedOIDCIdentity(c, oidcauth.AuthorizationResult{
			Intent:   oidcauth.IntentLogin,
			Identity: identity,
		})
	})

	response := oidcTestRequest(t, app, http.MethodGet, "/oidc/callback", nil, nil)
	defer response.Body.Close()
	requireOIDCHandoffTo(t, response, "/agent")
	require.Len(t, response.Cookies(), 2)

	linked := model.AuthIdentity{}
	require.NoError(t, database.DB.
		Where("provider = ? AND issuer = ? AND subject = ?", identity.Provider, identity.Issuer, identity.Subject).
		First(&linked).Error)
	// First() orders by the uuid primary key, so which duplicate wins is
	// arbitrary, exactly as it is for the email-code login. What matters is
	// that the address resolves to an account instead of being refused.
	assert.Contains(t, []uuid.UUID{primary.ID, other.ID}, linked.UserID)
}

func TestLinkedMicrosoftIdentityWithoutEmailHintAuthenticates(t *testing.T) {
	resetOIDCTestSessions()

	identity := uniqueOIDCTestIdentity(oidcauth.ProviderMicrosoft)
	identity.Email = ""
	identity.EmailVerified = false
	user := createOIDCTestUser(t, "linked-no-hint-"+uuid.NewString()+"@example.com", true)
	role := createOIDCTestRole(t, user.ID)
	tenantID := identity.TenantID
	linkedIdentity := model.AuthIdentity{
		UserID:      user.ID,
		Provider:    string(identity.Provider),
		Issuer:      identity.Issuer,
		Subject:     identity.Subject,
		TenantID:    &tenantID,
		EmailAtLink: user.Email,
		LastLoginAt: time.Now().Add(-time.Hour),
	}
	require.NoError(t, database.DB.Create(&linkedIdentity).Error)

	app := fiber.New(fiber.Config{Views: oidcTestViews{}})
	app.Get("/oidc/callback", func(c fiber.Ctx) error {
		return handleVerifiedOIDCIdentity(c, oidcauth.AuthorizationResult{
			Intent:   oidcauth.IntentLogin,
			Identity: identity,
		})
	})
	app.Get("/strict-session", func(c fiber.Ctx) error {
		sess, sessErr := middleware.GetSession(c)
		if sessErr != nil {
			return sessErr
		}
		userID, _ := sess.Get("user_id").(string)
		orgID, _ := sess.Get("org_id").(string)
		return c.JSON(fiber.Map{"user_id": userID, "org_id": orgID})
	})

	authResponse := oidcTestRequest(t, app, http.MethodGet, "/oidc/callback", nil, nil)
	defer authResponse.Body.Close()
	requireOIDCHandoffTo(t, authResponse, "/agent")
	require.Len(t, authResponse.Cookies(), 2)

	sessionResponse := oidcTestRequest(t, app, http.MethodGet, "/strict-session", nil, authResponse.Cookies()...)
	defer sessionResponse.Body.Close()
	require.Equal(t, http.StatusOK, sessionResponse.StatusCode)
	var sessionState struct {
		UserID string `json:"user_id"`
		OrgID  string `json:"org_id"`
	}
	require.NoError(t, json.NewDecoder(sessionResponse.Body).Decode(&sessionState))
	assert.Equal(t, user.ID.String(), sessionState.UserID)
	assert.Equal(t, role.OrgId.String(), sessionState.OrgID)
}

func TestUnlinkedMicrosoftIdentityWithoutEmailHintIsRejected(t *testing.T) {
	resetOIDCTestSessions()

	identity := uniqueOIDCTestIdentity(oidcauth.ProviderMicrosoft)
	identity.Email = ""
	identity.EmailVerified = false
	var usersBefore int64
	require.NoError(t, database.DB.Model(&model.User{}).Count(&usersBefore).Error)

	app := fiber.New(fiber.Config{Views: oidcTestViews{}})
	app.Get("/oidc/callback", func(c fiber.Ctx) error {
		return handleVerifiedOIDCIdentity(c, oidcauth.AuthorizationResult{
			Intent:   oidcauth.IntentLogin,
			Identity: identity,
		})
	})

	response := oidcTestRequest(t, app, http.MethodGet, "/oidc/callback", nil, nil)
	defer response.Body.Close()
	requireOIDCHandoffTo(t, response, "/login?oidc_error=invalid_identity&oidc_provider=microsoft")

	var usersAfter int64
	require.NoError(t, database.DB.Model(&model.User{}).Count(&usersAfter).Error)
	assert.Equal(t, usersBefore, usersAfter, "an unlinked subject without an email hint must not create a user")
	var identityCount int64
	require.NoError(t, database.DB.Model(&model.AuthIdentity{}).
		Where("provider = ? AND issuer = ? AND subject = ?", identity.Provider, identity.Issuer, identity.Subject).
		Count(&identityCount).Error)
	assert.Zero(t, identityCount)
}

func TestPendingOIDCLinkRejectsLoginCodeForDifferentUser(t *testing.T) {
	resetOIDCTestSessions()

	identity := uniqueOIDCTestIdentity(oidcauth.ProviderGoogle)
	targetUser := createOIDCTestUser(t, "target-"+uuid.NewString()+"@example.com", true)
	codeUser := createOIDCTestUser(t, "code-"+uuid.NewString()+"@example.com", true)
	createOIDCTestRole(t, codeUser.ID)

	code := strings.ToUpper(strings.ReplaceAll(uuid.NewString(), "-", "")[:6])
	expiresAt := time.Now().Add(10 * time.Minute)
	require.NoError(t, model.KVSet(database.DB, "LOGIN_CODE:"+code, codeUser.ID.String(), &expiresAt))

	app := fiber.New(fiber.Config{Views: oidcTestViews{}})
	app.Get("/stage", func(c fiber.Ctx) error {
		if err := stagePendingOIDCIdentity(c, identity, targetUser.ID); err != nil {
			return err
		}
		return c.SendStatus(http.StatusNoContent)
	})
	app.Post("/auth/enter-code", HandleLoginCodePost)

	stageResponse := oidcTestRequest(t, app, http.MethodGet, "/stage", nil, nil)
	defer stageResponse.Body.Close()
	require.Equal(t, http.StatusNoContent, stageResponse.StatusCode)
	cookie := requireOIDCTestSessionCookie(t, stageResponse)

	form := url.Values{"code": {code}}
	loginResponse := oidcTestRequest(t, app, http.MethodPost, "/auth/enter-code", form, cookie)
	defer loginResponse.Body.Close()
	assert.Equal(t, http.StatusUnauthorized, loginResponse.StatusCode)

	var identityCount int64
	require.NoError(t, database.DB.Model(&model.AuthIdentity{}).
		Where("provider = ? AND issuer = ? AND subject = ?", identity.Provider, identity.Issuer, identity.Subject).
		Count(&identityCount).Error)
	assert.Zero(t, identityCount, "a code for a different user must never attach the staged subject")

	_, err := model.KVGet(database.DB, "LOGIN_CODE:"+code)
	assert.NoError(t, err, "a target-mismatch rejection must not consume the other user's code")
}

func TestEnsureOIDCIdentityIsIdempotentForSameUserAndRejectsOtherUser(t *testing.T) {
	firstUser := createOIDCTestUser(t, "identity-owner-"+uuid.NewString()+"@example.com", true)
	otherUser := createOIDCTestUser(t, "identity-other-"+uuid.NewString()+"@example.com", true)
	identity := uniqueOIDCTestIdentity(oidcauth.ProviderMicrosoft)
	pending := pendingOIDCIdentity{
		Provider: identity.Provider,
		Issuer:   identity.Issuer,
		Subject:  identity.Subject,
		TenantID: identity.TenantID,
		Email:    strings.ToLower(identity.Email),
	}

	require.NoError(t, ensureOIDCIdentity(database.DB, pending, firstUser.ID))
	var initiallyPersisted model.AuthIdentity
	require.NoError(t, database.DB.Where(
		"provider = ? AND issuer = ? AND subject = ?",
		pending.Provider,
		pending.Issuer,
		pending.Subject,
	).First(&initiallyPersisted).Error)

	time.Sleep(time.Millisecond)
	require.NoError(t, ensureOIDCIdentity(database.DB, pending, firstUser.ID))
	var identities []model.AuthIdentity
	require.NoError(t, database.DB.Where(
		"provider = ? AND issuer = ? AND subject = ?",
		pending.Provider,
		pending.Issuer,
		pending.Subject,
	).Find(&identities).Error)
	require.Len(t, identities, 1)
	assert.Equal(t, initiallyPersisted.ID, identities[0].ID)
	assert.Equal(t, firstUser.ID, identities[0].UserID)
	assert.False(t, identities[0].LastLoginAt.Before(initiallyPersisted.LastLoginAt))

	err := ensureOIDCIdentity(database.DB, pending, otherUser.ID)
	assert.ErrorIs(t, err, errOIDCIdentityLinkedElsewhere)
	require.NoError(t, database.DB.Where("id = ?", initiallyPersisted.ID).First(&identities[0]).Error)
	assert.Equal(t, firstUser.ID, identities[0].UserID, "a subject conflict must preserve the original owner")
}

func TestSetOIDCAuthenticatedSessionsUseOnlySelectedRoleGrants(t *testing.T) {
	resetOIDCTestSessions()

	user := createOIDCTestUser(t, "role-scope-"+uuid.NewString()+"@example.com", true)
	selectedRole := createOIDCTestRole(t, user.ID)
	adminRole := model.Role{UserId: user.ID, OrgId: uuid.New(), IsAdmin: true, Permissions: model.Permissions{IsAgentAdmin: true}}
	require.NoError(t, database.DB.Create(&adminRole).Error)
	t.Cleanup(func() {
		database.DB.Unscoped().Where("id = ?", adminRole.ID).Delete(&model.Role{})
	})

	app := fiber.New()
	app.Get("/authenticate", func(c fiber.Ctx) error {
		if err := setAuthenticatedSessions(c, user, selectedRole); err != nil {
			return err
		}
		return c.SendStatus(http.StatusNoContent)
	})
	sessionState := func(sess *session.Session, err error) fiber.Map {
		if err != nil {
			return fiber.Map{"error": err.Error()}
		}
		isAdmin, hasIsAdmin := sess.Get("is_admin").(bool)
		isAgentAdmin, _ := sess.Get("is_agent_admin").(bool)
		orgID, _ := sess.Get("org_id").(string)
		return fiber.Map{
			"has_is_admin":   hasIsAdmin,
			"is_admin":       isAdmin,
			"is_agent_admin": isAgentAdmin,
			"has_is_staff":   sess.Get("is_staff") != nil,
			"org_id":         orgID,
		}
	}
	app.Get("/strict-session", func(c fiber.Ctx) error {
		return c.JSON(sessionState(middleware.GetSession(c)))
	})
	app.Get("/lax-session", func(c fiber.Ctx) error {
		return c.JSON(sessionState(middleware.GetLaxSession(c)))
	})

	authResponse := oidcTestRequest(t, app, http.MethodGet, "/authenticate", nil, nil)
	defer authResponse.Body.Close()
	require.Equal(t, http.StatusNoContent, authResponse.StatusCode)
	require.Len(t, authResponse.Cookies(), 2, "strict and lax sessions should both be established")

	for _, path := range []string{"/strict-session", "/lax-session"} {
		response := oidcTestRequest(t, app, http.MethodGet, path, nil, authResponse.Cookies()...)
		defer response.Body.Close()
		require.Equal(t, http.StatusOK, response.StatusCode)
		var state struct {
			HasIsAdmin   bool   `json:"has_is_admin"`
			IsAdmin      bool   `json:"is_admin"`
			IsAgentAdmin bool   `json:"is_agent_admin"`
			HasIsStaff   bool   `json:"has_is_staff"`
			OrgID        string `json:"org_id"`
		}
		require.NoError(t, json.NewDecoder(response.Body).Decode(&state))
		assert.True(t, state.HasIsAdmin, path)
		assert.False(t, state.IsAdmin, "%s: an admin role in another org must not elevate the selected member role", path)
		assert.False(t, state.IsAgentAdmin, path)
		assert.False(t, state.HasIsStaff, "%s: sessions no longer carry is_staff", path)
		assert.Equal(t, selectedRole.OrgId.String(), state.OrgID, path)
	}
}

// requireOIDCHandoffTo asserts a callback finished on the same-origin handoff
// page instead of a redirect. The browser has to commit a document on our own
// origin before the next navigation, or it withholds the strict session cookie
// this very response just set and the destination reads an empty session.
func requireOIDCHandoffTo(t *testing.T, response *http.Response, destination string) {
	t.Helper()
	require.Equal(t, http.StatusOK, response.StatusCode)
	assert.Empty(t, response.Header.Get(fiber.HeaderLocation), "a callback must not redirect")
	assert.Equal(t, "no-store", response.Header.Get(fiber.HeaderCacheControl))
	assert.Contains(t, response.Header.Get(fiber.HeaderContentType), fiber.MIMETextHTML)

	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	page := html.UnescapeString(string(body))
	assert.Contains(t, page, `<a id="oauth-success-return" href="`+destination+`">Return to murdr.ai</a>`)
	assert.Contains(t, page, "window.location.replace(link.href)")
}

// resetOIDCTestSessions mirrors the production stores: the same cookie names,
// the same SameSite attributes, and one shared storage behind both - the
// details a browser-level test has to see to be worth anything.
func resetOIDCTestSessions() *sharedSessionStorage {
	storage := newSharedSessionStorage()
	middleware.SessionStore = session.NewStore(session.Config{
		Extractor:      extractors.FromCookie(middleware.SessionCookieName),
		CookieHTTPOnly: true,
		CookieSameSite: "Strict",
		Storage:        storage,
	})
	middleware.LaxSessionStore = session.NewStore(session.Config{
		Extractor:      extractors.FromCookie(middleware.LaxSessionCookieName),
		CookieHTTPOnly: true,
		CookieSameSite: "Lax",
		Storage:        storage,
	})
	return storage
}

func uniqueOIDCTestIdentity(provider oidcauth.Provider) oidcauth.VerifiedIdentity {
	unique := uuid.NewString()
	identity := oidcauth.VerifiedIdentity{
		Provider:      provider,
		Issuer:        "https://issuer.example.test/" + string(provider),
		Subject:       "subject-" + unique,
		Email:         "oidc-" + unique + "@example.com",
		EmailVerified: true,
		FirstName:     "Ada",
		LastName:      "Lovelace",
	}
	if provider == oidcauth.ProviderMicrosoft {
		identity.TenantID = uuid.NewString()
	}
	return identity
}

func createOIDCTestUser(t *testing.T, email string, verified bool) model.User {
	t.Helper()
	user := model.User{Email: email, IsEmailVerified: verified}
	require.NoError(t, database.DB.Create(&user).Error)
	cleanupOIDCTestUsers(t, user.ID)
	return user
}

func createOIDCTestRole(t *testing.T, userID uuid.UUID) model.Role {
	t.Helper()
	role := model.Role{UserId: userID, OrgId: uuid.New()}
	require.NoError(t, database.DB.Create(&role).Error)
	t.Cleanup(func() {
		database.DB.Unscoped().Where("id = ?", role.ID).Delete(&model.Role{})
	})
	return role
}

func cleanupOIDCTestUsers(t *testing.T, userIDs ...uuid.UUID) {
	t.Helper()
	t.Cleanup(func() {
		database.DB.Where("user_id IN ?", userIDs).Delete(&model.AuthIdentity{})
		database.DB.Where("value IN ?", uuidStrings(userIDs)).Delete(&model.KVStore{})
		database.DB.Where("id IN ?", userIDs).Delete(&model.User{})
	})
}

func uuidStrings(ids []uuid.UUID) []string {
	values := make([]string, len(ids))
	for i, id := range ids {
		values[i] = id.String()
	}
	return values
}

func oidcTestRequest(
	t *testing.T,
	app *fiber.App,
	method string,
	path string,
	form url.Values,
	cookies ...*http.Cookie,
) *http.Response {
	t.Helper()
	var body *strings.Reader
	if form == nil {
		body = strings.NewReader("")
	} else {
		body = strings.NewReader(form.Encode())
	}
	request := httptest.NewRequest(method, path, body)
	if form != nil {
		request.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationForm)
	}
	for _, cookie := range cookies {
		if cookie != nil {
			request.AddCookie(cookie)
		}
	}
	response, err := app.Test(request, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(t, err)
	return response
}

func requireOIDCTestSessionCookie(t *testing.T, response *http.Response) *http.Cookie {
	t.Helper()
	cookies := response.Cookies()
	require.NotEmpty(t, cookies)
	return cookies[0]
}

type oidcTestViews struct{}

func (oidcTestViews) Load() error {
	return nil
}

func (oidcTestViews) Render(writer io.Writer, name string, binding interface{}, _ ...string) error {
	if name == "oauth_success" {
		data, _ := binding.(fiber.Map)
		destination, _ := data["returnUrl"].(string)
		_, err := io.WriteString(writer,
			`<a id="oauth-success-return" href="`+html.EscapeString(destination)+`">Return to murdr.ai</a>`+
				`<script>var link = document.getElementById('oauth-success-return'); window.location.replace(link.href)</script>`,
		)
		return err
	}
	_, err := io.WriteString(writer, "rendered")
	return err
}
