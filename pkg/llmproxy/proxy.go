// Package llmproxy is an HTTP proxy that puts LLM traffic from agent
// sandboxes behind per-caller authentication, spend limits, secret scrubbing,
// and usage accounting. Everything deployment-specific is behind the Backend
// interface (see backend.go); the handlers, provider translation, secret
// scrub/restore, and usage extraction here depend only on Fiber and the AWS
// SDK.
package llmproxy

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/valyala/fasthttp"
)

// upstreamClient is the shared net/http client for outbound provider calls.
// No explicit per-request idle timeout — we rely on:
//  1. Fiber's userContext cancellation when the client disconnects, which
//     propagates through http.Request.Context to close resp.Body.
//  2. net/http's Transport IdleConnTimeout for idle connection cleanup.
//
// If a connected-but-silent upstream becomes a real operational problem,
// wrap resp.Body in a deadline reader; v1 doesn't need it.
var upstreamClient = &http.Client{
	Timeout: 0, // per-request deadlines applied by caller
	Transport: &http.Transport{
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		DisableCompression:    true, // let upstream's chunked stream flow unmodified
	},
}

type proxyRequest struct {
	Ctx         fiber.Ctx
	Backend     Backend
	Provider    provider
	UpstreamURL string
	UpstreamKey string
	AgentCtx    AgentCtx
	Extractor   UsageExtractor
	// Body, when set, replaces the caller's raw body (e.g. after a model rewrite).
	Body []byte
	// Sign, when set, runs after headers are copied and can add auth headers
	// derived from the final request (SigV4 needs the body hash).
	Sign func(req *http.Request, body []byte) error
	// UsageModel, when set, overrides the model name the extractor reports so
	// credits are priced by the client-facing id rather than the upstream one.
	UsageModel string
	// UsageModelPrefix, when set, is put in front of the model name the
	// extractor reports (unless UsageModel replaces it).
	UsageModelPrefix string
	// StreamTransform, when set, rewrites each upstream SSE event before it is
	// sent to the client: it receives the parsed event name and data payload
	// and returns zero or more replacement data payloads. The usage extractor
	// always sees the original event. Nil means byte-for-byte passthrough.
	StreamTransform func(name string, data []byte) [][]byte
	// Secrets are scrubbed from the request body and restored in the
	// response (see secrets.go).
	Secrets []Secret
}

// handleProxy authenticates, checks limits, forwards the request, tees the
// response, and records usage.
func handleProxy(p proxyRequest) error {
	// Build upstream request from the caller's body + headers.
	body := p.Body
	if body == nil {
		body = append([]byte(nil), p.Ctx.Body()...)
	}
	body = scrubRequest(body, p.Secrets)
	body = maybeInjectStreamOptions(p.Provider, p.UpstreamURL, body)

	req, err := http.NewRequestWithContext(p.Ctx.Context(), "POST", p.UpstreamURL, bytes.NewReader(body))
	if err != nil {
		log.Printf("llmproxy: build upstream req: %v", err)
		return respondProviderError(p.Ctx, p.Provider, 500, proxyInternalCode(p.Provider), "proxy error")
	}
	copyIncomingHeaders(p.Ctx, req, p.Provider, p.UpstreamKey)
	if p.Sign != nil {
		if serr := p.Sign(req, body); serr != nil {
			log.Printf("llmproxy: sign upstream req: %v", serr)
			return respondProviderError(p.Ctx, p.Provider, 500, proxyInternalCode(p.Provider), "proxy error")
		}
	}

	resp, err := upstreamClient.Do(req)
	if err != nil {
		log.Printf("llmproxy: upstream %s: %v", p.UpstreamURL, err)
		return respondProviderError(p.Ctx, p.Provider, 502, proxyUpstreamCode(p.Provider), "upstream unavailable")
	}

	// Track whether the streaming path took ownership of resp.Body. If so, the
	// stream writer closes it; otherwise we close here.
	streamOwnsBody := false
	defer func() {
		if !streamOwnsBody {
			resp.Body.Close()
		}
	}()

	forwardResponseHeaders(p.Ctx, resp)

	isStream := strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream")

	if !isStream {
		buf, rerr := io.ReadAll(resp.Body)
		if rerr != nil {
			log.Printf("llmproxy: read non-stream body: %v", rerr)
			return respondProviderError(p.Ctx, p.Provider, 502, proxyUpstreamCode(p.Provider), "truncated response")
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			p.Extractor.ParseBody(buf)
			if u, ok := p.Extractor.Result(); ok {
				p.Backend.RecordUsage(p.Ctx.Context(), p.AgentCtx, p.usage(u))
			}
			buf = restoreOpenAIBody(buf, p.Secrets)
		}
		p.Ctx.Status(resp.StatusCode)
		return p.Ctx.Send(buf)
	}

	// Streaming path: hand the body to the writer goroutine.
	streamOwnsBody = true

	p.Ctx.Status(resp.StatusCode)
	p.Ctx.Response().Header.Set("Cache-Control", "no-cache")
	p.Ctx.Response().Header.Set("Connection", "keep-alive")

	// Capture context before the goroutine: fiber recycles p.Ctx after the
	// handler returns, so Context() must not be called inside the closure.
	streamCtx := p.Ctx.Context()
	restorer := newOpenAIStreamRestorer(p.Secrets)

	p.Ctx.RequestCtx().SetBodyStreamWriter(fasthttp.StreamWriter(func(w *bufio.Writer) {
		defer resp.Body.Close()
		reader := bufio.NewReader(resp.Body)
		sc := bufio.NewScanner(reader)
		sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		sc.Split(splitSSEEvents)

		for sc.Scan() {
			raw := sc.Bytes()
			name, data := parseSSEEvent(raw)
			if p.StreamTransform == nil {
				// Forward the original block byte-for-byte unless a placeholder
				// restore touched it; only then re-serialize (event: line kept
				// when the original had one).
				if events, changed := restorer.Rewrite(name, data); changed {
					for _, ev := range events {
						if werr := writeSSEEvent(w, ev.Name, ev.Data); werr != nil {
							return
						}
					}
				} else {
					if _, werr := w.Write(raw); werr != nil {
						return
					}
					if _, werr := w.Write([]byte("\n\n")); werr != nil {
						return
					}
					if ferr := w.Flush(); ferr != nil {
						return
					}
				}
			} else {
				// Transformed payloads are data-only replacements, so there is
				// no raw block to forward; each still runs through the
				// placeholder restorer before it is written.
				for _, payload := range p.StreamTransform(name, data) {
					events, changed := restorer.Rewrite(name, payload)
					if !changed {
						events = []sseEvent{{Data: payload}}
					}
					for _, ev := range events {
						if werr := writeSSEEvent(w, ev.Name, ev.Data); werr != nil {
							return
						}
					}
				}
			}
			p.Extractor.Feed(name, data)
		}
		if serr := sc.Err(); serr != nil {
			log.Printf("llmproxy: stream scan err: %v", serr)
		}
		if u, ok := p.Extractor.Result(); ok {
			p.Backend.RecordUsage(streamCtx, p.AgentCtx, p.usage(u))
		} else {
			log.Printf("llmproxy: stream ended without usage (agent=%s provider=%d)", p.AgentCtx.AgentID, p.Provider)
		}
	}))
	return nil
}

// usage applies the UsageModel override, if any, to an extracted Usage.
func (p proxyRequest) usage(u Usage) Usage {
	if p.UsageModel != "" {
		u.Model = p.UsageModel
	} else if p.UsageModelPrefix != "" && u.Model != "" {
		u.Model = p.UsageModelPrefix + u.Model
	}
	return u
}

// maybeInjectStreamOptions rewrites an OpenAI-shaped chat-completions request
// body to set stream_options.include_usage=true when streaming is on. Anthropic
// streams always carry usage. The Responses API (/v1/responses) rejects
// stream_options and emits usage via its own response.completed event, so
// inject only on the chat-completions path.
func maybeInjectStreamOptions(p provider, upstreamURL string, body []byte) []byte {
	if p != providerOpenAI && p != providerXAI && p != providerOpenRouter {
		return body
	}
	if !strings.HasSuffix(upstreamURL, "/chat/completions") {
		return body
	}
	if !bytes.Contains(body, []byte(`"stream":true`)) && !bytes.Contains(body, []byte(`"stream": true`)) {
		return body
	}
	if bytes.Contains(body, []byte(`"stream_options"`)) {
		return body
	}
	idx := bytes.LastIndex(body, []byte{'}'})
	if idx < 0 {
		return body
	}
	injected := append([]byte(nil), body[:idx]...)
	if idx > 0 && !bytes.HasSuffix(bytes.TrimSpace(body[:idx]), []byte{'{'}) {
		injected = append(injected, ',')
	}
	injected = append(injected, []byte(`"stream_options":{"include_usage":true}`)...)
	injected = append(injected, body[idx:]...)
	return injected
}

func copyIncomingHeaders(c fiber.Ctx, req *http.Request, p provider, upstreamKey string) {
	if p == providerXAI {
		// The xai path is SigV4-signed, and every header on the request goes
		// into the signature. Intermediaries in front of the proxy add
		// x-forwarded-for / x-real-ip, and AWS's front door appends the
		// connecting IP to x-forwarded-for after we sign, so forwarding the
		// caller's headers guarantees a mismatch. Send a fixed minimal set.
		ct := c.Get("Content-Type")
		if ct == "" {
			ct = "application/json"
		}
		req.Header.Set("Content-Type", ct)
		req.Header.Set("Accept", "application/json")
		return
	}
	hopByHop := map[string]bool{
		"connection": true, "keep-alive": true, "proxy-authenticate": true,
		"proxy-authorization": true, "te": true, "trailers": true,
		"transfer-encoding": true, "upgrade": true,
		"host": true, "content-length": true,
	}
	c.Request().Header.VisitAll(func(k, v []byte) {
		kl := strings.ToLower(string(k))
		if hopByHop[kl] || kl == "authorization" || kl == "x-api-key" {
			return
		}
		req.Header.Add(string(k), string(v))
	})
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if p == providerOpenAI || p == providerOpenRouter {
		req.Header.Set("Authorization", "Bearer "+upstreamKey)
	}
}

func forwardResponseHeaders(c fiber.Ctx, resp *http.Response) {
	skip := map[string]bool{
		"connection": true, "keep-alive": true, "transfer-encoding": true,
		"content-length": true,
		"set-cookie":     true, "server": true, "via": true, "cf-ray": true,
	}
	for k, vs := range resp.Header {
		if skip[strings.ToLower(k)] {
			continue
		}
		for _, v := range vs {
			c.Response().Header.Add(k, v)
		}
	}
}

func proxyInternalCode(p provider) string {
	if p == providerAnthropic {
		return codeAnthropicInternal
	}
	return codeOpenAIInternal
}

func proxyUpstreamCode(p provider) string {
	if p == providerAnthropic {
		return codeAnthropicOverload
	}
	return codeOpenAIUpstream
}

// EnvCredentials reads provider keys from the process environment: the OpenAI
// key from LLM_PROXY_OPENAI_KEY, then OPENAI_API_KEY, the OpenRouter key from
// LLM_PROXY_OPENROUTER_KEY, then OPENROUTER_API_KEY, and AWS credentials as
// loadBedrockAWSConfig resolves them. It is for backends with one set of keys
// for every caller (staticbackend, the llmproxy CLI). The tiga-bot server
// does not use it: each org enters its own keys.
func EnvCredentials(ctx context.Context) (Credentials, error) {
	cfg, err := loadBedrockAWSConfig(ctx)
	if err != nil {
		return Credentials{}, err
	}
	key := os.Getenv("LLM_PROXY_OPENAI_KEY")
	if key == "" {
		key = os.Getenv("OPENAI_API_KEY")
	}
	openRouterKey := os.Getenv("LLM_PROXY_OPENROUTER_KEY")
	if openRouterKey == "" {
		openRouterKey = os.Getenv("OPENROUTER_API_KEY")
	}
	return Credentials{OpenAIKey: key, OpenRouterKey: openRouterKey, AWS: cfg.Credentials}, nil
}

const (
	msgOpenAIKeyNotSet     = "OpenAI API key is not set. A team admin can add it in Settings."
	msgOpenRouterKeyNotSet = "OpenRouter API key is not set. A team admin can add it in Settings."
	msgAWSKeysNotSet       = "AWS credentials for Bedrock are not set. A team admin can add them in Settings."
)

// providerCredentials loads the caller's upstream keys. On failure it writes
// the 500 and returns ok=false.
func (x *proxy) providerCredentials(c fiber.Ctx, p provider, ac AgentCtx) (creds Credentials, ok bool, err error) {
	creds, cerr := x.backend.ProviderCredentials(c.Context(), ac)
	if cerr != nil {
		log.Printf("llmproxy: load provider credentials (org=%s): %v", ac.OrgID, cerr)
		return Credentials{}, false, respondProviderError(c, p, http.StatusInternalServerError, proxyInternalCode(p), "provider credentials could not be loaded")
	}
	return creds, true, nil
}

// respondCredentialsNotSet answers a caller that has no key for p. It is a
// 403, not a 5xx, so clients do not retry it as a server fault.
func respondCredentialsNotSet(c fiber.Ctx, p provider, msg string) error {
	code := codeOpenAIPermDenied
	if p == providerAnthropic {
		code = codeAnthropicPermission
	}
	return respondProviderError(c, p, http.StatusForbidden, code, msg)
}

// proxy binds the route handlers to a Backend.
type proxy struct {
	backend Backend
}

// Register mounts proxy routes on app, served against b. Call once during
// server startup.
func Register(app *fiber.App, b Backend) {
	x := &proxy{backend: b}

	anth := app.Group("/llm-proxy/anthropic")
	anth.Post("/v1/messages", x.handleAnthropicMessages)

	oai := app.Group("/llm-proxy/openai")
	oai.Post("/v1/chat/completions", x.handleOpenAIChatCompletions)
	oai.Post("/v1/responses", x.handleOpenAIResponses)
	oai.Post("/responses", x.handleOpenAIResponses)

	// Grok via Bedrock's OpenAI-compatible endpoint; same paths @ai-sdk/xai uses.
	xai := app.Group("/llm-proxy/xai")
	xai.Post("/v1/chat/completions", x.handleXAIChatCompletions)
	xai.Post("/v1/responses", x.handleXAIResponses)
	xai.Post("/responses", x.handleXAIResponses)

	// Any model on OpenRouter, with the org's OpenRouter key.
	or := app.Group("/llm-proxy/openrouter")
	or.Post("/v1/chat/completions", x.handleOpenRouterChatCompletions)
	or.Post("/v1/responses", x.handleOpenRouterResponses)
	or.Post("/responses", x.handleOpenRouterResponses)
	or.Get("/v1/models/user", handleOpenRouterModelsUser)
}
