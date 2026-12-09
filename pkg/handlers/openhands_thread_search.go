package handlers

import (
	"log"

	"tiga-bot/pkg/database"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
)

// SearchOpenHandsThreads finds the agent's threads whose conversation
// contains the text in ?q=, so the page can offer them to jump to. Who may
// search an agent is who may read its threads: loadOwnedAgent decides.
func SearchOpenHandsThreads(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	results, err := model.SearchAgentMessages(database.DB, cfg.OrgId, cfg.ID, c.Query("q"))
	if err != nil {
		// The query is not logged: it is the user's own words.
		log.Printf("openhands SearchThreads: agent=%s failed: %v", cfg.ID, err)
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to search conversations")
	}
	return c.JSON(results)
}
