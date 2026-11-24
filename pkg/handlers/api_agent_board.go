package handlers

import (
	"errors"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"gorm.io/gorm"
)

const notActiveMemberMsg = "not an active working group member"

// loadAPIKeyBoardGroup resolves the API key's agent and its group, refusing
// agents with no group or an inactive membership. It writes the error
// response itself; a nil membership means the handler should return err.
func loadAPIKeyBoardGroup(c fiber.Ctx) (*model.AgentConfig, *model.AgentGroupMembership, error) {
	cfg, err := loadAPIKeyAgent(c)
	if err != nil {
		return nil, nil, err
	}
	ms, err := model.GetWorkingGroupForAgent(database.DB, cfg.ID)
	if errors.Is(err, gorm.ErrRecordNotFound) || (err == nil && !ms.Member.IsActive) {
		return nil, nil, c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": notActiveMemberMsg})
	}
	if err != nil {
		return nil, nil, boardError(c, err)
	}
	return cfg, ms, nil
}

// ApiListAgentBoardPosts handles GET /api/v1/agent/board.
func ApiListAgentBoardPosts(c fiber.Ctx) error {
	_, ms, err := loadAPIKeyBoardGroup(c)
	if ms == nil {
		return err
	}
	opts, ok := parseBoardListOpts(c)
	if !ok {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid before or limit"})
	}
	posts, err := model.ListBoardPosts(database.DB, ms.Group.OrgId, ms.Group.ID, opts)
	if err != nil {
		return boardError(c, err)
	}
	return c.JSON(fiber.Map{"posts": posts, "next_before": nextBoardCursor(posts, opts.Limit)})
}

// ApiCreateAgentBoardPost handles POST /api/v1/agent/board.
func ApiCreateAgentBoardPost(c fiber.Ctx) error {
	cfg, ms, err := loadAPIKeyBoardGroup(c)
	if ms == nil {
		return err
	}
	req := boardPostRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	post, err := model.CreateBoardPost(database.DB, ms.Group.OrgId, ms.Group.ID, model.AgentAuthor(cfg.ID), req.Kind, req.Body)
	if errors.Is(err, model.ErrInvalidBoardPostKind) || errors.Is(err, model.ErrBoardPostBodyInvalid) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err != nil {
		return boardError(c, err)
	}
	return c.JSON(post)
}
