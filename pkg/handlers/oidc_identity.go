package handlers

import (
	"encoding/json"
	"errors"
	"log"
	"strings"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/oidcauth"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/session"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// pendingOIDCSessionKey holds a JSON pendingOIDCIdentity between the provider
// callback and the point where the user proves control of the address (email
// code) or finishes an already-trusted signup. Its lifetime is the session's;
// a stale value simply fails against an expired login code.
const pendingOIDCSessionKey = "pending_oidc_link"

var (
	errOIDCIdentityLinkedElsewhere = errors.New("OIDC identity is linked to another user")
	errPendingOIDCInvalid          = errors.New("pending OIDC identity is missing or invalid")
)

// pendingOIDCIdentity is the verified provider identity staged in the session.
// Provider tokens are never included; the row it becomes is keyed by issuer and
// subject.
type pendingOIDCIdentity struct {
	Provider     oidcauth.Provider `json:"provider"`
	Issuer       string            `json:"issuer"`
	Subject      string            `json:"subject"`
	TenantID     string            `json:"tenant_id,omitempty"`
	Email        string            `json:"email"`
	FirstName    string            `json:"first_name,omitempty"`
	LastName     string            `json:"last_name,omitempty"`
	TargetUserID uuid.UUID         `json:"target_user_id"`
}

func init() {
	SetOIDCVerifiedIdentityHandler(handleVerifiedOIDCIdentity)
}

// handleVerifiedOIDCIdentity turns a signature-checked provider identity into
// one of three outcomes:
//
//  1. the (issuer, subject) is already linked -> log in;
//  2. no link, the email matches an established account -> link and log in;
//  3. no link, no account -> account_not_found (there is no self-serve signup).
func handleVerifiedOIDCIdentity(c fiber.Ctx, result oidcauth.AuthorizationResult) error {
	identity := result.Identity
	if identity.Provider == "" || strings.TrimSpace(identity.Issuer) == "" || strings.TrimSpace(identity.Subject) == "" {
		return FinishOIDCWithError(c, result.Intent, "invalid_identity", identity.Provider)
	}
	db := database.DB

	linked := model.AuthIdentity{}
	err := db.Where(
		"provider = ? AND issuer = ? AND subject = ?",
		identity.Provider, identity.Issuer, identity.Subject,
	).First(&linked).Error
	if err == nil {
		return authenticateLinkedOIDCIdentity(c, result, linked)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("OIDC identity lookup failed for %s: %v", identity.Provider, err)
		return FinishOIDCWithError(c, result.Intent, "provider_error", identity.Provider)
	}

	if strings.TrimSpace(identity.Email) == "" {
		return FinishOIDCWithError(c, result.Intent, "invalid_identity", identity.Provider)
	}
	match, err := userMatchingOIDCEmail(db, identity.Email)
	if err == nil {
		return challengeOIDCEmailMatch(c, result, match)
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		log.Printf("OIDC email lookup failed for %s: %v", identity.Provider, err)
		return FinishOIDCWithError(c, result.Intent, "provider_error", identity.Provider)
	}

	// There is no self-serve signup: an unknown address has no account.
	return FinishOIDCWithError(c, result.Intent, "account_not_found", identity.Provider)
}

// failOIDCFlow turns an internal error into the same visible outcome as every
// other callback failure: the provider's error page, not a bare 500 dropped on
// the user mid-sign-in. The cause is logged here because the redirect
// deliberately tells the user nothing about it.
func failOIDCFlow(c fiber.Ctx, result oidcauth.AuthorizationResult, stage string, err error) error {
	log.Printf("OIDC %s failed for %s during %s: %v", result.Intent, result.Identity.Provider, stage, err)
	return FinishOIDCWithError(c, result.Intent, "provider_error", result.Identity.Provider)
}

// userMatchingOIDCEmail finds the account for a provider-asserted address the
// same way the email-code login does (HandleLoginPost, via
// model.FindUserByEmail): the same predicate and the first row. Nothing
// enforces uniqueness on users.email, so an address can match more than one
// row; both entry points must resolve that identically rather than one
// refusing where the other succeeds.
func userMatchingOIDCEmail(db *gorm.DB, email string) (model.User, error) {
	return model.FindUserByEmail(db, email)
}

// challengeOIDCEmailMatch handles case 2: an account already uses this address.
// An established account trusts the provider's validated work identity, links
// its stable subject, and logs in immediately.
func challengeOIDCEmailMatch(c fiber.Ctx, result oidcauth.AuthorizationResult, user model.User) error {
	db := database.DB
	var roleCount int64
	if err := db.Model(&model.Role{}).Where("user_id = ? AND deleted_at IS NULL", user.ID).Count(&roleCount).Error; err != nil {
		return failOIDCFlow(c, result, "role lookup", err)
	}

	if roleCount > 0 {
		pending := pendingOIDCIdentityFrom(result.Identity, user.ID)
		if err := ensureOIDCIdentity(db, pending, user.ID); err != nil {
			return failOIDCFlow(c, result, "linking provider identity", err)
		}

		linked := model.AuthIdentity{}
		if err := db.Where(
			"provider = ? AND issuer = ? AND subject = ?",
			pending.Provider, pending.Issuer, pending.Subject,
		).First(&linked).Error; err != nil {
			return failOIDCFlow(c, result, "loading provider identity", err)
		}
		return authenticateLinkedOIDCIdentity(c, result, linked)
	}

	// No org: the user belongs to no team, so there is nothing to sign in to.
	return FinishOIDCWithError(c, result.Intent, "account_not_found", result.Identity.Provider)
}

// authenticateLinkedOIDCIdentity handles case 1: the (issuer, subject) already
// maps to a user. With a usable org the user is logged in.
func authenticateLinkedOIDCIdentity(c fiber.Ctx, result oidcauth.AuthorizationResult, linked model.AuthIdentity) error {
	db := database.DB
	user := model.User{}
	if err := db.Where("id = ?", linked.UserID).First(&user).Error; err != nil {
		log.Printf("OIDC identity %s points to a missing user: %v", linked.ID, err)
		return FinishOIDCWithError(c, result.Intent, "account_not_found", result.Identity.Provider)
	}
	roles := []model.Role{}
	if err := db.Where("user_id = ? AND deleted_at IS NULL", user.ID).Order("created_at ASC").Find(&roles).Error; err != nil {
		return failOIDCFlow(c, result, "role lookup", err)
	}

	if len(roles) == 0 {
		return FinishOIDCWithError(c, result.Intent, "account_not_found", result.Identity.Provider)
	}

	// Bookkeeping, not a precondition for signing in: a failure here is logged
	// and stepped over rather than turned into a failed login.
	if err := db.Model(&model.AuthIdentity{}).Where("id = ?", linked.ID).Update("last_login_at", time.Now()).Error; err != nil {
		log.Printf("OIDC last_login_at update failed for identity %s: %v", linked.ID, err)
	}
	role := roles[0]
	if err := setAuthenticatedSessions(c, user, role); err != nil {
		return failOIDCFlow(c, result, "session creation", err)
	}
	return oidcHandoff(c, postAuthLandingPath)
}

// stagePendingOIDCIdentity stashes the provider identity so the email-code path
// (signup verify, or /auth/enter-code) can link it once the address is proven.
func stagePendingOIDCIdentity(c fiber.Ctx, identity oidcauth.VerifiedIdentity, targetUserID uuid.UUID) error {
	sess, err := middleware.GetSession(c)
	if err != nil {
		return err
	}
	defer sess.Release()
	if err := writePendingOIDCIdentity(sess, pendingOIDCIdentityFrom(identity, targetUserID)); err != nil {
		return err
	}
	return sess.Save()
}

func pendingOIDCIdentityFrom(identity oidcauth.VerifiedIdentity, targetUserID uuid.UUID) pendingOIDCIdentity {
	return pendingOIDCIdentity{
		Provider:     identity.Provider,
		Issuer:       strings.TrimSpace(identity.Issuer),
		Subject:      strings.TrimSpace(identity.Subject),
		TenantID:     strings.TrimSpace(identity.TenantID),
		Email:        strings.ToLower(strings.TrimSpace(identity.Email)),
		FirstName:    strings.TrimSpace(identity.FirstName),
		LastName:     strings.TrimSpace(identity.LastName),
		TargetUserID: targetUserID,
	}
}

func writePendingOIDCIdentity(sess *session.Session, pending pendingOIDCIdentity) error {
	encoded, err := json.Marshal(pending)
	if err != nil {
		return err
	}
	sess.Set(pendingOIDCSessionKey, string(encoded))
	return nil
}

func clearPendingOIDCSessionValues(sess *session.Session) {
	sess.Delete(pendingOIDCSessionKey)
}

func pendingOIDCIdentityFromSession(c fiber.Ctx) (pendingOIDCIdentity, bool, error) {
	sess, err := middleware.GetSession(c)
	if err != nil {
		return pendingOIDCIdentity{}, false, err
	}
	raw, _ := sess.Get(pendingOIDCSessionKey).(string)
	sess.Release()
	if strings.TrimSpace(raw) == "" {
		return pendingOIDCIdentity{}, false, nil
	}
	var pending pendingOIDCIdentity
	if err := json.Unmarshal([]byte(raw), &pending); err != nil {
		return pendingOIDCIdentity{}, true, errPendingOIDCInvalid
	}
	if _, err := oidcauth.ParseProvider(string(pending.Provider)); err != nil {
		return pending, true, errPendingOIDCInvalid
	}
	if strings.TrimSpace(pending.Issuer) == "" || strings.TrimSpace(pending.Subject) == "" ||
		strings.TrimSpace(pending.Email) == "" || pending.TargetUserID == uuid.Nil {
		return pending, true, errPendingOIDCInvalid
	}
	return pending, true, nil
}

// persistPendingOIDCLink writes the AuthIdentity row for a staged link once the
// user has proven the address, and clears the stash on success. It is a no-op
// when nothing is staged.
func persistPendingOIDCLink(c fiber.Ctx, userID uuid.UUID) error {
	pending, present, err := pendingOIDCIdentityFromSession(c)
	if err != nil || !present {
		return err
	}
	if pending.TargetUserID != userID {
		return errPendingOIDCInvalid
	}
	if err := ensureOIDCIdentity(database.DB, pending, userID); err != nil {
		return err
	}
	sess, err := middleware.GetSession(c)
	if err != nil {
		return err
	}
	defer sess.Release()
	clearPendingOIDCSessionValues(sess)
	return sess.Save()
}

func ensureOIDCIdentity(db *gorm.DB, pending pendingOIDCIdentity, userID uuid.UUID) error {
	existing := model.AuthIdentity{}
	err := db.Where(
		"provider = ? AND issuer = ? AND subject = ?",
		pending.Provider, pending.Issuer, pending.Subject,
	).First(&existing).Error
	if err == nil {
		if existing.UserID != userID {
			return errOIDCIdentityLinkedElsewhere
		}
		return db.Model(&existing).Update("last_login_at", time.Now()).Error
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	var tenantID *string
	if value := strings.TrimSpace(pending.TenantID); value != "" {
		tenantID = &value
	}
	return db.Create(&model.AuthIdentity{
		UserID:      userID,
		Provider:    string(pending.Provider),
		Issuer:      pending.Issuer,
		Subject:     pending.Subject,
		TenantID:    tenantID,
		EmailAtLink: pending.Email,
		LastLoginAt: time.Now(),
	}).Error
}

// setAuthenticatedSessions issues both cookies for a newly authenticated user
// (email code or OIDC) and retires the ones the request came in with. Reset()
// alone does not retire them here: the request that authenticates carries at
// most one of the two cookies, and fiber's shared request-local session id can
// hide even that one from its own store, leaving the old record alive.
//
// Fiber's session stores share one request-local session id, so resetting the
// strict record before opening the lax store is what makes the stores issue
// distinct records instead of silently reusing whichever store ran first.
func setAuthenticatedSessions(c fiber.Ctx, user model.User, role model.Role) error {
	previous := middleware.CapturePreviousSessionIDs(c)
	strictSession, err := middleware.GetSession(c)
	if err != nil {
		return err
	}
	defer strictSession.Release()
	if err := strictSession.Reset(); err != nil {
		return err
	}
	setAuthenticationSessionValues(strictSession, user, role)
	strictID := strictSession.ID()
	if err := strictSession.Save(); err != nil {
		return err
	}

	laxSession, err := middleware.GetLaxSession(c)
	if err != nil {
		return err
	}
	defer laxSession.Release()
	if err := laxSession.Reset(); err != nil {
		return err
	}
	setAuthenticationSessionValues(laxSession, user, role)
	laxID := laxSession.ID()
	if err := laxSession.Save(); err != nil {
		return err
	}

	previous.Invalidate(strictID, laxID)
	return nil
}

func setAuthenticationSessionValues(sess *session.Session, user model.User, role model.Role) {
	sess.Set("user_id", user.ID.String())
	sess.Set("org_id", role.OrgId.String())
	sess.Set("user_email", user.Email)
	sess.Set("user_name", user.Name)
	sess.Set("is_agent_admin", role.Permissions.IsAgentAdmin)
	sess.Set("is_admin", role.IsAdmin)
}

func oidcLoginViewData(data fiber.Map) fiber.Map {
	if data == nil {
		data = fiber.Map{}
	}
	data["google_enabled"] = oidcauth.ProviderConfigured("google")
	data["microsoft_enabled"] = oidcauth.ProviderConfigured("microsoft")
	return data
}

func clearPendingOIDCIdentityForLoginStart(c fiber.Ctx) error {
	sess, err := middleware.GetSession(c)
	if err != nil {
		return err
	}
	defer sess.Release()
	if raw, _ := sess.Get(pendingOIDCSessionKey).(string); strings.TrimSpace(raw) == "" {
		return nil
	}
	// Starting a different login flow abandons the whole staged OIDC action.
	clearPendingOIDCSessionValues(sess)
	return sess.Save()
}
