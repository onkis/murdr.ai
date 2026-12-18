import { afterEach, describe, expect, it } from "vitest"
import { applyTheme, getThemePreference, resolveTheme, setThemePreference, THEME_STORAGE_KEY } from "./theme.js"

describe("theme", () => {
	afterEach(() => {
		window.localStorage.clear()
		document.documentElement.removeAttribute("data-theme")
	})

	it("resolves an explicit choice regardless of the system setting", () => {
		expect(resolveTheme("light", false)).toBe("light")
		expect(resolveTheme("dark", true)).toBe("dark")
	})

	it("follows the system setting for 'system'", () => {
		expect(resolveTheme("system", true)).toBe("light")
		expect(resolveTheme("system", false)).toBe("dark")
	})

	it("defaults to 'system' when nothing valid is stored", () => {
		expect(getThemePreference()).toBe("system")
		window.localStorage.setItem(THEME_STORAGE_KEY, "sepia")
		expect(getThemePreference()).toBe("system")
	})

	it("stores the choice and sets data-theme on <html>", () => {
		setThemePreference("light")
		expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBe("light")
		expect(document.documentElement.getAttribute("data-theme")).toBe("light")

		setThemePreference("dark")
		expect(document.documentElement.hasAttribute("data-theme")).toBe(false)

		setThemePreference("system")
		expect(window.localStorage.getItem(THEME_STORAGE_KEY)).toBeNull()
	})

	it("updates the theme-color meta tag", () => {
		const meta = document.createElement("meta")
		meta.setAttribute("name", "theme-color")
		document.head.appendChild(meta)
		applyTheme("light")
		expect(meta.getAttribute("content")).toBe("#F5F4F0")
		applyTheme("dark")
		expect(meta.getAttribute("content")).toBe("#0E0F13")
		meta.remove()
	})
})
