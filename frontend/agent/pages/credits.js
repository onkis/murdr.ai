// Shared USD <-> credit conversion, display formatting, and decimal dollar
// input helpers. Must mirror creditsPerUSD in pkg/ai/ai.go: 1 USD = 1,000
// credits (1 credit = $0.001).
export const CREDITS_PER_USD = 1000

const INT_FORMAT = new Intl.NumberFormat("en-US")
const USD_WHOLE_FORMAT = new Intl.NumberFormat("en-US", {
	style: "currency",
	currency: "USD",
	minimumFractionDigits: 0,
	maximumFractionDigits: 0
})
const USD_FORMAT = new Intl.NumberFormat("en-US", {
	style: "currency",
	currency: "USD",
	minimumFractionDigits: 2,
	maximumFractionDigits: 2
})
const USD_MILLI_FORMAT = new Intl.NumberFormat("en-US", {
	style: "currency",
	currency: "USD",
	minimumFractionDigits: 3,
	maximumFractionDigits: 3
})

// creditsToDollars converts integer credits into a USD number.
export function creditsToDollars (credits) {
	const n = Number(credits)
	if (!Number.isFinite(n)) { return 0 }
	return n / CREDITS_PER_USD
}

// dollarsToCredits converts a USD number into non-negative integer credits,
// rounding to the nearest credit so JS float artifacts (e.g. 0.29 * 1000) do
// not truncate off by one.
export function dollarsToCredits (dollars) {
	const n = Number(dollars)
	if (!Number.isFinite(n) || n <= 0) { return 0 }
	return Math.min(Math.round(n * CREDITS_PER_USD), Number.MAX_SAFE_INTEGER)
}

// formatCreditsCount renders an exact comma-separated integer credit count so
// full 1-credit ($0.001) resolution is preserved alongside dollar values.
export function formatCreditsCount (credits) {
	const n = Number(credits)
	return INT_FORMAT.format(Number.isFinite(n) ? Math.round(n) : 0)
}

// formatDollars renders credits as standard two-decimal USD (e.g. "$1.23").
export function formatDollars (credits) {
	return USD_FORMAT.format(creditsToDollars(credits))
}

// formatDollarsCompact renders limits/caps concisely: "$35" for whole dollars,
// "$2.50" for cent amounts, and "$0.005" when sub-cent credits are non-zero.
export function formatDollarsCompact (credits) {
	const n = Number(credits)
	const c = Number.isFinite(n) ? Math.round(n) : 0
	if (c % CREDITS_PER_USD === 0) {
		return USD_WHOLE_FORMAT.format(c / CREDITS_PER_USD)
	}
	if (c % 10 === 0) {
		return USD_FORMAT.format(c / CREDITS_PER_USD)
	}
	return USD_MILLI_FORMAT.format(c / CREDITS_PER_USD)
}

// formatDollarsAbbreviated formats large stat-card dollar totals compactly
// while keeping everyday amounts ($0.00 through $99,999.99) exact to the cent.
export function formatDollarsAbbreviated (credits) {
	const dollars = creditsToDollars(credits)
	const abs = Math.abs(dollars)
	const sign = dollars < 0 ? "-" : ""
	if (abs >= 1e9) {
		return `${sign}$${(abs / 1e9).toFixed(2)}B`
	}
	if (abs >= 1e6) {
		return `${sign}$${(abs / 1e6).toFixed(2)}M`
	}
	if (abs >= 1e5) {
		return `${sign}$${(abs / 1e3).toFixed(2)}K`
	}
	return USD_FORMAT.format(dollars)
}

// formatDollarInput seeds a dollar text input from stored integer credits
// without losing precision: whole dollars omit ".00", cent values use two
// decimals, and sub-cent credit counts keep three decimals so existing caps
// round-trip losslessly.
export function formatDollarInput (credits) {
	const n = Number(credits)
	const c = Number.isFinite(n) && n > 0 ? Math.round(n) : 0
	if (c === 0) { return "0" }
	if (c % CREDITS_PER_USD === 0) {
		return String(c / CREDITS_PER_USD)
	}
	if (c % 10 === 0) {
		return (c / CREDITS_PER_USD).toFixed(2)
	}
	return (c / CREDITS_PER_USD).toFixed(3)
}

// sanitizeDollarInput strips currency symbols, commas, and non-numeric text
// while allowing a single decimal point and up to three fractional digits
// (1 credit = $0.001). Keeps in-progress strings like "12." intact while typing.
export function sanitizeDollarInput (raw) {
	const cleaned = String(raw ?? "").replace(/[^0-9.]/g, "")
	if (cleaned === "") { return "" }

	const dotIndex = cleaned.indexOf(".")
	if (dotIndex === -1) {
		return cleaned.replace(/^0+(?=\d)/, "")
	}

	const intPart = cleaned.slice(0, dotIndex).replace(/^0+(?=\d)/, "")
	const fracPart = cleaned.slice(dotIndex + 1).replace(/\./g, "").slice(0, 3)
	return `${intPart}.${fracPart}`
}

// parseDollarInput converts a dollar input string into integer credits.
export function parseDollarInput (raw) {
	const cleaned = sanitizeDollarInput(raw)
	if (cleaned === "" || cleaned === ".") { return 0 }
	return dollarsToCredits(parseFloat(cleaned))
}

// onDollarKeydown prevents invalid characters from flashing in a dollar input
// before the input event sanitizes them (paste is still handled by
// sanitizeDollarInput).
export function onDollarKeydown (event) {
	if (event.key.length > 1 || event.metaKey || event.ctrlKey || event.altKey) {
		return
	}
	if (/[0-9]/.test(event.key)) {
		return
	}
	if (event.key === ".") {
		const el = event.target
		const value = String(el?.value ?? "")
		const start = el?.selectionStart ?? value.length
		const end = el?.selectionEnd ?? value.length
		const withoutSelection = value.slice(0, start) + value.slice(end)
		if (!withoutSelection.includes(".")) {
			return
		}
	}
	event.preventDefault()
}
