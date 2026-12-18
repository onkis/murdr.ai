<template lang="pug">
.relative.overflow-hidden(
	:class=`[
		heightBehaviour === "min" ? "flex flex-col min-h-0 max-h-full" : "grow",
		shouldIncludePaddingContainer && "p-4 bg-murdr-feather rounded-xl border border-murdr-border"
	]`
)

	div(
		:class=`[
			heightBehaviour === "min" ? "flex flex-col min-h-0" : "absolute inset-0 flex flex-col p-4"
		]`
	)

		.min-h-content.max-h-full.overflow-auto.thin-scrollbar(
			ref="tableScrollArea"
			@mouseleave="hoveredIndex = null"
		)
			.grid.sticky.top-0.z-10.bg-murdr-feather.border-b.border-murdr-border.text-murdr-muted.text-xs.font-semibold(
				:style="gridStyle"
			)

				//- ✅ Select All Checkbox
				.p-2.text-left(
					v-if="selectable"
					:style="checkboxStickyStyle()"
				)
					.flex.items-center.relative(
						v-if="!crossPageSelection"
					)
						input.rounded.cursor-pointer(
							@click="handleTopSelectClick()"
							:checked="pageItemsSelectedCount"
							type="checkbox"
							class="w-3.5 h-3.5"
						)

					.flex.items-center.h-full(
						v-else
					)
						.relative.cursor-pointer.rounded
							input.rounded.cursor-pointer(
								:checked="(topCheckboxState === 'checked')"
								:indeterminate="topCheckboxState === 'indeterminate'"
								ref="TopCheckbox"
								type="checkbox"
								class="w-3.5 h-3.5"
							)
							.absolute.inset-0.rounded.cursor-pointer(
								@click="handleClickTopCheckbox()"
								class="w-3.5 h-3.5"
							)

						.relative(
							ref="DropdownEllipsis"
						)
							EllipsisVerticalIcon.w-4.h-4.flex-none.cursor-pointer.ring-blue-600.rounded-full(
								@click.stop="toggleDropdown()"
								class="hover:scale-[1.15] transition-all duration-150 active:ring-2 active:ring-offset-1"
							)

						//- 📝 Dropdown Menu (teleported so the scroll container's overflow clipping can't hide it)
						teleport(to="body")
							.fixed.border.border-murdr-border.rounded-xl.shadow-2xl.overflow-hidden.z-20(
								v-if="showSelectDropdown"
								ref="SelectDropdown"
								:style="{ top: dropdownPosition.top, left: dropdownPosition.left }"
							)
								.flex.flex-col.py-1.bg-murdr-feather.font-medium.text-xs.text-murdr-muted.tracking-wide
									//- Select All
									.flex.items-center.cursor-pointer.px-3.text-nowrap(
										v-if="dropdownConfig?.select_all"
										@click="handleSelectAllGlobal"
										class="gap-x-1.5 py-1.5 transition-colors duration-150 hover:bg-murdr-active hover:text-murdr-bone"
									)
										CheckCircleIcon.w-4.h-4.flex-none
										span.select-none Select All

									//- Select Page
									.flex.items-center.cursor-pointer.px-3.text-nowrap(
										v-if="dropdownConfig?.select_page"
										@click="handleSelectAllInPage"
										class="gap-x-1.5 py-1.5 transition-colors duration-150 hover:bg-murdr-active hover:text-murdr-bone"
									)
										CheckCircleIcon.w-4.h-4.flex-none
										span.select-none Select Page

									.w-full.h-px.bg-murdr-border(
										v-if="dropdownConfig?.show_divider"
										class="my-0.5"
									)

									//- Deselect All
									.flex.items-center.cursor-pointer.px-3.text-nowrap(
										v-if="dropdownConfig?.deselect_all"
										@click="handleDeselectAllGlobal"
										class="gap-x-1.5 py-1.5 hover:bg-murdr-active hover:text-murdr-bone transition-colors"
									)
										MinusCircleIcon.w-4.h-4.flex-none
										span.select-none Deselect All

									//- Deselect Page
									.flex.items-center.cursor-pointer.px-3.text-nowrap(
										v-if="dropdownConfig?.deselect_page"
										@click="handleDeselectAllInPage"
										class="gap-x-1.5 py-1.5 hover:bg-murdr-active hover:text-murdr-bone transition-colors"
									)
										MinusCircleIcon.w-4.h-4.flex-none
										span.select-none Deselect Page

				.px-3.py-3.text-left.font-semibold(
					v-for="(column, index) in primaryColumns"
					:key="column.key"
					:class="[isFixedBoundary(index) && 'border-r border-murdr-border', column.sortable && 'cursor-pointer hover:bg-murdr-active hover:text-murdr-bone']"
					class="transition-colors"
					:style="stickyStyle(column, index, hoveredHeaderKey === column.key && column.sortable)"
					@mouseenter="hoveredHeaderKey = column.key"
					@mouseleave="hoveredHeaderKey = null"
					@click="toggleSort(column)"
				)
					.flex.items-center.gap-x-1
						span.select-none {{ column.label }}
						component.w-4.h-4(
							v-if="column.sortable"
							:is="sortIcon(column)"
							:class="sortBy === column.key ? 'text-murdr-bone' : 'text-murdr-subtle'"
						)

				//- 🧯 Spacer: absorbs leftover width so fixedRight columns land flush right
				div(
					v-if="fixedRightColumns.length"
				)

				.px-3.py-3.text-left.font-semibold(
					v-for="(column, i) in fixedRightColumns"
					:key="column.key"
					:class="[!shouldHideFixedRightVerticalLine && isFixedRightBoundary(primaryColumns.length + i) && 'border-l border-murdr-border', column.sortable && 'cursor-pointer hover:bg-murdr-active hover:text-murdr-bone']"
					class="transition-colors"
					:style="stickyStyle(column, primaryColumns.length + i, hoveredHeaderKey === column.key && column.sortable)"
					@mouseenter="hoveredHeaderKey = column.key"
					@mouseleave="hoveredHeaderKey = null"
					@click="toggleSort(column)"
				)
					.flex.items-center.gap-x-1
						span.select-none {{ column.label }}
						component.w-4.h-4(
							v-if="column.sortable"
							:is="sortIcon(column)"
							:class="sortBy === column.key ? 'text-murdr-bone' : 'text-murdr-subtle'"
						)

			//- Loading State
			.grid.place-content-center.w-full.rounded-xl.h-44.text-murdr-muted(
				v-if="showLoadingState"
			)
				.text-sm Loading...

			//- Empty State
			.grid.place-content-center.w-full.rounded-xl.h-44.text-murdr-muted(
				v-else-if="showEmptyState && emptyStateMessage && !displayItems.length"
			)
				.text-sm {{ emptyStateMessage || 'No items to display' }}

			.grid.bg-murdr-feather.text-murdr-bone.text-sm.font-normal(
				v-else
				:style="gridStyle"
			)
				template(
					v-for="(row, index) in displayItems"
					:key="keyFor(row, index)"
				)
					//- ✅ Select Checkbox Cell
					.px-3(
						v-if="selectable && !isRowReady(row)"
						class="py-3.5"
						:class="[!isLastRow(index) && 'border-b border-murdr-border']"
						:style="checkboxStickyStyle()"
					)
					transition(
						v-else-if="selectable"
						enter-active-class="transition-all"
						enter-from-class="opacity-0 translate-y-4"
						enter-to-class=""
					)
						div(
							:class="['px-3 py-3.5 flex items-center', !isLastRow(index) && 'border-b border-murdr-border', rowsClickable && 'cursor-pointer']"
							:style="checkboxStickyStyle()"
							@mouseenter="hoveredIndex = index"
							@click="_handleSingleClick(index, $event)"
							@dblclick="_handleDoubleClick(index, $event)"
						)
							input.rounded.cursor-pointer.text-murdr-violet.ring-transparent(
								@click.stop="handleSelectClick(idFor(row))"
								:checked="selectedItems[idFor(row)]"
								type="checkbox"
								class="w-3.5 h-3.5 transition-all duration-150 focus:ring-transparent active:scale-110"
							)
					template(
						v-for="(column, columnIndex) in primaryColumns"
						:key="column.key"
					)
						.px-3(
							v-if="!isRowReady(row)"
							class="py-3.5"
							:class="[isFixedBoundary(columnIndex) && 'border-r border-murdr-border', !isLastRow(index) && 'border-b border-murdr-border']"
							:style="stickyStyle(column, columnIndex)"
							@mouseenter="hoveredIndex = index"
						)
						transition(
							v-else
							enter-active-class="transition-all"
							enter-from-class="opacity-0 translate-y-4"
							enter-to-class=""
						)
							div(
								:class="[column.cellClass || 'px-3 py-3.5 place-content-center', isFixedBoundary(columnIndex) && 'border-r border-murdr-border', !isLastRow(index) && 'border-b border-murdr-border', rowsClickable && 'cursor-pointer']"
								:style="[{ transitionDelay: column.delay ? `${column.delay}ms` : null }, stickyStyle(column, columnIndex)]"
								@mouseenter="hoveredIndex = index"
								@click="_handleSingleClick(index, $event)"
								@dblclick="_handleDoubleClick(index, $event)"
							)
								slot(
									:name="column.key"
									:row="row"
									:index="index"
									:column="column"
									:is-hovered="hoveredIndex === index"
								)
									| {{ row[column.key] }}

					//- 🧯 Spacer: absorbs leftover width so fixedRight columns land flush right
					div(
						v-if="fixedRightColumns.length"
						:class="[!isLastRow(index) && 'border-b border-murdr-border']"
						@mouseenter="hoveredIndex = index"
					)

					template(
						v-for="(column, i) in fixedRightColumns"
						:key="column.key"
					)
						.px-3(
							v-if="!isRowReady(row)"
							class="py-3.5"
							:class="[!shouldHideFixedRightVerticalLine && isFixedRightBoundary(primaryColumns.length + i) && 'border-l border-murdr-border', !isLastRow(index) && 'border-b border-murdr-border']"
							:style="stickyStyle(column, primaryColumns.length + i)"
							@mouseenter="hoveredIndex = index"
						)
						transition(
							v-else
							enter-active-class="transition-all"
							enter-from-class="opacity-0 translate-y-4"
							enter-to-class=""
						)
							div(
								:class="[column.cellClass || 'px-3 py-3.5 place-content-center', !shouldHideFixedRightVerticalLine && isFixedRightBoundary(primaryColumns.length + i) && 'border-l border-murdr-border', !isLastRow(index) && 'border-b border-murdr-border', rowsClickable && 'cursor-pointer']"
								:style="[{ transitionDelay: column.delay ? `${column.delay}ms` : null }, stickyStyle(column, primaryColumns.length + i)]"
								@mouseenter="hoveredIndex = index"
								@click="_handleSingleClick(index, $event)"
								@dblclick="_handleDoubleClick(index, $event)"
							)
								slot(
									:name="column.key"
									:row="row"
									:index="index"
									:column="column"
									:is-hovered="hoveredIndex === index"
								)
									| {{ row[column.key] }}
	slot(name="pagination")
</template>

<script>
import { ChevronUpIcon, ChevronDownIcon, ChevronUpDownIcon } from "@heroicons/vue/20/solid"
import { EllipsisVerticalIcon } from "@heroicons/vue/24/solid"
import { CheckCircleIcon, MinusCircleIcon } from "@heroicons/vue/24/outline"

const SELECT_COLUMN_WIDTH = 48
// Sticky/fixed header cells need an opaque hover background (to keep occluding
// scrolled content), so this is a solid color approximating the same soft
// blend as the hover used on non-sticky header cells; a CSS variable so it
// follows the light/dark theme.
const HEADER_HOVER_BG = "rgb(var(--murdr-active))"

export default {
	components: {
		EllipsisVerticalIcon,
		CheckCircleIcon,
		MinusCircleIcon
	},
	emits: ["sortChanged", "selectAll", "itemsSelect", "itemsUnselect", "rowClicked", "rowDoubleClicked"],
	props: {
		columns: {
			type: Array,
			required: true
		},
		rows: {
			type: Array,
			default: () => []
		},
		items: {
			type: Array,
			default: () => []
		},
		rowKey: {
			type: String,
			default: null
		},
		staggerKey: {
			type: String,
			default: null
		},
		columnOverflow: {
			type: Boolean,
			default: false
		},
		minColumnWidth: {
			type: String,
			default: "160px"
		},
		shouldIncludePaddingContainer: {
			type: Boolean,
			default: true
		},
		shouldHideFixedRightVerticalLine: {
			type: Boolean,
			default: true
		},
		// "fill" (default) stretches the table to fill its parent — the
		// parent must give it a definite height (e.g. a flex-grow ancestor),
		// since internally this mode positions the table absolutely to fill
		// its root. "min" instead sizes the table to its content, capped at
		// its parent's available height (via max-height), scrolling
		// internally once content exceeds that — use this when the table
		// sits in a container that should shrink-wrap short content instead
		// of always stretching to the bottom of the page.
		heightBehaviour: {
			type: String,
			default: "fill",
			validator: v => ["fill", "min"].includes(v)
		},

		// DataTable-parity props
		selectable: { type: Boolean, default: false },
		dataTableName: { type: String, default: null },
		canShowDropdown: { type: Boolean, default: false },
		defaultSelectAll: { type: Boolean, default: false },
		crossPageSelection: { type: Boolean, default: false },
		emptyStateMessage: { type: String, default: null },
		showEmptyState: { type: Boolean, default: false },
		showLoadingState: { type: Boolean, default: false },
		showLoadingPlaceholder: { type: Boolean, default: false },
		sortBy: { type: String, default: null },
		sortOrder: { type: String, default: "asc" },
		striped: { type: Boolean, default: true },
		hoverShadow: { type: Boolean, default: true },
		rowsClickable: { type: Boolean, default: false },
		highlightedRowIdx: { type: Number, default: null }
	},
	data () {
		return {
			hoveredIndex: null,
			hoveredHeaderKey: null,

			// Selection state (mirrors DataTable.vue)
			selectAllLocal: false,
			selectedItems: {},
			unselectedItems: {},
			itemsMap: {},
			displayItems: [],
			clickTimeout: null,
			showSelectDropdown: false,
			dropdownPosition: { top: "0px", left: "0px" }
		}
	},
	mounted () {
		this.selectAllLocal = this.defaultSelectAll

		if (this.resolvedRows?.length) {
			this._setItems([...this.resolvedRows])
		}
	},
	unmounted () {
		document.removeEventListener("click", this._handleClickEventWhileDropdownIsOpen, true)
	},
	watch: {
		resolvedRows (newItems) {
			this._setItems(newItems)
		},
		defaultSelectAll (newVal, oldVal) {
			if (newVal) {
				this.selectAll()
			} else if (newVal === false && oldVal === true) {
				this.handleDeselectAllGlobal()
			}

			this.selectAllLocal = newVal
		},
		/*
		 * Changing Table Identity
		 * A different table identity starts with an empty selection.
		 */
		dataTableName () {
			this.selectedItems = {}
			this.unselectedItems = {}
		}
	},
	computed: {
		resolvedRows () {
			return (this.items && this.items.length) ? this.items : this.rows
		},
		// fixedRight columns must actually be the trailing columns for sticky-right
		// positioning to land them at the true right edge, so split them out for
		// rendering (relative order within each group is preserved).
		primaryColumns () {
			return this.columns.filter((column) => !column.fixedRight)
		},
		fixedRightColumns () {
			return this.columns.filter((column) => column.fixedRight)
		},
		orderedColumns () {
			return [...this.primaryColumns, ...this.fixedRightColumns]
		},
		gridStyle () {
			const widths = []
			if (this.selectable) { widths.push(`${SELECT_COLUMN_WIDTH}px`) }

			if (!this.columnOverflow) {
				widths.push(...this.orderedColumns.map((column) => column.width || "minmax(0, 1fr)"))

				return { gridTemplateColumns: widths.join(" ") }
			}

			widths.push(...this.primaryColumns.map((column) => column.width || `minmax(${column.minWidth || this.minColumnWidth}, 1fr)`))

			// Absorbs leftover width (e.g. when every primary column has a fixed
			// width) so fixedRight columns land flush against the true right edge
			// of the scroll container, instead of just after the last primary
			// column with dead space beyond it.
			if (this.fixedRightColumns.length) {
				widths.push("minmax(0, 1fr)")
			}

			widths.push(...this.fixedRightColumns.map((column) => column.width || `minmax(${column.minWidth || this.minColumnWidth}, 1fr)`))

			return {
				gridTemplateColumns: widths.join(" "),
				width: "max-content",
				minWidth: "100%"
			}
		},
		pageItemsSelectedCount () {
			let i = 0
			this.displayItems.forEach(item => {
				if (this.selectedItems[this.idFor(item)]) { i += 1 }
			})

			return i
		},
		topCheckboxState () {
			const unselectedCount = Object.keys(this.unselectedItems)?.length || 0
			const selectedCount = Object.keys(this.selectedItems)?.length || 0
			const itemsInPageCount = this.resolvedRows?.length || 0

			if (this.selectAllLocal && !unselectedCount) {
				return "checked"
			} else if (!this.selectAllLocal && (selectedCount === itemsInPageCount) && itemsInPageCount) {
				return "checked"
			} else if (
				(this.selectAllLocal && unselectedCount) ||
				(!this.selectAllLocal && selectedCount)
			) {
				return "indeterminate"
			} else {
				return "unchecked"
			}
		},
		dropdownConfig () {
			const selectedItemsCount = Object?.keys(this.selectedItems)?.length || 0
			const unselectedItemsCount = Object?.keys(this.unselectedItems)?.length || 0
			const itemsInPageCount = this.resolvedRows?.length || 0

			let selectedItemsInPageCount = 0
			this.displayItems.forEach(item => {
				if (this.selectedItems[this.idFor(item)]) {
					selectedItemsInPageCount++
				}
			})

			const select_all = (unselectedItemsCount || !this.selectAllLocal)
			const select_page = (selectedItemsInPageCount !== itemsInPageCount)
			const deselect_all = (this.selectAllLocal || selectedItemsCount)
			const deselect_page = selectedItemsCount
			const show_divider = (select_all || select_page) && (deselect_all || deselect_page)

			return {
				select_all,
				select_page,

				show_divider,

				deselect_all,
				deselect_page
			}
		}
	},
	methods: {
		keyFor (row, index) {
			if (this.rowKey && row?.[this.rowKey] !== undefined) {
				return row[this.rowKey]
			}

			return index
		},
		idFor (row) {
			return this.rowKey ? row?.[this.rowKey] : row?.id
		},
		isRowReady (row) {
			return this.staggerKey ? !!row?.[this.staggerKey] : true
		},
		isLastRow (index) {
			return index === this.displayItems.length - 1
		},
		toggleSort (column) {
			if (!column.sortable) {
				return
			}

			let sortOrder
			if (this.sortBy === column.key) {
				sortOrder = this.sortOrder === "asc" ? "desc" : "asc"
			} else {
				sortOrder = "asc"
			}

			this.$emit("sortChanged", { sortBy: column.key, sortOrder })
		},
		sortIcon (column) {
			if (this.sortBy !== column.key) {
				return ChevronUpDownIcon
			}

			return this.sortOrder === "asc" ? ChevronUpIcon : ChevronDownIcon
		},
		fixedOffset (index) {
			let offset = this.selectable ? SELECT_COLUMN_WIDTH : 0
			for (let i = 0; i < index; i++) {
				const column = this.orderedColumns[i]
				if (column.fixed) {
					offset += parseInt(column.width || column.minWidth || this.minColumnWidth, 10) || 0
				}
			}

			return offset
		},
		isFixedBoundary (index) {
			const column = this.orderedColumns[index]
			const next = this.orderedColumns[index + 1]

			return this.columnOverflow && !!column?.fixed && !next?.fixed
		},
		fixedRightOffset (index) {
			let offset = 0
			for (let i = this.orderedColumns.length - 1; i > index; i--) {
				const column = this.orderedColumns[i]
				if (column.fixedRight) {
					offset += parseInt(column.width || column.minWidth || this.minColumnWidth, 10) || 0
				}
			}

			return offset
		},
		isFixedRightBoundary (index) {
			const column = this.orderedColumns[index]
			const prev = this.orderedColumns[index - 1]

			return this.columnOverflow && !!column?.fixedRight && !prev?.fixedRight
		},
		stickyStyle (column, index, isHovered = false) {
			if (!this.columnOverflow || (!column.fixed && !column.fixedRight)) {
				return null
			}

			if (column.fixedRight) {
				return {
					position: "sticky",
					right: `${this.fixedRightOffset(index)}px`,
					zIndex: 5,
					backgroundColor: isHovered ? HEADER_HOVER_BG : "inherit"
				}
			}

			return {
				position: "sticky",
				left: `${this.fixedOffset(index)}px`,
				zIndex: 5,
				backgroundColor: isHovered ? HEADER_HOVER_BG : "inherit"
			}
		},
		checkboxStickyStyle (isHovered = false) {
			if (!this.columnOverflow) {
				return null
			}

			return {
				position: "sticky",
				left: "0px",
				zIndex: 6,
				backgroundColor: isHovered ? HEADER_HOVER_BG : "inherit"
			}
		},

		/*
		 * Selection (mirrors DataTable.vue)
		 */
		emitSelection () {
			const selectedItems = []
			const selectedItemIds = []
			const pageUnselectedItems = []
			const pageUnselectedItemIds = []

			for (const item of this.displayItems) {
				const id = this.idFor(item)
				if (this.selectedItems[id]) {
					selectedItemIds.push(id)
					selectedItems.push(item)
				} else {
					pageUnselectedItemIds.push(id)
					pageUnselectedItems.push(item)
				}
			}

			// total items on page
			const totalItems = this.displayItems.length

			this.$emit("selectAll", this.selectAllLocal)
			this.$emit("itemsSelect", { selectedItems, selectedItemIds, totalItems, globalSelectedItems: this.selectedItems })
			this.$emit("itemsUnselect", { pageUnselectedItems, pageUnselectedItemIds, globalUnselectedItems: this.unselectedItems })
		},
		handleSelectClick (id) {
			if (this.selectedItems[id]) {
				if (this.defaultSelectAll || this.selectAllLocal) { this.unselectedItems[id] = this.itemsMap[id] }
				delete this.selectedItems[id]
			} else {
				this.selectedItems[id] = this.itemsMap[id]
				delete this.unselectedItems[id]
			}
			this.emitSelection()
		},
		handleClickTopCheckbox () {
			if (this.selectAllLocal) {
				/*
				 * Currently in select all state
				 * remove all items and remove select all state
				 */
				const newSelectAll = !this.selectAllLocal
				this.selectAllLocal = newSelectAll
				if (!newSelectAll) {
					this._removeAllItems()
				}
			} else {
				/*
				 * We are not in "select all state"
				 * Select / Deselect Everyone in the current page
				 */
				this.handleTopSelectClick()
			}

			this.emitSelection()
		},
		_handleClickEventWhileDropdownIsOpen (evt) {
			const isClickingEllipsis = this.$refs?.DropdownEllipsis?.contains(evt?.target)

			if (isClickingEllipsis) { return }

			if (!this.$refs?.SelectDropdown?.contains(evt?.target)) {
				this.showSelectDropdown = false
				document.removeEventListener("click", this._handleClickEventWhileDropdownIsOpen, true)
			} else {
				this.showSelectDropdown = false
			}
		},
		selectAll () {
			this.selectAllLocal = true
			this.unselectedItems = {}
			this._selectItemsInPage()
			this.emitSelection()
		},
		unselectAll () {
			this.selectAllLocal = false
			this.unselectedItems = {}
			this._removeAllItems()
			this.emitSelection()
		},

		/*
		 * DROPDOWN SELECT
		 */
		handleSelectAllInPage () {
			this.showSelectDropdown = false
			this._selectItemsInPage()
			this.emitSelection()
		},
		handleDeselectAllInPage () {
			this.showSelectDropdown = false
			this._unselectItemsInPage()
			this.emitSelection()
		},
		handleSelectAllGlobal () {
			this.selectAllLocal = true
			this.showSelectDropdown = false

			this._removeAllItems()
			this._selectItemsInPage()
			this.emitSelection()
		},
		handleDeselectAllGlobal () {
			this.showSelectDropdown = false

			this.unselectAll()
			this.emitSelection()
		},
		scrollToTop () {
			this.$refs.tableScrollArea.scrollTop = 0
		},

		/*
		 * DROPDOWN SELECT
		 */
		handleTopSelectClick () {
			/* Header Checkbox applies to all items in the current page of the table */
			let SHOULD_SELECT_ALL = true
			if (this.pageItemsSelectedCount) {
				SHOULD_SELECT_ALL = false
			}
			if (!SHOULD_SELECT_ALL) {
				this._unselectItemsInPage()
			} else {
				this._selectItemsInPage()
			}

			this.emitSelection()
		},
		toggleDropdown () {
			this.showSelectDropdown = !this.showSelectDropdown

			if (this.showSelectDropdown) {
				const rect = this.$refs.DropdownEllipsis?.getBoundingClientRect()
				if (rect) {
					this.dropdownPosition = { top: `${rect.bottom + 8}px`, left: `${rect.left}px` }
				}

				document.addEventListener("click", this._handleClickEventWhileDropdownIsOpen, true)
			} else {
				document.removeEventListener("click", this._handleClickEventWhileDropdownIsOpen, true)
			}
		},

		/*
		 * Helper Functions
		 */
		_setItems (newItems) {
			this._buildItemsMap()
			// Table is configured to default select everyone
			if (this.defaultSelectAll || this.selectAllLocal) {
				/* Every page is fully selected... UNLESS there is an unselected item */
				this.selectedItems = {}
				newItems.forEach(item => {
					const id = this.idFor(item)
					if (!this.unselectedItems[id]) {
						this.selectedItems[id] = item
					}
				})
			}

			this.displayItems = [...newItems]
			this.emitSelection()
		},
		_unselectItemsInPage () {
			/* Un-Select All Items On The Current Page  */
			for (const item of this.displayItems) {
				const id = this.idFor(item)
				this.unselectedItems[id] = item
				delete this.selectedItems[id]
			}
		},
		_selectItemsInPage () {
			/* Select All The Items On The Current Page */
			for (const item of this.displayItems) {
				const id = this.idFor(item)
				delete this.unselectedItems[id]
				this.selectedItems[id] = item
			}
		},
		_removeAllItems () {
			this.selectedItems = {}
		},
		_buildItemsMap () {
			this.itemsMap = this.resolvedRows.reduce((acc, item) => {
				acc[this.idFor(item)] = item
				return acc
			}, {})
		},
		_handleSingleClick (index, $event) {
			if (!this.rowsClickable) { return }

			// Clear any existing timeout to ensure it doesn't fire if double-click occurs
			clearTimeout(this.clickTimeout)
			// Set a timeout to differentiate between single and double clicks
			this.clickTimeout = setTimeout(() => {
				this.$emit("rowClicked", { index, $event })
			}, 200)
		},
		_handleDoubleClick (index, $event) {
			if (!this.rowsClickable) { return }

			// Clear the timeout to prevent single-click action from firing
			clearTimeout(this.clickTimeout)
			this.$emit("rowDoubleClicked", { index, $event })
		}
	}
}
</script>
<style scoped>
</style>
