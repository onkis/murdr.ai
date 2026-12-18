<template lang="pug">
.rounded-full.overflow-hidden(:class="trackClass")
	.h-full.rounded-full.transition-all.duration-500.ease-out(:class="barClass" :style="{ width: displayPct + '%' }")
</template>

<script>
// A progress bar that fills up from 0% to `pct` on mount, then smoothly
// glides to whatever new `pct` it's given afterward (e.g. on a data refresh).
export default {
	props: {
		pct: {
			type: Number,
			default: 0
		},
		barClass: {
			type: String,
			default: ""
		},
		trackClass: {
			type: String,
			default: "bg-murdr-border"
		}
	},
	data () {
		return {
			displayPct: 0
		}
	},
	watch: {
		pct (newVal) {
			this.displayPct = newVal
		}
	},
	mounted () {
		// displayPct starts at 0 and is already painted at that value by the
		// time this runs. Waiting two frames before setting the real value
		// guarantees the browser has committed the 0% paint first, so the
		// width transition to `pct` actually has something to animate from —
		// changing it in the same tick as the initial render wouldn't animate.
		requestAnimationFrame(() => {
			requestAnimationFrame(() => {
				this.displayPct = this.pct
			})
		})
	}
}
</script>
