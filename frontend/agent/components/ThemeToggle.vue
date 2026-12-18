<template lang="pug">
.theme-toggle.flex.items-center.rounded-lg.border.border-murdr-border.bg-murdr-feather(
	role="radiogroup"
	aria-label="Theme"
	class="p-0.5 gap-x-0.5"
)
	button.flex-1.inline-flex.items-center.justify-center.rounded-md.transition-colors.duration-150(
		v-for="option in options"
		:key="option.value"
		type="button"
		role="radio"
		class="h-7"
		:class="preference === option.value ? 'bg-murdr-active text-murdr-bone' : 'text-murdr-subtle hover:text-murdr-bone'"
		:aria-checked="preference === option.value ? 'true' : 'false'"
		:aria-label="option.label"
		:title="option.label"
		:data-theme-option="option.value"
		@click="choose(option.value)"
	)
		component.w-4.h-4(:is="option.icon")
</template>

<script>
import { markRaw } from "vue"
import { ComputerDesktopIcon, MoonIcon, SunIcon } from "@heroicons/vue/20/solid"
import { getThemePreference, setThemePreference, watchSystemTheme } from "../theme.js"

export default {
	name: "ThemeToggle",

	data () {
		return {
			preference: getThemePreference(),
			options: [
				{ value: "light", label: "Light theme", icon: markRaw(SunIcon) },
				{ value: "dark", label: "Dark theme", icon: markRaw(MoonIcon) },
				{ value: "system", label: "Match system theme", icon: markRaw(ComputerDesktopIcon) }
			]
		}
	},

	mounted () {
		this.stopWatching = watchSystemTheme()
	},

	beforeUnmount () {
		this.stopWatching?.()
	},

	methods: {
		choose (value) {
			this.preference = value
			setThemePreference(value)
		}
	}
}
</script>
