<template lang="pug">
span {{ format(displayValue) }}
</template>

<script>
// Renders `value`, animating from the previous displayed value up (or down)
// to the new one over a short duration. Re-mounting this component (e.g. a
// v-if/v-else swap) starts the count from 0, which is what gives the stat
// cards their "tick up" feel every time they appear.
export default {
	props: {
		value: {
			type: Number,
			default: 0
		},
		duration: {
			type: Number,
			default: 350
		},
		format: {
			type: Function,
			default: n => String(n)
		}
	},
	data () {
		return {
			displayValue: 0,
			rafId: null
		}
	},
	watch: {
		value: {
			immediate: true,
			handler (newVal, oldVal) {
				this._animateTo(Number(newVal) || 0, Number(oldVal) || 0)
			}
		}
	},
	beforeUnmount () {
		if (this.rafId) {
			cancelAnimationFrame(this.rafId)
		}
	},
	methods: {
		_animateTo (target, from) {
			if (this.rafId) {
				cancelAnimationFrame(this.rafId)
			}

			const delta = target - from
			if (!delta) {
				this.displayValue = target
				return
			}

			const start = performance.now()
			const tick = now => {
				const t = Math.min(1, (now - start) / this.duration)
				const eased = 1 - Math.pow(1 - t, 2) // ease-out, quick at the end
				this.displayValue = Math.round(from + delta * eased)

				if (t < 1) {
					this.rafId = requestAnimationFrame(tick)
				} else {
					this.displayValue = target
					this.rafId = null
				}
			}
			this.rafId = requestAnimationFrame(tick)
		}
	}
}
</script>
