<template lang="pug">
TransitionRoot(
	as="template"
	:show="open"
)
	Dialog(
		as="div"
		class="relative z-30"
		@close="cancel()"
	)
		TransitionChild(
			as="template"
			enter="ease-out duration-300"
			enter-from="opacity-0"
			enter-to="opacity-100"
			leave="ease-in duration-200"
			leave-from="opacity-100"
			leave-to="opacity-0"
		)
			.fixed.inset-0.murdr-scrim.transition-opacity
		.fixed.inset-0.z-10.w-screen.overflow-y-auto
			.flex.min-h-full.items-end.justify-center.p-4.text-center(
				class='sm:items-center lg:items-start lg:pt-5 sm:p-0'
			)
				TransitionChild(
					as="template"
					enter="ease-out duration-300"
					enter-from="opacity-0 translate-y-4 sm:translate-y-0 sm:scale-95"
					enter-to="opacity-100 translate-y-0 sm:scale-100"
					leave="ease-in duration-200"
					leave-from="opacity-100 translate-y-0 sm:scale-100"
					leave-to="opacity-0 translate-y-4 sm:translate-y-0 sm:scale-95"
				)
					DialogPanel(
						class="relative transform overflow-hidden rounded-2xl bg-murdr-feather border border-murdr-border text-murdr-bone px-4 pb-4 pt-5 text-left shadow-2xl transition-all sm:w-full sm:max-w-lg sm:p-6"
					)
						div(class="sm:flex sm:items-start")
							.mx-auto.flex.h-12.w-12.flex-shrink-0.items-center.justify-center.rounded-full(
								class="sm:mx-0 sm:h-10 sm:w-10"
								:class="iconBackground"
							)
								component(
									:is="icon"
									:class="iconStyle"
									aria-hidden="true"
								)
							.mt-3.text-center(class="sm:ml-4 sm:mt-0 sm:text-left")
								DialogTitle.text-base.font-display.font-semibold.leading-6.text-murdr-bone {{ titleText ||  "Are you sure?"}}
								.mt-2
									p.text-sm.text-murdr-muted {{ message || "Are you sure you want to do this?"}}

						.mt-4.flex.justify-end.gap-x-2
							AppButton(
								v-if="!hideCancelButton"
								@click="cancel"
								type="standard"
							) {{ cancelButtonText || "Cancel" }}

							AppButton(
								@click="confirm"
								:type="buttonStyle"
							) {{ confirmButtonText || "Confirm" }}
</template>

<script>
import { ref } from "vue"
import { Dialog, DialogPanel, DialogTitle, TransitionChild, TransitionRoot } from "@headlessui/vue"
import { ExclamationTriangleIcon } from "@heroicons/vue/24/outline"

export default {
	components: {
		// eslint-disable-next-line vue/no-reserved-component-names
		Dialog,
		DialogPanel,
		DialogTitle,
		TransitionChild,
		TransitionRoot,

		ExclamationTriangleIcon
	},
	data () {
		return {
			icon: null,
			resolve: null,
			open: ref(false),
			titleText: null,
			message: null,
			confirmButtonText: null,
			cancelButtonText: null,
			style: null,
			hideCancelButton: false
		}
	},
	mounted () {
		window.$confirm = this.openDialog
	},
	computed: {
		buttonStyle () {
			if (this.style === "info") {
				return "primary"
			} else {
				return "danger"
			}
		},

		iconStyle () {
			return {
				"h-6 w-6": true,
				"text-murdr-danger-ink": this.style === "danger",
				"text-murdr-lavender": this.style === "info"
			}
		},

		iconBackground () {
			return {
				"bg-murdr-danger-wash": this.style === "danger",
				"bg-murdr-violet-wash": this.style === "info"
			}
		}
	},
	methods: {
		openDialog (arg) {
			if (typeof arg === "string") {
				this.message = arg
				this.icon = ExclamationTriangleIcon
				this.style = "danger"

				this.titleText = null
				this.confirmButtonText = null
				this.cancelButtonText = null
			} else {
				const { title, message, confirmButtonText, cancelButtonText, style, icon, hideCancelButton } = arg
				this.hideCancelButton = hideCancelButton || false
				this.icon = icon || ExclamationTriangleIcon
				this.titleText = title
				this.message = message
				this.confirmButtonText = confirmButtonText
				this.cancelButtonText = cancelButtonText
				this.style = style || "info"
			}

			this.open = true
			return new Promise((resolve) => {
				this.resolve = resolve /* 😏 clever girl */
			})
		},
		confirm () {
			const CONFIRMED = true

			this.open = false
			this.resolve(CONFIRMED)
		},
		cancel () {
			const CONFIRMED = false

			this.open = false
			this.resolve(CONFIRMED)
		}
	}
}
</script>

<style scoped>
</style>
