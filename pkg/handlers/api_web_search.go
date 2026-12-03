package handlers

import (
	"encoding/json"
	"log"
	"strings"
	"tiga-bot/pkg/database"
	"tiga-bot/pkg/middleware"
	"tiga-bot/pkg/model"
	"tiga-bot/pkg/scrapingbee"

	"github.com/gofiber/fiber/v3"
	"github.com/google/uuid"
)

// webSearchBody is the JSON request body for HandleWebSearch.
type webSearchBody struct {
	Query      string `json:"query"`
	SearchType string `json:"search_type"` // search (default), news, or maps
	NumResults int    `json:"num_results"` // 1-20, default 10
	Page       int    `json:"page"`        // default 1
}

// webSearchTypes lists the accepted search_type values.
var webSearchTypes = map[string]bool{"search": true, "news": true, "maps": true}

// webSearchNotConfigured is the 503 message for an org with no ScrapingBee key.
const webSearchNotConfigured = "web search is not configured. A team admin can add a ScrapingBee key in Settings."

// HandleWebSearch handles POST /api/v1/web-search.
// It runs a web search and records the credit use for the org and agent.
// The tiga_websearch tool in each agent sandbox calls this endpoint.
// Web search is optional: it uses the ScrapingBee key the org's admin saved in
// Settings, and without one it answers 503 and records nothing.
func HandleWebSearch(ctx fiber.Ctx) error {
	orgId := middleware.GetOrgIdFromSessionAsUUID(ctx)
	if orgId == uuid.Nil {
		return ctx.SendStatus(401)
	}
	agentId := middleware.GetAgentIdFromSession(ctx)

	creds, err := model.LoadOrgProviderCredentials(database.DB.WithContext(ctx.RequestCtx()), orgId)
	if err != nil {
		log.Printf("web search: load provider credentials for org %s: %v", orgId, err)
		return ctx.Status(500).JSON(fiber.Map{"error": "web search could not read its configuration"})
	}
	apiKey, ok, err := creds.DecryptedScrapingBeeKey()
	if err != nil {
		log.Printf("web search: read ScrapingBee key for org %s: %v", orgId, err)
		return ctx.Status(500).JSON(fiber.Map{"error": "web search could not read its configuration"})
	}
	if !ok {
		return ctx.Status(503).JSON(fiber.Map{"error": webSearchNotConfigured})
	}

	body := webSearchBody{}
	if err := json.Unmarshal(ctx.Body(), &body); err != nil {
		return ctx.Status(400).JSON(fiber.Map{"error": "invalid JSON body: " + err.Error()})
	}

	body.Query = strings.TrimSpace(body.Query)
	if body.Query == "" {
		return ctx.Status(400).JSON(fiber.Map{"error": "query is required"})
	}
	if body.SearchType == "" {
		body.SearchType = "search"
	}
	if !webSearchTypes[body.SearchType] {
		return ctx.Status(400).JSON(fiber.Map{"error": "search_type must be one of: search, news, maps"})
	}
	if body.NumResults < 1 || body.NumResults > 20 {
		body.NumResults = 10
	}
	if body.Page < 1 {
		body.Page = 1
	}

	res, err := scrapingbee.GoogleSearch(ctx.RequestCtx(), orgId, agentId, apiKey,
		body.Query, body.SearchType, body.NumResults, body.Page)
	if err != nil {
		return ctx.Status(500).JSON(fiber.Map{"error": err.Error()})
	}

	return ctx.JSON(res)
}
