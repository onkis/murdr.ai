<template lang="pug">
.inline-flex.items-center.select-none(:class="wordmark ? 'gap-x-2' : ''")
	//- Three crows on the wire (light/hero mark)
	svg(
		v-if="variant === 'wire'"
		:width="size"
		:height="size"
		viewBox="0 0 64 64"
		role="img"
		:aria-label="wordmark ? undefined : 'murdr.ai'"
		:aria-hidden="wordmark ? 'true' : undefined"
	)
		path(d="M3 44 Q32 50 61 44" stroke="#7C6CF2" stroke-width="2.2" fill="none" stroke-linecap="round")
		g(transform="translate(3 23.5) scale(0.42)")
			path(d="M14 40 C14 28 24 20 34 20 C40 20 44 23 46 27 L56 29 L47 32 C47 40 42 46 34 48 L24 50 L9 56 L16 46 C14 44 14 42 14 40 Z" :style="{ fill: wireCrowColor }")
			path(d="M30 48 L29 56 M36 47 L36 56" :style="{ stroke: wireCrowColor }" stroke-width="3" stroke-linecap="round")
			circle(cx="40" cy="26" r="2.6" fill="#3FB8AF")
		g(transform="translate(19 12) scale(0.6)")
			path(d="M14 40 C14 28 24 20 34 20 C40 20 44 23 46 27 L56 29 L47 32 C47 40 42 46 34 48 L24 50 L9 56 L16 46 C14 44 14 42 14 40 Z" :style="{ fill: wireCrowColor }")
			path(d="M30 48 L29 56 M36 47 L36 56" :style="{ stroke: wireCrowColor }" stroke-width="3" stroke-linecap="round")
			circle(cx="40" cy="26" r="2.6" fill="#3FB8AF")
		g(transform="translate(41 23.5) scale(0.42)")
			path(d="M14 40 C14 28 24 20 34 20 C40 20 44 23 46 27 L56 29 L47 32 C47 40 42 46 34 48 L24 50 L9 56 L16 46 C14 44 14 42 14 40 Z" :style="{ fill: wireCrowColor }")
			path(d="M30 48 L29 56 M36 47 L36 56" :style="{ stroke: wireCrowColor }" stroke-width="3" stroke-linecap="round")
			circle(cx="40" cy="26" r="2.6" fill="#3FB8AF")

	//- Single perched crow (v1 crow — sidebar, app icon, favicon)
	svg(
		v-else
		:width="size"
		:height="size"
		viewBox="0 0 64 64"
		role="img"
		:aria-label="wordmark ? undefined : 'murdr.ai'"
		:aria-hidden="wordmark ? 'true' : undefined"
	)
		path(d="M8 57 H56" stroke="#7C6CF2" stroke-width="2.5" stroke-linecap="round")
		path(d="M14 40 C14 28 24 20 34 20 C40 20 44 23 46 27 L56 29 L47 32 C47 40 42 46 34 48 L24 50 L9 56 L16 46 C14 44 14 42 14 40 Z" :style="{ fill: crowColor }")
		path(d="M30 48 L29 56 M36 47 L36 56" :style="{ stroke: crowColor }" stroke-width="2.4" stroke-linecap="round")
		path(d="M21 37 C27 32 35 32 42 36" stroke="#7C6CF2" stroke-width="2.4" stroke-linecap="round" fill="none")
		path(d="M19 43 C25 39 31 39 37 41" stroke="#3FB8AF" stroke-width="1.8" stroke-linecap="round" fill="none")
		circle(cx="40" cy="25.5" r="2.4" fill="#3FB8AF")

	span.font-display.font-bold.tracking-tight(
		v-if="wordmark"
		:class="wordmarkClass"
		:style="{ color: wordmarkColor }"
	)
		| murdr
		span(:style="{ color: aiColor }") .ai
</template>

<script>
export default {
	name: "MurdrLogo",
	props: {
		variant: {
			type: String,
			default: "crow",
			validator: v => ["crow", "wire"].includes(v)
		},
		// The background the logo sits on. "auto" follows the light/dark theme
		// through CSS variables (see core.css).
		surface: {
			type: String,
			default: "auto",
			validator: v => ["auto", "dark", "light"].includes(v)
		},
		size: {
			type: [Number, String],
			default: 34
		},
		wordmark: {
			type: Boolean,
			default: true
		},
		wordmarkClass: {
			type: String,
			default: "text-[21px] leading-none"
		}
	},
	computed: {
		// The single crow's body: lavender on dark, night on light.
		crowColor () {
			if (this.surface === "auto") { return "rgb(var(--murdr-logo-body))" }
			return this.surface === "light" ? "#0E0F13" : "#B9B2FF"
		},
		wireCrowColor () {
			return this.crowColor
		},
		wordmarkColor () {
			return this.crowColor
		},
		aiColor () {
			if (this.surface === "auto") { return "rgb(var(--murdr-logo-ai))" }
			return this.surface === "light" ? "#7C6CF2" : "#3FB8AF"
		}
	}
}
</script>
