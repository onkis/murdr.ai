<template lang="pug">
.relative.rounded-lg.shadow-sm.min-w-8.h-min(
	:class=`[
		shouldJustifyRight && "ml-auto"
	]`
)
	input.block.w-full.rounded-lg.border-0.bg-murdr-feather.pl-4.pr-10.text-murdr-bone.ring-1.ring-inset.ring-murdr-border.py-2(
		:id="inputId"
		v-model="searchTerm"
		:placeholder='placeholder'

		class='placeholder:text-murdr-subtle focus:ring-1 focus:ring-inset focus:ring-murdr-violet sm:text-sm sm:leading-6'
		ref="SearchInput"
	)
	.pointer-events-none.absolute.inset-y-0.right-0.flex.items-center.pr-3
		MagnifyingGlassIcon.h-5.w-5.text-murdr-muted(aria-hidden='true')
</template>

<script>
import { debounce } from "lodash"
import { MagnifyingGlassIcon } from "@heroicons/vue/24/outline"

export default {
	components: { MagnifyingGlassIcon },
	emits: ["update:modelValue"],
	props: {
		modelValue: {
			type: String,
			default: ""
		},
		placeholder: {
			type: String,
			default: "Search..."
		},
		debounceDelay: {
			type: Number,
			default: 500
		},
		shouldJustifyRight: {
			type: Boolean,
			default: true
		},
		// inputId is the input's DOM id; give each instance on a page its own.
		inputId: {
			type: String,
			default: "search"
		}
	},
	data () {
		return {
			debouncedUpdate: null,
			searchTerm: ""
		}
	},
	created () {
		this.debouncedUpdate = debounce(this.emitUpdate, this.debounceDelay)
	},
	watch: {
		searchTerm: {
			handler: function (newVal) {
				if (!this.debouncedUpdate) { return }
				this.debouncedUpdate(newVal)
			},
			immediate: true
		},
		modelValue: {
			handler (newValue) {
				this.searchTerm = newValue
			},
			immediate: true
		}
	},
	methods: {
		emitUpdate (newVal) {
			this.$emit("update:modelValue", newVal)
		},
		_setInputDomValue (text) {
			const el = this.$refs.SearchInput
			if (el) {
				el.value = text
				this.searchTerm = text
			}
		}
	}
}
</script>

<style>
</style>
