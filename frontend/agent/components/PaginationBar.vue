<template lang="pug">
.murdr-pagination.w-fit.flex.justify-start(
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
			button.border.border-murdr-border.rounded-md.bg-murdr-feather.text-murdr-bone.mx-0.select-none.font-medium.cursor-pointer.text-xs.transition-colors.duration-100(
				@click="pageChanged(1)"
				:disabled="currentPage == 1"
				:class=`[
					(currentPage == 1) ? "text-murdr-subtle" : "hover:bg-murdr-active hover:border-murdr-border-strong",
					"disabled:cursor-not-allowed disabled:opacity-45 px-2.5 py-1"
				]`
			) First

		div(
			v-for="(i, index) in pagesForDisplay"
			:key="index"
		)
			button.select-none.rounded-md.min-w-7.px-2.py-1.text-xs.font-medium.text-center.transition-colors.duration-150(
				@click="pageChanged(i)"
				:class=`[
					(i) == currentPage ? "bg-murdr-violet-bright text-murdr-night font-semibold" : "bg-murdr-feather border border-murdr-border text-murdr-muted hover:bg-murdr-active hover:text-murdr-bone mx-0"
				]`
			) {{ i }}

		div(
			v-if="showFirstAndLastButtons"
		)
			button.border.border-murdr-border.rounded-md.bg-murdr-feather.text-murdr-bone.mx-0.select-none.font-medium.cursor-pointer.text-xs.transition-colors.duration-100(
				v-if="showFirstAndLastButtons"
				@click="pageChanged(totalPages)"
				:disabled="currentPage == totalPages"
				:class=`[
					(currentPage == totalPages) ? "text-murdr-subtle" : "hover:bg-murdr-active hover:border-murdr-border-strong",
					"disabled:cursor-not-allowed disabled:opacity-45 px-2.5 py-1"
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
