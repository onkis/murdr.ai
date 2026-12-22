package middleware

import (
	"encoding/json"
	"log"
	"os"
	"os/exec"
	"strings"
	"murdr/pkg/cache"
	"murdr/pkg/database"
	"murdr/pkg/keylock"
	"murdr/pkg/model"
	"murdr/pkg/util"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type apiKeyCacheEntry struct {
	User    model.User    `json:"user"`
	Role    model.Role    `json:"role"`
	AgentId uuid.NullUUID `json:"agent_id"`
}

func setApiKeyLocals(c fiber.Ctx, user model.User, role model.Role, agentId uuid.UUID) {
	orgId := role.OrgId.String()
	c.Locals("user_id", user.ID.String())
	c.Locals("user_email", user.Email)
	c.Locals("user_name", user.Name)
	c.Locals("org_id", orgId)
	c.Locals("org_id_snake", strings.ReplaceAll(orgId, "-", "_"))
	c.Locals("is_admin", role.IsAdmin)
	c.Locals("is_agent_admin", role.Permissions.IsAgentAdmin)
	c.Locals("agent_id", agentId.String())
}

// RequireApiKey authenticates a sandbox calling back with its agent's key
// (X-Murdr-Auth). Only keys bound to an agent
// are accepted (401 otherwise), and only on the fixed agent scope in
// agentkeyscope.go (403 otherwise).
func RequireApiKey(c fiber.Ctx) error {
	authToken := c.Get("X-Murdr-Auth")
	if authToken == "" {
		return c.SendStatus(401)
	}

	db := database.DB
	cacheKey := apiKeyCacheKey(authToken)

	// Try cache first — no DB hit if present
	if cacheValue, cached := cache.Get(cacheKey); cached && cacheValue != "" {
		var entry apiKeyCacheEntry
		if err := json.Unmarshal([]byte(cacheValue), &entry); err == nil {
			return authorizeAgentKey(c, entry.User, entry.Role, entry.AgentId.UUID)
		}
	}

	// Serialize cache fills with revocation. A lookup started before an
	// ownership transfer must not put the old key back after invalidation.
	unlock := keylock.Lock(cacheKey)
	defer unlock()
	var apiKey model.ApiKey
	if err := db.Where("key = ? AND deleted_at IS NULL", authToken).First(&apiKey).Error; err != nil {
		return c.SendStatus(401)
	}
	if apiKey.AgentId == uuid.Nil {
		return c.SendStatus(401)
	}

	var user model.User
	if err := db.Where("id = ?", apiKey.UserId).First(&user).Error; err != nil {
		return c.SendStatus(401)
	}

	var role model.Role
	if err := db.Where("user_id = ? AND org_id = ? AND deleted_at IS NULL", apiKey.UserId, apiKey.OrgId).First(&role).Error; err != nil {
		return c.SendStatus(401)
	}

	// Cache user+role as JSON for 5 minutes. DeleteApiKey invalidates this
	// key on revocation; the short TTL is a backstop for any revocation path
	// that bypasses the handler (e.g. manual DB deletion).
	entryJSON, cacheErr := json.Marshal(apiKeyCacheEntry{
		User:    user,
		Role:    role,
		AgentId: uuid.NullUUID{UUID: apiKey.AgentId, Valid: true},
	})
	if cacheErr == nil {
		cache.Set(cacheKey, string(entryJSON), 5*time.Minute)
	}

	unlock() // Do not hold the lock while running the handler.
	return authorizeAgentKey(c, user, role, apiKey.AgentId)
}

// authorizeAgentKey rejects a key with no agent, then a route outside the
// agent scope. It checks the agent again on the cache path so an entry
// written for a non-agent key can never pass.
func authorizeAgentKey(c fiber.Ctx, user model.User, role model.Role, agentId uuid.UUID) error {
	if agentId == uuid.Nil {
		return c.SendStatus(401)
	}
	if !AgentKeyRouteAllowed(c.Route().Method, c.Route().Path) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "agent API keys may only call the agent endpoints"})
	}
	setApiKeyLocals(c, user, role, agentId)
	return c.Next()
}

func AgentMustHaveCredits(c fiber.Ctx) error {
	agentId := GetAgentIdFromSession(c)
	if agentId == uuid.Nil {
		return c.Next()
	}

	var agentConfig model.AgentConfig
	if err := database.DB.Where("id = ?", agentId).First(&agentConfig).Error; err != nil {
		return err
	}

	/* 💰 Has the agent's org spent its max credit budget? Checked first, as in the LLM proxy's OverLimit. */
	orgReached, orgErr := util.HasOrgReachedSpendingLimit(c.RequestCtx(), database.DB, agentConfig.OrgId)
	if orgErr != nil {
		return orgErr
	} else if orgReached {
		return c.Status(402).JSON(fiber.Map{"is_org_limit_exceeded": true})
	}

	/* 💰 Has this agent exceeded its credit limit? */
	hasReachedSpendingLimit, limitStatus, err := agentConfig.HasAgentReachedSpendingLimit(c.RequestCtx(), database.DB)
	if err != nil {
		return err
	} else if hasReachedSpendingLimit {
		return c.Status(402).JSON(limitStatus)
	}

	/* 💰 Has the agent's owner exceeded their personal credit limit? */
	userReached, userStatus, userErr := model.HasUserReachedSpendingLimit(c.RequestCtx(), database.DB, agentConfig.UserId, agentConfig.OrgId)
	if userErr != nil {
		return userErr
	} else if userReached {
		return c.Status(402).JSON(fiber.Map{
			"is_daily_limit_exceeded":    limitStatus.IsDailyLimitExceeded,
			"is_weekly_limit_exceeded":   limitStatus.IsWeeklyLimitExceeded,
			"is_absolute_limit_exceeded": limitStatus.IsAbsoluteLimitExceeded,
			"is_user_limit_exceeded":     true,
			"user_limit_status":          userStatus,
		})
	}

	return c.Next()
}

func RequiresUser(c fiber.Ctx) error {
	signedIn, err := setSessionUserLocals(c)
	if err != nil {
		return err
	}
	if !signedIn {
		return rejectNoUser(c)
	}
	return c.Next()
}

// setSessionUserLocals checks the session user against the live role and sets
// the user locals. It releases the session before returning so the session is
// not held across the rest of the handler chain.
func setSessionUserLocals(c fiber.Ctx) (bool, error) {
	sess, sessErr := GetSession(c)
	if sessErr != nil {
		return false, sessErr
	}
	defer sess.Release()

	userIdStr, _ := sess.Get("user_id").(string)
	orgIdStr, _ := sess.Get("org_id").(string)
	userId, userParseErr := uuid.Parse(userIdStr)
	orgId, orgParseErr := uuid.Parse(orgIdStr)

	if userParseErr != nil || orgParseErr != nil {
		return false, nil
	}

	// The session only says who signed in. Whether they still belong to the
	// org, and as what, comes from the live role (cached ~60s, cleared on
	// role update/disable), so disabling or demoting takes effect at once.
	role, found, err := model.FindLiveRole(c.RequestCtx(), database.DB, userId, orgId)
	if err != nil {
		return false, err
	}
	if !found {
		log.Println("RequiresUser: no live role, ending session for user", userIdStr)
		if destroyErr := sess.Destroy(); destroyErr != nil {
			log.Println("RequiresUser: could not destroy session", destroyErr)
		}
		return false, nil
	}

	c.Locals("user_id", userIdStr)
	c.Locals("user_email", sess.Get("user_email"))
	c.Locals("user_name", sess.Get("user_name"))
	c.Locals("org_id", orgIdStr)
	c.Locals("org_id_snake", strings.ReplaceAll(orgIdStr, "-", "_"))
	c.Locals("is_admin", role.IsAdmin)
	c.Locals("is_agent_admin", role.Permissions.IsAgentAdmin)

	return true, nil
}

// rejectNoUser answers a request with no usable signed-in user: 401 for API
// calls, a redirect to /login for pages.
func rejectNoUser(c fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	if strings.Contains(c.OriginalURL(), "/api/") {
		return c.SendStatus(401)
	}
	return c.Redirect().Status(302).To("/login")
}

func RequiresUserIsAdmin(c fiber.Ctx) error {
	isAdmin, ok := c.Locals("is_admin").(bool)
	if !ok {
		isAdmin = false
	}

	if isAdmin {
		return c.Next()
	}
	// The caller is signed in (RequiresUser runs first) but is not an admin:
	// 403, not 401, so the web app does not mistake it for an expired session.
	return c.SendStatus(fiber.StatusForbidden)
}

func RequiresUserIsTester(c fiber.Ctx) error {
	email := strings.ToLower(c.Query("email"))
	if email == "" {
		return c.SendStatus(400)
	}

	var bearerToken string
	AuthorizationHeader := c.Get("Authorization")
	bearerToken = strings.ReplaceAll(AuthorizationHeader, "Bearer ", "")
	if bearerToken == "" {
		return c.SendStatus(401)
	}

	rec, err := model.KVGet(database.DB, "TEST_TOKEN:"+email)
	if err != nil && err.Error() == "record not found" {
		return c.SendStatus(401)
	} else if err != nil {
		return c.SendStatus(500)
	}

	if rec.Value != bearerToken {
		return c.SendStatus(401)
	} else {
		return c.Next()
	}
}

func Handle404(c fiber.Ctx) error {
	c.Status(fiber.StatusNotFound)
	return c.Render("404", fiber.Map{})
}

// RunBuildClientAssets rebuilds front-end assets on request in DEV: the
// Tailwind stylesheet and the agents Vue app bundle.
func RunBuildClientAssets(c fiber.Ctx) error {
	if os.Getenv("RUN_ENV") != "DEV" {
		return c.Next()
	}

	var command string
	switch c.Path() {
	case "/static/dist/app.css":
		log.Println("👷 Building tailwind assets")
		command = "node ./frontend/node_modules/.bin/tailwindcss -c ./frontend/tailwind/tailwind.config.js -i ./frontend/tailwind/core.css -o ./pkg/static/files/dist/app.css"
	case "/static/dist/agent/main.js":
		log.Println("👷 Building js for agents vue app")
		command = "node frontend/agent/esbuild.js"
	default:
		return c.Next()
	}

	commandParts := strings.Fields(command)
	output, cmdErr := exec.Command(commandParts[0], commandParts[1:]...).CombinedOutput()
	if cmdErr != nil {
		log.Println("asset build failed:", cmdErr)
		log.Println(string(output))
		return c.SendStatus(500)
	}
	return c.Next()
}
