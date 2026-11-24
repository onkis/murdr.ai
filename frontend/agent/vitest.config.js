import { defineConfig } from "vitest/config"
import vue from "@vitejs/plugin-vue"
import path from "path"

export default defineConfig({
	plugins: [vue()],
	resolve: {
		alias: {
			"/static/new_logo.png": path.resolve(__dirname, "../../pkg/static/files/new_logo.png"),
			// Pages import these base components; tests stub them via global
			// component stubs (see __tests__/setup.js), so redirect the page
			// imports to empty shims rather than pulling the real files and
			// their headlessui dependency graph.
			"../components/tg_base/TgButton.vue": path.resolve(__dirname, "__tests__/shims/empty-component.js"),
			"../components/FormInput.vue": path.resolve(__dirname, "__tests__/shims/empty-component.js"),
			"../components/TigaLabsToggle.vue": path.resolve(__dirname, "__tests__/shims/empty-toggle.js")
		}
	},
	test: {
		environment: "happy-dom",
		globals: false,
		setupFiles: ["./__tests__/setup.js"],
		include: ["**/*.test.js"],
		root: __dirname
	}
})
