package middleware

import (
	"strings"
	"murdr/pkg/cache"
	"murdr/pkg/keylock"

	"github.com/gofiber/fiber/v3"
)

// agentKeyRoutePrefix holds the callbacks a sandbox makes with its agent's
// key (MURDR_API_KEY): scheduled tasks, the working-group board, delegations.
const agentKeyRoutePrefix = "/api/v1/agent/"

// AgentKeyRouteAllowed reports whether an agent API key may call the route
// registered as method + path. This scope is fixed: every key belongs to an
// agent, and agents only call back for their own endpoints and web search.
// pkg/router's TestEveryApiKeyRouteIsAgentScoped fails if a RequireApiKey
// route falls outside it.
func AgentKeyRouteAllowed(method, path string) bool {
	if strings.HasPrefix(path, agentKeyRoutePrefix) {
		return true
	}
	return method == fiber.MethodPost && path == "/api/v1/web-search"
}

// ClearApiKeyCache drops RequireApiKey's cached entry for a key value so a
// revocation or owner change applies on the next request instead of after
// the 5-minute TTL.
func ClearApiKeyCache(apiKeyValue string) {
	if apiKeyValue == "" {
		return
	}
	key := apiKeyCacheKey(apiKeyValue)
	defer keylock.Lock(key)()
	cache.Del(key)
}

// apiKeyCacheKey is the cache key of RequireApiKey's entry for a key value.
func apiKeyCacheKey(apiKeyValue string) string {
	return "apikey:" + apiKeyValue
}
