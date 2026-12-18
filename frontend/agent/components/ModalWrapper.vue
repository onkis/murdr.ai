<template lang="pug">
TransitionRoot( as="template" :show="open" )
	Dialog(
		@close="handleClose"
		as="div"
		class="relative z-50"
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
			.fixed.inset-0.murdr-scrim.backdrop-blur-xs.transition-opacity

		.fixed.inset-0.z-10.overflow-y-auto
			.flex.min-h-full.items-start.justify-center.p-2.text-center.h-full(
				:class='modalPosition'
			)
				TransitionChild(
					as='template'
					enter='ease-out duration-300 lg:duration-500'
					enter-from='opacity-0 translate-y-6 lg:translate-y-12 lg:scale-95'
					enter-to='opacity-100 translate-y-0 lg:scale-100'
					leave='ease-in duration-200'
					leave-from='opacity-100 translate-y-0 lg:scale-100'
					leave-to='opacity-0 translate-y-6 lg:translate-y-6 lg:scale-95'
				)
					DialogPanel.relative.transform.rounded-2xl.bg-murdr-feather.border.border-murdr-border.text-murdr-bone.p-5.text-left.shadow-2xl.transition-all(
						:class=`[
							panelSizeClasses,
							{
								'overflow-hidden': !allowOverflow && !allowOverflowScroll,
								'overflow-y-scroll thin-scrollbar': allowOverflowScroll
							}
						]`
					)
						slot

</template>

<script>
import { ref } from "vue"
import { Dialog, DialogPanel, DialogTitle, TransitionChild, TransitionRoot } from "@headlessui/vue"

export default {
	// eslint-disable-next-line vue/no-reserved-component-names
	components: { Dialog, DialogPanel, DialogTitle, TransitionChild, TransitionRoot },
	props: {
		modalOpen: {
			type: Boolean,
			required: true
		},

		allowOverflow: {
			type: Boolean,
			default: false
		},

		allowOverflowScroll: {
			type: Boolean,
			default: false
		},

		panelSizeClasses: {
			type: String,
			default: "my-8 w-full max-w-lg"
		},

		canClickOffClose: {
			type: Boolean,
			default: true
		},

		modalPosition: {
			type: String,
			default: "sm:items-center md:items-start lg:items-start p-0 md:py-3 lg:py-4 xl:py-6"
		}
	},
	data () {
		return {
			open: ref(this.modalOpen)
		}
	},
	watch: {
		modalOpen (isModalOpen) {
			this.open = isModalOpen
		}
	},
	methods: {
		async handleClose () {
			if (!this.canClickOffClose) {
				return
			}

			this.open = false
			/* ⏳ wait close animation then emit to parent which will unmount this component via "v-if" */
			await this.$wait(500)
			this.$emit("closeDialog", { clickedOff: true })
		}
	}
}
</script>

<style scoped>
.checkmark-enter-active, .checkmark-leave-active {
		transition: opacity .15s ease, transform .25s ease;
}

.checkmark-enter-from {
		transform: translateY(-10px);
		opacity: 0;
}
.checkmark-leave-to {
		opacity: 0;
		transform: translateY(10px);
}
</style>
