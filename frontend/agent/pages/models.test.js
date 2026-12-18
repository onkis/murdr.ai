import { describe, it, expect } from "vitest"
import {
	AGENT_MODELS,
	DEFAULT_MODEL,
	KEY_PROVIDERS,
	keyProviderOf,
	groupModelsByProvider,
	STATUS,
	statusLabel,
	badgeClass,
	isTransitioning,
	POLL_INTERVAL_MS,
	MESSAGE_POLL_INTERVAL_MS
} from "./models.js"

// Values must match pkg/model/agentconfig.go (OH_AGENT_STATUS_*).
// Any drift here or there will misclassify agents in the UI.
describe("STATUS enum", () => {
	it("matches the Go constants", () => {
		expect(STATUS.NOTFOUND).toBe(0)
		expect(STATUS.STARTING).toBe(1)
		expect(STATUS.RUNNING).toBe(2)
		expect(STATUS.ERRORED).toBe(3)
		expect(STATUS.DELETING).toBe(4)
		expect(STATUS.TERMINATED).toBe(5)
		expect(STATUS.DEACTIVATED).toBe(6)
	})
})

describe("statusLabel", () => {
	it("returns a label for every known status", () => {
		expect(statusLabel(STATUS.NOTFOUND)).toBe("Not Found")
		expect(statusLabel(STATUS.STARTING)).toBe("Starting…")
		expect(statusLabel(STATUS.RUNNING)).toBe("Running")
		expect(statusLabel(STATUS.ERRORED)).toBe("Errored")
		expect(statusLabel(STATUS.DELETING)).toBe("Deleting")
		expect(statusLabel(STATUS.TERMINATED)).toBe("Terminated")
		expect(statusLabel(STATUS.DEACTIVATED)).toBe("Deactivated")
	})

	it("falls back to Unknown for unrecognized values", () => {
		expect(statusLabel(99)).toBe("Unknown")
		expect(statusLabel(undefined)).toBe("Unknown")
		expect(statusLabel(null)).toBe("Unknown")
	})
})

describe("badgeClass", () => {
	it("is teal for RUNNING", () => {
		expect(badgeClass(STATUS.RUNNING)).toBe("bg-murdr-teal-wash text-murdr-teal-ink")
	})

	it("is amber for STARTING and DELETING", () => {
		expect(badgeClass(STATUS.STARTING)).toBe("bg-murdr-amber-wash text-murdr-amber-ink")
		expect(badgeClass(STATUS.DELETING)).toBe("bg-murdr-amber-wash text-murdr-amber-ink")
	})

	it("is danger red for ERRORED and TERMINATED", () => {
		expect(badgeClass(STATUS.ERRORED)).toBe("bg-murdr-danger-wash text-murdr-danger-ink")
		expect(badgeClass(STATUS.TERMINATED)).toBe("bg-murdr-danger-wash text-murdr-danger-ink")
	})

	it("falls back to neutral dark for NOTFOUND, DEACTIVATED, and unknowns", () => {
		expect(badgeClass(STATUS.NOTFOUND)).toBe("bg-murdr-active text-murdr-muted")
		expect(badgeClass(STATUS.DEACTIVATED)).toBe("bg-murdr-active text-murdr-muted")
		expect(badgeClass(999)).toBe("bg-murdr-active text-murdr-muted")
	})
})

describe("isTransitioning", () => {
	it("is true only for STARTING", () => {
		expect(isTransitioning(STATUS.STARTING)).toBe(true)
	})

	it("is false for every other status", () => {
		expect(isTransitioning(STATUS.NOTFOUND)).toBe(false)
		expect(isTransitioning(STATUS.RUNNING)).toBe(false)
		expect(isTransitioning(STATUS.ERRORED)).toBe(false)
		expect(isTransitioning(STATUS.DELETING)).toBe(false)
		expect(isTransitioning(STATUS.TERMINATED)).toBe(false)
		expect(isTransitioning(STATUS.DEACTIVATED)).toBe(false)
		expect(isTransitioning(undefined)).toBe(false)
	})
})

describe("AGENT_MODELS", () => {
	it("has thirty-three { value, label } options: 10 anthropic, 10 openai, 2 xai, 11 openrouter", () => {
		expect(Array.isArray(AGENT_MODELS)).toBe(true)
		expect(AGENT_MODELS).toHaveLength(33)
		const count = prefix => AGENT_MODELS.filter(m => m.value.startsWith(prefix)).length
		expect(count("anthropic/")).toBe(10)
		expect(count("openai/")).toBe(10)
		expect(count("xai/")).toBe(2)
		expect(count("openrouter/")).toBe(11)
		expect(new Set(AGENT_MODELS.map(m => m.value)).size).toBe(33)
		for (const opt of AGENT_MODELS) {
			expect(typeof opt.value).toBe("string")
			expect(opt.value.length).toBeGreaterThan(0)
			expect(typeof opt.label).toBe("string")
			expect(opt.label.length).toBeGreaterThan(0)
		}
	})

	it("uses the provider/model identifier shape", () => {
		// e.g. anthropic/claude-sonnet-4-6, openai/gpt-5.5, xai/grok-4.6
		for (const opt of AGENT_MODELS) {
			expect(opt.value).toMatch(/^(anthropic|openai|xai|openrouter)\/.+/)
		}
	})

	it("gives OpenRouter models their OpenRouter id after the prefix: author/slug", () => {
		for (const opt of AGENT_MODELS.filter(m => m.value.startsWith("openrouter/"))) {
			expect(opt.value).toMatch(/^openrouter\/[a-z0-9-]+\/[a-z0-9.-]+$/)
		}
	})

	it("offers through OpenRouter only models the other providers do not", () => {
		for (const opt of AGENT_MODELS.filter(m => m.value.startsWith("openrouter/"))) {
			expect(opt.value).not.toMatch(/^openrouter\/(openai|anthropic|x-ai)\//)
		}
	})

	it("includes the anthropic, openai, and xai providers", () => {
		const providers = new Set(AGENT_MODELS.map(m => m.value.split("/")[0]))
		expect(providers.has("anthropic")).toBe(true)
		expect(providers.has("openai")).toBe(true)
		expect(providers.has("xai")).toBe(true)
	})

	it("knows whose key every listed model uses", () => {
		for (const opt of AGENT_MODELS) {
			expect(KEY_PROVIDERS.map(p => p.key)).toContain(keyProviderOf(opt.value))
		}
	})

	it("includes Grok 4.6 under the xai provider", () => {
		const grok = AGENT_MODELS.find(m => m.value === "xai/grok-4.6")
		expect(grok).toBeDefined()
		expect(grok.label).toBe("Grok 4.6")
	})

	it("includes the current frontier anthropic models", () => {
		const values = AGENT_MODELS.map(m => m.value)
		expect(values).toContain("anthropic/claude-fable-5-1")
		expect(values).toContain("anthropic/claude-opus-5")
		expect(values).toContain("anthropic/claude-opus-4-8")
		expect(values).toContain("anthropic/claude-sonnet-5")
	})

	it("includes GPT-5.6 Terra", () => {
		const values = AGENT_MODELS.map(m => m.value)
		expect(values).toContain("openai/gpt-5.6-terra")
	})

	it("includes GPT-6 Astra", () => {
		const values = AGENT_MODELS.map(m => m.value)
		expect(values).toContain("openai/gpt-6-astra")
	})

	it("includes Grok 4.7, GPT-6.1 Sol, GPT-6 Luna and the Claude 5.5 family", () => {
		const values = AGENT_MODELS.map(m => m.value)
		expect(values).toContain("xai/grok-4.7")
		expect(values).toContain("openai/gpt-6.1-sol")
		expect(values).toContain("openai/gpt-6.1-terra")
		expect(values).toContain("openai/gpt-6-luna")
		expect(values).toContain("anthropic/claude-opus-5-5")
		expect(values).toContain("anthropic/claude-sonnet-5-5")
		expect(values).toContain("anthropic/claude-haiku-5-5")
	})
})

describe("DEFAULT_MODEL", () => {
	it("is a model the catalogue offers", () => {
		expect(AGENT_MODELS.map(m => m.value)).toContain(DEFAULT_MODEL)
	})

	it("is openai/gpt-5.6-terra", () => {
		expect(DEFAULT_MODEL).toBe("openai/gpt-5.6-terra")
	})
})

describe("poll cadence constants", () => {
	it("are positive integers", () => {
		expect(Number.isInteger(POLL_INTERVAL_MS)).toBe(true)
		expect(POLL_INTERVAL_MS).toBeGreaterThan(0)
		expect(Number.isInteger(MESSAGE_POLL_INTERVAL_MS)).toBe(true)
		expect(MESSAGE_POLL_INTERVAL_MS).toBeGreaterThan(0)
	})

	it("message polling is no faster than status polling", () => {
		// The Messages tab hits a heavier endpoint, so it should not run
		// more often than the status poll.
		expect(MESSAGE_POLL_INTERVAL_MS).toBeGreaterThanOrEqual(POLL_INTERVAL_MS)
	})
})

// The pickers head models by whose key is used. The headings match the key
// rows on the Settings page.
describe("groupModelsByProvider", () => {
	it("heads the models OpenAI, AWS Bedrock, OpenRouter, in that order", () => {
		const groups = groupModelsByProvider(AGENT_MODELS)
		expect(groups.map(g => g.label)).toEqual(["OpenAI", "AWS Bedrock", "OpenRouter"])
		expect(groups.map(g => g.provider)).toEqual(["openai", "bedrock", "openrouter"])
	})

	it("puts Claude and Grok together under AWS Bedrock", () => {
		const bedrock = groupModelsByProvider(AGENT_MODELS).find(g => g.provider === "bedrock")
		const values = bedrock.rows.map(m => m.value)
		expect(values).toContain("anthropic/claude-opus-5-5")
		expect(values).toContain("xai/grok-4.7")
		expect(values.every(v => v.startsWith("anthropic/") || v.startsWith("xai/"))).toBe(true)
		expect(values).toHaveLength(12)
	})

	it("lists every model once and keeps the list order inside a group", () => {
		const groups = groupModelsByProvider(AGENT_MODELS)
		expect(groups.flatMap(g => g.rows)).toHaveLength(AGENT_MODELS.length)
		const openai = groups.find(g => g.provider === "openai").rows
		expect(openai).toEqual(AGENT_MODELS.filter(m => m.value.startsWith("openai/")))
	})

	it("leaves out a provider with no models and one it does not know", () => {
		const groups = groupModelsByProvider([
			{ value: "xai/grok-4.7", label: "Grok 4.7" },
			{ value: "mystery/model", label: "Mystery" }
		])
		expect(groups.map(g => g.label)).toEqual(["AWS Bedrock"])
	})

	it("maps each model prefix to its key provider", () => {
		expect(keyProviderOf("openai/gpt-5.5")).toBe("openai")
		expect(keyProviderOf("anthropic/claude-opus-5")).toBe("bedrock")
		expect(keyProviderOf("xai/grok-4.6")).toBe("bedrock")
		expect(keyProviderOf("openrouter/google/gemini-4-neon")).toBe("openrouter")
		expect(keyProviderOf("mystery/model")).toBe("")
	})
})
