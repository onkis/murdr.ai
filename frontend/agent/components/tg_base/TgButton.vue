<template lang="pug">
button.h-min.inline-flex.flex-row.justify-items-center.items-center.border.rounded.text-sm.outline-2.outline-offset-4(
	:class=`[
		// Solid
		type === "primary" && "bg-blue-700 border-blue-700 hover:bg-blue-800 active:bg-blue-600 focus:outline-blue-600 text-white",
		type === "standard" && "bg-white shadow-sm border-gray-300 text-gray-800 hover:bg-gray-50 active:bg-gray-100 focus:outline-gray-300",
		type === "secondary" && "bg-gray-300 border-gray-300 hover:bg-gray-400 hover:border-gray-400 active:bg-gray-300 focus:outline-gray-400 text-gray-800",
		type === "danger" && "bg-red-600 border-red-600 hover:bg-red-700 hover:border-red-700 active:bg-red-600 focus:outline-red-700 text-white",
		type === "success" && "bg-emerald-600 border-emerald-600 hover:bg-emerald-800 hover:border-emerald-800 active:bg-emerald-600 focus:outline-emerald-600 text-white",

		// Outline
		type === "dangerOutline" && "border-red-600 text-red-600 hover:bg-red-100 active:bg-red-300 focus:outline-red-600",
		type === "primaryOutline" && "border-blue-700 text-blue-700 hover:bg-blue-100 active:bg-blue-300 focus:outline-blue-600",

		"px-3 py-1 transition-colors duration-200 gap-px font-medium",

		"disabled:opacity-50 disabled:pointer-events-none select-none"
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
