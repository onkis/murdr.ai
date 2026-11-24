const esbuild = require("esbuild")
const vuePlugin = require("esbuild-plugin-vue3")

esbuild.build({
	entryPoints: ["frontend/agent/main.js"],
	bundle: true,
	sourcemap: true,
	splitting: true,
	format: "esm",
	outdir: "pkg/static/files/dist/agent/",
	publicPath: "/static/dist/agent/",
	plugins: [vuePlugin()],
	define: {
		global: "window"
	},
	loader: {
		".eot": "file",
		".woff": "file",
		".woff2": "file",
		".svg": "file",
		".ttf": "file",
		".png": "file",
		".jpg": "file"
	}
}).catch(() => process.exit(1))
