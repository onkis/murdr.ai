package llmproxy

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"strings"

	"github.com/gofiber/fiber/v3"
)

type openaiExtractor struct {
	u    Usage
	seen bool
}

func newOpenAIExtractor() *openaiExtractor { return &openaiExtractor{} }

// The "cost" fields below are OpenRouter's: its price for the request in
// dollars. OpenAI and Bedrock send none, so CostUSD stays zero for them.
type openaiChunk struct {
	Model string `json:"model"`
	Usage *struct {
		PromptTokens     int     `json:"prompt_tokens"`
		CompletionTokens int     `json:"completion_tokens"`
		TotalTokens      int     `json:"total_tokens"`
		Cost             float64 `json:"cost"`
	} `json:"usage"`
	// Responses API streaming: response.completed wraps the final response
	// (including usage) under "response". Usage uses input_tokens/output_tokens
	// instead of prompt_tokens/completion_tokens.
	Response *struct {
		Model string `json:"model"`
		Usage *struct {
			InputTokens  int     `json:"input_tokens"`
			OutputTokens int     `json:"output_tokens"`
			TotalTokens  int     `json:"total_tokens"`
			Cost         float64 `json:"cost"`
		} `json:"usage"`
	} `json:"response"`
}

type openaiNonStream struct {
	Model string `json:"model"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
		// /v1/responses uses input_tokens/output_tokens instead.
		InputTokens  int     `json:"input_tokens"`
		OutputTokens int     `json:"output_tokens"`
		Cost         float64 `json:"cost"`
	} `json:"usage"`
}

func (o *openaiExtractor) Feed(_ string, data []byte) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("[DONE]")) {
		return
	}
	var ch openaiChunk
	if err := json.Unmarshal(data, &ch); err != nil {
		return
	}
	if o.u.Model == "" && ch.Model != "" {
		o.u.Model = ch.Model
	}
	if ch.Usage != nil {
		o.u.PromptTokens = ch.Usage.PromptTokens
		o.u.CompletionTokens = ch.Usage.CompletionTokens
		o.u.TotalTokens = ch.Usage.TotalTokens
		o.u.CostUSD = ch.Usage.Cost
		o.seen = true
	}
	if ch.Response != nil {
		if o.u.Model == "" && ch.Response.Model != "" {
			o.u.Model = ch.Response.Model
		}
		if ch.Response.Usage != nil {
			o.u.PromptTokens = ch.Response.Usage.InputTokens
			o.u.CompletionTokens = ch.Response.Usage.OutputTokens
			o.u.TotalTokens = ch.Response.Usage.TotalTokens
			o.u.CostUSD = ch.Response.Usage.Cost
			o.seen = true
		}
	}
}

func (o *openaiExtractor) ParseBody(body []byte) {
	var ns openaiNonStream
	if err := json.Unmarshal(body, &ns); err != nil {
		return
	}
	o.u.Model = ns.Model
	if ns.Usage.PromptTokens > 0 || ns.Usage.CompletionTokens > 0 {
		o.u.PromptTokens = ns.Usage.PromptTokens
		o.u.CompletionTokens = ns.Usage.CompletionTokens
		o.u.TotalTokens = ns.Usage.TotalTokens
	} else {
		// /v1/responses shape
		o.u.PromptTokens = ns.Usage.InputTokens
		o.u.CompletionTokens = ns.Usage.OutputTokens
	}
	o.u.CostUSD = ns.Usage.Cost
	o.seen = true
}

func (o *openaiExtractor) Result() (Usage, bool) {
	if !o.seen {
		return Usage{}, false
	}
	if o.u.TotalTokens == 0 {
		o.u.TotalTokens = o.u.PromptTokens + o.u.CompletionTokens
	}
	return o.u, true
}

// --- handler ---

const openaiUpstreamBase = "https://api.openai.com"

var openaiUpstreamBaseOverride string

// openaiBase resolves the upstream base URL: test override, then the
// LLM_PROXY_OPENAI_BASE env var, then api.openai.com.
func openaiBase() string {
	if openaiUpstreamBaseOverride != "" {
		return openaiUpstreamBaseOverride
	}
	if v := strings.TrimSpace(os.Getenv("LLM_PROXY_OPENAI_BASE")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return openaiUpstreamBase
}

func (x *proxy) handleOpenAIChatCompletions(c fiber.Ctx) error {
	return x.runOpenAI(c, "/v1/chat/completions")
}

func (x *proxy) handleOpenAIResponses(c fiber.Ctx) error {
	return x.runOpenAI(c, "/v1/responses")
}

func (x *proxy) runOpenAI(c fiber.Ctx, upstreamPath string) error {
	bearer := extractOpenAIBearer(c)

	ac, err := x.backend.Authenticate(c.Context(), bearer)
	if err != nil {
		return respondProviderError(c, providerOpenAI, 401, codeOpenAIAuth, err.Error())
	}

	if over, lerr := x.backend.OverLimit(c.Context(), ac); lerr != nil {
		return respondProviderError(c, providerOpenAI, 500, codeOpenAIInternal, "limit check failed")
	} else if over {
		return respondProviderError(c, providerOpenAI, 402, codeOpenAIQuota, "credit limit exceeded")
	}

	creds, ok, cerr := x.providerCredentials(c, providerOpenAI, ac)
	if !ok {
		return cerr
	}
	upstreamKey := creds.OpenAIKey
	if upstreamKey == "" {
		return respondCredentialsNotSet(c, providerOpenAI, msgOpenAIKeyNotSet)
	}

	// Secret scrubbing is always on: fail closed if the agent's secrets
	// cannot be resolved rather than forward the prompt unscrubbed.
	secrets, serr := x.backend.LoadSecrets(c.Context(), ac, bearer)
	if serr != nil {
		log.Printf("llmproxy: load agent secrets (agent=%s): %v", ac.AgentID, serr)
		return respondProviderError(c, providerOpenAI, 500, codeOpenAIInternal, "secret load failed")
	}
	sortSecrets(secrets)

	return handleProxy(proxyRequest{
		Ctx:         c,
		Backend:     x.backend,
		Provider:    providerOpenAI,
		UpstreamURL: openaiBase() + upstreamPath,
		UpstreamKey: upstreamKey,
		AgentCtx:    ac,
		Extractor:   newOpenAIExtractor(),
		Secrets:     secrets,
	})
}

func extractOpenAIBearer(c fiber.Ctx) string {
	v := c.Get("Authorization")
	if v == "" {
		return ""
	}
	if len(v) > 7 && (v[:7] == "Bearer " || v[:7] == "bearer ") {
		return v[7:]
	}
	return v
}
