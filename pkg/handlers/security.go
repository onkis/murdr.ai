package handlers

import (
	"log"

	"github.com/gofiber/fiber/v3"
)

func CSPReport(c fiber.Ctx) error {
	log.Printf("CSP_VIOLATION body=%s ua=%q", string(c.Body()), c.Get("User-Agent"))
	return c.SendStatus(204)
}
