<template lang="pug">
.flex.flex-col.gap-y-3
	FormInput(
		name="agentName"
		v-model="form.name"
		label="Name"
		placeholder="My Coding Agent"
	)

	.flex.flex-col.gap-y-1
		label.text-sm.font-medium.text-murdr-muted(for="modelProvider") Model Provider
		select.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.py-2.px-4.text-murdr-bone(
			id="modelProvider"
			v-model="form.modelProvider"
		)
			option(value="murdr") murdr.ai
			option(value="api_key") API Key

	.flex.flex-col.gap-y-1
		label.text-sm.font-medium.text-murdr-muted(for="model") Model
		select.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.py-2.px-4.text-murdr-bone(
			id="model"
			v-model="form.model"
		)
			optgroup(
				v-for="group in modelGroups"
				:key="group.provider"
				:label="group.label"
			)
				option(
					v-for="opt in group.rows"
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
import { AGENT_MODELS, DEFAULT_MODEL, groupModelsByProvider } from "./models.js"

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
		// Keep the existing model only if it's a known model;
		// otherwise fall back to the default.
		const model = AGENT_MODELS.find(m => m.value === init.model)
			? init.model
			: DEFAULT_MODEL
		return {
			form: {
				name: init.name || "",
				model,
				modelProvider: init.modelProvider || "murdr",
				// Edit modal never receives the existing key — see EditAgentModal
				// for why. Create modal starts blank.
				apiKey,
				baseUrl
			},
			apiKeyTouched: false
		}
	},
	computed: {
		// The models under their provider headings: OpenAI, AWS Bedrock,
		// OpenRouter.
		modelGroups () {
			return groupModelsByProvider(AGENT_MODELS)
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
			const settings = { model: this.form.model }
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
