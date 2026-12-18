<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col.gap-y-4
		.flex.items-start.justify-between.gap-x-2
			div
				.font-display.text-lg.font-semibold.text-murdr-bone
					| Set Model
				.text-xs.text-murdr-muted(
					class="mt-0.5"
				)
					| {{ agent.name }} &middot; takes effect on the next run
			XCircleClose(
				@click="close"
			)

		.overflow-y-auto.thin-scrollbar(
			class="max-h-64 lg:max-h-72 xl:max-h-80"
		)
			.flex.flex-col.gap-y-1(
				v-for="group in modelGroups"
				:key="group.provider"
			)
				.text-xs.font-semibold.text-murdr-muted.uppercase(
					class="mt-1.5 px-0.5 tracking-wide"
				)
					| {{ group.label }}
				.flex.items-center.gap-x-3.rounded-lg.border.cursor-pointer.transition-colors(
					v-for="m in group.rows"
					:key="m.value"
					@click="selectedModel = m.value"
					class="px-3 py-2 hover:bg-murdr-active/70"
					:class="m.value === selectedModel ? 'border-murdr-violet bg-murdr-violet-wash/60' : 'border-murdr-border bg-murdr-night/50'"
				)
					.rounded-full.border.flex-none.flex.items-center.justify-center(
						class="w-4 h-4"
						:class="m.value === selectedModel ? 'border-murdr-violet-bright' : 'border-murdr-border-strong'"
					)
						.rounded-full.bg-murdr-violet-bright(
							v-if="m.value === selectedModel"
							class="w-1.5 h-1.5"
						)
					.flex-1.flex.items-baseline.gap-x-2.min-w-0
						span.text-sm.font-medium.text-murdr-bone {{ m.label }}
						span.text-xs.font-bold.text-murdr-teal-ink.bg-murdr-teal-wash.rounded-full(
							v-if="m.value === defaultModel"
							class="px-1.5 py-0.5"
						) DEFAULT
					span.text-xs.font-mono.text-murdr-subtle(
						class="whitespace-nowrap"
					)
						| {{ m.value }}

		.flex.flex-col.gap-y-3.border-t.border-murdr-border.pt-3
			.flex.items-center.gap-x-1.cursor-pointer.text-murdr-muted.w-fit(
				@click="keyOpen = !keyOpen"
				class="hover:text-murdr-lavender"
			)
				ChevronRightIcon.transition-transform(
					class="w-3.5 h-3.5"
					:class="keyOpen ? 'rotate-90' : ''"
				)
				span.text-sm.font-medium Use my own API key
				span.text-xs.text-murdr-subtle &mdash; {{ routingHint }}

			.flex.flex-col.gap-y-3.pl-5(
				v-if="keyOpen"
			)
				FormInput(
					name="setModelApiKey"
					v-model="apiKey"
					label="API Key"
					:placeholder="apiKeyPlaceholder"
					input-type="password"
					@input="apiKeyTouched = true"
				)
				FormInput(
					name="setModelBaseUrl"
					v-model="baseUrl"
					label="Base URL (optional)"
					placeholder="Leave blank for the default, e.g. https://api.openai.com/v1"
				)

		.flex.gap-x-2
			TgButton.flex-1(
				type="standard"
				@click="close"
			)
				span Cancel
			TgButton.flex-1(
				type="primary"
				@click="handleSave"
				:disabled="submitting"
			)
				span Apply
</template>

<script>
import { ChevronRightIcon } from "@heroicons/vue/20/solid"

import ModalWrapper from "../components/ModalWrapper.vue"
import FormInput from "../components/FormInput.vue"
import TgButton from "../components/tg_base/TgButton.vue"
import XCircleClose from "../components/tg_base/XCircleClose.vue"
import { AGENT_MODELS, DEFAULT_MODEL, groupModelsByProvider } from "./models.js"

const aw = window.aw

export default {
	components: {
		ModalWrapper,
		FormInput,
		TgButton,
		XCircleClose,
		ChevronRightIcon
	},
	props: {
		agent: {
			type: Object,
			required: true
		}
	},
	emits: ["updated", "closed"],
	data () {
		const s = this.agent.settings || {}
		const model = AGENT_MODELS.find(m => m.value === s.model)
			? s.model
			: DEFAULT_MODEL
		// The key itself never round-trips to the browser (redactAgent blanks
		// Settings.APIKey on every response) — has_api_key is the redacted
		// stand-in the backend sends instead.
		const hadApiKey = Boolean(this.agent.has_api_key)
		return {
			open: true,
			submitting: false,
			modelGroups: groupModelsByProvider(AGENT_MODELS),
			defaultModel: DEFAULT_MODEL,
			selectedModel: model,
			hadApiKey,
			// Disclosure starts open when the agent is already on its own key,
			// so the current routing is visible rather than hidden.
			keyOpen: hadApiKey,
			apiKey: "",
			apiKeyTouched: false,
			baseUrl: s.base_url || ""
		}
	},
	computed: {
		apiKeyPlaceholder () {
			return this.hadApiKey ? "Leave blank to keep existing key" : "sk-..."
		},
		routingHint () {
			return this.hadApiKey ? "currently routed through your key" : "currently routed through murdr.ai"
		}
	},
	methods: {
		async handleSave () {
			if (this.submitting) {
				return
			}

			const settings = { model: this.selectedModel }
			if (this.keyOpen) {
				if (this.apiKeyTouched && this.apiKey) {
					settings.api_key = this.apiKey
				}
				if (this.baseUrl) {
					settings.base_url = this.baseUrl
				}
			}

			// Preserve sandbox/lifecycle fields by merging onto the existing
			// settings; the backend also defends SandboxName, but sending what
			// we already know keeps the UI in sync if the request races with a
			// status change.
			const merged = { ...(this.agent.settings || {}), ...settings }

			// Disclosure closed after having been on an API key — explicitly
			// tell the backend to wipe the previously stored key.
			const clearAPIKey = this.hadApiKey && !this.keyOpen
			if (clearAPIKey) {
				delete merged.api_key
				delete merged.base_url
			}

			this.submitting = true
			const [err, res] = await aw(this.$http.put(`/api/openhands/agents/${this.agent.id}`, {
				settings: merged,
				clear_api_key: clearAPIKey
			}, { loading: 250 }))
			this.submitting = false

			if (err) {
				const msg = err?.response?.data || "Failed to update model"
				AlertManager.error(typeof msg === "string" ? msg : "Failed to update model")
				return
			}

			AlertManager.success("Model updated")
			this.open = false
			await this.$wait(500)
			this.$emit("updated", res?.data)
		},
		async close () {
			this.open = false
			await this.$wait(500)
			this.$emit("closed")
		}
	}
}
</script>
