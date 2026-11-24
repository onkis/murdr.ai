package handlers

import (
	"errors"
	"log"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

type UserAndRoleResponse struct {
	UserId        string            `json:"user_id"`
	UserName      string            `json:"user_name"`
	IsAdmin       bool              `json:"is_admin"`
	RoleDeletedAt gorm.DeletedAt    `json:"role_deleted_at"`
	Permissions   model.Permissions `json:"permissions"`
	RoleId        string            `json:"role_id"`

	CreditLimits       model.UserCreditLimitSettings `json:"credit_limits"`
	CreditsSpentDaily  int64                         `json:"credits_spent_daily" gorm:"-"`
	CreditsSpentWeekly int64                         `json:"credits_spent_weekly" gorm:"-"`
}

func ListUsersAndRoles(ctx fiber.Ctx) error {
	db := database.DB
	orgId := middleware.GetOrgIdFromSessionAsUUID(ctx)
	userAndRoles := []UserAndRoleResponse{}

	/* unscoped - ignores paranoid */
	listErr := db.Unscoped().Table("roles as r").
		Joins("inner join users u on r.user_id = u.id").
		Select("u.id as user_id, u.name as user_name, r.is_admin as is_admin, r.permissions as permissions, r.id as role_id, r.deleted_at as role_deleted_at, r.credit_limits as credit_limits").
		Where("r.org_id = ?", orgId).
		Order("u.name ASC").
		Find(&userAndRoles).Error

	if listErr != nil {
		log.Println("Error listing users and roles: ", listErr)
		return listErr
	}

	spent, spentErr := model.UserCreditsSpentByOrg(db, orgId)
	if spentErr != nil {
		log.Println("Error summing user credits in ListUsersAndRoles: ", spentErr)
		return spentErr
	}
	for i := range userAndRoles {
		if userId, err := uuid.Parse(userAndRoles[i].UserId); err == nil {
			userAndRoles[i].CreditsSpentDaily = spent[userId].Daily
			userAndRoles[i].CreditsSpentWeekly = spent[userId].Weekly
		}
	}

	return ctx.JSON(userAndRoles)
}

// afterRoleLoadForUpdate, when set (tests only), runs between a permission
// handler's read of the role and its write, to reproduce concurrent edits.
var afterRoleLoadForUpdate func()

func UpdateRole(ctx fiber.Ctx) error {
	/*
	 * UpdateRole
	 * Can only update "permissions" and "is_admin"
	 */

	db := database.DB
	orgId := middleware.GetOrgIdFromSessionAsUUID(ctx)
	roleId := ctx.Params("id")

	roleIdUUID, parseErr := uuid.Parse(roleId)
	if parseErr != nil {
		log.Println("Error parsing userId in UpdateRole", parseErr)
		return parseErr
	}

	body := new(model.Role)
	bodyParseErr := ctx.Bind().Body(body)
	if bodyParseErr != nil {
		log.Println("failed to parse body", bodyParseErr)
		return bodyParseErr
	}

	/* ✔️ ORIGINAL ROLE ROW */
	role := model.Role{}
	err := db.Model(&model.Role{}).Where("id = ? AND org_id = ?", roleIdUUID, orgId).
		First(&role).Error
	if err != nil {
		log.Println("Error finding role in UpdateRole", err)
		return err
	}
	if afterRoleLoadForUpdate != nil {
		afterRoleLoadForUpdate()
	}

	// Never leave the org without a live admin.
	if role.IsAdmin && !body.IsAdmin {
		admins, countErr := model.CountLiveAdmins(db, orgId)
		if countErr != nil {
			return countErr
		}
		if admins <= 1 {
			return ctx.Status(fiber.StatusConflict).SendString("cannot remove admin from the last admin in the organization; make another user an admin first")
		}
	}

	role.Permissions = body.Permissions
	role.IsAdmin = body.IsAdmin

	// Write only the columns this handler owns. Save(&role) would write the
	// whole row read above and undo a concurrent UpdateRoleCreditLimits.
	saveErr := db.Model(&model.Role{}).
		Where("id = ? AND org_id = ?", roleIdUUID, orgId).
		Select("permissions", "is_admin").
		Updates(model.Role{Permissions: role.Permissions, IsAdmin: role.IsAdmin}).Error
	if saveErr != nil {
		log.Println("Error saving role in UpdateRole", saveErr)
		return saveErr
	}
	model.ClearLiveRoleCache(ctx.RequestCtx(), database.REDIS, orgId, role.UserId)

	return ctx.SendStatus(fiber.StatusOK)
}

// UpdateRoleCreditLimitsRequest uses pointers so "not sent" can be told apart
// from "set to 0/false". A limit number must travel with its *_enabled flag,
// mirroring BulkSetAgentsCreditLimitsRequest.
type UpdateRoleCreditLimitsRequest struct {
	DailyLimit        *int  `json:"daily_limit"`
	DailyLimitEnabled *bool `json:"daily_limit_enabled"`

	WeeklyLimit        *int  `json:"weekly_limit"`
	WeeklyLimitEnabled *bool `json:"weekly_limit_enabled"`
}

// UpdateRoleCreditLimits handles PUT /api/role/:id/credit-limits.
// Org admin only (RequiresUserIsAdmin in router.go). Writes only the
// credit_limits column so it can't race UpdateRole's full-row Save.
func UpdateRoleCreditLimits(ctx fiber.Ctx) error {
	db := database.DB
	orgId := middleware.GetOrgIdFromSessionAsUUID(ctx)

	roleId, parseErr := uuid.Parse(ctx.Params("id"))
	if parseErr != nil {
		return ctx.Status(fiber.StatusBadRequest).SendString("invalid role id")
	}

	body := UpdateRoleCreditLimitsRequest{}
	if err := ctx.Bind().Body(&body); err != nil {
		return ctx.Status(fiber.StatusBadRequest).SendString("invalid request body")
	}
	if body.DailyLimit != nil && body.DailyLimitEnabled == nil {
		return ctx.Status(fiber.StatusBadRequest).SendString("daily_limit requires daily_limit_enabled")
	}
	if body.WeeklyLimit != nil && body.WeeklyLimitEnabled == nil {
		return ctx.Status(fiber.StatusBadRequest).SendString("weekly_limit requires weekly_limit_enabled")
	}
	if (body.DailyLimit != nil && *body.DailyLimit < 0) || (body.WeeklyLimit != nil && *body.WeeklyLimit < 0) {
		return ctx.Status(fiber.StatusBadRequest).SendString("limits must not be negative")
	}

	role := model.Role{}
	findErr := db.Where("id = ? AND org_id = ?", roleId, orgId).First(&role).Error
	if errors.Is(findErr, gorm.ErrRecordNotFound) {
		return ctx.Status(fiber.StatusNotFound).SendString("role not found")
	} else if findErr != nil {
		return findErr
	}

	limits := role.CreditLimits
	if body.DailyLimit != nil {
		limits.DailyLimit = *body.DailyLimit
	}
	if body.DailyLimitEnabled != nil {
		limits.DailyLimitEnabled = *body.DailyLimitEnabled
	}
	if body.WeeklyLimit != nil {
		limits.WeeklyLimit = *body.WeeklyLimit
	}
	if body.WeeklyLimitEnabled != nil {
		limits.WeeklyLimitEnabled = *body.WeeklyLimitEnabled
	}

	updateErr := db.Model(&model.Role{}).
		Where("id = ? AND org_id = ?", roleId, orgId).
		Update("credit_limits", limits).Error
	if updateErr != nil {
		log.Println("Error saving credit limits in UpdateRoleCreditLimits", updateErr)
		return updateErr
	}

	// Drop the cached "under limit" flag so the new limit applies at once.
	model.ClearUserUnderLimitCache(ctx.RequestCtx(), database.REDIS, orgId, role.UserId)

	return ctx.JSON(limits)
}

// BulkSetRoleCreditLimitsRequest replaces the credit limits of every listed
// role. All four limit fields are required: bulk apply overwrites both
// windows, unlike the single-role PUT which merges what was sent.
type BulkSetRoleCreditLimitsRequest struct {
	RoleIds []uuid.UUID `json:"role_ids"`

	DailyLimit        *int  `json:"daily_limit"`
	DailyLimitEnabled *bool `json:"daily_limit_enabled"`

	WeeklyLimit        *int  `json:"weekly_limit"`
	WeeklyLimitEnabled *bool `json:"weekly_limit_enabled"`
}

// BulkRoleIdsRequest lists the roles a bulk credit-limit action targets.
type BulkRoleIdsRequest struct {
	RoleIds []uuid.UUID `json:"role_ids"`
}

// BulkSetRoleCreditLimits handles PUT /api/roles/bulk-credit-limits.
// Org admin only (RequiresUserIsAdmin in router.go). Roles outside the
// session org and disabled (soft-deleted) roles are skipped; the response's
// "updated" count tells the UI how many were changed.
func BulkSetRoleCreditLimits(ctx fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(ctx)

	body := BulkSetRoleCreditLimitsRequest{}
	if err := ctx.Bind().Body(&body); err != nil {
		return ctx.Status(fiber.StatusBadRequest).SendString("invalid request body")
	}
	if len(body.RoleIds) == 0 {
		return ctx.Status(fiber.StatusBadRequest).SendString("role_ids is required")
	}
	if body.DailyLimit == nil || body.DailyLimitEnabled == nil || body.WeeklyLimit == nil || body.WeeklyLimitEnabled == nil {
		return ctx.Status(fiber.StatusBadRequest).SendString("daily_limit, daily_limit_enabled, weekly_limit and weekly_limit_enabled are all required")
	}
	if *body.DailyLimit < 0 || *body.WeeklyLimit < 0 {
		return ctx.Status(fiber.StatusBadRequest).SendString("limits must not be negative")
	}

	limits := model.UserCreditLimitSettings{
		DailyLimit:         *body.DailyLimit,
		DailyLimitEnabled:  *body.DailyLimitEnabled,
		WeeklyLimit:        *body.WeeklyLimit,
		WeeklyLimitEnabled: *body.WeeklyLimitEnabled,
	}

	return applyBulkRoleCreditLimits(ctx, orgId, body.RoleIds, limits)
}

// BulkClearRoleCreditLimits handles PUT /api/roles/bulk-clear-credit-limits.
// It turns both windows off but keeps the numbers, so re-enabling a limit
// restores the last cap.
func BulkClearRoleCreditLimits(ctx fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(ctx)

	body := BulkRoleIdsRequest{}
	if err := ctx.Bind().Body(&body); err != nil {
		return ctx.Status(fiber.StatusBadRequest).SendString("invalid request body")
	}
	if len(body.RoleIds) == 0 {
		return ctx.Status(fiber.StatusBadRequest).SendString("role_ids is required")
	}

	return applyBulkRoleCreditLimits(ctx, orgId, body.RoleIds,
		gorm.Expr(`COALESCE(credit_limits, '{}'::jsonb) || '{"daily_limit_enabled":false,"weekly_limit_enabled":false}'::jsonb`))
}

// applyBulkRoleCreditLimits writes value to credit_limits on the org's live
// roles in roleIds, drops each affected user's "under limit" cache, and
// responds with the number of roles updated.
func applyBulkRoleCreditLimits(ctx fiber.Ctx, orgId uuid.UUID, roleIds []uuid.UUID, value any) error {
	db := database.DB

	result := db.Model(&model.Role{}).
		Where("id IN ? AND org_id = ?", roleIds, orgId).
		Update("credit_limits", value)
	if result.Error != nil {
		log.Println("Error bulk updating credit limits", result.Error)
		return result.Error
	}

	var userIds []uuid.UUID
	if err := db.Model(&model.Role{}).
		Where("id IN ? AND org_id = ?", roleIds, orgId).
		Pluck("user_id", &userIds).Error; err != nil {
		log.Println("Error finding users for credit limit cache clear", err)
		return err
	}
	for _, userId := range userIds {
		model.ClearUserUnderLimitCache(ctx.RequestCtx(), database.REDIS, orgId, userId)
	}

	return ctx.JSON(fiber.Map{"updated": result.RowsAffected})
}
