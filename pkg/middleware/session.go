package middleware

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/extractors"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

var SessionStore *session.Store
var LaxSessionStore *session.Store //Deprecated

const (
	SessionCookieName       = "murdr_session"
	LegacySessionCookieName = "tiga_bot_session"
	LaxSessionCookieName    = "chrome_ext_token" //Deprecated
)

func sessionCookieExtractor() extractors.Extractor {
	return extractors.Extractor{
		Source: extractors.SourceCookie,
		Key:    SessionCookieName,
		Extract: func(c fiber.Ctx) (string, error) {
			if v := c.Cookies(SessionCookieName); v != "" {
				return v, nil
			}
			if v := c.Cookies(LegacySessionCookieName); v != "" {
				return v, nil
			}
			return "", extractors.ErrNotFound
		},
	}
}

// InitSession builds the two session stores on the sessions table of db.
func InitSession(db *gorm.DB) {
	sessionExpiration := 30 * (24 * time.Hour)
	laxSessionExpiration := 30 * (24 * time.Hour) //Deprecated

	storage := NewGormSessionStorage(db)

	var sessionConfig session.Config = session.Config{
		IdleTimeout:    sessionExpiration,
		Extractor:      sessionCookieExtractor(),
		CookieHTTPOnly: true,
		Storage:        storage,
		CookieSameSite: "Strict",
	}

	var laxSessionConfig session.Config = session.Config{ //Deprecated
		IdleTimeout:    laxSessionExpiration,
		Extractor:      extractors.FromCookie(LaxSessionCookieName),
		CookieHTTPOnly: true,
		Storage:        storage,
		CookieSameSite: "Lax",
	}

	if os.Getenv("RUN_ENV") != "DEV" {
		sessionConfig.CookieSecure = true
		laxSessionConfig.CookieSecure = true
	}

	SessionStore = session.NewStore(sessionConfig)
	LaxSessionStore = session.NewStore(laxSessionConfig) //Deprecated
}

// GetSession loads the strict session for this request. Fiber v3 pools
// sessions and no longer recycles them on Save, so the caller must call
// Release() once it is done with the session (Save first if it changed).
//
// An error means the session record could not be read. The caller returns it
// so that the one request fails; the process also runs the background workers
// and must not exit over it.
func GetSession(c fiber.Ctx) (*session.Session, error) {
	sess, err := SessionStore.Get(c)
	if err != nil {
		return nil, fmt.Errorf("session unavailable: %w", err)
	}
	return sess, nil
}

// GetLaxSession loads the lax session; the caller must Release() it, as with
// GetSession.
//
// Deprecated
func GetLaxSession(c fiber.Ctx) (*session.Session, error) {
	sess, err := LaxSessionStore.Get(c)
	if err != nil {
		return nil, fmt.Errorf("session unavailable: %w", err)
	}
	return sess, nil
}

// PreviousSessionIDs holds the session ids a request arrived with so that
// re-authentication can delete the records they point at once new sessions are
// issued.
//
// Capturing them from the cookies is what makes the cleanup reliable. Fiber's
// two stores share one request-local slot for the current session id, so the
// store that runs first and finds no cookie of its own writes an id the other
// store then adopts. The second store never reads its own cookie in that case,
// so its Reset() deletes an id nobody holds and the record the browser was
// actually carrying survives - still valid, for the full session lifetime.
type PreviousSessionIDs struct {
	Strict string
	Lax    string
}

func CapturePreviousSessionIDs(c fiber.Ctx) PreviousSessionIDs {
	// Cloned: c.Cookies returns a view of the request header, and Reset()
	// deletes the session cookie from that header before Invalidate runs.
	strict := c.Cookies(SessionCookieName)
	if strict == "" {
		strict = c.Cookies(LegacySessionCookieName)
	}
	return PreviousSessionIDs{
		Strict: strings.Clone(strict),
		Lax:    strings.Clone(c.Cookies(LaxSessionCookieName)),
	}
}

// Invalidate drops the superseded records, keeping the ids just issued.
func (previous PreviousSessionIDs) Invalidate(strictID string, laxID string) {
	deleteSupersededSession(SessionStore, previous.Strict, strictID)
	deleteSupersededSession(LaxSessionStore, previous.Lax, laxID)
}

func deleteSupersededSession(store *session.Store, id string, issuedID string) {
	if store == nil || id == "" || id == issuedID {
		return
	}
	if err := store.Delete(context.Background(), id); err != nil {
		log.Println("could not delete superseded session", err)
	}
}

// SaveSession saves and then releases the session (Fiber v2's Save did both),
// so the session must not be used afterwards. The session is released whether
// or not the save succeeds.
func SaveSession(session *session.Session) error {
	defer session.Release()
	if err := session.Save(); err != nil {
		return fmt.Errorf("could not save session: %w", err)
	}
	return nil
}

func SessionDataAsMap(c fiber.Ctx) map[string]any {
	data := map[string]any{}
	session, err := GetSession(c)
	if err != nil {
		log.Println("SessionDataAsMap:", err)
		return data
	}
	defer session.Release()

	keys := session.Keys()
	for _, key := range keys {
		name, ok := key.(string)
		if !ok {
			continue
		}
		data[name] = session.Get(key)
	}

	return data
}

func GetUserIdFromSessionAsUUID(c fiber.Ctx) uuid.UUID {
	userId, _ := c.Locals("user_id").(string)
	uuid, parseErr := uuid.Parse(userId)
	if parseErr != nil {
		log.Panic("GetUserIdFromSessionAsUUID UUID parse Error", parseErr)
	}

	return uuid
}

func GetAgentIdFromSession(c fiber.Ctx) uuid.UUID {
	agentId, _ := c.Locals("agent_id").(string)

	if strings.TrimSpace(agentId) == "" {
		return uuid.Nil
	} else {
		uuid, parseErr := uuid.Parse(agentId)
		if parseErr != nil {
			log.Println("Failed to parse agent_id | session.go#GetAgentIdFromSession")
		}

		return uuid
	}
}

func GetOrgIdFromSessionAsUUID(c fiber.Ctx) uuid.UUID {
	orgIdStr, _ := c.Locals("org_id").(string)

	uuid, parseErr := uuid.Parse(orgIdStr)
	if parseErr != nil {
		log.Panic("GetOrgIdFromSessionAsUUID UUID parse Error", parseErr)
	}
	return uuid
}
