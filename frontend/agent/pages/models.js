// Canonical IDs accepted by `claude --model`, ANTHROPIC_MODEL, or settings.json.
export const CLAUDE_MODELS = [
	{ value: "claude-fable-5-1", label: "Claude Fable 5.1" },
	{ value: "claude-opus-5-5", label: "Claude Opus 5.5" },
	{ value: "claude-opus-5", label: "Claude Opus 5" },
	{ value: "claude-opus-4-8", label: "Claude Opus 4.8" },
	{ value: "claude-opus-4-7", label: "Claude Opus 4.7" },
	{ value: "claude-sonnet-5-5", label: "Claude Sonnet 5.5" },
	{ value: "claude-sonnet-5", label: "Claude Sonnet 5" },
	{ value: "claude-sonnet-4-6", label: "Claude Sonnet 4.6" },
	{ value: "claude-haiku-5-5", label: "Claude Haiku 5.5" },
	{ value: "claude-haiku-4-5", label: "Claude Haiku 4.5" }
]

// LiteLLM provider/model strings; passed verbatim to the OpenHands CLI as LLM_MODEL.
export const OPENHANDS_MODELS = [
	{ value: "openai/gpt-6.1-sol", label: "GPT-6.1 Sol" },
	{ value: "openai/gpt-6.1-terra", label: "GPT-6.1 Terra" },
	{ value: "openai/gpt-6-luna", label: "GPT-6 Luna" },
	{ value: "openai/gpt-5.6-sol", label: "GPT-5.6 Sol" },
	{ value: "openai/gpt-5.6-luna", label: "GPT-5.6 Luna" },
	{ value: "openai/gpt-5.5", label: "GPT-5.5" },
	{ value: "openai/gpt-5.4", label: "GPT-5.4" },
	{ value: "openai/gpt-5.4-mini", label: "GPT-5.4 mini" }
]

// OpenCode provider/model identifiers; written into opencode.json's provider
// override at run time (see pkg/agentruntime/opencoderun.go::buildOpencodeConfig).
// In Tiga (proxy) mode the provider segment picks the route: /llm-proxy/anthropic,
// /llm-proxy/openai, or /llm-proxy/xai. The bare model name must have a matching
// pricing row in pkg/ai/ai.go and, for Bedrock-backed providers, a Bedrock ID in pkg/llmproxy.
export const OPENCODE_MODELS = [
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
	{ value: "xai/grok-4.6", label: "Grok 4.6" }
]

// Pi (https://pi.dev) takes the same provider/model identifiers as OpenCode and
// uses the same proxy routes; see pkg/agentruntime/pirun.go::buildPiModels.
export const PI_MODELS = OPENCODE_MODELS

export const MODELS_BY_RUNNER = {
	claude: CLAUDE_MODELS,
	openhands: OPENHANDS_MODELS,
	opencode: OPENCODE_MODELS,
	pi: PI_MODELS
}

export const DEFAULT_MODEL_BY_RUNNER = {
	claude: "claude-opus-4-7",
	openhands: "openai/gpt-5.5",
	opencode: "openai/gpt-5.6-terra",
	pi: "openai/gpt-5.6-terra"
}

// The agent programs a user can choose between. The values mirror RunnerOpencode
// and RunnerPi in pkg/agentruntime/harness.go; an agent with no runner stored
// uses the default.
export const DEFAULT_RUNNER = "opencode"
export const AGENT_RUNNERS = [
	{ value: "opencode", label: "OpenCode", hint: "Shows each reply when it is complete" },
	{ value: "pi", label: "Pi", hint: "Shows replies as they are written" }
]

// Returns a runner the UI can offer: the agent's own when it is one of
// AGENT_RUNNERS, otherwise the default.
export function runnerOf (settings) {
	const runner = settings?.runner
	return AGENT_RUNNERS.some(r => r.value === runner) ? runner : DEFAULT_RUNNER
}

export const PROVIDER_LABELS = {
	anthropic: "Anthropic",
	openai: "OpenAI",
	xai: "xAI"
}

// Groups a provider/model list (e.g. OPENCODE_MODELS) into sections keyed by
// the segment before the "/", in first-seen provider order. Used by the Set
// Model modal to render models under provider headings.
export function groupModelsByProvider (models) {
	const order = []
	const byProvider = {}
	for (const m of models) {
		const provider = m.value.split("/")[0]
		if (!byProvider[provider]) {
			byProvider[provider] = []
			order.push(provider)
		}
		byProvider[provider].push(m)
	}
	return order.map(provider => ({
		provider,
		label: PROVIDER_LABELS[provider] || provider,
		rows: byProvider[provider]
	}))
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
		case STATUS.RUNNING: return "bg-green-100 text-green-800"
		case STATUS.STARTING: return "bg-amber-100 text-amber-800"
		case STATUS.DELETING: return "bg-amber-100 text-amber-800"
		case STATUS.ERRORED: return "bg-red-100 text-red-800"
		case STATUS.TERMINATED: return "bg-red-100 text-red-800"
		default: return "bg-gray-100 text-gray-600"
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
