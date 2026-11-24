package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"tiga-bot/pkg/creditusage"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/util"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// GetOrgForUser handles GET /api/org
// Get organization details for current user (requires user authentication)
func GetOrgForUser(ctx fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(ctx)

	org := model.Org{}
	if err := database.DB.Where("id = ?", orgId).First(&org).Error; err != nil {
		return err
	}

	return ctx.JSON(org)
}

// orgUpdatableColumns are the org columns an admin may set through
// PUT /api/org/:id. Any other key in the body is ignored, so a stale or
// full-org payload can never write id, created_at or columns that no longer
// exist.
var orgUpdatableColumns = []string{"name", "max_credit_budget", "llm_proxy_disabled"}

// UpdateOrgForUser handles PUT /api/org/:id
// Update organization settings (requires org admin)
// Request body: any of name, max_credit_budget, llm_proxy_disabled
func UpdateOrgForUser(ctx fiber.Ctx) error {
	orgIdSession := middleware.GetOrgIdFromSessionAsUUID(ctx)

	orgIdParams, parseErr := uuid.Parse(ctx.Params("id"))
	if parseErr != nil {
		return ctx.Status(400).SendString("org id is invalid")
	}

	if orgIdParams != orgIdSession {
		return ctx.SendStatus(401)
	}

	body := map[string]any{}
	err := json.Unmarshal(ctx.Body(), &body)
	if err != nil {
		return ctx.Status(400).SendString("request body is invalid")
	}

	updates := map[string]any{}
	for _, column := range orgUpdatableColumns {
		if value, ok := body[column]; ok {
			updates[column] = value
		}
	}

	if name, ok := updates["name"]; ok {
		if _, isString := name.(string); !isString {
			return ctx.Status(400).SendString("name must be a string")
		}
	}
	if disabled, ok := updates["llm_proxy_disabled"]; ok {
		if _, isBool := disabled.(bool); !isBool {
			return ctx.Status(400).SendString("llm_proxy_disabled must be a boolean")
		}
	}

	budgetChanged := false
	if rawBudget, ok := updates["max_credit_budget"]; ok {
		budget, budgetErr := parseMaxCreditBudget(rawBudget)
		if budgetErr != nil {
			return ctx.Status(400).SendString(budgetErr.Error())
		}
		updates["max_credit_budget"] = budget
		budgetChanged = true
	}

	if len(updates) == 0 {
		return ctx.SendStatus(200)
	}

	/* Update Org */
	updateErr := database.DB.Model(&model.Org{}).
		Where("id = ?", orgIdParams).
		Updates(updates).Error

	if updateErr != nil {
		return fmt.Errorf("error updating org | %w", updateErr)
	}

	// Drop the cached "budget reached" flag so the next credit check
	// recomputes it against the new budget.
	if budgetChanged {
		if delErr := database.REDIS.Del(ctx.RequestCtx(), util.OrgSpendingLimitRedisKey(orgIdParams)).Err(); delErr != nil {
			return fmt.Errorf("invalidating org spending limit cache | %w", delErr)
		}
	}

	return ctx.SendStatus(200)
}

// parseMaxCreditBudget validates a max_credit_budget value from a JSON body:
// a whole number of credits, zero (no cap) or more, no larger than JSON
// numbers hold exactly (2^53).
func parseMaxCreditBudget(raw any) (int64, error) {
	n, ok := raw.(float64)
	if !ok || n != math.Trunc(n) || n < 0 || n > 1<<53 {
		return 0, errors.New("max_credit_budget must be a whole number >= 0")
	}
	return int64(n), nil
}

/*
 * GetUsersForOrg - lists all active user for org
 * 1. Get all active roles for org
 * 2. Get all users for each role
 */
// GetUsersForOrg handles GET /api/org/users
// Get all users in the organization (requires user authentication)
func GetUsersForOrg(ctx fiber.Ctx) error {
	db := database.DB
	orgId := middleware.GetOrgIdFromSessionAsUUID(ctx)

	roles := []model.Role{}
	/* Get Roles | Active Users For Org */
	getRolesErr := db.Model(&model.Role{}).Where("org_id = ?", orgId).Find(&roles).Error

	if getRolesErr != nil {
		log.Println("problem getting roles GetUsersForOrg", getRolesErr)
		return getRolesErr
	}

	/* All the active user ids for org */
	userIds := []uuid.UUID{}
	for _, role := range roles {
		userIds = append(userIds, role.UserId)
	}

	users := []model.User{}
	getUsersErr := db.Model(&model.User{}).
		Select("name, email, id").
		Where("id IN ?", userIds).
		Order("name").
		Find(&users).Error
	if getUsersErr != nil {
		log.Println("problem getting users GetUsersForOrg", getUsersErr)
		return getUsersErr
	}

	return ctx.JSON(users)
}

// OrgCreditUsageRes is the org's credit spend against its max credit
// budget, plus the session user's personal limit status.
type OrgCreditUsageRes struct {
	// Spent is the org's all-time credit spend.
	Spent int64 `json:"spent"`
	// MaxCreditBudget is the admin-set cap on Spent; 0 means no org cap.
	MaxCreditBudget int64 `json:"max_credit_budget"`
	// BudgetReached is true when MaxCreditBudget > 0 and Spent >= it.
	BudgetReached bool `json:"budget_reached"`

	// UserLimitStatus is the session user's personal credit limit in this org
	// (Role.CreditLimits). Both flags are false for an unlimited user.
	UserLimitStatus *UserLimitStatusRes `json:"user_limit_status"`
}

// UserLimitStatusRes says which personal limit is exceeded and when each
// window resets, for the "Personal Credit Limit Reached" modal.
type UserLimitStatusRes struct {
	IsDailyLimitExceeded  bool      `json:"is_daily_limit_exceeded"`
	IsWeeklyLimitExceeded bool      `json:"is_weekly_limit_exceeded"`
	DailyResetsAt         time.Time `json:"daily_resets_at"`
	WeeklyResetsAt        time.Time `json:"weekly_resets_at"`
}

// GetCreditUsageForOrg handles GET /api/org/credit-usage
// Get credit usage statistics for organization (requires user authentication)
func GetCreditUsageForOrg(ctx fiber.Ctx) error {
	db := database.DB
	redisClient := database.REDIS
	sessionOrgId := middleware.GetOrgIdFromSessionAsUUID(ctx)
	orgId, parseErr := uuid.Parse(ctx.Params("id"))
	if parseErr != nil {
		return ctx.Status(400).SendString(fmt.Sprintf("org id is invalid %s", parseErr))
	}

	if orgId != sessionOrgId {
		return ctx.Status(401).SendString("unauthorized")
	}

	org := model.Org{}
	orgFindErr := db.Where("id = ?", orgId).First(&org).Error
	if errors.Is(orgFindErr, gorm.ErrRecordNotFound) {
		return ctx.Status(400).SendString("org not found")
	} else if orgFindErr != nil {
		return orgFindErr
	}

	spent, spentErr := util.OrgCreditsSpent(db, orgId)
	if spentErr != nil {
		return spentErr
	}
	creditUsage := OrgCreditUsageRes{
		Spent:           spent,
		MaxCreditBudget: org.MaxCreditBudget,
		BudgetReached:   util.OrgBudgetReached(spent, org.MaxCreditBudget),
	}

	// UserIdFrom, not GetUserIdFromSessionAsUUID: no session user means no
	// personal limit, not a panic.
	sessionUserId := creditusage.UserIdFrom(ctx.RequestCtx())
	_, userStatus, userLimitErr := model.HasUserReachedSpendingLimit(ctx.RequestCtx(), db, redisClient, sessionUserId, orgId)
	if userLimitErr != nil {
		return userLimitErr
	}
	dailyResetsAt, weeklyResetsAt := model.CreditWindowResets(time.Now())
	creditUsage.UserLimitStatus = &UserLimitStatusRes{
		IsDailyLimitExceeded:  userStatus.IsDailyLimitExceeded,
		IsWeeklyLimitExceeded: userStatus.IsWeeklyLimitExceeded,
		DailyResetsAt:         dailyResetsAt,
		WeeklyResetsAt:        weeklyResetsAt,
	}

	return ctx.JSON(creditUsage)
}

/* DisableUser - Admin Only Function */
// DisableUser handles PUT /api/org/users/:id/disable
// Disable a user in the organization (requires user authentication)
// Path params: id - User ID
func DisableUser(ctx fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(ctx)

	/* 🧑🏻‍💻 userId - (this is the userId making the request) */
	userId := middleware.GetUserIdFromSessionAsUUID(ctx)

	db := database.DB

	/* userId to delete */
	delUserId := ctx.Params("id")
	delUserIdUUID, parseFailed := uuid.Parse(delUserId)
	if parseFailed != nil {
		return fmt.Errorf("problem parsing user id | handlers/org.go#DeleteUser %s", parseFailed)
	}

	if userId == delUserIdUUID {
		/* Admin Cannot Delete Themselves */
		return ctx.SendStatus(405)
	}

	/* Never leave the org without a live admin. */
	target := model.Role{}
	if err := db.Where("org_id = ? AND user_id = ?", orgId, delUserIdUUID).First(&target).Error; err == nil && target.IsAdmin {
		admins, countErr := model.CountLiveAdmins(db, orgId)
		if countErr != nil {
			return countErr
		}
		if admins <= 1 {
			return ctx.Status(fiber.StatusConflict).SendString("cannot disable the last admin in the organization; make another user an admin first")
		}
	} else if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}

	/* ✔️ Delete Role */
	delRoleErr := db.Delete(&model.Role{}, "org_id = ? AND user_id = ?", orgId, delUserIdUUID).Error
	if delRoleErr != nil {
		return fmt.Errorf("problem deleting role record for user | handlers/org.go#DeleteUser %s", delRoleErr)
	}
	model.ClearLiveRoleCache(ctx.RequestCtx(), database.REDIS, orgId, delUserIdUUID)

	return ctx.SendStatus(204)
}

// ReActivate handles PUT /api/org/users/:id/reactivate
// Reactivate a disabled user in the organization (requires user authentication)
// Path params: id - User ID
func ReActivate(ctx fiber.Ctx) error {
	db := database.DB

	orgId := middleware.GetOrgIdFromSessionAsUUID(ctx)
	userIdToReActivate, parseErr := uuid.Parse(ctx.Params("id"))
	if parseErr != nil {
		return ctx.Status(400).SendString("user id is invalid")
	}

	if err := reactivateUserInOrg(db, orgId, userIdToReActivate); err != nil {
		return err
	}
	model.ClearLiveRoleCache(ctx.RequestCtx(), database.REDIS, orgId, userIdToReActivate)

	return ctx.SendStatus(200)
}

/* reactivateUserInOrg undoes DisableUser: restores the user's role(s) in this org */
func reactivateUserInOrg(db *gorm.DB, orgId uuid.UUID, userId uuid.UUID) error {
	delRoleErr := db.Unscoped().Model(&model.Role{}).
		Where("org_id = ? AND user_id = ?", orgId, userId).Update("deleted_at", nil).Error
	if delRoleErr != nil {
		log.Println("problem reactivating role | handlers/org.go#reactivateUserInOrg", delRoleErr)
		return delRoleErr
	}

	return nil
}
