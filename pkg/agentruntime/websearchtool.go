package agentruntime

import (
	_ "embed"
	"log"

	"murdr/pkg/database"
	"murdr/pkg/model"

	"github.com/google/uuid"
)

// webSearchToolSource is a pi extension that gives sandboxed agents web search.
// It calls the murdr.ai API endpoint POST /api/v1/web-search, which records credit use.
// The tool is named "murdr_websearch", not "websearch", so that it can never
// be confused with a harness's built-in search tool, which would not record credits.
// Before each run, prepareSandboxEnv writes it to piWebSearchToolPath when
// webSearchEnabled. Thus, each asset change becomes available automatically.
//
//go:embed assets/murdr_websearch.ts
var webSearchToolSource string

// webSearchEnabled reports whether the org's agents get murdr_websearch.
// Web search is optional: it needs the ScrapingBee key a team admin saves in
// Settings. Without one the tool is not given to agents, and
// POST /api/v1/web-search answers 503. A failed lookup runs the agent without
// the tool rather than failing the message.
func webSearchEnabled(orgId uuid.UUID) bool {
	creds, err := model.LoadOrgProviderCredentials(database.DB, orgId)
	if err != nil {
		log.Printf("load web search key for org %s: %v", orgId, err)
		return false
	}
	return creds.HasScrapingBeeKey()
}
