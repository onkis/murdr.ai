import { describe, expect, it, vi } from "vitest"
import {
	CREDITS_PER_USD,
	creditsToDollars,
	dollarsToCredits,
	formatCreditsCount,
	formatDollarInput,
	formatDollars,
	formatDollarsAbbreviated,
	formatDollarsCompact,
	onDollarKeydown,
	parseDollarInput,
	sanitizeDollarInput
} from "./credits.js"

describe("credits helpers", () => {
	it("converts credits <-> dollars at 1,000 credits per USD without float drift", () => {
		expect(CREDITS_PER_USD).toBe(1000)
		expect(creditsToDollars(0)).toBe(0)
		expect(creditsToDollars(1000)).toBe(1)
		expect(creditsToDollars(1234)).toBe(1.234)
		expect(creditsToDollars(undefined)).toBe(0)

		expect(dollarsToCredits(0)).toBe(0)
		expect(dollarsToCredits(-5)).toBe(0)
		expect(dollarsToCredits(1)).toBe(1000)
		// 0.29 * 1000 is 289.99999999999994 in IEEE-754; rounding must land on 290.
		expect(dollarsToCredits(0.29)).toBe(290)
		expect(dollarsToCredits(12.34)).toBe(12340)
		expect(dollarsToCredits(0.005)).toBe(5)
		expect(dollarsToCredits(NaN)).toBe(0)
	})

	it("formats exact comma-separated credit counts", () => {
		expect(formatCreditsCount(0)).toBe("0")
		expect(formatCreditsCount(42)).toBe("42")
		expect(formatCreditsCount(1234)).toBe("1,234")
		expect(formatCreditsCount(35000)).toBe("35,000")
		expect(formatCreditsCount(null)).toBe("0")
	})

	it("formats dollars to two decimals", () => {
		expect(formatDollars(0)).toBe("$0.00")
		expect(formatDollars(4)).toBe("$0.00")
		expect(formatDollars(50)).toBe("$0.05")
		expect(formatDollars(1234)).toBe("$1.23")
		expect(formatDollars(35000)).toBe("$35.00")
		expect(formatDollars(1250000)).toBe("$1,250.00")
	})

	it("formats compact dollars cleanly for whole, cent, and sub-cent caps", () => {
		expect(formatDollarsCompact(0)).toBe("$0")
		expect(formatDollarsCompact(2000)).toBe("$2")
		expect(formatDollarsCompact(35000)).toBe("$35")
		expect(formatDollarsCompact(2500)).toBe("$2.50")
		expect(formatDollarsCompact(50)).toBe("$0.05")
		expect(formatDollarsCompact(5)).toBe("$0.005")
		expect(formatDollarsCompact(1234)).toBe("$1.234")
	})

	it("abbreviates large dollar totals for stat cards", () => {
		expect(formatDollarsAbbreviated(500)).toBe("$0.50")
		expect(formatDollarsAbbreviated(1250000)).toBe("$1,250.00")
		expect(formatDollarsAbbreviated(125000000)).toBe("$125.00K")
		expect(formatDollarsAbbreviated(1500000000)).toBe("$1.50M")
		expect(formatDollarsAbbreviated(2500000000000)).toBe("$2.50B")
	})

	it("seeds dollar inputs and round-trips arbitrary integer credits losslessly", () => {
		expect(formatDollarInput(0)).toBe("0")
		expect(formatDollarInput(5000)).toBe("5")
		expect(formatDollarInput(12500)).toBe("12.50")
		expect(formatDollarInput(50)).toBe("0.05")
		expect(formatDollarInput(1234)).toBe("1.234")
		expect(formatDollarInput(5)).toBe("0.005")

		for (const credits of [0, 1, 5, 10, 42, 50, 290, 999, 1000, 1234, 12500, 35000, 999999]) {
			expect(parseDollarInput(formatDollarInput(credits))).toBe(credits)
		}
	})

	it("sanitizes and parses typed/pasted dollar strings", () => {
		expect(sanitizeDollarInput("$1,250.50")).toBe("1250.50")
		expect(sanitizeDollarInput("12.")).toBe("12.")
		expect(sanitizeDollarInput(".5")).toBe(".5")
		expect(sanitizeDollarInput("12.3456")).toBe("12.345")
		expect(sanitizeDollarInput("12.3.4")).toBe("12.34")
		expect(sanitizeDollarInput("05")).toBe("5")
		expect(sanitizeDollarInput("0")).toBe("0")
		expect(sanitizeDollarInput("0.")).toBe("0.")
		expect(sanitizeDollarInput("abc")).toBe("")

		expect(parseDollarInput("$1,250.50")).toBe(1250500)
		expect(parseDollarInput("12.")).toBe(12000)
		expect(parseDollarInput(".5")).toBe(500)
		expect(parseDollarInput("")).toBe(0)
		expect(parseDollarInput(".")).toBe(0)
	})

	it("blocks invalid characters on keydown while allowing digits, one decimal point, and shortcuts", () => {
		const fire = (key, value = "", extra = {}) => {
			const preventDefault = vi.fn()
			onDollarKeydown({
				key,
				metaKey: false,
				ctrlKey: false,
				altKey: false,
				target: { value, selectionStart: value.length, selectionEnd: value.length },
				preventDefault,
				...extra
			})
			return preventDefault
		}

		expect(fire("5", "12")).not.toHaveBeenCalled()
		expect(fire(".", "12")).not.toHaveBeenCalled()
		expect(fire(".", "12.3")).toHaveBeenCalled()
		expect(fire(".", "12.3", { target: { value: "12.3", selectionStart: 0, selectionEnd: 4 } })).not.toHaveBeenCalled()
		expect(fire("a", "12")).toHaveBeenCalled()
		expect(fire("-", "12")).toHaveBeenCalled()
		expect(fire("Backspace", "12")).not.toHaveBeenCalled()
		expect(fire("v", "12", { metaKey: true })).not.toHaveBeenCalled()
	})
})
