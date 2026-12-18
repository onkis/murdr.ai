<template lang="pug">
.w-full.rounded-full.overflow-hidden.border(
	:style="{ backgroundColor: backgroundColor, borderColor: borderColor }"
)
	.h-full.rounded-full(
		:class="animateFill && `transition-[width] duration-500`"
		:style="{ width: `${animateFill ? displayPercent : percent}%`, backgroundColor: fillColor }"
	)
</template>

<script>
export default {
	props: {
		backgroundColor: {
			type: String,
			required: false,
			default: "rgb(var(--murdr-border))"
		},
		fillColor: {
			type: String,
			required: false,
			default: "rgb(var(--murdr-teal))"
		},
		borderColor: {
			type: String,
			required: false,
			default: "rgb(var(--murdr-border))"
		},
		percentage: {
			type: Number,
			required: false,
			default: null
		},
		total: {
			type: Number,
			required: false,
			default: null
		},
		used: {
			type: Number,
			required: false,
			default: null
		},
		animateFill: {
			type: Boolean,
			required: false,
			default: false
		}
	},

	data () {
		return {
			displayPercent: 0
		}
	},

	computed: {
		percent () {
			if (this.percentage !== null) {
				return Math.min(100, Math.max(0, this.percentage * 100))
			}
			if (this.total) {
				return Math.min(100, Math.max(0, (this.used / this.total) * 100))
			}
			return 0
		}
	},

	watch: {
		percent: {
			immediate: true,
			handler (val) {
				requestAnimationFrame(() => {
					this.displayPercent = val
				})
			}
		}
	}
}
</script>
