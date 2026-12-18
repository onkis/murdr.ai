<template lang="pug">
textarea.text-base.resize-none.overflow-y-auto(
  v-model="textValue"
  @input='autoResize("tgtextarea")'
	:placeholder="placeholder"
	:name="name"
	class="focus:ring-0"
	ref="tgtextarea"
)
</template>
<script>
export default {
	emits: ["update:modelValue"],
	components: {},
	props: {
		modelValue: {
			type: String,
			required: true,
			default: ""
		},
		placeholder: {
			type: String,
			default: ""
		},
		name: {
			type: String,
			default: ""
		},
		minHeight: {
			type: Number,
			default: 0
		},
		maxHeight: {
			type: Number,
			default: 350
		}
	},
	data () {
		return {
			textValue: this.modelValue
		}
	},
	watch: {
		modelValue (newValue) {
			this.textValue = newValue
		},
		textValue (newValue) {
			this.$emit("update:modelValue", newValue)
			this.autoResize("tgtextarea")
		}
	},
	mounted () {
		this.autoResize("tgtextarea")
	},
	methods: {
		autoResize (ref) {
			this.$nextTick(() => {
				const textarea = this.$refs?.[ref]

				// Reset the height to shrink back if text is deleted
				textarea.style.height = "auto"

				// Determine the new height (either the content's scrollHeight or the maxHeight)
				let newHeight = Math.min(textarea.scrollHeight, this.maxHeight)

				if (this.minHeight < this.maxHeight) {
					newHeight = Math.max(newHeight, this.minHeight)
				}

				// Set the new height
				textarea.style.height = `${newHeight}px`

				// Apply scrolling if the content's scrollHeight exceeds the maxHeight
				textarea.style.overflowY = textarea.scrollHeight > this.maxHeight ? "auto" : "hidden"
			})
		}
	}
}
</script>
<style scoped>
</style>
