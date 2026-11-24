package llmproxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/gofiber/fiber/v3"
)

// The /llm-proxy/xai routes serve Grok through Amazon Bedrock's OpenAI-compatible
// endpoint (bedrock-runtime.<region>.amazonaws.com/openai/v1/...). The request
// keeps the OpenAI wire shape that opencode's @ai-sdk/xai provider sends; the
// proxy only rewrites the model id to a Bedrock cross-region inference profile
// and SigV4-signs the call with the same AWS credentials the Anthropic path uses.

// xaiBedrockModelMap pins the xai model ids clients send to Bedrock inference
// profile IDs. Grok has no in-region id on bedrock-runtime, so the geo profile
// is the only valid form. Update when new models ship; unknown models return
// 404 model_not_found to the client.
var xaiBedrockModelMap = map[string]string{
	"grok-4.7": "us.xai.grok-4.7",
	"grok-4.6": "us.xai.grok-4.6",
}

const bedrockSigV4Service = "bedrock"

var xaiUpstreamBaseOverride string

// xaiUpstreamBase resolves the upstream base URL: test override, then the
// LLM_PROXY_XAI_BASE env var, then Bedrock's OpenAI-compatible endpoint.
func xaiUpstreamBase() string {
	if xaiUpstreamBaseOverride != "" {
		return xaiUpstreamBaseOverride
	}
	if v := strings.TrimSpace(os.Getenv("LLM_PROXY_XAI_BASE")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return "https://bedrock-runtime." + bedrockRegion() + ".amazonaws.com/openai"
}

// xaiBedrockModelIDFor strips an optional "xai/" prefix and looks the model up.
func xaiBedrockModelIDFor(inbound string) (bedrockID, bare string, ok bool) {
	bare = strings.TrimPrefix(inbound, "xai/")
	bedrockID, ok = xaiBedrockModelMap[bare]
	return bedrockID, bare, ok
}

var errXAIUnknownModel = errors.New("unknown xai model")

// rewriteXAIModel replaces the request's "model" with its Bedrock inference
// profile id. Returns the bare client-facing model name for usage pricing.
func rewriteXAIModel(body []byte) (out []byte, bare string, err error) {
	var raw map[string]json.RawMessage
	if err = json.Unmarshal(body, &raw); err != nil {
		return nil, "", fmt.Errorf("invalid json: %w", err)
	}
	modelRaw, present := raw["model"]
	if !present {
		return nil, "", errors.New("missing model")
	}
	var inbound string
	if err = json.Unmarshal(modelRaw, &inbound); err != nil {
		return nil, "", fmt.Errorf("model not a string: %w", err)
	}
	bedrockID, bare, ok := xaiBedrockModelIDFor(inbound)
	if !ok {
		return nil, inbound, errXAIUnknownModel
	}
	quoted, _ := json.Marshal(bedrockID)
	raw["model"] = quoted
	out, err = json.Marshal(raw)
	if err != nil {
		return nil, "", fmt.Errorf("re-marshal: %w", err)
	}
	return out, bare, nil
}

// bedrockSigV4Signer returns a proxyRequest.Sign func that signs the upstream
// request for the bedrock service in cfg.Region.
func bedrockSigV4Signer(cfg aws.Config) func(req *http.Request, body []byte) error {
	return func(req *http.Request, body []byte) error {
		creds, err := cfg.Credentials.Retrieve(req.Context())
		if err != nil {
			return fmt.Errorf("retrieve aws credentials: %w", err)
		}
		sum := sha256.Sum256(body)
		return v4.NewSigner().SignHTTP(req.Context(), creds, req, hex.EncodeToString(sum[:]),
			bedrockSigV4Service, cfg.Region, time.Now())
	}
}

func (x *proxy) handleXAIChatCompletions(c fiber.Ctx) error {
	return x.runXAI(c, "/v1/chat/completions")
}

func (x *proxy) handleXAIResponses(c fiber.Ctx) error {
	return x.runXAI(c, "/v1/responses")
}

func (x *proxy) runXAI(c fiber.Ctx, upstreamPath string) error {
	bearer := extractOpenAIBearer(c)

	ac, err := x.backend.Authenticate(c.Context(), bearer)
	if err != nil {
		return respondProviderError(c, providerXAI, http.StatusUnauthorized, codeOpenAIAuth, err.Error())
	}

	if over, lerr := x.backend.OverLimit(c.Context(), ac); lerr != nil {
		return respondProviderError(c, providerXAI, http.StatusInternalServerError, codeOpenAIInternal, "limit check failed")
	} else if over {
		return respondProviderError(c, providerXAI, http.StatusPaymentRequired, codeOpenAIQuota, "credit limit exceeded")
	}

	body, bare, rerr := rewriteXAIModel(append([]byte(nil), c.Body()...))
	if errors.Is(rerr, errXAIUnknownModel) {
		return respondProviderError(c, providerXAI, http.StatusNotFound, "model_not_found", fmt.Sprintf("model %q not available via Bedrock", bare))
	}
	if rerr != nil {
		return respondProviderError(c, providerXAI, http.StatusBadRequest, "invalid_request_error", "invalid request body: "+rerr.Error())
	}

	cfg, cerr := getBedrockAWSConfig(c.Context())
	if cerr != nil {
		log.Printf("llmproxy: bedrock aws config: %v", cerr)
		return respondProviderError(c, providerXAI, http.StatusInternalServerError, codeOpenAIInternal, "bedrock not configured: "+cerr.Error())
	}

	// Secret scrubbing is always on: fail closed if the agent's secrets
	// cannot be resolved rather than forward the prompt unscrubbed.
	secrets, serr := x.backend.LoadSecrets(c.Context(), ac, bearer)
	if serr != nil {
		log.Printf("llmproxy: load agent secrets (agent=%s): %v", ac.AgentID, serr)
		return respondProviderError(c, providerXAI, http.StatusInternalServerError, codeOpenAIInternal, "secret load failed")
	}
	sortSecrets(secrets)

	req := proxyRequest{
		Ctx:         c,
		Backend:     x.backend,
		Provider:    providerXAI,
		UpstreamURL: xaiUpstreamBase() + upstreamPath,
		AgentCtx:    ac,
		Extractor:   newOpenAIExtractor(),
		Body:        body,
		Sign:        bedrockSigV4Signer(cfg),
		UsageModel:  bare,
		Secrets:     secrets,
	}
	if upstreamPath == "/v1/chat/completions" {
		req.StreamTransform = newXAIToolCallCoalescer().Transform
	}
	return handleProxy(req)
}

// --- tool-call coalescing for the chat-completions stream ---
//
// Bedrock streams tool calls the OpenAI way: a first delta carrying id, type
// and function.name, then deltas carrying only function.arguments. xAI's own
// API sends each tool call whole in a single delta, and @ai-sdk/xai's chat
// chunk schema requires id/type/name on every tool_calls entry, so the
// argument-only deltas fail validation and kill the run. The coalescer buffers
// the pieces and emits one complete tool_calls delta ahead of the finish chunk.

type xaiPendingToolCall struct {
	Index     int    `json:"index"`
	ID        string `json:"id"`
	Type      string `json:"type"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type xaiToolCallCoalescer struct {
	pending map[int]*xaiPendingToolCall
	order   []int
}

func newXAIToolCallCoalescer() *xaiToolCallCoalescer {
	return &xaiToolCallCoalescer{pending: map[int]*xaiPendingToolCall{}}
}

// xaiChunkToolCall is the subset of a streamed tool_calls entry we read.
type xaiChunkToolCall struct {
	Index    int     `json:"index"`
	ID       *string `json:"id"`
	Type     *string `json:"type"`
	Function *struct {
		Name      *string `json:"name"`
		Arguments *string `json:"arguments"`
	} `json:"function"`
}

// Transform implements proxyRequest.StreamTransform.
func (x *xaiToolCallCoalescer) Transform(_ string, data []byte) [][]byte {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil
	}
	if bytes.Equal(trimmed, []byte("[DONE]")) {
		return append(x.flush(nil), data)
	}
	var chunk map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &chunk); err != nil {
		return [][]byte{data}
	}
	var choices []map[string]json.RawMessage
	if err := json.Unmarshal(chunk["choices"], &choices); err != nil || len(choices) != 1 {
		return [][]byte{data}
	}
	choice := choices[0]
	var delta map[string]json.RawMessage
	if err := json.Unmarshal(choice["delta"], &delta); err != nil {
		return [][]byte{data}
	}
	finished := choice["finish_reason"] != nil && !bytes.Equal(bytes.TrimSpace(choice["finish_reason"]), []byte("null"))

	var out [][]byte
	if toolsRaw, has := delta["tool_calls"]; has {
		var calls []xaiChunkToolCall
		if err := json.Unmarshal(toolsRaw, &calls); err != nil {
			return [][]byte{data}
		}
		for _, call := range calls {
			x.absorb(call)
		}
		delete(delta, "tool_calls")
		_, hasUsage := chunk["usage"]
		if len(delta) == 0 && !finished && (!hasUsage || bytes.Equal(bytes.TrimSpace(chunk["usage"]), []byte("null"))) {
			return nil
		}
		reDelta, err := json.Marshal(delta)
		if err != nil {
			return [][]byte{data}
		}
		choice["delta"] = reDelta
		reChoices, err := json.Marshal([]map[string]json.RawMessage{choice})
		if err != nil {
			return [][]byte{data}
		}
		chunk["choices"] = reChoices
		if data, err = json.Marshal(chunk); err != nil {
			return [][]byte{data}
		}
	}
	if finished {
		out = x.flush(chunk)
	}
	return append(out, data)
}

func (x *xaiToolCallCoalescer) absorb(call xaiChunkToolCall) {
	p, ok := x.pending[call.Index]
	if !ok {
		p = &xaiPendingToolCall{Index: call.Index, Type: "function"}
		x.pending[call.Index] = p
		x.order = append(x.order, call.Index)
	}
	if call.ID != nil && *call.ID != "" {
		p.ID = *call.ID
	}
	if call.Type != nil && *call.Type != "" {
		p.Type = *call.Type
	}
	if call.Function != nil {
		if call.Function.Name != nil && *call.Function.Name != "" {
			p.Name = *call.Function.Name
		}
		if call.Function.Arguments != nil {
			p.Arguments += *call.Function.Arguments
		}
	}
}

// flush emits the pending tool calls as one complete tool_calls delta, copying
// the envelope fields from meta (the finish chunk) when available.
func (x *xaiToolCallCoalescer) flush(meta map[string]json.RawMessage) [][]byte {
	if len(x.order) == 0 {
		return nil
	}
	calls := make([]map[string]any, 0, len(x.order))
	for _, idx := range x.order {
		p := x.pending[idx]
		calls = append(calls, map[string]any{
			"index": p.Index,
			"id":    p.ID,
			"type":  p.Type,
			"function": map[string]any{
				"name":      p.Name,
				"arguments": p.Arguments,
			},
		})
	}
	x.pending = map[int]*xaiPendingToolCall{}
	x.order = nil

	chunk := map[string]any{
		"object": "chat.completion.chunk",
		"choices": []map[string]any{{
			"index":         0,
			"delta":         map[string]any{"tool_calls": calls},
			"finish_reason": nil,
		}},
	}
	for _, k := range []string{"id", "created", "model", "object", "system_fingerprint", "service_tier"} {
		if v, ok := meta[k]; ok {
			chunk[k] = v
		}
	}
	payload, err := json.Marshal(chunk)
	if err != nil {
		return nil
	}
	return [][]byte{payload}
}
