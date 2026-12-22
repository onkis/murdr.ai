package handlers

import (
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"murdr/pkg/database"
	"murdr/pkg/middleware"
	"murdr/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

// The platform routes (/api/v1/agent/platform/*) let an agent with platform
// access create agents and working groups. The agent acts with its owner's
// rights and no more: the key carries the owner's id and role, the working
// group routes need an agent admin exactly as the pages do, and an agent it
// creates belongs to the owner and never has platform access itself.

const (
	// platformAgentCreateLimit caps how many agents one agent may create in
	// platformAgentCreateWindow, so a confused or misled run cannot fill the
	// engine with sandboxes.
	platformAgentCreateLimit  = 10
	platformAgentCreateWindow = 24 * time.Hour
	platformAgentNameMaxLen   = 120
)

func platformError(c fiber.Ctx, status int, msg string) error {
	return c.Status(status).JSON(fiber.Map{"error": msg})
}

// loadPlatformAgent returns the calling agent when its key is valid and an
// agent admin has turned platform access on for it. On failure it has already
// written the response and returns nil.
func loadPlatformAgent(c fiber.Ctx) *model.AgentConfig {
	cfg, err := loadAPIKeyAgent(c)
	if err != nil {
		var fe *fiber.Error
		if errors.As(err, &fe) {
			_ = platformError(c, fe.Code, fe.Message)
		} else {
			_ = platformError(c, fiber.StatusInternalServerError, "failed to load agent")
		}
		return nil
	}
	if !cfg.Settings.PlatformAccess {
		_ = platformError(c, fiber.StatusForbidden, "platform access is not enabled for this agent; an agent admin can turn it on in the agent's Customize tab")
		return nil
	}
	return cfg
}

// loadPlatformGroupAgent is loadPlatformAgent for the working-group routes,
// which also need the agent's owner to be an agent admin.
func loadPlatformGroupAgent(c fiber.Ctx) *model.AgentConfig {
	cfg := loadPlatformAgent(c)
	if cfg == nil {
		return nil
	}
	if !requireAgentAdmin(c) {
		_ = platformError(c, fiber.StatusForbidden, "working groups and agent roles can only be managed by an agent admin, and this agent's owner is not one")
		return nil
	}
	return cfg
}

// platformGroupError maps model working-group errors to JSON responses.
func platformGroupError(c fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, model.ErrWorkingGroupNotFound),
		errors.Is(err, model.ErrWorkingGroupMemberNotFound),
		errors.Is(err, model.ErrWorkingGroupAgentNotFound):
		return platformError(c, fiber.StatusNotFound, err.Error())
	case errors.Is(err, model.ErrWorkingGroupNameTaken),
		errors.Is(err, model.ErrAgentAlreadyInWorkingGroup),
		errors.Is(err, model.ErrWorkingGroupHasLead):
		return platformError(c, fiber.StatusConflict, err.Error())
	case errors.Is(err, model.ErrWorkingGroupNameInvalid),
		errors.Is(err, model.ErrInvalidWorkingGroupRole),
		errors.Is(err, model.ErrAgentRoleTooLong):
		return platformError(c, fiber.StatusBadRequest, err.Error())
	}
	log.Printf("agent platform: %v", err)
	return platformError(c, fiber.StatusInternalServerError, "something went wrong; try again")
}

func respondPlatformGroup(c fiber.Ctx, orgId, groupId uuid.UUID) error {
	view, err := model.GetWorkingGroupView(database.DB, orgId, groupId)
	if err != nil {
		return platformGroupError(c, err)
	}
	return c.JSON(view)
}

// platformAgentView is what an agent sees of another agent: enough to pick
// one and put it in a group, and no settings.
type platformAgentView struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	Model           string    `json:"model"`
	RoleName        string    `json:"role_name"`
	RoleDescription string    `json:"role_description"`
	Status          string    `json:"status"`
	IsSelf          bool      `json:"is_self"`
	WorkingGroup    string    `json:"working_group"`
}

func platformAgentStatus(status int) string {
	switch status {
	case model.OH_AGENT_STATUS_RUNNING:
		return "running"
	case model.OH_AGENT_STATUS_STARTING:
		return "starting"
	case model.OH_AGENT_STATUS_ERRORED:
		return "errored"
	}
	return "not_running"
}

// ApiListPlatformAgents handles GET /api/v1/agent/platform/agents: the agents
// the calling agent's owner can see (their own; every agent in the org for an
// agent admin).
func ApiListPlatformAgents(c fiber.Ctx) error {
	cfg := loadPlatformAgent(c)
	if cfg == nil {
		return nil
	}
	q := database.DB.
		Where("org_id = ?", cfg.OrgId)
	if !requireAgentAdmin(c) {
		q = q.Where("user_id = ?", cfg.UserId)
	}
	var agents []model.AgentConfig
	if err := q.Order("name ASC").Find(&agents).Error; err != nil {
		log.Printf("agent platform: list agents for %s: %v", cfg.ID, err)
		return platformError(c, fiber.StatusInternalServerError, "failed to list agents")
	}
	ids := make([]uuid.UUID, len(agents))
	for i := range agents {
		ids[i] = agents[i].ID
	}
	groupByAgent := map[uuid.UUID]string{}
	if len(ids) > 0 {
		var rows []struct {
			AgentConfigId uuid.UUID
			Name          string
		}
		err := database.DB.Table("agent_working_group_members AS m").
			Select("m.agent_config_id, g.name").
			Joins("JOIN agent_working_groups AS g ON g.id = m.group_id").
			Where("m.org_id = ?", cfg.OrgId).
			Where("m.agent_config_id IN ?", ids).
			Scan(&rows).Error
		if err != nil {
			log.Printf("agent platform: list agent groups for %s: %v", cfg.ID, err)
			return platformError(c, fiber.StatusInternalServerError, "failed to list agents")
		}
		for _, r := range rows {
			groupByAgent[r.AgentConfigId] = r.Name
		}
	}
	out := make([]platformAgentView, len(agents))
	for i, a := range agents {
		out[i] = platformAgentView{
			ID: a.ID, Name: a.Name, Model: a.Settings.Model,
			RoleName: a.RoleName, RoleDescription: a.RoleDescription,
			Status: platformAgentStatus(a.Status), IsSelf: a.ID == cfg.ID,
			WorkingGroup: groupByAgent[a.ID],
		}
	}
	return c.JSON(out)
}

type createPlatformAgentRequest struct {
	Name            string `json:"name"`
	Model           string `json:"model"`
	RoleName        string `json:"role_name"`
	RoleDescription string `json:"role_description"`
}

// ApiCreatePlatformAgent handles POST /api/v1/agent/platform/agents. The new
// agent belongs to the calling agent's owner, runs through the LLM proxy and
// has no platform access.
func ApiCreatePlatformAgent(c fiber.Ctx) error {
	cfg := loadPlatformAgent(c)
	if cfg == nil {
		return nil
	}
	req := createPlatformAgentRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return platformError(c, fiber.StatusBadRequest, "invalid request body")
	}
	name := strings.TrimSpace(req.Name)
	if name == "" || len([]rune(name)) > platformAgentNameMaxLen {
		return platformError(c, fiber.StatusBadRequest, fmt.Sprintf("name must be 1-%d characters", platformAgentNameMaxLen))
	}
	hasRole := strings.TrimSpace(req.RoleName) != "" || strings.TrimSpace(req.RoleDescription) != ""
	if hasRole && !requireAgentAdmin(c) {
		return platformError(c, fiber.StatusForbidden, "agent roles can only be set by an agent admin, and this agent's owner is not one; create the agent without role_name and role_description")
	}
	settings := model.AgentSettings{Model: strings.TrimSpace(req.Model)}
	if settings.Model == "" {
		settings.Model = cfg.Settings.Model
	} else if settings.ProviderFromModel() == "" {
		return platformError(c, fiber.StatusBadRequest, "unknown model; leave model out to use your own, or use the model id of an existing agent (see the agent list)")
	}
	settings.CreatedByAgentId = cfg.ID.String()

	var existing model.AgentConfig
	err := database.DB.
		Where("org_id = ?", cfg.OrgId).
		Where("user_id = ?", cfg.UserId).
		Where("name = ?", name).
		First(&existing).Error
	if err == nil {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"error":    "an agent with this name already exists; use it, or pick another name",
			"agent_id": existing.ID,
		})
	}

	var recent int64
	err = database.DB.Model(&model.AgentConfig{}).
		Unscoped().
		Where("org_id = ?", cfg.OrgId).
		Where("settings ->> 'created_by_agent_id' = ?", cfg.ID.String()).
		Where("created_at >= ?", time.Now().Add(-platformAgentCreateWindow)).
		Count(&recent).Error
	if err != nil {
		log.Printf("agent platform: count agents created by %s: %v", cfg.ID, err)
		return platformError(c, fiber.StatusInternalServerError, "failed to create agent")
	}
	if recent >= platformAgentCreateLimit {
		return platformError(c, fiber.StatusTooManyRequests, fmt.Sprintf("this agent has created %d agents in the last 24 hours, which is the limit; tell the user", platformAgentCreateLimit))
	}

	created, err := createAgentForUser(c.RequestCtx(), database.DB, cfg.OrgId, cfg.UserId, name, settings, model.AgentCreditLimitSettings{})
	if err != nil {
		log.Printf("agent platform: create agent for %s: %v", cfg.ID, err)
		return platformError(c, fiber.StatusInternalServerError, "failed to create agent")
	}
	if hasRole {
		if err := model.SetAgentRole(database.DB, cfg.OrgId, created.ID, req.RoleName, req.RoleDescription); err != nil {
			if errors.Is(err, model.ErrAgentRoleTooLong) {
				return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
					"error":    "the agent was created, but its role was not set: " + err.Error(),
					"agent_id": created.ID,
				})
			}
			return platformGroupError(c, err)
		}
		created.RoleName = strings.TrimSpace(req.RoleName)
		created.RoleDescription = strings.TrimSpace(req.RoleDescription)
	}
	return c.JSON(platformAgentView{
		ID: created.ID, Name: created.Name, Model: created.Settings.Model,
		RoleName: created.RoleName, RoleDescription: created.RoleDescription,
		Status: platformAgentStatus(created.Status),
	})
}

// ApiListPlatformWorkingGroups handles GET /api/v1/agent/platform/working-groups.
func ApiListPlatformWorkingGroups(c fiber.Ctx) error {
	cfg := loadPlatformGroupAgent(c)
	if cfg == nil {
		return nil
	}
	groups, err := model.ListWorkingGroups(database.DB, cfg.OrgId)
	if err != nil {
		return platformGroupError(c, err)
	}
	return c.JSON(groups)
}

// ApiCreatePlatformWorkingGroup handles POST /api/v1/agent/platform/working-groups.
func ApiCreatePlatformWorkingGroup(c fiber.Ctx) error {
	cfg := loadPlatformGroupAgent(c)
	if cfg == nil {
		return nil
	}
	req := workingGroupRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return platformError(c, fiber.StatusBadRequest, "invalid request body")
	}
	g, err := model.CreateWorkingGroup(database.DB, cfg.OrgId, middleware.GetUserIdFromSessionAsUUID(c), req.Name, req.Description)
	if err != nil {
		return platformGroupError(c, err)
	}
	return respondPlatformGroup(c, cfg.OrgId, g.ID)
}

type addPlatformGroupMemberRequest struct {
	AgentId uuid.UUID `json:"agent_id"`
	Role    string    `json:"role"`
	// IsActive defaults to true: an agent that adds a member means it to take
	// part. (The page adds members inactive and has a separate switch.)
	IsActive *bool `json:"is_active"`
}

// ApiAddPlatformWorkingGroupMember handles POST /api/v1/agent/platform/working-groups/:id/members.
func ApiAddPlatformWorkingGroupMember(c fiber.Ctx) error {
	cfg := loadPlatformGroupAgent(c)
	if cfg == nil {
		return nil
	}
	groupId, ok := parseUUIDParam(c, "id")
	if !ok {
		return platformError(c, fiber.StatusBadRequest, "invalid working group id")
	}
	req := addPlatformGroupMemberRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return platformError(c, fiber.StatusBadRequest, "invalid request body; agent_id must be an agent's id")
	}
	m, err := model.AddWorkingGroupMember(database.DB, cfg.OrgId, groupId, req.AgentId, req.Role)
	if err != nil {
		return platformGroupError(c, err)
	}
	if req.IsActive == nil || *req.IsActive {
		on := true
		if _, err := model.UpdateWorkingGroupMember(database.DB, cfg.OrgId, groupId, m.ID, nil, &on); err != nil {
			return platformGroupError(c, err)
		}
	}
	return respondPlatformGroup(c, cfg.OrgId, groupId)
}

// ApiUpdatePlatformWorkingGroupMember handles PATCH /api/v1/agent/platform/working-groups/:id/members/:memberId.
func ApiUpdatePlatformWorkingGroupMember(c fiber.Ctx) error {
	cfg := loadPlatformGroupAgent(c)
	if cfg == nil {
		return nil
	}
	groupId, ok := parseUUIDParam(c, "id")
	memberId, ok2 := parseUUIDParam(c, "memberId")
	if !ok || !ok2 {
		return platformError(c, fiber.StatusBadRequest, "invalid id")
	}
	req := updateWorkingGroupMemberRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return platformError(c, fiber.StatusBadRequest, "invalid request body")
	}
	if _, err := model.UpdateWorkingGroupMember(database.DB, cfg.OrgId, groupId, memberId, req.Role, req.IsActive); err != nil {
		return platformGroupError(c, err)
	}
	return respondPlatformGroup(c, cfg.OrgId, groupId)
}

// ApiRemovePlatformWorkingGroupMember handles DELETE /api/v1/agent/platform/working-groups/:id/members/:memberId.
func ApiRemovePlatformWorkingGroupMember(c fiber.Ctx) error {
	cfg := loadPlatformGroupAgent(c)
	if cfg == nil {
		return nil
	}
	groupId, ok := parseUUIDParam(c, "id")
	memberId, ok2 := parseUUIDParam(c, "memberId")
	if !ok || !ok2 {
		return platformError(c, fiber.StatusBadRequest, "invalid id")
	}
	if err := model.RemoveWorkingGroupMember(database.DB, cfg.OrgId, groupId, memberId); err != nil {
		return platformGroupError(c, err)
	}
	return respondPlatformGroup(c, cfg.OrgId, groupId)
}
