package handlers

import (
	"errors"
	"log"
	"tiga-bot/pkg/blaxelagent"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/llmproxy"
	"tiga-bot/pkg/model"

	"github.com/gofiber/fiber/v3"
)

// syncSecretsFile writes the secrets of an agent into its sandbox .env file.
// Tests replace it so that they do not need a Blaxel sandbox.
var syncSecretsFile = blaxelagent.SyncSecretsFile

// setSecretRequest is the body of PUT /agents/:id/secrets/:name.
// A missing value keeps the current value and changes only the description.
type setSecretRequest struct {
	Value       *string `json:"value"`
	Description string  `json:"description"`
}

// ListOpenHandsAgentSecrets returns the secrets of an agent without values.
func ListOpenHandsAgentSecrets(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	return c.JSON(cfg.Settings.SecretViews())
}

// SetOpenHandsAgentSecret creates or replaces one secret.
// See applyAgentSecretChange for the order of the sandbox write and the save.
func SetOpenHandsAgentSecret(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	req := setSecretRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	// The LLM proxy must be able to scrub every secret from prompts. It
	// fails each request closed on a value it cannot scrub, so such a value
	// is refused here, before it reaches the sandbox.
	if req.Value != nil && *req.Value != "" && !llmproxy.IsScrubbable(*req.Value) {
		return c.Status(fiber.StatusBadRequest).SendString(
			"Secret value must be a single line of at least 8 characters, without spaces or the characters \" \\ < > &")
	}
	return applyAgentSecretChange(c, cfg, func(s *model.AgentSettings) error {
		return s.SetSecret(c.Params("name"), req.Description, req.Value)
	})
}

// DeleteOpenHandsAgentSecret removes one secret from the agent and its sandbox.
func DeleteOpenHandsAgentSecret(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	return applyAgentSecretChange(c, cfg, func(s *model.AgentSettings) error {
		if !s.DeleteSecret(c.Params("name")) {
			return model.ErrAgentSecretNotFound
		}
		return nil
	})
}

// applyAgentSecretChange applies change to the secrets of cfg.
// The agent must be running, because the change goes to its .env file now.
// The sandbox write comes before the database save. If the write fails,
// nothing is saved, so a failed delete never leaves a value on disk that the
// UI no longer shows.
func applyAgentSecretChange(c fiber.Ctx, cfg *model.AgentConfig, change func(*model.AgentSettings) error) error {
	if cfg.Status != model.OH_AGENT_STATUS_RUNNING || cfg.Settings.SandboxName == "" {
		return c.Status(fiber.StatusConflict).SendString("Start the agent to manage secrets")
	}
	// Change a copy, so that a failed write leaves cfg unchanged.
	next := *cfg
	next.Settings.Secrets = append([]model.AgentSecret(nil), cfg.Settings.Secrets...)
	if err := change(&next.Settings); err != nil {
		if errors.Is(err, model.ErrAgentSecretNotFound) {
			return c.Status(fiber.StatusNotFound).SendString("Secret not found")
		}
		return c.Status(fiber.StatusBadRequest).SendString(err.Error())
	}
	if err := syncSecretsFile(c.RequestCtx(), &next); err != nil {
		log.Printf("openhands secrets: sync .env for agent %s: %v", cfg.ID, err)
		return c.Status(fiber.StatusBadGateway).SendString("Failed to update the agent sandbox. Try again.")
	}
	if err := database.DB.Save(&next).Error; err != nil {
		log.Printf("openhands secrets: save agent %s: %v", cfg.ID, err)
		return c.Status(fiber.StatusInternalServerError).SendString("Failed to save secret")
	}
	return c.JSON(next.Settings.SecretViews())
}
