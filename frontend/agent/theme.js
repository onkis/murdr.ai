// Light/dark theme. The choice ("system", "light" or "dark") is kept in
// localStorage; "system" follows the OS setting. The page <head> runs the same
// resolution inline before first paint (see pkg/views/*.pug), so this module
// only has to react to later changes. Dark is the stylesheet default; light is
// html[data-theme="light"] (see frontend/tailwind/core.css).

export const THEME_STORAGE_KEY = "murdr-theme"
export const THEME_PREFERENCES = ["light", "dark", "system"]

const THEME_COLOR = { dark: "#0E0F13", light: "#F5F4F0" }
const LIGHT_QUERY = "(prefers-color-scheme: light)"

export function getThemePreference () {
	try {
		const stored = window.localStorage.getItem(THEME_STORAGE_KEY)
		return THEME_PREFERENCES.includes(stored) ? stored : "system"
	} catch {
		return "system"
	}
}

// resolveTheme turns a preference into the theme to show.
export function resolveTheme (preference, systemPrefersLight) {
	if (preference === "light" || preference === "dark") { return preference }
	return systemPrefersLight ? "light" : "dark"
}

function systemPrefersLight () {
	return !!window.matchMedia?.(LIGHT_QUERY).matches
}

export function applyTheme (preference = getThemePreference()) {
	const theme = resolveTheme(preference, systemPrefersLight())
	const root = document.documentElement
	if (theme === "light") {
		root.setAttribute("data-theme", "light")
	} else {
		root.removeAttribute("data-theme")
	}
	document.querySelectorAll("meta[name='theme-color']").forEach(meta => {
		meta.setAttribute("content", THEME_COLOR[theme])
	})
	return theme
}

export function setThemePreference (preference) {
	if (!THEME_PREFERENCES.includes(preference)) { return }
	try {
		if (preference === "system") {
			window.localStorage.removeItem(THEME_STORAGE_KEY)
		} else {
			window.localStorage.setItem(THEME_STORAGE_KEY, preference)
		}
	} catch {
		// Storage can be unavailable (private mode); the choice then lasts
		// only for this page.
	}
	applyTheme(preference)
}

// watchSystemTheme re-applies the theme when the OS setting changes while the
// preference is "system". It returns a function that stops watching.
export function watchSystemTheme () {
	const query = window.matchMedia?.(LIGHT_QUERY)
	if (!query?.addEventListener) { return () => {} }
	const onChange = () => {
		if (getThemePreference() === "system") { applyTheme("system") }
	}
	query.addEventListener("change", onChange)
	return () => query.removeEventListener("change", onChange)
}
