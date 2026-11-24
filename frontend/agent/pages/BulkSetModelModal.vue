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
					| {{ count }} agent{{ count > 1 ? "s" : "" }} &middot; takes effect on the next run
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
				span.text-xs.font-light.text-gray-400 &mdash; applies to all {{ count }} agent{{ count > 1 ? "s" : "" }}

			.flex.flex-col.gap-y-3.pl-5(
				v-if="keyOpen"
			)
				FormInput(
					name="bulkSetModelApiKey"
					v-model="apiKey"
					label="API Key"
					placeholder="sk-..."
					input-type="password"
				)
				FormInput(
					name="bulkSetModelBaseUrl"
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
				@click="handleApply"
				:disabled="!selectedModel || submitting"
			)
				span Apply
</template>

<script>
import { ChevronRightIcon } from "@heroicons/vue/20/solid"

import ModalWrapper from "../components/ModalWrapper.vue"
import FormInput from "../components/FormInput.vue"
import TgButton from "../components/tg_base/TgButton.vue"
import XCircleClose from "../components/tg_base/XCircleClose.vue"
import { OPENCODE_MODELS, DEFAULT_MODEL_BY_RUNNER, groupModelsByProvider } from "./models.js"

// Agents are opencode-only; the runner is fixed — same as SetModelModal.
const RUNNER = "opencode"

export default {
	components: {
		ModalWrapper,
		FormInput,
		TgButton,
		XCircleClose,
		ChevronRightIcon
	},
	props: {
		count: {
			type: Number,
			required: true
		}
	},
	emits: ["close", "confirmed"],
	data () {
		return {
			open: true,
			submitting: false,
			modelGroups: groupModelsByProvider(OPENCODE_MODELS),
			defaultModel: DEFAULT_MODEL_BY_RUNNER[RUNNER],
			// No agent to read a current model/key off of here (this may span
			// many agents on different models), so nothing is pre-selected —
			// unlike SetModelModal, which seeds from the single agent it's for.
			selectedModel: null,
			keyOpen: false,
			apiKey: "",
			baseUrl: ""
		}
	},
	methods: {
		async handleApply () {
			if (!this.selectedModel || this.submitting) {
				return
			}
			this.submitting = true
			this.open = false
			await this.$wait(500)
			this.$emit("confirmed", {
				model: this.selectedModel,
				apiKey: this.keyOpen ? this.apiKey.trim() : "",
				baseUrl: this.keyOpen ? this.baseUrl.trim() : ""
			})
		},
		async close () {
			this.open = false
			await this.$wait(500)
			this.$emit("close")
		}
	}
}
</script>
