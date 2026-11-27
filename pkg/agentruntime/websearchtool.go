package agentruntime

import (
	_ "embed"
	"os"
)

// webSearchToolSource is an opencode custom tool that gives sandboxed agents web search.
// It calls the Tiga API endpoint POST /api/v1/web-search, which records credit use.
// The file name "tiga_websearch" sets the tool id. It must not be "websearch": the opencode
// tool registry hides every tool with the built-in websearch id unless a search provider
// is configured, and that filter drops a custom tool of the same name too (verified
// 2026-09-11: the file was on disk, the tool was absent from every agent's tool list).
// buildOpencodeConfig denies the built-in websearch id so it can never appear beside this tool.
// Before each run, prepareSandboxEnv writes it to opencodeWebSearchToolPath when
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
