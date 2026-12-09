import neostandard from "neostandard"
import vue from "eslint-plugin-vue"
import globals from "globals"

export default [
	{
		ignores: [
			"**/node_modules/**",
			"**/build/**",
			"scratch/**",
			"../build/**",
			"../pkg/static/files/dist/**"
		]
	},
	...neostandard({ files: ["**/*.vue"] }),
	...vue.configs["flat/essential"],
	{
		languageOptions: {
			ecmaVersion: "latest",
			sourceType: "module",
			globals: {
				...globals.browser,
				AlertManager: "readonly",
				aw: "readonly"
			}
		}
	},
	{
		rules: {
			"no-prototype-builtins": "off",
			camelcase: "off",
			"@stylistic/padded-blocks": "off",
			"@stylistic/no-tabs": "off",
			"@stylistic/indent": ["error", "tab", { SwitchCase: 1 }],
			"@stylistic/linebreak-style": ["error", "unix"],
			"@stylistic/quotes": ["error", "double"],
			"dot-notation": "error",
			"no-var": "error",
			"@stylistic/no-multiple-empty-lines": ["error", { max: 1 }],
			"@stylistic/no-trailing-spaces": "error",
			"@stylistic/eol-last": "error",
			curly: ["error", "all"]
		}
	}
]
