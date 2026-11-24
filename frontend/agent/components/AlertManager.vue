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
			.rounded-md.p-2.w-full.drop-shadow-md(
				:class=`[
					alertConfig.type === 'error' ? 'bg-red-200' : '',
					alertConfig.type === 'success' ? 'bg-green-200' : ''
				]`
			)
				.flex.items-center.gap-x-2.w-full
					.flex-shrink-0
						CheckCircleIcon.h-5.w-5.text-green-800(
							v-if="alertConfig?.type === 'success'"
						)
						XCircleIcon.h-5.w-5.text-red-800(
							v-if="alertConfig?.type === 'error'"
						)
					.flex-grow
						h3.text-sm.font-medium(
							:class=`[
								alertConfig?.type === 'error' ? 'text-red-800' : '',
								alertConfig?.type === 'success' ? 'text-green-800' : ''
							]`
						) {{ alertConfig.message }}
							.ml-auto.pl-3

					//- Error
					button.inline-flex.rounded-md(
						@click="alertClose()"
						:class=`[
							(alertConfig?.type === 'error') && "text-red-800 hover:bg-red-100 focus:ring-red-600focus:ring-offset-red-50",
							(alertConfig?.type === 'success') && "text-green-800 hover:hover:bg-green-100 focus:ring-green-600 focus:ring-offset-green-50",
							"p-1.5 focus:outline-none focus:ring-2 focus:ring-offset-2 "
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
