<template lang="pug">
Switch(
    v-model="enabled"
    :class=`[
				isEnabled ? 'cursor-pointer' : 'pointer-events-none cursor-not-allowed opacity-50',
        enabled ? 'bg-murdr-violet hover:bg-murdr-violet-bright' : 'bg-murdr-border hover:bg-murdr-border-strong',
				deleteHovered ? 'bg-red-600' : '',
        containerSizeClasses,
        'relative inline-flex flex-shrink-0 rounded-full border-2 border-transparent transition-colors duration-200 ease-in-out focus:outline-none focus:ring-1 focus:ring-murdr-violet focus:ring-offset-2 focus:ring-offset-murdr-feather'
    ]`
)
	span( class="sr-only ") Use setting
	span(
		aria-hidden="true"
		:class=`[
			enabled ? toggleTranslateClass + ' bg-white' : 'translate-x-0 bg-murdr-muted',
			toggleSizeClasses,
			'pointer-events-none inline-block transform rounded-full shadow ring-0 transition duration-200 ease-in-out'
		]`
	)
</template>

<script>
import { ref, watch, computed } from "vue"
import { Switch } from "@headlessui/vue"

export default {
	// eslint-disable-next-line vue/no-reserved-component-names
	components: { Switch },

	emits: ["toggle-changed", "update:modelValue"],

	setup (props, { emit }) {
		const enabled = ref(props.modelValue || false)

		watch(() => props.modelValue, (newVal) => {
			enabled.value = newVal
		})

		watch(() => enabled.value, (newVal) => {
			emit("update:modelValue", newVal)
			emit("toggle-changed", newVal)
		})

		const containerSizeClasses = computed(() => {
			return props.size === "small" ? "h-5 w-9" : "h-6 w-11"
		})

		const toggleSizeClasses = computed(() => {
			return props.size === "small" ? "h-4 w-4" : "h-5 w-5"
		})

		const toggleTranslateClass = computed(() => {
			return props.size === "small" ? "translate-x-4" : "translate-x-5"
		})

		return {
			enabled,
			containerSizeClasses,
			toggleSizeClasses,
			toggleTranslateClass
		}
	},

	props: {
		modelValue: {
			type: Boolean,
			default: false
		},
		isEnabled: {
			type: Boolean,
			default: true
		},
		size: {
			type: String,
			default: "large",
			validator: (value) => ["small", "large"].includes(value)
		},
		deleteHovered: {
			type: Boolean,
			default: false
		}
	}
}
</script>
