package handlers

import (
	"errors"
	"log"
	"strconv"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type boardPostRequest struct {
	Kind string `json:"kind"`
	Body string `json:"body"`
}

// parseBoardListOpts reads ?before=&limit=&q=&pinned=1, shared by the agent
// and human board GETs.
func parseBoardListOpts(c fiber.Ctx) (model.ListBoardPostsOpts, bool) {
	opts := model.ListBoardPostsOpts{Query: c.Query("q"), PinnedOnly: c.Query("pinned") == "1"}
	if s := c.Query("before"); s != "" {
		id, err := uuid.Parse(s)
		if err != nil {
			return opts, false
		}
		opts.BeforeId = &id
	}
	if s := c.Query("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil {
			return opts, false
		}
		opts.Limit = n
	}
	opts.Limit = model.ClampBoardLimit(opts.Limit)
	return opts, true
}

// nextBoardCursor offers the last post's id as the next cursor when the page
// is full; a short page means there is nothing older.
func nextBoardCursor(posts []model.BoardPostView, limit int) *uuid.UUID {
	if len(posts) < limit || len(posts) == 0 {
		return nil
	}
	id := posts[len(posts)-1].ID
	return &id
}

func boardError(c fiber.Ctx, err error) error {
	switch {
	case errors.Is(err, model.ErrBoardPostNotFound), errors.Is(err, model.ErrWorkingGroupNotFound):
		return c.Status(fiber.StatusNotFound).SendString(err.Error())
	case errors.Is(err, model.ErrInvalidBoardPostKind), errors.Is(err, model.ErrBoardPostBodyInvalid):
		return c.Status(fiber.StatusBadRequest).SendString(err.Error())
	}
	log.Printf("group board: %v", err)
	return c.Status(fiber.StatusInternalServerError).SendString("Something went wrong")
}

// loadBoardGroup resolves :id to a group in the caller's org that the caller
// may see: agent admins see every group, others only groups containing an
// agent they own. Anything else is a 404 so group existence isn't revealed.
func loadBoardGroup(c fiber.Ctx) (*model.WorkingGroupView, bool, error) {
	groupId, ok := parseUUIDParam(c, "id")
	if !ok {
		return nil, false, c.Status(fiber.StatusBadRequest).SendString("Invalid working group ID")
	}
	orgId := middleware.GetOrgIdFromSessionAsUUID(c)
	group, err := model.GetWorkingGroupView(database.DB, orgId, groupId)
	if err != nil {
		return nil, false, boardError(c, err)
	}
	if requireAgentAdmin(c) {
		return group, true, nil
	}
	owns, err := model.UserOwnsGroupMemberAgent(database.DB, orgId, groupId, middleware.GetUserIdFromSessionAsUUID(c))
	if err != nil {
		return nil, false, boardError(c, err)
	}
	if !owns {
		return nil, false, c.Status(fiber.StatusNotFound).SendString("Working group not found")
	}
	return group, false, nil
}

// ListAgentGroupBoard handles GET /api/openhands/working-groups/:id/board.
func ListAgentGroupBoard(c fiber.Ctx) error {
	group, canModerate, err := loadBoardGroup(c)
	if group == nil {
		return err
	}
	opts, ok := parseBoardListOpts(c)
	if !ok {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid before or limit")
	}
	posts, err := model.ListBoardPosts(database.DB, group.OrgId, group.ID, opts)
	if err != nil {
		return boardError(c, err)
	}
	return c.JSON(fiber.Map{
		"group":        fiber.Map{"id": group.ID, "name": group.Name},
		"can_moderate": canModerate,
		"posts":        posts,
		"next_before":  nextBoardCursor(posts, opts.Limit),
	})
}

// CreateAgentGroupBoardPost handles POST /api/openhands/working-groups/:id/board.
func CreateAgentGroupBoardPost(c fiber.Ctx) error {
	group, _, err := loadBoardGroup(c)
	if group == nil {
		return err
	}
	req := boardPostRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid request body")
	}
	post, err := model.CreateBoardPost(database.DB, group.OrgId, group.ID,
		model.UserAuthor(middleware.GetUserIdFromSessionAsUUID(c)), req.Kind, req.Body)
	if err != nil {
		return boardError(c, err)
	}
	return c.JSON(post)
}

func setBoardPostPinned(c fiber.Ctx, pinned bool) error {
	if !requireAgentAdmin(c) {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	groupId, ok := parseUUIDParam(c, "id")
	postId, ok2 := parseUUIDParam(c, "postId")
	if !ok || !ok2 {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid ID")
	}
	post, err := model.SetBoardPostPinned(database.DB, middleware.GetOrgIdFromSessionAsUUID(c), groupId, postId,
		middleware.GetUserIdFromSessionAsUUID(c), pinned)
	if err != nil {
		return boardError(c, err)
	}
	return c.JSON(post)
}

// PinAgentGroupBoardPost handles PUT /api/openhands/working-groups/:id/board/:postId/pin.
func PinAgentGroupBoardPost(c fiber.Ctx) error { return setBoardPostPinned(c, true) }

// UnpinAgentGroupBoardPost handles DELETE /api/openhands/working-groups/:id/board/:postId/pin.
func UnpinAgentGroupBoardPost(c fiber.Ctx) error { return setBoardPostPinned(c, false) }

// DeleteAgentGroupBoardPost handles DELETE /api/openhands/working-groups/:id/board/:postId.
func DeleteAgentGroupBoardPost(c fiber.Ctx) error {
	if !requireAgentAdmin(c) {
		return c.Status(fiber.StatusBadRequest).SendString("Admin access required")
	}
	groupId, ok := parseUUIDParam(c, "id")
	postId, ok2 := parseUUIDParam(c, "postId")
	if !ok || !ok2 {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid ID")
	}
	if err := model.DeleteBoardPost(database.DB, middleware.GetOrgIdFromSessionAsUUID(c), groupId, postId); err != nil {
		return boardError(c, err)
	}
	return c.JSON(fiber.Map{"status": "deleted"})
}
