package handlers

import (
	"errors"
	"log"
	"strings"

	"tiga-bot/pkg/blaxelagent"

	"github.com/gofiber/fiber/v3"
)

type runOpenHandsShellCommandRequest struct {
	Command string `json:"command"`
}

// RunOpenHandsAgentShellCommand runs one shell command in the agent's Blaxel
// sandbox and returns stdout, stderr, and the exit code once it finishes.
// Runs are not stored, and the command and output are not logged.
// Returns 409 if the agent is not running and 504 if the command times out.
func RunOpenHandsAgentShellCommand(c fiber.Ctx) error {
	cfg, err := loadOwnedAgent(c)
	if err != nil {
		return err
	}
	req := runOpenHandsShellCommandRequest{}
	if err := c.Bind().Body(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).SendString("Failed to parse request body")
	}
	if strings.TrimSpace(req.Command) == "" {
		return c.Status(fiber.StatusBadRequest).SendString("Command is required")
	}
	if cfg.Settings.SandboxName == "" {
		return c.Status(fiber.StatusConflict).SendString("Agent is not running")
	}

	result, err := blaxelagent.RunShellCommand(c.RequestCtx(), cfg.Settings.SandboxName, req.Command)
	if err != nil {
		if errors.Is(err, blaxelagent.ErrShellCommandTimedOut) {
			return c.Status(fiber.StatusGatewayTimeout).SendString("Command timed out after " + blaxelagent.ShellCommandTimeout.String())
		}
		log.Printf("openhands RunShellCommand: agent=%s failed: %v", cfg.ID, err)
		return c.Status(fiber.StatusInternalServerError).SendString(err.Error())
	}
	return c.JSON(result)
}
