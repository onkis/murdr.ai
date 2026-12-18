<template lang="pug">
Switch(
		v-model="value"
		:class=`[
				value ? 'bg-murdr-violet hover:bg-murdr-violet-bright' : 'bg-murdr-border hover:bg-murdr-border-strong',
				'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-1 focus:ring-murdr-violet focus:ring-offset-2 focus:ring-offset-murdr-feather'
		]`
)
		span( class="sr-only ") Use setting
		span(
				aria-hidden="true"
				:class=`[
						value ? 'translate-x-5 bg-white' : 'translate-x-0 bg-murdr-muted',
						'pointer-events-none inline-block h-5 w-5 transform rounded-full shadow ring-0 transition duration-200 ease-in-out'
					]`
		)
</template>

<script>
import { Switch } from "@headlessui/vue"

export default {
	// eslint-disable-next-line vue/no-reserved-component-names
	components: { Switch },
	emits: ["update:modelValue", "changed"],
	data () {
		return {}
	},
	computed: {
		value: {
			get () {
				return this.modelValue
			},
			set (value) {
				this.$emit("changed", value)
				this.$emit("update:modelValue", value)
			}
		}
	},

	props: {
		modelValue: {
			type: Boolean,
			default: false,
			required: true
		}
	}
}
</script>
