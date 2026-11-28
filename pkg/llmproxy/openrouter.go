package llmproxy

import (
	"log"
	"os"
	"strings"

	"github.com/gofiber/fiber/v3"
)

// openrouterUpstreamBase already ends in the API version, so upstream paths
// are added without a /v1 of their own.
const openrouterUpstreamBase = "https://openrouter.ai/api/v1"

// openrouterUsagePrefix is put in front of the model OpenRouter reports
// ("google/gemini-2.5-pro"), so usage rows carry the same id the agent was
// given and cannot be mistaken for a direct OpenAI or Bedrock model.
const openrouterUsagePrefix = "openrouter/"

var openrouterUpstreamBaseOverride string

// openrouterBase resolves the upstream base URL: test override, then the
// LLM_PROXY_OPENROUTER_BASE env var, then openrouter.ai.
func openrouterBase() string {
	if openrouterUpstreamBaseOverride != "" {
		return openrouterUpstreamBaseOverride
	}
	if v := strings.TrimSpace(os.Getenv("LLM_PROXY_OPENROUTER_BASE")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return openrouterUpstreamBase
}

func (x *proxy) handleOpenRouterChatCompletions(c fiber.Ctx) error {
	return x.runOpenRouter(c, "/chat/completions")
}

func (x *proxy) handleOpenRouterResponses(c fiber.Ctx) error {
	return x.runOpenRouter(c, "/responses")
}

// handleOpenRouterModelsUser answers pi's model-list probe. pi's OpenRouter
// provider asks its base URL for GET /models/user to narrow its built-in
// model list to what the key may use, and keeps the whole list when the
// answer is 404. The proxy has no such list, so it says 404 itself rather
// than leave the request to whatever the host app does with unknown paths.
func handleOpenRouterModelsUser(c fiber.Ctx) error {
	return respondProviderError(c, providerOpenRouter, 404, "not_found", "the proxy does not list models")
}

// runOpenRouter forwards an OpenAI-shaped request to OpenRouter with the
// caller's OpenRouter key. The model id in the body is OpenRouter's own
// ("author/slug") and is passed through unchanged. OpenRouter reports the
// dollar cost of each request in its usage, which the extractor carries to
// the backend as Usage.CostUSD.
func (x *proxy) runOpenRouter(c fiber.Ctx, upstreamPath string) error {
	bearer := extractOpenAIBearer(c)

	ac, err := x.backend.Authenticate(c.Context(), bearer)
	if err != nil {
		return respondProviderError(c, providerOpenRouter, 401, codeOpenAIAuth, err.Error())
	}

	if over, lerr := x.backend.OverLimit(c.Context(), ac); lerr != nil {
		return respondProviderError(c, providerOpenRouter, 500, codeOpenAIInternal, "limit check failed")
	} else if over {
		return respondProviderError(c, providerOpenRouter, 402, codeOpenAIQuota, "credit limit exceeded")
	}

	creds, ok, cerr := x.providerCredentials(c, providerOpenRouter, ac)
	if !ok {
		return cerr
	}
	if creds.OpenRouterKey == "" {
		return respondCredentialsNotSet(c, providerOpenRouter, msgOpenRouterKeyNotSet)
	}

	// Secret scrubbing is always on: fail closed if the agent's secrets
	// cannot be resolved rather than forward the prompt unscrubbed.
	secrets, serr := x.backend.LoadSecrets(c.Context(), ac, bearer)
	if serr != nil {
		log.Printf("llmproxy: load agent secrets (agent=%s): %v", ac.AgentID, serr)
		return respondProviderError(c, providerOpenRouter, 500, codeOpenAIInternal, "secret load failed")
	}
	sortSecrets(secrets)

	return handleProxy(proxyRequest{
		Ctx:              c,
		Backend:          x.backend,
		Provider:         providerOpenRouter,
		UpstreamURL:      openrouterBase() + upstreamPath,
		UpstreamKey:      creds.OpenRouterKey,
		AgentCtx:         ac,
		Extractor:        newOpenAIExtractor(),
		UsageModelPrefix: openrouterUsagePrefix,
		Secrets:          secrets,
	})
}
