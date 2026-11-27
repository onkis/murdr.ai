<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col.gap-y-4
		.flex.items-start.justify-between.gap-x-2
			div
				.text-lg.font-semibold.text-gray-900
					| Set Model
				.text-xs.font-light.text-gray-500(
					class="mt-0.5"
				)
					| {{ agent.name }} &middot; takes effect on the next run
			XCircleClose(
				@click="close"
			)

		.flex.flex-col.gap-y-1
			.text-xs.font-semibold.text-gray-500.uppercase(
				class="px-0.5 tracking-wide"
			)
				| Agent harness
			.flex.gap-x-2
				.flex-1.flex.flex-col.rounded-lg.border.cursor-pointer.transition-colors(
					v-for="r in runners"
					:key="r.value"
					:data-test="`runner-${r.value}`"
					@click="selectedRunner = r.value"
					class="px-3 py-2 hover:bg-gray-50"
					:class="r.value === selectedRunner ? 'border-blue-700 bg-blue-50' : 'border-gray-200'"
				)
					span.text-sm.font-medium.text-gray-800 {{ r.label }}
					span.text-xs.font-light.text-gray-500 {{ r.hint }}
			.text-xs.font-light.text-gray-500(
				v-if="selectedRunner !== initialRunner"
				class="px-0.5"
			)
				| New conversations use {{ selectedRunnerLabel }}. A conversation that already started keeps its harness.

		.overflow-y-auto.thin-scrollbar(
			class="max-h-64 lg:max-h-72 xl:max-h-80"
		)
			.flex.flex-col.gap-y-1(
				v-for="group in modelGroups"
				:key="group.provider"
			)
				.text-xs.font-semibold.text-gray-500.uppercase.mt-1(
					class="px-0.5 tracking-wide"
				)
					| {{ group.label }}
				.flex.items-center.gap-x-3.rounded-lg.border.cursor-pointer.transition-colors(
					v-for="m in group.rows"
					:key="m.value"
					@click="selectedModel = m.value"
					class="px-3 py-2 hover:bg-gray-50"
					:class="m.value === selectedModel ? 'border-blue-700 bg-blue-50' : 'border-gray-200'"
				)
					.rounded-full.border.flex-none.flex.items-center.justify-center(
						class="w-4 h-4"
						:class="m.value === selectedModel ? 'border-blue-700' : 'border-gray-300'"
					)
						.rounded-full.bg-blue-700(
							v-if="m.value === selectedModel"
							class="w-1.5 h-1.5"
						)
					.flex-1.flex.items-baseline.gap-x-2.min-w-0
						span.text-sm.font-medium.text-gray-800 {{ m.label }}
						span.text-xs.font-semibold.text-green-800.bg-green-100.rounded-full(
							v-if="m.value === defaultModel"
							class="px-1.5 py-0.5"
						) DEFAULT
					span.text-xs.font-mono.text-gray-400(
						class="whitespace-nowrap"
					)
						| {{ m.value }}

		.flex.flex-col.gap-y-3.border-t.border-gray-200.pt-3
			.flex.items-center.gap-x-1.cursor-pointer.text-gray-600.w-fit(
				@click="keyOpen = !keyOpen"
				class="hover:text-blue-700"
			)
				ChevronRightIcon.transition-transform(
					class="w-3.5 h-3.5"
					:class="keyOpen ? 'rotate-90' : ''"
				)
				span.text-sm.font-medium Use my own API key
				span.text-xs.font-light.text-gray-400 &mdash; {{ routingHint }}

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
import { AGENT_RUNNERS, MODELS_BY_RUNNER, DEFAULT_MODEL_BY_RUNNER, groupModelsByProvider, runnerOf } from "./models.js"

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
		const runner = runnerOf(s)
		const model = MODELS_BY_RUNNER[runner].find(m => m.value === s.model)
			? s.model
			: DEFAULT_MODEL_BY_RUNNER[runner]
		// The key itself never round-trips to the browser (redactAgent blanks
		// Settings.APIKey on every response) — has_api_key is the redacted
		// stand-in the backend sends instead.
		const hadApiKey = Boolean(this.agent.has_api_key)
		return {
			open: true,
			submitting: false,
			runners: AGENT_RUNNERS,
			initialRunner: runner,
			selectedRunner: runner,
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
		modelGroups () {
			return groupModelsByProvider(MODELS_BY_RUNNER[this.selectedRunner])
		},
		defaultModel () {
			return DEFAULT_MODEL_BY_RUNNER[this.selectedRunner]
		},
		selectedRunnerLabel () {
			return this.runners.find(r => r.value === this.selectedRunner)?.label || this.selectedRunner
		},
		apiKeyPlaceholder () {
			return this.hadApiKey ? "Leave blank to keep existing key" : "sk-..."
		},
		routingHint () {
			return this.hadApiKey ? "currently routed through your key" : "currently routed through Tiga"
		}
	},
	methods: {
		async handleSave () {
			if (this.submitting) {
				return
			}

			const settings = { runner: this.selectedRunner, model: this.selectedModel }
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
