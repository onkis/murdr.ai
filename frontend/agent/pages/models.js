// The models an agent can run on, as provider/model identifiers. pi takes the
// identifier as it is (pkg/agentruntime/pirun.go). In murdr.ai (proxy) mode the
// provider segment picks the route: /llm-proxy/anthropic, /llm-proxy/openai,
// /llm-proxy/xai or /llm-proxy/openrouter.
//
// anthropic/, openai/ and xai/ models: the bare model name must have a pricing
// row in pkg/ai/ai.go and, for the two Bedrock-backed providers, a Bedrock ID
// in pkg/llmproxy.
//
// openrouter/ models: everything after the prefix is OpenRouter's own id
// ("author/slug", see https://openrouter.ai/models) and is sent to OpenRouter
// unchanged. They need no pricing row: OpenRouter reports the cost of each
// request. List here only models the other providers do not offer.
export const AGENT_MODELS = [
	{ value: "anthropic/claude-fable-5-1", label: "Claude Fable 5.1" },
	{ value: "anthropic/claude-opus-5-5", label: "Claude Opus 5.5" },
	{ value: "anthropic/claude-opus-5", label: "Claude Opus 5" },
	{ value: "anthropic/claude-opus-4-8", label: "Claude Opus 4.8" },
	{ value: "anthropic/claude-opus-4-7", label: "Claude Opus 4.7" },
	{ value: "anthropic/claude-sonnet-5-5", label: "Claude Sonnet 5.5" },
	{ value: "anthropic/claude-sonnet-5", label: "Claude Sonnet 5" },
	{ value: "anthropic/claude-sonnet-4-6", label: "Claude Sonnet 4.6" },
	{ value: "anthropic/claude-haiku-5-5", label: "Claude Haiku 5.5" },
	{ value: "anthropic/claude-haiku-4-5", label: "Claude Haiku 4.5" },
	{ value: "openai/gpt-6.1-sol", label: "GPT-6.1 Sol" },
	{ value: "openai/gpt-6.1-terra", label: "GPT-6.1 Terra" },
	{ value: "openai/gpt-6-astra", label: "GPT-6 Astra" },
	{ value: "openai/gpt-6-luna", label: "GPT-6 Luna" },
	{ value: "openai/gpt-5.6-sol", label: "GPT-5.6 Sol" },
	{ value: "openai/gpt-5.6-terra", label: "GPT-5.6 Terra" },
	{ value: "openai/gpt-5.6-luna", label: "GPT-5.6 Luna" },
	{ value: "openai/gpt-5.5", label: "GPT-5.5" },
	{ value: "openai/gpt-5.4", label: "GPT-5.4" },
	{ value: "openai/gpt-5.4-mini", label: "GPT-5.4 mini" },
	{ value: "xai/grok-4.7", label: "Grok 4.7" },
	{ value: "xai/grok-4.6", label: "Grok 4.6" },
	{ value: "openrouter/google/gemini-4-neon", label: "Gemini 4 Neon" },
	{ value: "openrouter/google/gemini-4-carbon", label: "Gemini 4 Carbon" },
	{ value: "openrouter/google/gemini-4-hydrogen", label: "Gemini 4 Hydrogen" },
	{ value: "openrouter/google/gemini-3.8-flash", label: "Gemini 3.8 Flash" },
	{ value: "openrouter/deepseek/deepseek-v4-pro", label: "DeepSeek V4 Pro" },
	{ value: "openrouter/deepseek/deepseek-v4.1-flash", label: "DeepSeek V4.1 Flash" },
	{ value: "openrouter/deepseek/deepseek-v4.1-flash-1214", label: "DeepSeek V4.1 Flash 1214" },
	{ value: "openrouter/qwen/qwen4-max", label: "Qwen4 Max" },
	{ value: "openrouter/moonshotai/kimi-k3.1-pro", label: "Kimi K3.1 Pro" },
	{ value: "openrouter/z-ai/glm-5.3", label: "GLM 5.3" },
	{ value: "openrouter/mistralai/mistral-large-4-0", label: "Mistral Large 4" }
]

export const DEFAULT_MODEL = "openai/gpt-5.6-terra"

// KEY_PROVIDERS are the providers a model can run through, named for whose
// key pays for it, in the order the pickers show them. They are the key rows
// on the Settings page ("Provider keys"). prefixes are the model id
// segments before the first "/" that use that key: Claude (anthropic) and
// Grok (xai) both run on AWS Bedrock with the team's AWS keys.
export const KEY_PROVIDERS = [
	{ key: "openai", label: "OpenAI", prefixes: ["openai"] },
	{ key: "bedrock", label: "AWS Bedrock", prefixes: ["anthropic", "xai"] },
	{ key: "openrouter", label: "OpenRouter", prefixes: ["openrouter"] }
]

// keyProviderOf returns the KEY_PROVIDERS key for a provider/model id, or ""
// for an id with an unknown prefix.
export function keyProviderOf (modelValue) {
	const prefix = String(modelValue).split("/")[0]
	const provider = KEY_PROVIDERS.find(p => p.prefixes.includes(prefix))
	return provider ? provider.key : ""
}

// Groups a provider/model list (e.g. AGENT_MODELS) into one section per key
// provider, in KEY_PROVIDERS order, for the model pickers to render under
// provider headings. A provider with no models in the list has no section.
export function groupModelsByProvider (models) {
	return KEY_PROVIDERS
		.map(p => ({
			provider: p.key,
			label: p.label,
			rows: models.filter(m => keyProviderOf(m.value) === p.key)
		}))
		.filter(group => group.rows.length > 0)
}

// Mirrors the Go status enum in pkg/model/agentconfig.go (OH_AGENT_STATUS_*).
// NOTFOUND (0) means "row exists, no live sandbox"; DELETING / TERMINATED /
// DEACTIVATED mirror the sandbox's teardown and termination states, and ERRORED
// is reserved for a hard sandbox failure.
export const STATUS = {
	NOTFOUND: 0,
	STARTING: 1,
	RUNNING: 2,
	ERRORED: 3,
	DELETING: 4,
	TERMINATED: 5,
	DEACTIVATED: 6
}

// Shared by list + detail pages so the badge renders identically.
export function statusLabel (s) {
	switch (s) {
		case STATUS.NOTFOUND: return "Not Found"
		case STATUS.STARTING: return "Starting…"
		case STATUS.RUNNING: return "Running"
		case STATUS.ERRORED: return "Errored"
		case STATUS.DELETING: return "Deleting"
		case STATUS.TERMINATED: return "Terminated"
		case STATUS.DEACTIVATED: return "Deactivated"
		default: return "Unknown"
	}
}

export function badgeClass (s) {
	switch (s) {
		case STATUS.RUNNING: return "bg-murdr-teal-wash text-murdr-teal-ink"
		case STATUS.STARTING: return "bg-murdr-amber-wash text-murdr-amber-ink"
		case STATUS.DELETING: return "bg-murdr-amber-wash text-murdr-amber-ink"
		case STATUS.ERRORED: return "bg-murdr-danger-wash text-murdr-danger-ink"
		case STATUS.TERMINATED: return "bg-murdr-danger-wash text-murdr-danger-ink"
		default: return "bg-murdr-active text-murdr-muted"
	}
}

export function isTransitioning (s) {
	return s === STATUS.STARTING
}

// Poll cadence while an agent is STARTING. Responsive without hammering
// the API for users with the tab left open.
export const POLL_INTERVAL_MS = 2000

// Poll cadence for the Messages tab on AgentPage. Slightly slower
// than status polling because each request hits the DB for messages.
export const MESSAGE_POLL_INTERVAL_MS = 3000
