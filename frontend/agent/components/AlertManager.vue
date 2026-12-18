<template lang="pug">
transition(
	name="fade"
)
	#AlertManager.fixed.top-0.pt-2(
		v-if="alertConfig"
		:class=`[
			"z-[100] right-1/2 translate-x-[50%]"
		]`
	)
		//- X-AXIS CONTAINER
		.w-full(
			class="sm:px-2 md:px-2 lg:px-4 xl:px-4"
		)
			.rounded-xl.px-3.py-2.w-full.shadow-xl.border(
				:class=`[
					alertConfig.type === 'error' ? 'bg-murdr-danger-wash border-red-500/40' : '',
					alertConfig.type === 'success' ? 'bg-murdr-teal-wash border-murdr-teal/40' : ''
				]`
			)
				.flex.items-center.gap-x-2.w-full
					.flex-shrink-0
						CheckCircleIcon.h-5.w-5.text-murdr-teal-ink(
							v-if="alertConfig?.type === 'success'"
						)
						XCircleIcon.h-5.w-5.text-murdr-danger-ink(
							v-if="alertConfig?.type === 'error'"
						)
					.flex-grow
						h3.text-sm.font-medium(
							:class=`[
								alertConfig?.type === 'error' ? 'text-murdr-danger-ink' : '',
								alertConfig?.type === 'success' ? 'text-murdr-teal-ink' : ''
							]`
						) {{ alertConfig.message }}
							.ml-auto.pl-3

					//- Dismiss
					button.inline-flex.rounded-md(
						@click="alertClose()"
						:class=`[
							(alertConfig?.type === 'error') && "text-murdr-danger-ink hover:bg-red-500/15 focus:ring-red-500",
							(alertConfig?.type === 'success') && "text-murdr-teal-ink hover:bg-murdr-teal/15 focus:ring-murdr-teal",
							"p-1.5 focus:outline-none focus:ring-2"
						]`
						type='button'
					)
						span.sr-only Dismiss
						XMarkIcon.h-5.w-5(aria-hidden='true')
</template>
<script>
import { CheckCircleIcon, XCircleIcon, XMarkIcon } from "@heroicons/vue/20/solid"
export default {
	components: { CheckCircleIcon, XCircleIcon, XMarkIcon },
	props: ["isMenuCollapsed"],
	emits: [],
	data () {
		return {
			alertConfig: null
		}
	},
	mounted () {
		window.AlertManager = {
			error: this.alertError,
			success: this.alertSuccess
		}
	},
	methods: {
		alertError (message, removeAfter = 2000) {
			this._alert({ message, type: "error", removeAfter })
		},

		alertSuccess (message, removeAfter = 2000) {
			this._alert({ message, type: "success", removeAfter })
		},

		_alert (config) {
			const that = this
			that.alertConfig = { ...config }

			if (config.removeAfter) {
				setTimeout(() => {
					that.alertClose()
				}, config.removeAfter)
			}
		},

		alertClose () {
			this.alertConfig = null
		}
	}
}
</script>
<style scoped>
.fade-enter-from {
	opacity: 0;
	transform: translateY(10px) translateX(50%) scale(0.95);
}

.fade-enter-active {
	transition: opacity .2s ease-in, transform .25s ease;
}

.fade-leave-active {
	transition: opacity .2s ease-in, transform .15s ease;
}

.fade-leave-to {
	transform: translateY(-10px) translateX(50%);
	opacity: 0;
}
</style>
