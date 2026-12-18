<template lang="pug">
.flex.flex-col(
	class="gap-y-1.5"
	:class=`{
		"h-[92px]": label && showErrors,
		"h-[72px]": label && !showErrors,
		"h-[65px]": !label && showErrors,
	}`
)
	label(
		v-if="label"
		:class="labelClasses"
		:for="name"
	) {{ label }}

	input.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.transition-colors(
		@blur="$emit('blur', name, modelValue)"
		@focus="$emit('focus')"
		@input="$emit('update:modelValue', $event.target.value)"
		:class=`[
			errMessage && "border-red-500",
			"placeholder:text-murdr-subtle focus:border-murdr-violet focus:text-murdr-bone focus:ring-0",
			inputType === "range" ? "" : "py-2 px-4"
		]`
		:id="name"
		:name="name"
		:placeholder="placeholder"
		:value="modelValue"
		ref="inputRef"
		autocomplete="off"
		:type="inputType"
		:min="min"
		:max="max"
	)
	.flex.items-center.gap-x-1.text-xs.text-murdr-danger-ink.error(
		v-if="errMessage"
	)
		ExclamationTriangleIcon.w-4.h-4
		| {{ errMessage }}
</template>

<script>
import { ExclamationTriangleIcon } from "@heroicons/vue/24/solid"

export default {
	emits: ["update:modelValue", "blur", "focus"],
	components: { ExclamationTriangleIcon },

	props: {
		name: {
			type: String,
			required: true
		},
		label: {
			type: String,
			required: false,
			default: ""
		},
		labelStyle: {
			type: String,
			required: false,
			default: "dark"
		},
		labelClassesProp: {
			type: String,
			required: false,
			default: ""
		},
		placeholder: {
			type: String,
			required: false,
			default: ""
		},
		errMessage: {
			type: String,
			required: false,
			default: ""
		},
		showErrors: {
			type: Boolean,
			required: false,
			default: true
		},
		modelValue: {
			type: [String, Number],
			default: ""
		},
		inputType: {
			type: String,
			required: false,
			default: ""
		},
		min: {
			type: String,
			required: false,
			default: ""
		},
		max: {
			type: String,
			required: false,
			default: ""
		}
	},

	computed: {
		labelClasses () {
			if (this.labelClassesProp) {
				return this.labelClassesProp
			}
			return {
				"text-murdr-bone text-sm font-medium": this.labelStyle === "dark",
				"text-murdr-muted font-medium text-sm": this.labelStyle === "light",
				"text-murdr-bone w-fit": this.labelStyle === "default"
			}
		}
	},

	methods: {
		focus () {
			this.$refs.inputRef.focus()
		}
	}
}
</script>

<style scoped>
.h-92px {
	height: 92px;
}

.error {
  animation: error_shake .25s ease-in-out;
}

@keyframes error_shake {
  0% {
    transform: translateX(0px);
  }
  25% {
    transform: translateX(5px);
  }
  50%{
    transform: translateX(-5px);
  }
  75% {
    transform: translateX(5px);
  }
  100% {
    transform: translateX(0px);
  }
}
</style>
