package handlers

import (
	"errors"
	"log"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

// requireAgentAdmin gates the working-group handlers. Like the agent-context
// handlers, a failure is a 400 (not 401) so the frontend's axios interceptor
// doesn't treat it as "logged out" — see the comment in pkg/router/router.go.
func requireAgentAdmin(c fiber.Ctx) bool {
	isAgentAdmin, _ := c.Locals("is_agent_admin").(bool)
	return isAgentAdmin
}

// workingGroupError maps model working-group errors to HTTP responses.
func workingGroupError(c fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, model.ErrWorkingGroupNotFound),
		errors.Is(err, model.ErrWorkingGroupMemberNotFound),
		errors.Is(err, model.ErrWorkingGroupAgentNotFound):
		return c.Status(fiber.StatusNotFound).SendString(err.Error())
	case errors.Is(err, model.ErrWorkingGroupNameTaken),
		errors.Is(err, model.ErrAgentAlreadyInWorkingGroup),
		errors.Is(err, model.ErrWorkingGroupHasLead):
		return c.Status(fiber.StatusConflict).SendString(err.Error())
	case errors.Is(err, model.ErrWorkingGroupNameInvalid),
		errors.Is(err, model.ErrInvalidWorkingGroupRole),
		errors.Is(err, model.ErrAgentRoleTooLong):
		return c.Status(fiber.StatusBadRequest).SendString(err.Error())
	}
	log.Printf("working groups: %v", err)
	return c.Status(fiber.StatusInternalServerError).SendString("Something went wrong")
}

type setAgentRoleRequest struct {
	RoleName        string `json:"role_name"`
	RoleDescription string `json:"role_description"`
}

// SetOpenHandsAgentRole handles PUT /api/openhands/agents/:id/role. Agent
// admins only (loadAgentAdminOnly 404s anyone else).
func SetOpenHandsAgentRole(c fiber.Ctx) error {
	cfg, err := loadAgentAdminOnly(c)
	if err != nil {
		return err
	}
	req := setAgentRoleRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid request body")
	}
	if err := model.SetAgentRole(database.DB, cfg.OrgId, cfg.ID, req.RoleName, req.RoleDescription); err != nil {
		return workingGroupError(c, err)
	}
	var updated model.AgentConfig
	if err := database.DB.Select("role_name", "role_description").First(&updated, "id = ?", cfg.ID).Error; err != nil {
		return workingGroupError(c, err)
	}
	return c.JSON(fiber.Map{"role_name": updated.RoleName, "role_description": updated.RoleDescription})
}

type workingGroupRequest struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

type addWorkingGroupMemberRequest struct {
	AgentId uuid.UUID `json:"agent_id"`
	Role    string    `json:"role"`
}

type updateWorkingGroupMemberRequest struct {
	Role     *string `json:"role"`
	IsActive *bool   `json:"is_active"`
}

func parseUUIDParam(c fiber.Ctx, name string) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Params(name))
	return id, err == nil
}

// respondWorkingGroup replies with the group's current view so the UI can
// replace its card in one step after any mutation.
func respondWorkingGroup(c fiber.Ctx, orgId, groupId uuid.UUID) error {
	view, err := model.GetWorkingGroupView(database.DB, orgId, groupId)
	if err != nil {
		return workingGroupError(c, err)
	}
	return c.JSON(view)
}

// ListAgentWorkingGroups handles GET /api/openhands/working-groups.
func ListAgentWorkingGroups(c fiber.Ctx) error {
	if !requireAgentAdmin(c) {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	groups, err := model.ListWorkingGroups(database.DB, middleware.GetOrgIdFromSessionAsUUID(c))
	if err != nil {
		return workingGroupError(c, err)
	}
	return c.JSON(groups)
}

// CreateAgentWorkingGroup handles POST /api/openhands/working-groups.
func CreateAgentWorkingGroup(c fiber.Ctx) error {
	if !requireAgentAdmin(c) {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	req := workingGroupRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid request body")
	}
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	g, err := model.CreateWorkingGroup(database.DB, orgId, middleware.GetUserIdFromSessionAsUUID(c), req.Name, req.Description)
	if err != nil {
		return workingGroupError(c, err)
	}
	return respondWorkingGroup(c, orgId, g.ID)
}

// UpdateAgentWorkingGroup handles PUT /api/openhands/working-groups/:id.
func UpdateAgentWorkingGroup(c fiber.Ctx) error {
	if !requireAgentAdmin(c) {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	groupId, ok := parseUUIDParam(c, "id")
	if !ok {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid working group ID")
	}
	req := workingGroupRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid request body")
	}
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	if _, err := model.UpdateWorkingGroup(database.DB, orgId, groupId, req.Name, req.Description); err != nil {
		return workingGroupError(c, err)
	}
	return respondWorkingGroup(c, orgId, groupId)
}

// DeleteAgentWorkingGroup handles DELETE /api/openhands/working-groups/:id.
func DeleteAgentWorkingGroup(c fiber.Ctx) error {
	if !requireAgentAdmin(c) {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	groupId, ok := parseUUIDParam(c, "id")
	if !ok {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid working group ID")
	}
	if err := model.DeleteWorkingGroup(database.DB, middleware.GetOrgIdFromSessionAsUUID(c), groupId); err != nil {
		return workingGroupError(c, err)
	}
	return c.JSON(fiber.Map{"status": "deleted"})
}

// AddAgentWorkingGroupMember handles POST /api/openhands/working-groups/:id/members.
func AddAgentWorkingGroupMember(c fiber.Ctx) error {
	if !requireAgentAdmin(c) {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	groupId, ok := parseUUIDParam(c, "id")
	if !ok {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid working group ID")
	}
	req := addWorkingGroupMemberRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid request body")
	}
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	if _, err := model.AddWorkingGroupMember(database.DB, orgId, groupId, req.AgentId, req.Role); err != nil {
		return workingGroupError(c, err)
	}
	return respondWorkingGroup(c, orgId, groupId)
}

// UpdateAgentWorkingGroupMember handles PATCH /api/openhands/working-groups/:id/members/:memberId.
func UpdateAgentWorkingGroupMember(c fiber.Ctx) error {
	if !requireAgentAdmin(c) {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	groupId, ok := parseUUIDParam(c, "id")
	memberId, ok2 := parseUUIDParam(c, "memberId")
	if !ok || !ok2 {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid ID")
	}
	req := updateWorkingGroupMemberRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid request body")
	}
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	if _, err := model.UpdateWorkingGroupMember(database.DB, orgId, groupId, memberId, req.Role, req.IsActive); err != nil {
		return workingGroupError(c, err)
	}
	return respondWorkingGroup(c, orgId, groupId)
}

// RemoveAgentWorkingGroupMember handles DELETE /api/openhands/working-groups/:id/members/:memberId.
func RemoveAgentWorkingGroupMember(c fiber.Ctx) error {
	if !requireAgentAdmin(c) {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	groupId, ok := parseUUIDParam(c, "id")
	memberId, ok2 := parseUUIDParam(c, "memberId")
	if !ok || !ok2 {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid ID")
	}
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	if err := model.RemoveWorkingGroupMember(database.DB, orgId, groupId, memberId); err != nil {
		return workingGroupError(c, err)
	}
	return respondWorkingGroup(c, orgId, groupId)
}
