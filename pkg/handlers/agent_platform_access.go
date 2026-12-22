package handlers

import (
	"time"

	"murdr/pkg/database"

	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

type setPlatformAccessRequest struct {
	Enabled bool `json:"enabled"`
}

// SetOpenHandsAgentPlatformAccess handles PUT /api/openhands/agents/:id/platform-access.
// Agent admins only: with platform access on, the agent can create agents and
// (for an admin owner) manage working groups through /api/v1/agent/platform/*.
// It writes the one settings key, so it cannot undo a concurrent settings save.
func SetOpenHandsAgentPlatformAccess(c fiber.Ctx) error {
	cfg, err := loadAgentAdminOnly(c)
	if err != nil {
		return err
	}
	req := setPlatformAccessRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid request body")
	}
	value := "false"
	if req.Enabled {
		value = "true"
	}
	// Table, not Model(&AgentConfig{}): the save hooks validate a whole row.
	result := database.DB.Table("agent_configs").
		Where("id = ?", cfg.ID).
		Where("org_id = ?", cfg.OrgId).
		Where("user_id = ?", cfg.UserId).
		Where("deleted_at IS NULL").
		Updates(map[string]any{
			"settings":   gorm.Expr("json_set(settings, '$.platform_access', json(?))", value),
			"updated_at": time.Now(),
		})
	if result.Error != nil {
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to update platform access")
	}
	if result.RowsAffected == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Agent not found")
	}
	return c.JSON(fiber.Map{"platform_access": req.Enabled})
}
