<template lang="pug">
.flex.flex-col.gap-y-3
	FormInput(
		name="agentName"
		v-model="form.name"
		label="Name"
		placeholder="My Coding Agent"
	)

	.flex.flex-col.gap-y-1
		label.text-sm.font-medium.text-gray-700(for="modelProvider") Model Provider
		select.w-full.rounded-lg.border.border-gray-300.py-2.px-4.text-gray-800(
			id="modelProvider"
			v-model="form.modelProvider"
		)
			option(value="tiga") Tiga
			option(value="api_key") API Key

	.flex.flex-col.gap-y-1
		label.text-sm.font-medium.text-gray-700(for="model") Model
		select.w-full.rounded-lg.border.border-gray-300.py-2.px-4.text-gray-800(
			id="model"
			v-model="form.model"
		)
			option(
				v-for="opt in availableModels"
				:key="opt.value"
				:value="opt.value"
			) {{ opt.label }}

	template(v-if="form.modelProvider === 'api_key'")
		FormInput(
			name="apiKey"
			v-model="form.apiKey"
			label="API Key"
			:placeholder="apiKeyPlaceholder"
			input-type="password"
			@input="apiKeyTouched = true"
		)
		FormInput(
			name="baseUrl"
			v-model="form.baseUrl"
			label="Base URL (optional)"
			placeholder="Leave blank for the default, e.g. https://api.openai.com/v1"
		)
</template>

<script>
import FormInput from "../components/FormInput.vue"
import { OPENCODE_MODELS, DEFAULT_MODEL_BY_RUNNER } from "./models.js"

// Agents are opencode-only; the runner is fixed.
const RUNNER = "opencode"

export default {
	components: { FormInput },
	props: {
		mode: {
			type: String,
			default: "create",
			validator: (v) => ["create", "edit"].includes(v)
		},
		initial: {
			type: Object,
			default: null
		}
	},
	data () {
		const init = this.initial || {}
		const apiKey = init.apiKey || ""
		const baseUrl = init.baseUrl || ""
		// Keep the existing model only if it's a valid opencode model;
		// otherwise fall back to the opencode default.
		const model = OPENCODE_MODELS.find(m => m.value === init.model)
			? init.model
			: DEFAULT_MODEL_BY_RUNNER[RUNNER]
		return {
			form: {
				name: init.name || "",
				model,
				modelProvider: init.modelProvider || "tiga",
				// Edit modal never receives the existing key — see EditAgentModal
				// for why. Create modal starts blank.
				apiKey,
				baseUrl
			},
			apiKeyTouched: false
		}
	},
	computed: {
		availableModels () {
			return OPENCODE_MODELS
		},
		apiKeyPlaceholder () {
			return this.mode === "edit" ? "Leave blank to keep existing key" : "sk-..."
		}
	},
	methods: {
		// Returns a settings payload sized for the chosen model provider, plus
		// metadata the parent needs to decide on update semantics.
		getPayload () {
			const provider = this.form.modelProvider
			const settings = {
				runner: RUNNER,
				model: this.form.model
			}
			if (provider === "api_key") {
				if (this.apiKeyTouched && this.form.apiKey) {
					settings.api_key = this.form.apiKey
				}
				if (this.form.baseUrl) {
					settings.base_url = this.form.baseUrl
				}
			}
			return {
				name: this.form.name,
				modelProvider: provider,
				apiKeyTouched: this.apiKeyTouched,
				settings
			}
		},
		// Validates the form for create flow (api_key must be supplied if
		// provider === "api_key"). Edit flow allows blank api_key (keeps
		// existing).
		isValid () {
			if (!this.form.name) { return false }
			if (this.form.modelProvider === "api_key" && this.mode === "create") {
				if (!this.form.apiKey) { return false }
			}
			return true
		}
	}
}
</script>
