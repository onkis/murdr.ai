package llmproxy

import (
	"encoding/json"

	"github.com/gofiber/fiber/v3"
)

type provider int

const (
	providerAnthropic provider = iota
	providerOpenAI
	// providerXAI serves Grok through Bedrock's OpenAI-compatible endpoint, so
	// it speaks the OpenAI wire shape for both requests and errors.
	providerXAI
	// providerOpenRouter forwards to OpenRouter, which also speaks the OpenAI
	// wire shape.
	providerOpenRouter
)

// respondProviderError returns a provider-native error JSON body so the
// caller's SDK / CLI renders it normally. All proxy-originated errors go
// through here.
func respondProviderError(c fiber.Ctx, p provider, status int, code, msg string) error {
	c.Status(status)
	c.Set("Content-Type", "application/json")
	var body []byte
	switch p {
	case providerAnthropic:
		body, _ = json.Marshal(map[string]any{
			"type": "error",
			"error": map[string]any{
				"type":    code,
				"message": msg,
			},
		})
	case providerOpenAI, providerXAI, providerOpenRouter:
		body, _ = json.Marshal(map[string]any{
			"error": map[string]any{
				"type":    code,
				"message": msg,
			},
		})
	}
	return c.Send(body)
}

// Canonical error code strings — keep these close to provider vocabulary so
// agents / SDKs treat them like a native provider response.
const (
	codeAnthropicAuth       = "authentication_error"
	codeAnthropicPermission = "permission_error"
	codeAnthropicInternal   = "api_error"
	codeAnthropicOverload   = "overloaded_error"

	codeOpenAIAuth       = "invalid_api_key"
	codeOpenAIQuota      = "insufficient_quota"
	codeOpenAIPermDenied = "permission_error"
	codeOpenAIInternal   = "internal_error"
	codeOpenAIUpstream   = "bad_gateway"
)
