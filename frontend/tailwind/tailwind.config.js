/** @type {import('tailwindcss').Config} */
const defaultTheme = require("tailwindcss/defaultTheme")

// themeColor maps a palette name to its CSS variable (see core.css), keeping
// Tailwind's opacity modifiers (bg-murdr-violet/40) working.
const themeColor = name => `rgb(var(--murdr-${name}) / <alpha-value>)`

module.exports = {
	content: [
		"./frontend/agent/**/*.{vue,js}",
		"./frontend/tailwind/core.css",
		"./pkg/views/*.pug"
	],
	safelist: [
		"bg-amber-400",
		"bg-emerald-600",
		"bg-yellow-500",
		"bg-purple-500",
		"bg-pink-500",
		"bg-blue-500",
		"bg-teal-500",
		"border-gray-400",
		"sm:my-8",
		"sm:w-full",
		"sm:max-w-lg"
	],
	theme: {
		extend: {
			fontFamily: {
				sans: ["Inter", ...defaultTheme.fontFamily.sans],
				display: ["Sora", "Inter", ...defaultTheme.fontFamily.sans],
				logo: ["Sora", "Inter", ...defaultTheme.fontFamily.sans],
				mono: ["JetBrains Mono", ...defaultTheme.fontFamily.mono]
			},
			colors: {
				// murdr.ai palette (v5). Values live in frontend/tailwind/core.css as
				// CSS variables, so the same class works in dark and light mode.
				murdr: {
					night: themeColor("night"),
					canvas: themeColor("canvas"),
					feather: themeColor("feather"),
					raised: themeColor("raised"),
					active: themeColor("active"),
					border: themeColor("border"),
					"border-strong": themeColor("border-strong"),
					bone: themeColor("bone"),
					muted: themeColor("muted"),
					subtle: themeColor("subtle"),
					violet: themeColor("violet"),
					"violet-bright": themeColor("violet-bright"),
					"violet-hover": themeColor("violet-hover"),
					lavender: themeColor("lavender"),
					"violet-wash": themeColor("violet-wash"),
					"violet-ink": themeColor("violet-ink"),
					teal: themeColor("teal"),
					"teal-wash": themeColor("teal-wash"),
					"teal-ink": themeColor("teal-ink"),
					"amber-wash": themeColor("amber-wash"),
					"amber-ink": themeColor("amber-ink"),
					"danger-wash": themeColor("danger-wash"),
					"danger-ink": themeColor("danger-ink")
				},
				primary: themeColor("violet-bright"),
				"primary-light": themeColor("lavender"),
				"primary-active": themeColor("active"),
				"teal-light": themeColor("teal"),
				"error-light": themeColor("danger-wash"),
				"error-btn": themeColor("danger-ink"),
				warning: themeColor("amber-ink"),
				"moss-green": themeColor("teal"),
				"moss-green-light": themeColor("teal-ink"),
				"dark-blue": themeColor("night"),
				secondary: themeColor("muted"),
				"secondary-light": themeColor("subtle"),
				"dark-gray": themeColor("bone"),
				"light-gray": themeColor("border"),
				"bright-gray": themeColor("canvas"),
				success: themeColor("teal"),
				"toggle-active": "rgb(var(--murdr-violet) / 0.2)"
			}
		}
	},
	plugins: [
		require("@tailwindcss/forms"),
		require("@tailwindcss/typography")
	]
}
