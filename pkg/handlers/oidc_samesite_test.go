package handlers

import (
	"context"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/oidcauth"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// browserClient applies the two SameSite rules that decide whether the OIDC
// callback works: a navigation whose initiator is another site never carries a
// SameSite=Strict cookie, and a server redirect inherits that initiator, so a
// chain starting at the provider stays cross-site however many hops it takes.
// Set-Cookie is honoured either way - storing a cookie is not restricted by
// SameSite, which is exactly why a callback can set a session that the redirect
// target then fails to send back.
//
// Tests that build requests with hand-written Cookie headers cannot see any of
// this; every scenario below passes there whether or not the fix exists.
type browserClient struct {
	t   *testing.T
	app *fiber.App
	jar map[string]storedCookie
}

type storedCookie struct {
	value    string
	sameSite http.SameSite
}

type visitedPage struct {
	path     string
	response *http.Response
	body     string
}

func newBrowserClient(t *testing.T, app *fiber.App) *browserClient {
	return &browserClient{t: t, app: app, jar: map[string]storedCookie{}}
}

// arriveFromProvider models the top-level GET the identity provider sends the
// browser back with.
func (b *browserClient) arriveFromProvider(path string) visitedPage {
	return b.navigate(path, true)
}

func (b *browserClient) open(path string) visitedPage {
	return b.navigate(path, false)
}

func (b *browserClient) navigate(path string, initiatedByAnotherSite bool) visitedPage {
	b.t.Helper()
	for hop := 0; hop < 8; hop++ {
		response, body := b.send(http.MethodGet, path, nil, initiatedByAnotherSite)
		if location := response.Header.Get(fiber.HeaderLocation); location != "" {
			require.True(b.t, strings.HasPrefix(location, "/"), "unexpected off-site redirect to %s", location)
			// A redirect is not a new initiator: the chain is still attributed
			// to whoever started it.
			path = location
			continue
		}
		if destination, ok := handoffDestinationOf(body); ok {
			// This page is committed on our own origin, so it - not the
			// provider - initiates what it navigates to next.
			path, initiatedByAnotherSite = destination, false
			continue
		}
		return visitedPage{path: path, response: response, body: body}
	}
	require.FailNow(b.t, "navigation never settled", path)
	return visitedPage{}
}

// submit models a form post from the page the browser is currently showing,
// which is always one of ours.
func (b *browserClient) submit(path string, form url.Values) (*http.Response, string) {
	b.t.Helper()
	return b.send(http.MethodPost, path, form, false)
}

func (b *browserClient) send(method string, path string, form url.Values, initiatedByAnotherSite bool) (*http.Response, string) {
	b.t.Helper()
	body := strings.NewReader("")
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	request := httptest.NewRequest(method, path, body)
	if form != nil {
		request.Header.Set(fiber.HeaderContentType, fiber.MIMEApplicationForm)
	}
	for name, cookie := range b.jar {
		if initiatedByAnotherSite && cookie.sameSite == http.SameSiteStrictMode {
			continue
		}
		request.AddCookie(&http.Cookie{Name: name, Value: cookie.value})
	}

	response, err := b.app.Test(request, fiber.TestConfig{Timeout: 0, FailOnTimeout: false})
	require.NoError(b.t, err)
	b.storeCookies(response)
	content, err := io.ReadAll(response.Body)
	require.NoError(b.t, err)
	require.NoError(b.t, response.Body.Close())
	return response, string(content)
}

func (b *browserClient) storeCookies(response *http.Response) {
	for _, cookie := range response.Cookies() {
		if cookie.MaxAge < 0 || (!cookie.Expires.IsZero() && cookie.Expires.Before(time.Now())) {
			delete(b.jar, cookie.Name)
			continue
		}
		b.jar[cookie.Name] = storedCookie{value: cookie.Value, sameSite: cookie.SameSite}
	}
}

func (b *browserClient) cookie(name string) (storedCookie, bool) {
	cookie, ok := b.jar[name]
	return cookie, ok
}

var oidcHandoffLinkPattern = regexp.MustCompile(`<a id="oauth-success-return" href="([^"]+)"`)

func handoffDestinationOf(body string) (string, bool) {
	match := oidcHandoffLinkPattern.FindStringSubmatch(body)
	if match == nil {
		return "", false
	}
	return html.UnescapeString(match[1]), true
}

func (page visitedPage) render(t *testing.T) map[string]any {
	t.Helper()
	rendered := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(page.body), &rendered), "body was not a rendered view: %s", page.body)
	return rendered
}

// recordingViews stands in for the Pug engine and hands the view name and its
// data back as JSON so a test can assert on what the page was told to show.
type recordingViews struct{}

func (recordingViews) Load() error { return nil }

func (recordingViews) Render(writer io.Writer, name string, binding interface{}, _ ...string) error {
	if name == "oauth_success" {
		data, _ := binding.(fiber.Map)
		destination, _ := data["returnUrl"].(string)
		_, err := io.WriteString(writer, `<a id="oauth-success-return" href="`+html.EscapeString(destination)+`">Return to murdr.ai</a>`)
		return err
	}
	payload := fiber.Map{"view": name}
	if data, ok := binding.(fiber.Map); ok {
		for key, value := range data {
			payload[key] = value
		}
	}
	return json.NewEncoder(writer).Encode(payload)
}

// sharedSessionStorage mirrors production, where the strict and lax stores are
// backed by the same storage.
type sharedSessionStorage struct {
	mu      sync.Mutex
	entries map[string][]byte
}

func newSharedSessionStorage() *sharedSessionStorage {
	return &sharedSessionStorage{entries: map[string][]byte{}}
}

func (storage *sharedSessionStorage) Get(key string) ([]byte, error) {
	storage.mu.Lock()
	defer storage.mu.Unlock()
	return storage.entries[key], nil
}

func (storage *sharedSessionStorage) Set(key string, value []byte, _ time.Duration) error {
	storage.mu.Lock()
	defer storage.mu.Unlock()
	storage.entries[key] = value
	return nil
}

func (storage *sharedSessionStorage) Delete(key string) error {
	storage.mu.Lock()
	defer storage.mu.Unlock()
	delete(storage.entries, key)
	return nil
}

func (storage *sharedSessionStorage) Reset() error {
	storage.mu.Lock()
	defer storage.mu.Unlock()
	storage.entries = map[string][]byte{}
	return nil
}

func (storage *sharedSessionStorage) GetWithContext(_ context.Context, key string) ([]byte, error) {
	return storage.Get(key)
}

func (storage *sharedSessionStorage) SetWithContext(_ context.Context, key string, value []byte, exp time.Duration) error {
	return storage.Set(key, value, exp)
}

func (storage *sharedSessionStorage) DeleteWithContext(_ context.Context, key string) error {
	return storage.Delete(key)
}

func (storage *sharedSessionStorage) ResetWithContext(_ context.Context) error {
	return storage.Reset()
}

func (storage *sharedSessionStorage) Close() error { return nil }

// has reports whether a session id has a record. Fiber v3 stores session
// records under a "session:" prefix.
func (storage *sharedSessionStorage) has(id string) bool {
	storage.mu.Lock()
	defer storage.mu.Unlock()
	_, ok := storage.entries["session:"+id]
	return ok
}

// oidcBrowserApp wires the real routes a provider callback can land on.
func oidcBrowserApp(t *testing.T) *fiber.App {
	t.Helper()
	app := fiber.New(fiber.Config{Views: recordingViews{}})
	app.Get("/auth/oidc/:provider/callback", HandleOIDCCallback)
	app.Get("/login", HandleLogin)
	app.Get("/login-code", HandleLoginCode)
	app.Post("/auth/login-code", HandleLoginCodePost)
	// The authenticated pages behind RequiresUser only need to report what the
	// strict session says about the visitor.
	authenticated := func(c fiber.Ctx) error {
		sess := middleware.SessionDataAsMap(c)
		return c.JSON(fiber.Map{
			"view":    "authenticated",
			"user_id": sess["user_id"],
			"org_id":  sess["org_id"],
		})
	}
	app.Get("/agent", authenticated)
	return app
}

func configureOIDCCallbackResult(t *testing.T, result oidcauth.AuthorizationResult) {
	t.Helper()
	oidcHandlerRuntime.Lock()
	previousService := oidcHandlerRuntime.service
	previousHandler := oidcHandlerRuntime.verifiedHandler
	oidcHandlerRuntime.service = &fakeOIDCFlow{completeResult: result}
	oidcHandlerRuntime.verifiedHandler = handleVerifiedOIDCIdentity
	oidcHandlerRuntime.Unlock()
	t.Cleanup(func() {
		oidcHandlerRuntime.Lock()
		oidcHandlerRuntime.service = previousService
		oidcHandlerRuntime.verifiedHandler = previousHandler
		oidcHandlerRuntime.Unlock()
	})
}

func callbackPath(provider oidcauth.Provider) string {
	return "/auth/oidc/" + string(provider) + "/callback?state=opaque-state&code=one-time-code"
}

func prepareOIDCBrowserTest(t *testing.T) {
	t.Helper()
	resetOIDCTestSessions()
	t.Setenv("RUN_ENV", "DEV")
	t.Setenv("SIGNUP_ORG_ID", "")
	t.Setenv("SIGNUP_COL_ID", "")
	t.Setenv("SIGNUP_LIST_ID", "")
}

// An already-linked identity logs straight in, which is the one path that
// writes both session cookies inside the cross-site callback.
func TestLoginWithLinkedIdentityReachesTheAppInARealBrowser(t *testing.T) {
	prepareOIDCBrowserTest(t)
	identity := uniqueOIDCTestIdentity(oidcauth.ProviderGoogle)
	user := createOIDCTestUser(t, identity.Email, true)
	role := createOIDCTestRole(t, user.ID)
	linkOIDCTestIdentity(t, identity, user.ID)
	configureOIDCCallbackResult(t, oidcauth.AuthorizationResult{
		Intent:   oidcauth.IntentLogin,
		Identity: identity,
	})

	browser := newBrowserClient(t, oidcBrowserApp(t))
	landing := browser.arriveFromProvider(callbackPath(oidcauth.ProviderGoogle))

	assert.Equal(t, "/agent", landing.path)
	rendered := landing.render(t)
	assert.Equal(t, user.ID.String(), rendered["user_id"],
		"the app page must receive the strict session the callback issued")
	assert.Equal(t, role.OrgId.String(), rendered["org_id"])
}

// No link yet, but the address already belongs to a finished account: the
// provider identity is linked and authenticated without an email-code detour.
func TestLoginWithUnlinkedMatchingEmailLinksImmediatelyInARealBrowser(t *testing.T) {
	prepareOIDCBrowserTest(t)
	identity := uniqueOIDCTestIdentity(oidcauth.ProviderMicrosoft)
	identity.EmailVerified = false
	user := createOIDCTestUser(t, identity.Email, true)
	role := createOIDCTestRole(t, user.ID)
	configureOIDCCallbackResult(t, oidcauth.AuthorizationResult{
		Intent:   oidcauth.IntentLogin,
		Identity: identity,
	})

	browser := newBrowserClient(t, oidcBrowserApp(t))
	landing := browser.arriveFromProvider(callbackPath(oidcauth.ProviderMicrosoft))

	assert.Equal(t, "/agent", landing.path)
	rendered := landing.render(t)
	assert.Equal(t, user.ID.String(), rendered["user_id"])
	assert.Equal(t, role.OrgId.String(), rendered["org_id"])

	linked := model.AuthIdentity{}
	require.NoError(t, database.DB.
		Where("provider = ? AND issuer = ? AND subject = ?", identity.Provider, identity.Issuer, identity.Subject).
		First(&linked).Error)
	assert.Equal(t, user.ID, linked.UserID)

	var loginCodeCount int64
	require.NoError(t, database.DB.Model(&model.KVStore{}).
		Where("value = ? AND key LIKE ?", user.ID.String(), "LOGIN_CODE:%").
		Count(&loginCodeCount).Error)
	assert.Zero(t, loginCodeCount)
}

// The guard for everything above: with a redirect in place of the handoff page
// the strict cookie never comes back, which is precisely the failure the
// hand-written-cookie tests cannot reproduce.
func TestStrictSessionCookieIsWithheldFromACallbackRedirectButNotFromTheHandoff(t *testing.T) {
	resetOIDCTestSessions()
	app := fiber.New(fiber.Config{Views: oidcTestViews{}})
	app.Get("/callback-with-redirect", func(c fiber.Ctx) error {
		if err := stageStrictSessionValue(c, "staged-by-callback"); err != nil {
			return err
		}
		return c.Redirect().Status(fiber.StatusSeeOther).To("/agent")
	})
	app.Get("/callback-with-handoff", func(c fiber.Ctx) error {
		if err := stageStrictSessionValue(c, "staged-by-callback"); err != nil {
			return err
		}
		return oidcHandoff(c, "/agent")
	})
	app.Get("/agent", func(c fiber.Ctx) error {
		return c.JSON(fiber.Map{"staged": middleware.SessionDataAsMap(c)["staged"]})
	})

	redirected := newBrowserClient(t, app).arriveFromProvider("/callback-with-redirect")
	assert.Equal(t, "/agent", redirected.path)
	assert.Equal(t, nil, redirected.render(t)["staged"],
		"a browser withholds a strict cookie across a redirect it attributes to another site")

	handed := newBrowserClient(t, app).arriveFromProvider("/callback-with-handoff")
	assert.Equal(t, "/agent", handed.path)
	assert.Equal(t, "staged-by-callback", handed.render(t)["staged"],
		"a page committed on our origin makes the next navigation same-site")
}

// Authenticating through the callback replaces both cookies, so the records
// they used to point at must not stay usable. The lax record is the one at
// risk: the callback request carries the lax cookie but fiber's shared
// request-local session id can keep its own store from ever reading it.
func TestOIDCLoginRetiresTheSessionRecordsTheBrowserArrivedWith(t *testing.T) {
	prepareOIDCBrowserTest(t)
	storage := resetOIDCTestSessions()
	identity := uniqueOIDCTestIdentity(oidcauth.ProviderGoogle)
	user := createOIDCTestUser(t, identity.Email, true)
	createOIDCTestRole(t, user.ID)
	linkOIDCTestIdentity(t, identity, user.ID)
	configureOIDCCallbackResult(t, oidcauth.AuthorizationResult{
		Intent:   oidcauth.IntentLogin,
		Identity: identity,
	})

	app := oidcBrowserApp(t)
	// Only the lax session, so the record under test is unambiguously the one
	// the browser carries into the cross-site callback.
	app.Get("/seed-lax-session", func(c fiber.Ctx) error {
		lax, sessErr := middleware.GetLaxSession(c)
		if sessErr != nil {
			return sessErr
		}
		lax.Set("user_id", uuid.NewString())
		return lax.Save()
	})

	browser := newBrowserClient(t, app)
	browser.open("/seed-lax-session")
	previousLax, ok := browser.cookie(middleware.LaxSessionCookieName)
	require.True(t, ok)
	require.True(t, storage.has(previousLax.value))
	_, hasStrict := browser.cookie(middleware.SessionCookieName)
	require.False(t, hasStrict, "the callback must be the request that first issues a strict session")

	browser.arriveFromProvider(callbackPath(oidcauth.ProviderGoogle))

	issuedStrict, ok := browser.cookie(middleware.SessionCookieName)
	require.True(t, ok)
	issuedLax, ok := browser.cookie(middleware.LaxSessionCookieName)
	require.True(t, ok)
	assert.NotEqual(t, previousLax.value, issuedLax.value, "authentication must issue a new lax session")
	assert.NotEqual(t, issuedStrict.value, issuedLax.value, "the two cookies must not share one record")
	assert.True(t, storage.has(issuedStrict.value))
	assert.True(t, storage.has(issuedLax.value))
	assert.False(t, storage.has(previousLax.value),
		"the superseded lax session must be gone from storage, not merely replaced in the cookie jar")
}

// loginCodeForUser reads the one-time code straight out of its KV row, the way
// a developer reads it out of the server log. Tests drive the real code path
// with it - there is no DEV shortcut at the code step.
func loginCodeForUser(t *testing.T, userID uuid.UUID) string {
	t.Helper()
	row := model.KVStore{}
	require.NoError(t, database.DB.
		Where("value = ? AND key LIKE ?", userID.String(), "LOGIN_CODE:%").
		First(&row).Error, "no login code was issued for %s", userID)
	return strings.TrimPrefix(row.Key, "LOGIN_CODE:")
}

func stageStrictSessionValue(c fiber.Ctx, value string) error {
	sess, sessErr := middleware.GetSession(c)
	if sessErr != nil {
		return sessErr
	}
	sess.Set("staged", value)
	return sess.Save()
}

func gjsonString(t *testing.T, body string, key string) string {
	t.Helper()
	payload := map[string]any{}
	require.NoError(t, json.Unmarshal([]byte(body), &payload), body)
	value, _ := payload[key].(string)
	return value
}

func linkOIDCTestIdentity(t *testing.T, identity oidcauth.VerifiedIdentity, userID uuid.UUID) model.AuthIdentity {
	t.Helper()
	tenantID := identity.TenantID
	linked := model.AuthIdentity{
		UserID:      userID,
		Provider:    string(identity.Provider),
		Issuer:      identity.Issuer,
		Subject:     identity.Subject,
		EmailAtLink: identity.Email,
		LastLoginAt: time.Now().Add(-time.Hour),
	}
	if tenantID != "" {
		linked.TenantID = &tenantID
	}
	require.NoError(t, database.DB.Create(&linked).Error)
	return linked
}
