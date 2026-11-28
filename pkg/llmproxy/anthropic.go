package llmproxy

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	bedrocktypes "github.com/aws/aws-sdk-go-v2/service/bedrockruntime/types"
	"github.com/aws/smithy-go"
	"github.com/gofiber/fiber/v3"
	"github.com/valyala/fasthttp"
)

// The Anthropic-shaped /v1/messages route is served exclusively by Amazon
// Bedrock. Auth follows the same pattern as pkg/s3: in dev (RUN_ENV != "PRODUCTION")
// we load static credentials from AWS_ACCESS_KEY_ID / AWS_SECRET_ACCESS_KEY;
// in stage/prod the SDK picks up the ECS task role via the container metadata
// endpoint. Bedrock model access lives in the same AWS account as the workload,
// so no sts:AssumeRole is needed — the task role just needs bedrock:InvokeModel*.

const bedrockAnthropicVersion = "bedrock-2023-05-31"

// bedrockModelMap pins the Anthropic-shaped model strings clients send to
// Bedrock cross-region inference-profile IDs. Update when new models ship;
// unknown models return 404 not_found_error to the client.
var bedrockModelMap = map[string]string{
	"claude-opus-5-5":   "us.anthropic.claude-opus-5-5",
	"claude-sonnet-5-5": "us.anthropic.claude-sonnet-5-5",
	"claude-haiku-5-5":  "us.anthropic.claude-haiku-5-5",
	"claude-fable-5-1":  "us.anthropic.claude-fable-5-1",
	"claude-opus-5":     "us.anthropic.claude-opus-5",
	"claude-opus-4-8":   "us.anthropic.claude-opus-4-8",
	"claude-opus-4-7":   "us.anthropic.claude-opus-4-7",
	"claude-sonnet-5":   "us.anthropic.claude-sonnet-5",
	"claude-sonnet-4-6": "us.anthropic.claude-sonnet-4-6",
	"claude-haiku-4-5":  "us.anthropic.claude-haiku-4-5-20251001-v1:0",
}

// bedrockUnsupportedTopLevelFields are Anthropic Messages API fields that
// Bedrock's stricter Pydantic schema rejects with "Extra inputs are not
// permitted". Strip them before forwarding. Add new entries here as Anthropic
// ships features ahead of Bedrock — symptom is a 400 with that exact error
// message naming the field.
var bedrockUnsupportedTopLevelFields = []string{
	"context_management",
}

// bedrockUnsupportedToolFields are per-tool fields — keys inside each element
// of the top-level "tools" array — that Bedrock rejects with "Extra inputs are
// not permitted" (e.g. tools.0.custom.eager_input_streaming). The agent harness attaches
// eager_input_streaming as an Anthropic beta hint that Bedrock's Anthropic build
// doesn't accept. Same maintenance rule as bedrockUnsupportedTopLevelFields: add
// entries when a 400 names a tools.N.<field> path.
var bedrockUnsupportedToolFields = []string{
	"eager_input_streaming",
}

// bedrockForwardedBetas is the allowlist of anthropic-beta values the proxy
// copies from the client's header into Bedrock's anthropic_beta body field.
// The SDK path drops HTTP headers, and Bedrock 400s the whole request on a
// beta it doesn't know ("Unexpected value(s) ... for the anthropic-beta
// header"), so the header can't be forwarded verbatim. Every entry here was
// tested against us.anthropic.claude-fable-5-1 on 2026-09-17; add a value only
// after testing it the same way. thinking-binding-controls is what lets
// the harness's thinking.block_binding through for Claude 5.1+ models.
// context-1m-2025-08-07 is accepted but changes the billing tier, so it is
// deliberately left out.
var bedrockForwardedBetas = map[string]bool{
	"interleaved-thinking-2025-05-14":        true,
	"fine-grained-tool-streaming-2025-05-14": true,
	"thinking-binding-controls-2026-08-01":   true,
	"context-management-2025-06-27":          true,
	"mid-conversation-system-2026-04-07":     true,
	"structured-outputs-2025-11-13":          true,
}

// bedrockBetasFromHeader parses a comma-separated anthropic-beta header and
// returns the allowlisted values, in order, without duplicates.
func bedrockBetasFromHeader(header string) []string {
	var out []string
	seen := map[string]bool{}
	for _, part := range strings.Split(header, ",") {
		beta := strings.TrimSpace(part)
		if beta == "" || !bedrockForwardedBetas[beta] || seen[beta] {
			continue
		}
		seen[beta] = true
		out = append(out, beta)
	}
	return out
}

func bedrockRegion() string {
	v := strings.TrimSpace(os.Getenv("LLM_PROXY_BEDROCK_REGION"))
	if v == "" {
		return "us-east-1"
	}
	return v
}

// loadBedrockAWSConfig resolves AWS credentials from the process environment,
// for EnvCredentials. Mirrors pkg/s3/s3.go:getAWSConfig — default chain in
// PRODUCTION (ECS task role on Fargate), static credentials from env in dev.
func loadBedrockAWSConfig(ctx context.Context) (aws.Config, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(bedrockRegion()))
	if err != nil {
		return cfg, fmt.Errorf("load aws config: %w", err)
	}
	if os.Getenv("RUN_ENV") != "PRODUCTION" {
		cfg.Credentials = aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider(
			os.Getenv("AWS_ACCESS_KEY_ID"),
			os.Getenv("AWS_SECRET_ACCESS_KEY"),
			"",
		))
	}
	return cfg, nil
}

// --- usage extractor ---

type anthropicExtractor struct {
	u    Usage
	seen bool
}

func newAnthropicExtractor() *anthropicExtractor { return &anthropicExtractor{} }

type anthMessageStart struct {
	Message struct {
		Model string `json:"model"`
		Usage struct {
			InputTokens              int `json:"input_tokens"`
			OutputTokens             int `json:"output_tokens"`
			CacheReadInputTokens     int `json:"cache_read_input_tokens"`
			CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	} `json:"message"`
}

type anthMessageDelta struct {
	Usage struct {
		OutputTokens int `json:"output_tokens"`
	} `json:"usage"`
}

type anthNonStream struct {
	Model string `json:"model"`
	Usage struct {
		InputTokens              int `json:"input_tokens"`
		OutputTokens             int `json:"output_tokens"`
		CacheReadInputTokens     int `json:"cache_read_input_tokens"`
		CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	} `json:"usage"`
}

func (a *anthropicExtractor) Feed(event string, data []byte) {
	switch event {
	case "message_start":
		var ms anthMessageStart
		if err := json.Unmarshal(data, &ms); err != nil {
			return
		}
		a.u.Model = ms.Message.Model
		a.u.PromptTokens = ms.Message.Usage.InputTokens
		a.u.CompletionTokens = ms.Message.Usage.OutputTokens
		a.u.CacheReadTokens = ms.Message.Usage.CacheReadInputTokens
		a.u.CacheCreateTokens = ms.Message.Usage.CacheCreationInputTokens
		a.seen = true
	case "message_delta":
		var md anthMessageDelta
		if err := json.Unmarshal(data, &md); err != nil {
			return
		}
		if md.Usage.OutputTokens > 0 {
			a.u.CompletionTokens = md.Usage.OutputTokens
			a.seen = true
		}
	}
}

func (a *anthropicExtractor) ParseBody(body []byte) {
	var ns anthNonStream
	if err := json.Unmarshal(body, &ns); err != nil {
		return
	}
	a.u.Model = ns.Model
	a.u.PromptTokens = ns.Usage.InputTokens
	a.u.CompletionTokens = ns.Usage.OutputTokens
	a.u.CacheReadTokens = ns.Usage.CacheReadInputTokens
	a.u.CacheCreateTokens = ns.Usage.CacheCreationInputTokens
	a.seen = true
}

func (a *anthropicExtractor) Result() (Usage, bool) {
	if !a.seen {
		return Usage{}, false
	}
	a.u.TotalTokens = a.u.PromptTokens + a.u.CompletionTokens
	return a.u, true
}

// --- model translation ---

func bedrockModelIDFor(inbound string) (string, bool) {
	if id, ok := bedrockModelMap[inbound]; ok {
		return id, true
	}
	if id, ok := bedrockModelMap[normalizeAnthropicModelForLookup(inbound)]; ok {
		return id, true
	}
	return "", false
}

// normalizeAnthropicModelForLookup strips an optional "anthropic/" prefix and
// a trailing "-YYYYMMDD" date suffix, so e.g. "anthropic/claude-opus-4-7-20251219"
// maps to the same Bedrock ID as "claude-opus-4-7".
func normalizeAnthropicModelForLookup(s string) string {
	s = strings.TrimPrefix(s, "anthropic/")
	if idx := strings.LastIndexByte(s, '-'); idx > 0 {
		suffix := s[idx+1:]
		if len(suffix) == 8 && allDigits(suffix) {
			s = s[:idx]
		}
	}
	return s
}

func allDigits(s string) bool {
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// translateAnthropicBodyForBedrock takes a standard Anthropic Messages API
// request body and produces the body Bedrock's InvokeModel expects: the
// "model" field is removed (Bedrock takes the model in the URL path),
// "anthropic_version" is set to the literal Bedrock-required value, any
// fields Bedrock rejects as "extra inputs" are dropped, and betas (already
// filtered through bedrockBetasFromHeader) are merged into "anthropic_beta".
// Returns the inbound model name so the caller can map to a Bedrock ID and
// normalize the usage-tracking model later.
func translateAnthropicBodyForBedrock(body []byte, betas []string) (translated []byte, inboundModel string, isStream bool, err error) {
	var raw map[string]json.RawMessage
	if err = json.Unmarshal(body, &raw); err != nil {
		return nil, "", false, fmt.Errorf("invalid json: %w", err)
	}
	modelRaw, ok := raw["model"]
	if !ok {
		return nil, "", false, errors.New("missing model")
	}
	if err = json.Unmarshal(modelRaw, &inboundModel); err != nil {
		return nil, "", false, fmt.Errorf("model not a string: %w", err)
	}
	if streamRaw, ok := raw["stream"]; ok {
		var b bool
		if jerr := json.Unmarshal(streamRaw, &b); jerr == nil && b {
			isStream = true
		}
	}
	delete(raw, "model")
	// Streaming is selected by which Bedrock SDK method we call
	// (InvokeModel vs InvokeModelWithResponseStream); the body must not
	// carry "stream".
	delete(raw, "stream")
	for _, f := range bedrockUnsupportedTopLevelFields {
		delete(raw, f)
	}
	stripUnsupportedToolFields(raw)
	mergeBedrockBetas(raw, betas)
	raw["anthropic_version"] = json.RawMessage(`"` + bedrockAnthropicVersion + `"`)
	out, merr := json.Marshal(raw)
	if merr != nil {
		return nil, "", false, fmt.Errorf("re-marshal: %w", merr)
	}
	return out, inboundModel, isStream, nil
}

// mergeBedrockBetas unions betas into raw["anthropic_beta"], keeping the
// body's existing order first and leaving the field absent when the union is
// empty. An existing value that isn't a string array is left untouched so
// Bedrock reports the malformed field instead of the proxy hiding it.
func mergeBedrockBetas(raw map[string]json.RawMessage, betas []string) {
	var existing []string
	if cur, ok := raw["anthropic_beta"]; ok {
		if err := json.Unmarshal(cur, &existing); err != nil {
			return
		}
	}
	seen := make(map[string]bool, len(existing)+len(betas))
	merged := make([]string, 0, len(existing)+len(betas))
	for _, b := range append(existing, betas...) {
		if b == "" || seen[b] {
			continue
		}
		seen[b] = true
		merged = append(merged, b)
	}
	if len(merged) == 0 {
		return
	}
	if enc, err := json.Marshal(merged); err == nil {
		raw["anthropic_beta"] = enc
	}
}

// stripUnsupportedToolFields removes per-tool keys Bedrock rejects (see
// bedrockUnsupportedToolFields) from each element of raw["tools"], in place.
// No-op when there's no tools array, when the array isn't a list of objects,
// or when none of the offending fields are present — leaving the original
// bytes untouched so requests that are already Bedrock-clean aren't perturbed.
func stripUnsupportedToolFields(raw map[string]json.RawMessage) {
	toolsRaw, ok := raw["tools"]
	if !ok || len(bedrockUnsupportedToolFields) == 0 {
		return
	}
	var tools []map[string]json.RawMessage
	if err := json.Unmarshal(toolsRaw, &tools); err != nil {
		return // unexpected shape — let Bedrock validate it
	}
	changed := false
	for _, tool := range tools {
		for _, f := range bedrockUnsupportedToolFields {
			if _, present := tool[f]; present {
				delete(tool, f)
				changed = true
			}
		}
	}
	if !changed {
		return
	}
	if reTools, err := json.Marshal(tools); err == nil {
		raw["tools"] = reTools
	}
}

// --- bedrock invoker ---

// bedrockEventStream is the slim contract runBedrockStreaming consumes. The
// real impl wraps the SDK's typed stream; tests fake it with a pre-built
// channel of payload bytes.
type bedrockEventStream interface {
	Events() <-chan []byte
	Close() error
	Err() error
}

// bedrockInvoker calls Bedrock as the given credentials. Every call names its
// own, because each org brings its own AWS keys.
type bedrockInvoker interface {
	InvokeModel(ctx context.Context, creds aws.CredentialsProvider, modelID string, body []byte) ([]byte, error)
	InvokeModelStream(ctx context.Context, creds aws.CredentialsProvider, modelID string, body []byte) (bedrockEventStream, error)
}

// withBedrockCredentials makes one SDK call sign with creds.
func withBedrockCredentials(creds aws.CredentialsProvider) func(*bedrockruntime.Options) {
	return func(o *bedrockruntime.Options) { o.Credentials = creds }
}

type sdkBedrockInvoker struct {
	cli *bedrockruntime.Client
}

func (s *sdkBedrockInvoker) InvokeModel(ctx context.Context, creds aws.CredentialsProvider, modelID string, body []byte) ([]byte, error) {
	out, err := s.cli.InvokeModel(ctx, &bedrockruntime.InvokeModelInput{
		ModelId:     aws.String(modelID),
		Body:        body,
		ContentType: aws.String("application/json"),
		Accept:      aws.String("application/json"),
	}, withBedrockCredentials(creds))
	if err != nil {
		return nil, err
	}
	return out.Body, nil
}

func (s *sdkBedrockInvoker) InvokeModelStream(ctx context.Context, creds aws.CredentialsProvider, modelID string, body []byte) (bedrockEventStream, error) {
	out, err := s.cli.InvokeModelWithResponseStream(ctx, &bedrockruntime.InvokeModelWithResponseStreamInput{
		ModelId:     aws.String(modelID),
		Body:        body,
		ContentType: aws.String("application/json"),
		Accept:      aws.String("application/json"),
	}, withBedrockCredentials(creds))
	if err != nil {
		return nil, err
	}
	return newSDKEventStreamAdapter(out.GetStream()), nil
}

// sdkEventStreamAdapter pumps the SDK's typed event channel onto a plain []byte
// channel of Anthropic-shaped JSON payloads. ResponseStreamMemberChunk is the
// only event member we forward; other member types (errors) surface via Err().
type sdkEventStreamAdapter struct {
	src  *bedrockruntime.InvokeModelWithResponseStreamEventStream
	out  chan []byte
	once sync.Once
}

func newSDKEventStreamAdapter(src *bedrockruntime.InvokeModelWithResponseStreamEventStream) *sdkEventStreamAdapter {
	return &sdkEventStreamAdapter{src: src}
}

func (a *sdkEventStreamAdapter) Events() <-chan []byte {
	a.once.Do(func() {
		a.out = make(chan []byte, 16)
		go func() {
			defer close(a.out)
			for ev := range a.src.Events() {
				if chunk, ok := ev.(*bedrocktypes.ResponseStreamMemberChunk); ok {
					// The SDK reuses the underlying buffer; copy before handing off.
					payload := append([]byte(nil), chunk.Value.Bytes...)
					a.out <- payload
				}
			}
		}()
	})
	return a.out
}

func (a *sdkEventStreamAdapter) Close() error { return a.src.Close() }
func (a *sdkEventStreamAdapter) Err() error   { return a.src.Err() }

var (
	bedrockOnce        sync.Once
	bedrockInvokerInst bedrockInvoker
	bedrockInitErr     error
)

// bedrockSharedConfig is the aws.Config of the shared Bedrock client: region
// and SDK defaults, with anonymous credentials.
func bedrockSharedConfig(ctx context.Context) (aws.Config, error) {
	cfg, err := awsconfig.LoadDefaultConfig(ctx,
		awsconfig.WithRegion(bedrockRegion()),
		awsconfig.WithCredentialsProvider(aws.AnonymousCredentials{}),
	)
	if err != nil {
		return cfg, fmt.Errorf("load aws config: %w", err)
	}
	return cfg, nil
}

// bedrockInvokerOverride is a test hook — when set, replaces the SDK-backed invoker.
var bedrockInvokerOverride bedrockInvoker

func getBedrockInvoker(ctx context.Context) (bedrockInvoker, error) {
	if bedrockInvokerOverride != nil {
		return bedrockInvokerOverride, nil
	}
	// One client for the process, shared by every org. It holds no usable
	// credentials of its own: each call passes the caller's, and a call that
	// did not would be sent unsigned and refused, never signed with the
	// server's own AWS identity.
	bedrockOnce.Do(func() {
		cfg, err := bedrockSharedConfig(ctx)
		if err != nil {
			bedrockInitErr = err
			return
		}
		bedrockInvokerInst = &sdkBedrockInvoker{cli: bedrockruntime.NewFromConfig(cfg)}
	})
	if bedrockInitErr != nil {
		return nil, bedrockInitErr
	}
	return bedrockInvokerInst, nil
}

// --- handler ---

func (x *proxy) handleAnthropicMessages(c fiber.Ctx) error {
	bearer := extractAnthropicBearer(c)
	ac, err := x.backend.Authenticate(c.Context(), bearer)
	if err != nil {
		return respondProviderError(c, providerAnthropic, http.StatusUnauthorized, codeAnthropicAuth, err.Error())
	}
	if over, lerr := x.backend.OverLimit(c.Context(), ac); lerr != nil {
		return respondProviderError(c, providerAnthropic, http.StatusInternalServerError, codeAnthropicInternal, "limit check failed")
	} else if over {
		return respondProviderError(c, providerAnthropic, http.StatusPaymentRequired, codeAnthropicPermission, "credit limit exceeded")
	}

	creds, ok, cerr := x.providerCredentials(c, providerAnthropic, ac)
	if !ok {
		return cerr
	}
	if creds.AWS == nil {
		return respondCredentialsNotSet(c, providerAnthropic, msgAWSKeysNotSet)
	}

	invoker, err := getBedrockInvoker(c.Context())
	if err != nil {
		log.Printf("llmproxy: bedrock invoker init: %v", err)
		return respondProviderError(c, providerAnthropic, http.StatusInternalServerError, codeAnthropicInternal, "bedrock not configured: "+err.Error())
	}

	body := append([]byte(nil), c.Body()...)
	betas := bedrockBetasFromHeader(c.Get("anthropic-beta"))
	translated, inboundModel, isStream, terr := translateAnthropicBodyForBedrock(body, betas)
	if terr != nil {
		return respondProviderError(c, providerAnthropic, http.StatusBadRequest, "invalid_request_error", "invalid request body: "+terr.Error())
	}
	bedrockID, ok := bedrockModelIDFor(inboundModel)
	if !ok {
		return respondProviderError(c, providerAnthropic, http.StatusNotFound, "not_found_error", fmt.Sprintf("model %q not available via Bedrock", inboundModel))
	}

	// Secret scrubbing is always on: if the agent's secrets cannot be
	// resolved, fail closed rather than forward the prompt unscrubbed.
	secrets, serr := x.backend.LoadSecrets(c.Context(), ac, bearer)
	if serr != nil {
		log.Printf("llmproxy: load agent secrets (agent=%s): %v", ac.AgentID, serr)
		return respondProviderError(c, providerAnthropic, http.StatusInternalServerError, codeAnthropicInternal, "secret load failed")
	}
	sortSecrets(secrets)
	translated = scrubRequest(translated, secrets)

	if isStream {
		return x.runBedrockStreaming(c, invoker, creds.AWS, bedrockID, inboundModel, translated, ac, secrets)
	}
	return x.runBedrockNonStreaming(c, invoker, creds.AWS, bedrockID, inboundModel, translated, ac, secrets)
}

func (x *proxy) runBedrockNonStreaming(c fiber.Ctx, invoker bedrockInvoker, creds aws.CredentialsProvider, bedrockID, inboundModel string, body []byte, ac AgentCtx, secrets []Secret) error {
	out, err := invoker.InvokeModel(c.Context(), creds, bedrockID, body)
	if err != nil {
		status, code, msg := mapBedrockError(err)
		return respondProviderError(c, providerAnthropic, status, code, msg)
	}
	ex := newAnthropicExtractor()
	ex.ParseBody(out)
	if u, ok := ex.Result(); ok {
		u.Model = inboundModel
		x.backend.RecordUsage(c.Context(), ac, u)
	}
	out = restoreAnthropicBody(out, secrets)
	c.Set("Content-Type", "application/json")
	c.Status(http.StatusOK)
	return c.Send(out)
}

func (x *proxy) runBedrockStreaming(c fiber.Ctx, invoker bedrockInvoker, creds aws.CredentialsProvider, bedrockID, inboundModel string, body []byte, ac AgentCtx, secrets []Secret) error {
	stream, err := invoker.InvokeModelStream(c.Context(), creds, bedrockID, body)
	if err != nil {
		status, code, msg := mapBedrockError(err)
		return respondProviderError(c, providerAnthropic, status, code, msg)
	}

	c.Set("Content-Type", "text/event-stream")
	c.Set("Cache-Control", "no-cache")
	c.Set("Connection", "keep-alive")
	c.Status(http.StatusOK)

	// Capture before the goroutine — Fiber recycles c after the handler returns.
	streamCtx := c.Context()
	agentID := ac.AgentID
	restorer := newAnthropicStreamRestorer(secrets)

	c.RequestCtx().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
		defer stream.Close()
		ex := newAnthropicExtractor()
		for chunk := range stream.Events() {
			evType := extractEventType(chunk)
			// Usage is extracted from the original chunk; the client gets the
			// restored payload(s). Note Anthropic streams always name events,
			// so a synthetic delta needs its own event: line too.
			for _, payload := range restorer.Rewrite(evType, chunk) {
				if werr := writeSSEEvent(w, extractEventType(payload), payload); werr != nil {
					return
				}
			}
			ex.Feed(evType, chunk)
		}
		if serr := stream.Err(); serr != nil {
			log.Printf("llmproxy: bedrock stream err: %v", serr)
		}
		if u, ok := ex.Result(); ok {
			u.Model = inboundModel
			x.backend.RecordUsage(streamCtx, ac, u)
		} else {
			log.Printf("llmproxy: bedrock stream ended without usage (agent=%s)", agentID)
		}
	}))
	return nil
}

// extractEventType peeks at the JSON payload to find the "type" field. The
// Anthropic events Bedrock emits all carry it; if parsing fails we still emit
// the data line under an empty event name (clients tolerate this fine).
func extractEventType(payload []byte) string {
	var probe struct {
		Type string `json:"type"`
	}
	_ = json.Unmarshal(payload, &probe)
	return probe.Type
}

// mapBedrockError translates an SDK error to (status, anthropic-shaped code, msg).
func mapBedrockError(err error) (int, string, string) {
	var apiErr smithy.APIError
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "ThrottlingException":
			return http.StatusTooManyRequests, "rate_limit_error", apiErr.ErrorMessage()
		case "ValidationException":
			return http.StatusBadRequest, "invalid_request_error", apiErr.ErrorMessage()
		case "AccessDeniedException":
			return http.StatusForbidden, codeAnthropicPermission, apiErr.ErrorMessage()
		case "ResourceNotFoundException":
			return http.StatusNotFound, "not_found_error", apiErr.ErrorMessage()
		case "ModelNotReadyException", "ServiceUnavailableException":
			return http.StatusServiceUnavailable, codeAnthropicOverload, apiErr.ErrorMessage()
		case "ModelStreamErrorException", "ModelTimeoutException":
			return http.StatusBadGateway, codeAnthropicOverload, apiErr.ErrorMessage()
		}
		return http.StatusBadGateway, codeAnthropicOverload, apiErr.ErrorMessage()
	}
	return http.StatusBadGateway, codeAnthropicOverload, "bedrock upstream error: " + err.Error()
}

// extractAnthropicBearer accepts both x-api-key and Authorization: Bearer.
func extractAnthropicBearer(c fiber.Ctx) string {
	if v := c.Get("x-api-key"); v != "" {
		return v
	}
	if v := c.Get("Authorization"); v != "" {
		if len(v) > 7 && (v[:7] == "Bearer " || v[:7] == "bearer ") {
			return v[7:]
		}
		return v
	}
	return ""
}
