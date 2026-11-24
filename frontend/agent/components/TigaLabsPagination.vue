<template lang="pug">
.tiga-pagination.w-fit.flex.justify-start(
	:class=`[
		disabled && "select-none cursor-not-allowed opacity-50"
	]`
)
	.flex.justify-center.items-center(
		:class=`[
			disabled && "pointer-events-none",
			"gap-x-1.5"
		]`
	)
		div(
			v-if="showFirstAndLastButtons"
		)
			button.border.rounded.bg-white.mx-0.px-2.select-none.font-light.cursor-pointer.text-sm.transition-all.duration-100(
				@click="pageChanged(1)"
				:disabled="currentPage == 1"
				:class=`[
					(currentPage == 1) ? "text-gray-500" : "hover:bg-blue-50 active:scale-[1.025]",
					"disabled:cursor-not-allowed disabled:opacity-[0.5] py-0.5"
				]`
			) First

		div(
			v-for="(i, index) in pagesForDisplay"
			:key="index"
		)
			button.select-none.rounded.min-w-6.px-1.text-center.transition-all.duration-150(
				@click="pageChanged(i)"
				:class=`[
					(i) == currentPage ? "bg-blue-700 text-white" : "bg-white text-blue-700 hover:bg-blue-500/50 hover:text-white mx-0",
					"active:scale-110 "
				]`
			) {{ i }}

		div(
			v-if="showFirstAndLastButtons"
		)
			button.border.rounded.bg-white.mx-0.px-2.select-none.font-light.cursor-pointer.text-sm.transition-all.duration-100(
				v-if="showFirstAndLastButtons"
				@click="pageChanged(totalPages)"
				:disabled="currentPage == totalPages"
				:class=`[
					(currentPage == totalPages) ? "text-gray-500" : "hover:bg-blue-50 active:scale-[1.025]",
					"disabled:cursor-not-allowed disabled:opacity-[0.5] py-0.5"
				]`
			) Last
</template>

<script>
export default {
	props: {
		disabled: { type: Boolean, default: false },
		total: { type: Number, required: true },
		currentPage: { type: Number, required: true },
		pageSize: { type: Number, required: true },
		maxButtons: { type: Number, required: false, default: 5 },
		showFirstAndLastButtons: { type: Boolean, required: false, default: true }
	},
	data () {
		return {}
	},
	computed: {
		startPage () {
			return Math.max(1, this.currentPage - Math.floor(this.maxButtons / 2))
		},
		pagesForDisplay () {
			const pages = []

			for (let i = 0; i < Math.min(this.maxButtons, this.totalPages); i++) {
				if ((this.startPage + i) <= this.totalPages) {
					pages.push(this.startPage + i)
				}
			}

			return pages
		},
		totalPages () {
			return Math.ceil(this.total / this.pageSize)
		}
	},
	methods: {
		pageChanged (page) {
			if (page === this.currentPage) { return }
			this.$emit("pageChanged", page)
		}
	}
}
</script>
