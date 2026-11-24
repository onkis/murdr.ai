/** @type {import('tailwindcss').Config} */
const defaultTheme = require("tailwindcss/defaultTheme")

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
				sans: ["Inter var", ...defaultTheme.fontFamily.sans],
				logo: ["Genos", ...defaultTheme.fontFamily.sans]
			},
			colors: {
				primary: "#3056D3",
				"violet-50": "#F4F7FF",
				"primary-light": "#7082FF",
				"primary-active": "#F4F7FF",
				"teal-light": "#00CFFE",
				"error-light": "#FDE8E8",
				"error-btn": "#F87171",
				warning: "#FBBF24",
				"moss-green": "#13C296",
				"moss-green-light": "#009068",
				"dark-blue": "#263238",
				secondary: "#607884",
				"secondary-light": "#8E9BAF",
				"dark-gray": "rgba(38, 50, 56, 1)",
				"light-gray": "#CFD8DC",
				"bright-gray": "#F8FAFC",
				"toggle-active": "rgba(41, 114, 210, 0.15)",

				success: "rgba(0, 144, 104, 1)"
			}
		}
	},
	plugins: [
		require("@tailwindcss/forms"),
		require("@tailwindcss/typography")
	]
}
