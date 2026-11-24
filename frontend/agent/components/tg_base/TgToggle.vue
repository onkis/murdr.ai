<template lang="pug">
Switch(
		v-model="value"
		:class=`[
				value ? 'bg-blue-600 hover:bg-blue-700' : 'bg-gray-200 hover:bg-gray-300',
				'relative inline-flex h-6 w-11 flex-shrink-0 cursor-pointer rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-1 focus:ring-toggle-active focus:ring-offset-2'
		]`
)
		span( class="sr-only ") Use setting
		span(
				aria-hidden="true"
				:class=`[
						value ? 'translate-x-5 bg-white' : 'translate-x-0 bg-blue-600',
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
