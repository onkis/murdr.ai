package agentruntime

import (
	_ "embed"
	"os"
)

// webSearchToolSource is a pi extension that gives sandboxed agents web search.
// It calls the Tiga API endpoint POST /api/v1/web-search, which records credit use.
// The tool is named "tiga_websearch", not "websearch", so that it can never
// be confused with a harness's built-in search tool, which would not record credits.
// Before each run, prepareSandboxEnv writes it to piWebSearchToolPath when
// webSearchEnabled. Thus, each asset change becomes available automatically.
//
//go:embed assets/tiga_websearch.ts
var webSearchToolSource string

// webSearchEnabled reports whether the server can serve tiga_websearch.
// Web search is optional: without SCRAPING_BEE_KEY the tool is not given to agents,
// and POST /api/v1/web-search answers 503.
func webSearchEnabled() bool {
	return os.Getenv("SCRAPING_BEE_KEY") != ""
}
