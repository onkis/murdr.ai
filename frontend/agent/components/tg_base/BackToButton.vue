<template lang="pug">
.flex.items-center.duration-300.transition-all.w-fit.text-blue-700.cursor-pointer.gap-x-2(
  @click="handleClick()"
  class="hover:-translate-x-1 hover:opacity-[0.5] active:opacity-[0.75]"
)
  ArrowLeftIcon.w-5.h-5
  .font-medium(v-if="backToLabel") Back to {{ backToLabel }}
  .font-medium(v-else-if="defaultLabel") {{ defaultLabel }}
</template>
<script>
import { ArrowLeftIcon } from "@heroicons/vue/24/outline"
import { NAV_HISTORY_KEY } from "../../navHistory.js"

export default {
	components: { ArrowLeftIcon },
	props: {
		defaultPath: { type: String, required: true },
		defaultLabel: { type: String, required: true },
		validPages: { type: Array, required: false, default: () => [] },
		excludedPages: { type: Array, required: false, default: () => [] }
	},
	data () {
		return {
			history: [],
			backToPath: null,
			backToQuery: null,
			backToLabel: null
		}
	},
	async mounted () {
		const _navigationHistory = await localStorage.getItem(NAV_HISTORY_KEY) || "[]"
		const history = JSON.parse(_navigationHistory)
		const excludePagesKeys = new Set([this.excludePages])
		const validPageKeys = new Set([...this?.validPages])

		for (let i = 0; i < history?.length; i++) {
			const nav = history[i]

			if (this.$router?.currentRoute?._value?.meta?.pageKey === nav?.pageKey) {
				continue
			}

			if (validPageKeys?.size && !validPageKeys.has(nav?.pageKey)) {
				continue
			}

			if (excludePagesKeys?.size && excludePagesKeys.has(nav?.pageKey)) {
				continue
			}

			this.backToQuery = nav?.query
			this.backToPath = nav?.fullPath
			this.backToLabel = nav?.backToLabel
			return
		}
	},
	methods: {
		handleClick () {
			this.$router.push({
				path: this.backToPath || this.defaultPath,
				query: this.backToQuery
			})
		}
	}
}
</script>
<style scoped>
</style>
