<template lang="pug">
button.h-min.inline-flex.flex-row.justify-items-center.items-center.border.rounded-lg.text-sm.outline-2.outline-offset-2(
	:class=`[
		// Solid
		type === "primary" && "bg-murdr-violet-bright border-murdr-violet-bright hover:bg-murdr-violet-hover hover:border-murdr-violet-hover active:bg-murdr-violet focus:outline-murdr-violet text-murdr-night font-semibold",
		type === "standard" && "bg-murdr-feather border-murdr-border text-murdr-bone hover:bg-murdr-active hover:border-murdr-border-strong active:bg-murdr-night focus:outline-murdr-violet",
		type === "secondary" && "bg-murdr-active border-murdr-border hover:bg-murdr-border hover:border-murdr-border-strong active:bg-murdr-feather focus:outline-murdr-violet text-murdr-bone",
		type === "danger" && "bg-red-600 border-red-600 hover:bg-red-500 hover:border-red-500 active:bg-red-700 focus:outline-red-500 text-white",
		type === "success" && "bg-murdr-teal border-murdr-teal hover:bg-murdr-teal-ink hover:border-murdr-teal-ink active:bg-murdr-teal focus:outline-murdr-teal text-murdr-night font-semibold",

		// Outline
		type === "dangerOutline" && "bg-transparent border-red-500/50 text-murdr-danger-ink hover:bg-murdr-danger-wash hover:border-red-500/80 active:bg-murdr-danger-wash focus:outline-red-500",
		type === "primaryOutline" && "bg-transparent border-murdr-violet/60 text-murdr-lavender hover:bg-murdr-violet-wash hover:border-murdr-violet active:bg-murdr-violet-wash focus:outline-murdr-violet",

		"px-3 py-1.5 transition-colors duration-150 gap-px font-medium",

		"disabled:opacity-45 disabled:pointer-events-none select-none"
	]`
)
	span.p-px.w-full
		slot
</template>
<script>
export default {
	components: {},
	props: {
		type: {
			type: String,
			default: "",
			validator: value => [
				"primary",
				"secondary",
				"standard",
				"success",
				"warning",
				"danger",
				"primaryOutline",
				"dangerOutline",
				""
			].includes(value)
		}
	},
	emits: [],
	data () {
		return {}
	},
	methods: {}
}
</script>
<style scoped></style>
