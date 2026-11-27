import { describe, it, expect } from "vitest"
import {
	CLAUDE_MODELS,
	OPENHANDS_MODELS,
	OPENCODE_MODELS,
	MODELS_BY_RUNNER,
	DEFAULT_MODEL_BY_RUNNER,
	AGENT_RUNNERS,
	DEFAULT_RUNNER,
	runnerOf,
	PROVIDER_LABELS,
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
	it("is green for RUNNING", () => {
		expect(badgeClass(STATUS.RUNNING)).toBe("bg-green-100 text-green-800")
	})

	it("is amber for STARTING and DELETING", () => {
		expect(badgeClass(STATUS.STARTING)).toBe("bg-amber-100 text-amber-800")
		expect(badgeClass(STATUS.DELETING)).toBe("bg-amber-100 text-amber-800")
	})

	it("is red for ERRORED and TERMINATED", () => {
		expect(badgeClass(STATUS.ERRORED)).toBe("bg-red-100 text-red-800")
		expect(badgeClass(STATUS.TERMINATED)).toBe("bg-red-100 text-red-800")
	})

	it("falls back to gray for NOTFOUND, DEACTIVATED, and unknowns", () => {
		expect(badgeClass(STATUS.NOTFOUND)).toBe("bg-gray-100 text-gray-600")
		expect(badgeClass(STATUS.DEACTIVATED)).toBe("bg-gray-100 text-gray-600")
		expect(badgeClass(999)).toBe("bg-gray-100 text-gray-600")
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

describe("CLAUDE_MODELS", () => {
	it("has exactly ten { value, label } options", () => {
		expect(Array.isArray(CLAUDE_MODELS)).toBe(true)
		expect(CLAUDE_MODELS).toHaveLength(10)
		for (const opt of CLAUDE_MODELS) {
			expect(typeof opt.value).toBe("string")
			expect(opt.value.length).toBeGreaterThan(0)
			expect(typeof opt.label).toBe("string")
			expect(opt.label.length).toBeGreaterThan(0)
		}
	})

	it("uses canonical Claude Code CLI model IDs (no provider prefix, dashed version)", () => {
		// e.g. claude-fable-5-1, claude-opus-5, claude-sonnet-4-6
		for (const opt of CLAUDE_MODELS) {
			expect(opt.value).toMatch(/^claude-(fable|opus|sonnet|haiku)-\d+(-\d+)?$/)
		}
	})

	it("includes the current frontier models", () => {
		const values = CLAUDE_MODELS.map(m => m.value)
		expect(values).toContain("claude-fable-5-1")
		expect(values).toContain("claude-opus-5")
		expect(values).toContain("claude-opus-4-8")
		expect(values).toContain("claude-sonnet-5")
	})

	it("includes the Claude 5.5 family", () => {
		const values = CLAUDE_MODELS.map(m => m.value)
		expect(values).toContain("claude-opus-5-5")
		expect(values).toContain("claude-sonnet-5-5")
		expect(values).toContain("claude-haiku-5-5")
	})
})

describe("OPENHANDS_MODELS", () => {
	it("has exactly eight { value, label } options", () => {
		expect(Array.isArray(OPENHANDS_MODELS)).toBe(true)
		expect(OPENHANDS_MODELS).toHaveLength(8)
		for (const opt of OPENHANDS_MODELS) {
			expect(typeof opt.value).toBe("string")
			expect(opt.value.length).toBeGreaterThan(0)
			expect(typeof opt.label).toBe("string")
			expect(opt.label.length).toBeGreaterThan(0)
		}
	})

	it("uses LiteLLM provider/model format and targets gpt-5.x / gpt-6.x variants", () => {
		// e.g. openai/gpt-6.1-sol, openai/gpt-6-luna, openai/gpt-5.5, openai/gpt-5.4-mini
		for (const opt of OPENHANDS_MODELS) {
			expect(opt.value).toMatch(/^[a-z0-9_-]+\/.+/)
			expect(opt.value).toMatch(/^openai\/gpt-(5\.[456]|6(\.1)?)(-(mini|sol|terra|luna))?$/)
		}
	})

	it("includes GPT-6.1 Terra", () => {
		expect(OPENHANDS_MODELS.map(m => m.value)).toContain("openai/gpt-6.1-terra")
	})
})

describe("OPENCODE_MODELS", () => {
	it("has twenty-two { value, label } options spanning anthropic + openai + xai", () => {
		expect(Array.isArray(OPENCODE_MODELS)).toBe(true)
		expect(OPENCODE_MODELS).toHaveLength(22)
		for (const opt of OPENCODE_MODELS) {
			expect(typeof opt.value).toBe("string")
			expect(opt.value.length).toBeGreaterThan(0)
			expect(typeof opt.label).toBe("string")
			expect(opt.label.length).toBeGreaterThan(0)
		}
	})

	it("uses opencode's provider/model identifier shape", () => {
		// e.g. anthropic/claude-sonnet-4-6, openai/gpt-5.5, xai/grok-4.6
		for (const opt of OPENCODE_MODELS) {
			expect(opt.value).toMatch(/^(anthropic|openai|xai)\/.+/)
		}
	})

	it("includes the anthropic, openai, and xai providers", () => {
		const providers = new Set(OPENCODE_MODELS.map(m => m.value.split("/")[0]))
		expect(providers.has("anthropic")).toBe(true)
		expect(providers.has("openai")).toBe(true)
		expect(providers.has("xai")).toBe(true)
	})

	it("labels every provider it lists", () => {
		for (const provider of new Set(OPENCODE_MODELS.map(m => m.value.split("/")[0]))) {
			expect(PROVIDER_LABELS[provider]).toBeTruthy()
		}
	})

	it("includes Grok 4.6 under the xai provider", () => {
		const grok = OPENCODE_MODELS.find(m => m.value === "xai/grok-4.6")
		expect(grok).toBeDefined()
		expect(grok.label).toBe("Grok 4.6")
	})

	it("includes the current frontier anthropic models", () => {
		const values = OPENCODE_MODELS.map(m => m.value)
		expect(values).toContain("anthropic/claude-fable-5-1")
		expect(values).toContain("anthropic/claude-opus-5")
		expect(values).toContain("anthropic/claude-opus-4-8")
		expect(values).toContain("anthropic/claude-sonnet-5")
	})

	it("includes GPT-5.6 Terra for OpenCode", () => {
		const values = OPENCODE_MODELS.map(m => m.value)
		expect(values).toContain("openai/gpt-5.6-terra")
	})

	it("includes GPT-6 Astra for OpenCode", () => {
		const values = OPENCODE_MODELS.map(m => m.value)
		expect(values).toContain("openai/gpt-6-astra")
	})

	it("includes Grok 4.7, GPT-6.1 Sol, GPT-6 Luna and the Claude 5.5 family", () => {
		const values = OPENCODE_MODELS.map(m => m.value)
		expect(values).toContain("xai/grok-4.7")
		expect(values).toContain("openai/gpt-6.1-sol")
		expect(values).toContain("openai/gpt-6.1-terra")
		expect(values).toContain("openai/gpt-6-luna")
		expect(values).toContain("anthropic/claude-opus-5-5")
		expect(values).toContain("anthropic/claude-sonnet-5-5")
		expect(values).toContain("anthropic/claude-haiku-5-5")
	})
})

describe("MODELS_BY_RUNNER", () => {
	it("maps each runner to its model list", () => {
		expect(MODELS_BY_RUNNER.claude).toBe(CLAUDE_MODELS)
		expect(MODELS_BY_RUNNER.openhands).toBe(OPENHANDS_MODELS)
		expect(MODELS_BY_RUNNER.opencode).toBe(OPENCODE_MODELS)
		expect(MODELS_BY_RUNNER.pi).toBe(OPENCODE_MODELS)
	})
})

describe("AGENT_RUNNERS", () => {
	it("offers opencode and pi, each with models and a default model", () => {
		expect(AGENT_RUNNERS.map(r => r.value)).toEqual(["opencode", "pi"])
		for (const r of AGENT_RUNNERS) {
			const values = MODELS_BY_RUNNER[r.value].map(m => m.value)
			expect(values).toContain(DEFAULT_MODEL_BY_RUNNER[r.value])
		}
		expect(AGENT_RUNNERS.map(r => r.value)).toContain(DEFAULT_RUNNER)
	})

	it("reads an agent's runner, falling back to the default", () => {
		expect(runnerOf({ runner: "pi" })).toBe("pi")
		expect(runnerOf({ runner: "opencode" })).toBe("opencode")
		expect(runnerOf({})).toBe("opencode")
		expect(runnerOf(undefined)).toBe("opencode")
		expect(runnerOf({ runner: "claude" })).toBe("opencode")
	})
})

describe("DEFAULT_MODEL_BY_RUNNER", () => {
	it("defaults to a value that exists in the matching runner's list", () => {
		const claudeValues = CLAUDE_MODELS.map(m => m.value)
		const openhandsValues = OPENHANDS_MODELS.map(m => m.value)
		const opencodeValues = OPENCODE_MODELS.map(m => m.value)
		expect(claudeValues).toContain(DEFAULT_MODEL_BY_RUNNER.claude)
		expect(openhandsValues).toContain(DEFAULT_MODEL_BY_RUNNER.openhands)
		expect(opencodeValues).toContain(DEFAULT_MODEL_BY_RUNNER.opencode)
	})

	it("defaults opencode to openai/gpt-5.6-terra", () => {
		expect(DEFAULT_MODEL_BY_RUNNER.opencode).toBe("openai/gpt-5.6-terra")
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
