package handlers

import (
	"errors"
	"log"

	"tiga-bot/pkg/agentruntime"
	"tiga-bot/pkg/database"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

type createDelegationRequest struct {
	Agent          string `json:"agent"`
	Task           string `json:"task"`
	ExpectedOutput string `json:"expected_output"`
	ThreadId       string `json:"thread_id"`
}

// ApiCreateAgentDelegation handles POST /api/v1/agent/delegations: the
// calling agent (an active working-group lead) hands a task to a specialist.
func ApiCreateAgentDelegation(c fiber.Ctx) error {
	cfg, err := loadAPIKeyAgent(c)
	if err != nil {
		return err
	}
	req := createDelegationRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "invalid request body"})
	}
	threadId, err := uuid.Parse(req.ThreadId)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "thread_id must be this conversation's id (TIGA_THREAD_ID)"})
	}
	created, err := agentruntime.CreateDelegation(c.Context(), database.DB, agentruntime.DelegationRequest{
		LeadAgentId: cfg.ID, ThreadId: threadId,
		Agent: req.Agent, Task: req.Task, ExpectedOutput: req.ExpectedOutput,
	})
	var de *agentruntime.DelegationError
	if errors.As(err, &de) {
		return c.Status(de.Status).JSON(fiber.Map{"error": de.Message})
	}
	if err != nil {
		log.Printf("create delegation for agent %s: %v", cfg.ID, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "delegation failed; try again"})
	}
	return c.JSON(created)
}
