package handlers

import (
	"errors"
	"log"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
)

type importOpenHandsThreadsRequest struct {
	Source        string                       `json:"source"`
	Conversations []model.ImportedConversation `json:"conversations"`
}

// ImportOpenHandsThreads adds conversations from another product to the
// agent as threads. The page reads the export and sends it in batches (see
// frontend/agent/pages/claudeExport.js); a conversation sent before is
// skipped. Who may import into an agent is who may use it: loadOwnedAgent
// decides. The agent does not have to be running: only rows are written.
func ImportOpenHandsThreads(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	req := importOpenHandsThreadsRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Invalid import request")
	}
	result, err := model.ImportAgentThreads(database.DB, cfg, middleware.GetUserIdFromSessionAsUUID(c), req.Source, req.Conversations)
	if errors.Is(err, model.ErrThreadImportInvalid) {
		return c.Status(fiber.StatusBadRequest).SendString(err.Error())
	}
	if err != nil {
		log.Printf("openhands ImportThreads: agent=%s failed: %v", cfg.ID, err)
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to import conversations")
	}
	return c.JSON(result)
}
