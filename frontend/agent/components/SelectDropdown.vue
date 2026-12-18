<template lang="pug">
Listbox(
	v-model='selected'
	v-slot="{ open }"
	@update:modelValue="handleSelectionChange"
	:class="[noMinWidth ? '' : 'min-w-[120px]']"
	as='div'
)
	.relative
		ListboxButton.h-10.relative.w-full.cursor-pointer.rounded-lg.bg-murdr-feather.pl-3.pr-10.text-left.text-murdr-bone.ring-1.ring-inset.ring-murdr-border(
			ref="triggerButton"
			:class=`[
				open && 'ring-murdr-violet',
				"focus:outline-none focus:ring-murdr-violet py-1.5 sm:text-sm sm:leading-6 hover:border-murdr-border-strong"
			]`
			@click="handleButtonClick"
		)
			span.block.truncate.text-murdr-bone {{ selectedDisplay || selected?.[labelField] || placeholder }}
			span.pointer-events-none.absolute.inset-y-0.right-0.flex.items-center.pr-2
				ChevronDownIcon.h-5.w-5.text-murdr-muted(aria-hidden='true')

		Teleport(to="body" :disabled="!useFixed")
			transition(
				enter-active-class='transition ease-out duration-200'
				enter-from-class='transform opacity-0 scale-75'
				enter-to-class='transform opacity-100 scale-100'
				leave-active-class='transition ease-in duration-100'
				leave-from-class='transform opacity-10 scale-100'
				leave-to-class='transform opacity-0 scale-95'
			)
				ListboxOptions.rounded-xl.bg-murdr-feather.border.border-murdr-border.text-base.shadow-2xl.overflow-hidden(
					v-if="options.length > 0"
					:class=`[
						useFixed
							? 'fixed z-[200]'
							: openUpward
								? 'absolute z-10 min-w-full bottom-full mb-1'
								: 'absolute z-10 min-w-full top-full mt-1',
						{'max-w-full': !allowOverflowWidth}
					]`
					:style="useFixed ? dropdownStyle : {}"
					class='focus:outline-none sm:text-sm'
				)
					.p-2.relative(
						v-if="searchable"
					)
						FormInput.block(
							v-model="searchTerm"
							@keydown="handleKeyPress"
							:show-errors="false"

							name="search"
							placeholder="Search"
							ref="searchInput"
						)
						.pointer-events-none.absolute.inset-y-0.right-0.flex.items-center.pr-4
							MagnifyingGlassIcon.h-5.w-5.text-murdr-muted(aria-hidden='true')

					.overflow-auto.thin-scrollbar(
						:style="{ maxHeight: `${maxHeight}px` }"
					)
						ListboxOption(
							v-for='option in displayOptions'
							v-slot='{ active, selected }'
							:key='option?.[(valueField || keyField)]'
							:value='option'
							as='template'
						)
							div(
								v-if="$slots.option"
								@mouseenter="setLastHoveredOption(option)"
							)
								slot(
									:item="option"
									:active="active || lastHoveredOption?.[valueField] === option[valueField]"
									name="option"
								)
							li.text-murdr-bone.relative.select-none.py-2.pl-4.pr-4.cursor-pointer(
								v-else
								:class=`{
									'bg-murdr-active': active || lastHoveredOption?.[(valueField || keyField)] === option[(valueField || keyField)],
									'h-9': option?.name === "" // Empty option
								}`
							)
								span {{ option?.[labelField] }}
</template>

<script>
import { Listbox, ListboxButton, ListboxLabel, ListboxOption, ListboxOptions } from "@headlessui/vue"
import { ChevronDownIcon } from "@heroicons/vue/20/solid"
import { MagnifyingGlassIcon } from "@heroicons/vue/24/outline"
import { isEqual } from "lodash"
import FormInput from "./FormInput.vue"

export const shouldOpenUpward = ({ top, bottom }, viewportHeight, dropdownHeight) => {
	const spaceBelow = viewportHeight - bottom
	const spaceAbove = top
	return spaceBelow < dropdownHeight && spaceAbove > spaceBelow
}

export default {
	components: { FormInput, ChevronDownIcon, MagnifyingGlassIcon, Listbox, ListboxButton, ListboxLabel, ListboxOption, ListboxOptions },

	props: {
		placeholder: {
			type: String,
			required: false,
			default: "Select"
		},
		valueField: {
			type: String,
			required: false,
			default: "value"
		},
		keyField: { // Used when valueField is "" for object returns
			type: String,
			required: false,
			default: "value"
		},
		labelField: {
			type: String,
			required: false,
			default: "name"
		},
		options: {
			type: Array,
			required: true,
			default: () => []
		},
		searchable: {
			type: Boolean,
			required: false,
			default: false
		},
		selectedDisplay: {
			type: String,
			required: false,
			default: ""
		},
		allowOverflowWidth: {
			type: Boolean,
			required: false,
			default: true
		},
		maxHeight: {
			type: Number,
			required: false,
			default: 240
		},
		noMinWidth: {
			type: Boolean,
			required: false,
			default: false
		},
		useFixed: {
			type: Boolean,
			required: false,
			default: false
		},
		modelValue: {
			required: false,
			type: [String, Number, Object],
			default: null
		}
	},

	data () {
		return {
			selected: {},
			lastHoveredOption: null,
			searchTerm: "",
			isOpen: false,
			openUpward: false,
			dropdownStyle: {}
		}
	},

	mounted () {
		if (this.valueField === "") {
			this.selected = this.options.find(option => isEqual(option, this.modelValue)) || {}
		} else {
			this.selected = this.options.find(option => option[this.valueField] === this.modelValue) || {}
		}
	},

	watch: {
		modelValue (value) {
			if (this.valueField === "") {
				this.selected = this.options.find(option => isEqual(option, value)) || {}
			} else {
				this.selected = this.options.find(option => option[this.valueField] === value) || {}
			}
		},

		options: {
			handler (newOptions) {
				if (this.valueField === "") {
					this.selected = newOptions.find(option => isEqual(option, this.modelValue)) || {}
				} else {
					this.selected = newOptions.find(option => option[this.valueField] === this.modelValue) || {}
				}
			},
			deep: true
		}
	},

	computed: {
		displayOptions () {
			const { searchTerm } = this
			if (searchTerm) {
				return this.options.filter(option => (option[this.labelField].toLowerCase().includes(searchTerm.toLowerCase())))
			} else {
				return [...this.options]
			}
		}
	},

	methods: {
		handleSelectionChange (value) {
			this.searchTerm = ""
			this.isOpen = false
			if (this.valueField === "") {
				this.$emit("update:modelValue", value)
				this.$emit("selected", value)
			} else {
				this.$emit("update:modelValue", value?.[this.valueField])
				this.$emit("selected", value?.[this.valueField])
			}
		},

		handleButtonClick () {
			this.computeDropdownPosition()
			this.focusSearchInput()
		},

		computeDropdownPosition () {
			const el = this.$refs.triggerButton?.$el
			if (!el) { return }
			const rect = el.getBoundingClientRect()
			const searchHeight = this.searchable ? 56 : 0
			const optionsHeight = Math.min(this.maxHeight, this.displayOptions.length * 36)
			const dropdownHeight = optionsHeight + searchHeight + 8
			this.openUpward = shouldOpenUpward(rect, window.innerHeight, dropdownHeight)

			if (this.useFixed) {
				this.dropdownStyle = this.openUpward
					? {
						bottom: `${window.innerHeight - rect.top + 4}px`,
						left: `${rect.left}px`,
						width: `${rect.width}px`
					}
					: {
						top: `${rect.bottom + 4}px`,
						left: `${rect.left}px`,
						width: `${rect.width}px`
					}
			}
		},

		focusSearchInput () {
			if (!this.searchable) { return }

			const that = this

			if (this.isOpen) {
				this.isOpen = false
				this.searchTerm = ""
				return
			}

			this.isOpen = true

			// The search input is not rendered if there are no options to select
			if (this.options.length === 0) { return }
			setTimeout(() => {
				that.$refs.searchInput.focus()
			}, 200)
		},

		handleKeyPress (e) {
			if (e.key === "Escape") {
				this.isOpen = false
				this.searchTerm = ""

			} else {
				e.stopPropagation()
			}
		},

		setLastHoveredOption (option) {
			this.lastHoveredOption = option
		}
	}
}
</script>

<style scoped></style>
