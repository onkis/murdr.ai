package handlers

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/mailer"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/util"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// sendHTMLEmail sends through Resend (pkg/mailer); tests replace it (SetSendHTMLEmail).
var sendHTMLEmail = mailer.SendHTMLEmail

// CODE_FOR_DEV exposes the most recently generated login code for tests.
var CODE_FOR_DEV string = ""

// recordDevLoginCode publishes the code just generated so tests can read it.
// In DEV, or with LOG_EMAILS=true, SendLoginCodeForEmail prints it instead of
// emailing it ("🔐 login code for ..."),
// which is how a developer gets it - they read the log and type the code like
// any other user. Nothing consumes this to authenticate: every code submitted
// at the code step is checked against the one-time KV row, in DEV as in
// production.
func recordDevLoginCode(code string) {
	if os.Getenv("RUN_ENV") == "DEV" {
		CODE_FOR_DEV = code
	}
}

// HandleLogin handles GET / and GET /login
// Login page handler - redirects to /agent if already authenticated
func HandleLogin(c fiber.Ctx) error {
	// Read/clear the strict signup session before touching the deprecated lax
	// store. Fiber's two session stores share request-local bookkeeping, so the
	// reverse order can make this request miss the strict session cookie.
	if err := clearPendingOIDCIdentityForLoginStart(c); err != nil {
		return err
	}

	sess, err := middleware.GetLaxSession(c)
	if err != nil {
		return err
	}
	defer sess.Release()
	userId, _ := sess.Get("user_id").(string)
	if userId == "" {
		userId, _ = c.Locals("user_id").(string)
	}
	userUUID, _ := uuid.Parse(userId)

	if userUUID != uuid.Nil {
		c.Set("Cache-Control", "no-store")
		return c.Redirect().Status(302).To(postAuthLandingPath)
	}

	return c.Render("login", oidcLoginViewData(fiber.Map{
		"title": "Login: Enter your email address",
	}))
}

// HandleLoginPost handles POST /auth/login
// Process login form submission with email validation and code generation
// Body: Form data with email field
func HandleLoginPost(c fiber.Ctx) error {
	db := database.DB
	email := strings.ToLower(strings.TrimSpace(c.FormValue("email")))
	ip := c.IP()

	sess, err := middleware.GetSession(c)
	if err != nil {
		return err
	}
	userId := sess.Get("user_id")
	sess.Release()
	if userId != nil {
		c.Set("Cache-Control", "no-store")
		return c.Redirect().Status(302).To(postAuthLandingPath)
	}
	if err := clearPendingOIDCIdentityForLoginStart(c); err != nil {
		return err
	}

	validate := validator.New()
	err = validate.Var(email, "required,email")
	if err != nil {
		log.Println("AUTH_ISSUE: submitted email failed validation | auth.go#HandleLoginPost", "email:", email, "ip:", ip)
		return c.Status(400).SendString("email address is invalid")
	}

	rec, findErr := model.FindUserByEmail(db, email)
	if findErr != nil && errors.Is(findErr, gorm.ErrRecordNotFound) {
		log.Println("AUTH_ISSUE: no user found for email | auth.go#HandleLoginPost", "email:", email, "ip:", ip)
		return c.Render("login", oidcLoginViewData(fiber.Map{
			"title":              "Login: Enter your email address",
			"user_not_found":     true,
			"email_address_used": email,
		}))
	} else if findErr != nil {
		log.Println("AUTH_ISSUE: db error looking up user by email | auth.go#HandleLoginPost", "email:", email, "ip:", ip, "err:", findErr)
		return c.SendStatus(400)
	}

	foundRole := model.Role{}
	findRoleErr := db.
		Where("user_id = ?", rec.ID).
		First(&foundRole).Error
	if findRoleErr != nil && !errors.Is(findRoleErr, gorm.ErrRecordNotFound) {
		log.Println("AUTH_ISSUE: Failed to check for existing role | auth.go#HandleLoginPost", "user_id:", rec.ID, "err:", findRoleErr)
		return findRoleErr
	} else if findRoleErr != nil && errors.Is(findRoleErr, gorm.ErrRecordNotFound) {
		log.Println("AUTH_ISSUE: user has no role/org | auth.go#HandleLoginPost", "email:", email, "user_id:", rec.ID)
		return c.Render("login", oidcLoginViewData(fiber.Map{
			"title":              "Login: Enter your email address",
			"roles_not_found":    true,
			"email_address_used": email,
		}))
	}

	code, err := SendLoginCodeForEmail(db, c.RequestCtx(), rec.Email, rec.ID)
	if err != nil {
		log.Println("AUTH_ISSUE: Failed to send email login code | auth.go#HandleLoginPost", "email:", email, "user_id:", rec.ID, "err:", err)
		return c.Status(fiber.StatusServiceUnavailable).Render("login", oidcLoginViewData(fiber.Map{
			"title":              "Login: Enter your email address",
			"send_failed":        true,
			"email_address_used": email,
		}))
	}

	recordDevLoginCode(code)

	return c.Redirect().Status(301).To("/login-code")
}

// Send a login code for a user
// setups a temporary code in the KV store that will be
// authenticated by the login process
func SendLoginCodeForEmail(
	db *gorm.DB,
	ctx context.Context,
	email string,
	userId uuid.UUID,
) (string, error) {
	/* 💂 Validation(s) */
	if db == nil {
		log.Println("AUTH_ISSUE: db is nil | auth.go#SendLoginCodeForEmail")
		return "", errors.New("db is nil | auth.go#SendLoginCodeForEmail")
	}
	if ctx == nil {
		log.Println("AUTH_ISSUE: ctx is nil | auth.go#SendLoginCodeForEmail")
		return "", errors.New("ctx is nil | auth.go#SendLoginCodeForEmail")
	}
	if email == "" {
		log.Println("AUTH_ISSUE: email is empty | auth.go#SendLoginCodeForEmail")
		return "", errors.New("email is empty | auth.go#SendLoginCodeForEmail")
	}
	if userId == uuid.Nil {
		log.Println("AUTH_ISSUE: userId is nil | auth.go#SendLoginCodeForEmail")
		return "", errors.New("userId is nil | auth.go#SendLoginCodeForEmail")
	}

	/* 📝 Generate a login code */
	loginCode := util.RandomString(6)

	if os.Getenv("RUN_ENV") == "DEV" || mailer.LogEmailsFlag() {
		log.Printf("🔐 login code for %s: %s", email, loginCode)
	} else {
		/* 📝 Create an email's HTML */
		emailhtml, err := mailer.LoginEmailBody(loginCode)
		if err != nil {
			log.Println("AUTH_ISSUE: login email template error | auth.go#SendLoginCodeForEmail", "email:", email, "user_id:", userId, "err:", err)
			return "", err
		}

		/* 📝 Send the email */
		sendEmailErr := sendHTMLEmail(ctx, email, mailer.LoginEmailSubject, emailhtml)
		if sendEmailErr != nil {
			log.Println("AUTH_ISSUE: failed to send login code email | auth.go#SendLoginCodeForEmail", "email:", email, "user_id:", userId, "err:", sendEmailErr)
			return "", sendEmailErr
		}
	}

	/* 📝 Save the login code in Key Value Store */
	expiresAt := time.Now().Add(time.Minute * 10)
	setKeyErr := model.KVSet(db, "LOGIN_CODE:"+loginCode, userId.String(), &expiresAt)
	if setKeyErr != nil {
		log.Println("AUTH_ISSUE: failed to save login code in KV store | auth.go#SendLoginCodeForEmail", "email:", email, "user_id:", userId, "err:", setKeyErr)
		return "", setKeyErr
	}

	return loginCode, nil
}

// HandleLoginCode handles GET /auth/login/code
// Display login code entry page
func HandleLoginCode(c fiber.Ctx) error {
	sess, err := middleware.GetSession(c)
	if err != nil {
		return err
	}

	userId := sess.Get("user_id")
	sess.Release()

	if userId != nil {
		c.Set("Cache-Control", "no-store")
		return c.Redirect().Status(302).To(postAuthLandingPath)
	}

	return c.Render("login_code", fiber.Map{
		"title": "Login: Enter your login code",
	})
}

// HandleGetLoginCodeForTestUser handles GET /auth/test-login-code
// Get login code for test user (development only - TODO: secure this endpoint)
func HandleGetLoginCodeForTestUser(c fiber.Ctx) error {
	db := database.DB

	email := strings.ToLower(strings.TrimSpace(c.Query("email")))
	rec := model.User{}
	//Find the user and check for roles
	findErr := db.Where("email = ?", email).First(&rec).Error
	if findErr != nil && errors.Is(findErr, gorm.ErrRecordNotFound) {
		return c.SendStatus(fiber.ErrNotFound.Code) //Probably a better way to do this...
	}
	var numOfRoles int64
	countRolesErr := db.Model(&model.Role{}).Where("user_id = ?", rec.ID).Count(&numOfRoles).Error
	if countRolesErr != nil {
		return countRolesErr
	} else if numOfRoles == 0 {
		return c.SendStatus(fiber.ErrUnauthorized.Code)
	}
	//check the user is on the whitelist
	whitelist := strings.Split(os.Getenv("TEST_USER_WHITELIST"), ",")
	isOnWhitelist := false
	for _, user := range whitelist {
		if user == email {
			isOnWhitelist = true
			break
		}
	}
	if !isOnWhitelist {
		return c.SendStatus(401)
	}

	loginCode := util.RandomString(6)
	fiveMin, _ := time.ParseDuration("5m")

	expiresAt := time.Now().Add(fiveMin)

	model.KVSet(db, "LOGIN_CODE:"+loginCode, rec.ID.String(), &expiresAt)

	return c.JSON(map[string]any{
		"login_code": loginCode,
	})
}

// HandleLoginCodePost handles POST /auth/enter-code
// Process login code verification and create user session
// Body: Form data with login_code field
func HandleLoginCodePost(c fiber.Ctx) error {
	db := database.DB
	code := strings.ToUpper(strings.TrimSpace(c.FormValue("code")))
	ip := c.IP()
	userAgent := c.Get("User-Agent")

	val, err := model.KVGet(db, "LOGIN_CODE:"+code)

	if err == nil && len(val.Value) == 36 {
		user := model.User{}

		userErr := db.Where("id = ?", val.Value).First(&user).Error

		if userErr != nil {
			log.Println("AUTH_ISSUE: code was valid but user lookup failed | auth.go#HandleLoginCodePost", "user_id:", val.Value, "err:", userErr)
			return userErr
		}

		// log.Println("found user", user)

		// The user's role determines the org. Pick the oldest, as the OIDC
		// path does, so a user with more than one role always lands in the same org.
		role := model.Role{}
		orgError := db.Where("user_id = ? AND deleted_at IS NULL", user.ID).Order("created_at ASC").First(&role).Error
		if orgError != nil {
			log.Println("AUTH_ISSUE: code was valid but role/org lookup failed | auth.go#HandleLoginCodePost", "user_id:", user.ID, "err:", orgError)
			return orgError
		}

		if linkErr := persistPendingOIDCLink(c, user.ID); linkErr != nil {
			log.Println("AUTH_ISSUE: OIDC identity link failed after email-code verification | auth.go#HandleLoginCodePost", "user_id:", user.ID, "err:", linkErr)
			return c.SendStatus(fiber.StatusUnauthorized)
		}
		if err := setAuthenticatedSessions(c, user, role); err != nil {
			return err
		}

		kvErrDelErr := db.Delete(val).Error

		if kvErrDelErr != nil {
			log.Println("AUTH_ISSUE: problem deleting login key for user | auth.go#HandleLoginCodePost", user.ID, kvErrDelErr)
		}

		c.Set("Cache-Control", "no-store")

		return c.Redirect().Status(302).To(postAuthLandingPath)

	} else {
		// err == nil here just means "code not found or expired" (KVGet's own
		// query already filters out expired rows) - a real DB/connectivity
		// error looks IDENTICAL to a bad code to the user (401), so log which
		// case it actually was to tell a bad code apart from a system issue.
		if err != nil {
			log.Println("AUTH_ISSUE: error looking up login code (treated as invalid code) | auth.go#HandleLoginCodePost", "ip:", ip, "user_agent:", userAgent, "err:", err)
		} else {
			log.Println("AUTH_ISSUE: login code not found or expired | auth.go#HandleLoginCodePost", "code_len:", len(code), "ip:", ip, "user_agent:", userAgent)
		}
		return c.SendStatus(fiber.ErrUnauthorized.Code)
	}
}

// HandleLogout handles GET /logout and POST /logout
// Clear user session and redirect to login page
func HandleLogout(c fiber.Ctx) error {
	/* 🗑️ Destroy Lax Session */
	laxSession, err := middleware.GetLaxSession(c)
	if err != nil {
		return err
	}
	defer laxSession.Release()
	laxErr := laxSession.Destroy()
	if laxErr != nil {
		log.Println("AUTH_ISSUE: logout failed destroying lax session | auth.go#HandleLogout", laxErr)
		return fmt.Errorf("logout Failed! Problem Removing Session | %w", laxErr)
	}

	/* 🗑️ Destroy main Session */
	session, err := middleware.GetSession(c)
	if err != nil {
		return err
	}
	defer session.Release()
	err = session.Destroy()
	if err != nil {
		log.Println("AUTH_ISSUE: logout failed destroying strict session | auth.go#HandleLogout", err)
		return fmt.Errorf("logout Failed! Problem Removing Session | %w", err)
	}

	redirectLocation := c.Query("r")
	if !isLocalRedirectPath(redirectLocation) {
		redirectLocation = "/login"
	}

	c.Set("Cache-Control", "no-store")
	return c.Redirect().Status(302).To(redirectLocation)
}

// isLocalRedirectPath reports whether r is a path on this site: it starts
// with a single "/" (not "//" or "/\", which browsers treat as another host)
// and holds no control characters, which browsers strip before parsing.
func isLocalRedirectPath(r string) bool {
	if len(r) == 0 || r[0] != '/' {
		return false
	}
	if len(r) > 1 && (r[1] == '/' || r[1] == '\\') {
		return false
	}
	for _, ch := range r {
		if ch < 0x20 || ch == 0x7f {
			return false
		}
	}
	return true
}

// postAuthLandingPath is where a completed interactive sign-in lands.
const postAuthLandingPath = "/agent"
