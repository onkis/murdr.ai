<template lang="pug">
#AgentContextManagementPage.flex.flex-col.gap-y-4.h-full.pb-4
	.sticky.z-10.w-full.flex.flex-col.gap-y-3.bg-slate-50.shadow(
		class="top-0 px-6 py-4 md:px-6 lg:px-4"
	)
		.flex.items-center.gap-x-3
			.text-gray-800.text-2xl.font-bold.tracking-wide
				| Agent Context
			.text-xs.font-semibold.text-blue-700.bg-blue-50.border.border-blue-100.rounded-full.tracking-wide.uppercase(
				class="px-2.5 py-0.5"
			)
				| Org admin
			.text-sm.text-gray-500
				| {{ totalContexts }} {{ totalContexts === 1 ? "entry" : "entries" }}
			.flex-1
			//- Skills an agent installed for itself are added when one of its
			//- runs ends; this looks in every running agent's sandbox now.
			TgButton(
				type="standard"
				:disabled="scanning"
				@click="scanAgents"
			)
				.flex.items-center.gap-x-2
					ArrowPathIcon.w-4.h-4(:class="{ 'animate-spin': scanning }")
					span.select-none
						| {{ scanning ? "Scanning…" : "Scan Agents for Skills" }}
			TgButton(
				type="primary"
				@click="openCreateModal"
			)
				.flex.items-center.gap-x-2
					PlusIcon.w-4.h-4
					span.select-none
						| New Context

	.flex-auto.min-h-0.px-4.flex.flex-col.gap-y-3
		.flex.justify-end
			TigaLabsSearchInput(
				v-model="search"
				class="sm:w-80 lg:w-96"
				placeholder="Search by name or content"
			)

		//- Selection summary
		.flex-none.flex.h-10.items-center.gap-x-4(v-if="contexts.length > 0")
			.flex.items-center.gap-x-2
				.flex.items-center.justify-between
					span.text-sm.font-bold( v-if="totalSelectedDisplay" )
						| {{ totalSelectedDisplay?.toLocaleString() }}&nbsp;
					span.text-sm(
						v-if="totalSelectedDisplay"
					) of&nbsp;
					span.text-sm.font-bold {{ totalContexts?.toLocaleString() }}&nbsp;
					span.text-sm Entries&nbsp;
					span.text-sm(
						v-if="totalSelectedDisplay"
					) Selected

				.text-sm.font-medium.text-blue-600.rounded-sm.cursor-pointer.select-none(
					v-if="(totalSelectedDisplay && totalSelectedDisplay < totalContexts)"
					@click="$refs.AgentContextsGridTable.selectAll()"
					class="px-1 py-0.5 hover:bg-blue-100 hover:rounded active:bg-blue-100/75 transition-all duration-100"
				) Select All

				TgButton(
					v-if="singleSelectedContext && !singleSelectedContext.isAgentOwned"
					type="standard"
					@click="openAssignModal(singleSelectedContext)"
				) Add to Agent(s)

				TgButton(
					v-if="singleSelectedContext && singleSelectedContext.isAgentOwned"
					type="standard"
					@click="addToLibrary(singleSelectedContext)"
				) Add to Library

				TgButton(
					v-if="singleSelectedContext && !singleSelectedContext.isAgentOwned && singleSelectedContext.assignedAgents.length > 0"
					type="dangerOutline"
					@click="openRemoveModal(singleSelectedContext)"
				) Remove from Agent(s)

				TgButton(
					v-if="totalSelectedDisplay"
					type="dangerOutline"
					@click="deleteBulk"
				) Delete Selected

		.min-h-0.max-h-full.flex.flex-col.border.border-gray-300.rounded-xl.bg-white.overflow-hidden
			.text-center.text-gray-400.py-10(
				v-if="contexts.length === 0"
			)
				| No agent context entries match these filters.

			GridTable(
				v-else
				ref="AgentContextsGridTable"
				@items-select="handleSelected"
				@items-unselect="handleUnselected"
				@select-all="handleSelectAll"
				@sort-changed="sortChanged"

				:columns="tableColumns"
				:rows="pagedContexts"
				row-key="id"
				:sort-by="sortBy"
				:sort-order="sortOrder"
				:shouldHideFixedRightVerticalLine="false"

				height-behaviour="min"
				:cross-page-selection="true"
				:should-include-padding-container="false"
				:column-overflow="true"
				:selectable="true"
			)
				template(#name="{ row }")
					.flex.items-center.cursor-pointer.w-fit(
						class="gap-x-2 transition-transform duration-150 hover:scale-105"
						@click="goToContext(row)"
					)
						component.w-5.h-5.flex-none(:is="typeIcon(row.type)" :class="typeIconClass(row.type)")
						.flex.flex-col
							.text-sm.font-semibold.text-gray-800(
								class="hover:underline"
							)
								| {{ row.name }}
							.text-xs.text-gray-400(style="font-family:ui-monospace,Menlo,monospace")
								| {{ row.slug }} · {{ contentSizeLabel(row.content) }}
								//- A skill's folder beside its SKILL.md: playbooks, scripts.
								span(
									v-if="row.fileCount"
									:title="row.filesTruncated ? 'The skill folder holds more than is kept here; it may not work on other agents.' : ''"
								)
									| &nbsp;· +{{ row.fileCount }} {{ row.fileCount === 1 ? "file" : "files" }}{{ row.filesTruncated ? " (incomplete)" : "" }}
							span.inline-flex.items-center.rounded-full.bg-amber-100.text-amber-800.font-semibold.w-fit(
								v-if="row.isAgentOwned"
								class="px-2 py-0.5 mt-0.5 text-[11px]"
								:title="`Found in the agent's sandbox at ${row.sourcePath}. It follows that sandbox until you add it to the library.`"
							)
								| Installed by agent

				template(#assigned_agents="{ row }")
					//- An agent-installed skill belongs to the one agent that has it.
					span.inline-flex.items-center.rounded-full.bg-gray-100.text-xs.font-medium.text-gray-700.truncate(
						v-if="row.isAgentOwned"
						class="px-2 py-0.5 max-w-[10rem]"
					)
						| {{ row.assignedAgents[0]?.name || "Unnamed agent" }}
					.cursor-pointer.w-fit(
						v-else
						class="transition-transform duration-150 hover:scale-105"
						@click="openAssignModal(row)"
					)
						.text-xs.font-medium.text-blue-600(v-if="row.assignedAgents.length === 0" class="hover:underline")
							| + Add to Agents
						span.inline-flex.items-center.rounded-full.bg-gray-100.text-xs.font-medium.text-gray-700.truncate(
							v-else-if="row.assignedAgents.length === 1"
							class="px-2 py-0.5 max-w-[10rem]"
						)
							| {{ row.assignedAgents[0].name || "Unnamed agent" }}
						span.inline-flex.items-center.rounded-full.bg-gray-100.text-xs.font-medium.text-gray-700(
							v-else
							class="px-2 py-0.5"
						)
							| {{ row.assignedAgents.length }} agents

				template(#owner="{ row }")
					.flex.items-center.gap-x-2
						.w-6.h-6.rounded-full.bg-blue-50.text-blue-700.text-xs.font-semibold.flex.items-center.justify-center.flex-none
							| {{ initials(row.owner) || "--" }}
						.text-sm.text-gray-800.truncate {{ row.owner || "Unknown" }}

				template(#type="{ row }")
					span.inline-flex.items-center.rounded-full.text-xs.font-semibold.select-none(
						class="px-2.5 py-0.5"
						:class="typeBadgeClass(row.type)"
					)
						| {{ typeLabel(row.type) }}

				template(#is_admin_manageable_only="{ row }")
					.flex.items-center.gap-x-2.rounded.border.border-gray-100.cursor-pointer.select-none(
						@click="toggleAdminManageableOnly(row)"
						:class=`[
							"p-2 hover:bg-blue-50 hover:scale-[1.015] hover:shadow-sm transition-all"
						]`
					)
						LockClosedIcon.h-4.w-4.text-gray-500.flex-none
						.text-xs.font-semibold.text-gray-800.grow
							| Admin Control Only
						input.rounded.cursor-pointer.text-blue-700.flex-none(
							type="checkbox"
							:checked="row.isAdminManageableOnly"
							class="w-3.5 h-3.5 focus:ring-transparent pointer-events-none"
						)

				template(#content="{ row }")
					.text-sm.text-gray-600.truncate(style="max-width: 18rem")
						| {{ contentPreview(row.content) }}

				template(#created_at="{ row }")
					.flex.flex-col(v-if="row.createdAt")
						.text-sm.font-semibold.text-gray-800
							| {{ $formatDate(row.createdAt, 'YYYY-MM-DD') }}
						.text-xs.text-gray-400
							| {{ $formatDate(row.createdAt, 'ddd, MMM D') }}
					.text-sm.text-gray-400(v-else) --

				template(#actions="{ row }")
					.relative.w-full.pr-2.agent-context-row-actions
						EllipsisVerticalIcon.w-5.h-5.text-gray-400.cursor-pointer.inline-block.rounded-full(
							class="hover:bg-gray-100 hover:text-gray-600 active:bg-gray-200 active:text-gray-700 transition-colors duration-150"
							@click.stop="toggleRowMenu(row, $event)"
						)

						//- Teleported so GridTable's own overflow scroll container can't clip the menu.
						teleport(to="body")
							.fixed.z-20.bg-white.border.border-gray-200.rounded-lg.shadow-lg.text-left.agent-context-row-menu(
								v-if="openRowMenuId === row.id"
								:style="{ top: rowMenuPosition.top, right: rowMenuPosition.right }"
								class="w-48 py-1"
							)
								button.w-full.text-left.text-sm.text-gray-700(
									v-if="row.isAgentOwned"
									class="px-3 py-1.5 hover:bg-gray-50 active:bg-gray-100 transition-colors duration-100"
									@click="addToLibrary(row)"
								)
									.flex.items-center.gap-x-2
										PlusIcon.w-4.h-4.flex-none
										span.select-none Add to Library
								button.w-full.text-left.text-sm.text-gray-700(
									v-if="!row.isAgentOwned"
									class="px-3 py-1.5 hover:bg-gray-50 active:bg-gray-100 transition-colors duration-100"
									@click="openAssignModal(row)"
								)
									.flex.items-center.gap-x-2
										CloudArrowUpIcon.w-4.h-4.flex-none
										span.select-none Add to Agent
								button.w-full.text-left.text-sm.text-gray-700(
									v-if="!row.isAgentOwned && row.assignedAgents.length > 0"
									class="px-3 py-1.5 hover:bg-gray-50 active:bg-gray-100 transition-colors duration-100"
									@click="openRemoveModal(row)"
								)
									.flex.items-center.gap-x-2
										MinusCircleIcon.w-4.h-4.flex-none
										span.select-none Remove from Agent
								button.w-full.text-left.text-sm.text-gray-700(
									v-if="!row.isAgentOwned"
									class="px-3 py-1.5 hover:bg-gray-50 active:bg-gray-100 transition-colors duration-100"
									@click="openEditModal(row)"
								)
									.flex.items-center.gap-x-2
										PencilSquareIcon.w-4.h-4.flex-none
										span.select-none Edit
								button.w-full.text-left.text-sm.text-red-600(
									class="px-3 py-1.5 hover:bg-red-50 active:bg-red-100 transition-colors duration-100"
									@click="deleteSingle(row)"
								)
									.flex.items-center.gap-x-2
										TrashIcon.w-4.h-4.flex-none
										span.select-none Delete

			.flex-none.border-t.border-gray-200.flex.items-center.justify-between(
				class="px-4 py-2.5"
			)
				.text-xs.text-gray-400
					| Showing {{ pageStart }} – {{ pageEnd }} of {{ contexts.length }} entries
				TigaLabsPagination(
					@page-changed="page = $event"

					:current-page="page"
					:page-size="PAGE_SIZE"
					:total="contexts.length"
				)
</template>

<script>
import { inject } from "vue"
import { PlusIcon, DocumentIcon, CommandLineIcon, EllipsisVerticalIcon, PencilSquareIcon, TrashIcon, CloudArrowUpIcon, MinusCircleIcon, LockClosedIcon, ArrowPathIcon } from "@heroicons/vue/20/solid"

import TgButton from "../components/tg_base/TgButton.vue"
import TigaLabsSearchInput from "../components/TigaLabsSearchInput.vue"
import GridTable from "../components/tg_base/GridTable.vue"
import TigaLabsPagination from "../components/TigaLabsPagination.vue"
import NewAgentContextModal from "./NewAgentContextModal.vue"
import EditAgentContextModal from "./EditAgentContextModal.vue"
import AssignAgentContextModal from "./AssignAgentContextModal.vue"
import RemoveAgentContextModal from "./RemoveAgentContextModal.vue"

const { $confirm } = window

const PAGE_SIZE = 50

// Mirrors model.AgentContextTypeSkill / model.AgentContextTypeSystemPrompt in
// pkg/model/agentcontext.go.
const TYPE_LABEL = {
	skill: "Skill",
	system_prompt: "Core Instructions"
}

const TYPE_BADGE_CLASS = {
	skill: "bg-blue-100 text-blue-800",
	system_prompt: "bg-purple-100 text-purple-800"
}

const TYPE_ICON = {
	skill: "DocumentIcon",
	system_prompt: "CommandLineIcon"
}

const TYPE_ICON_CLASS = {
	skill: "text-blue-800",
	system_prompt: "text-purple-800"
}

export default {
	components: {
		PlusIcon,
		DocumentIcon,
		CommandLineIcon,
		EllipsisVerticalIcon,
		PencilSquareIcon,
		TrashIcon,
		CloudArrowUpIcon,
		MinusCircleIcon,
		LockClosedIcon,
		ArrowPathIcon,
		TgButton,
		TigaLabsSearchInput,
		GridTable,
		TigaLabsPagination
	},
	setup () {
		const modalManager = inject("modalManager")
		return { modalManager }
	},
	data () {
		return {
			PAGE_SIZE,
			contexts: [],
			scanning: false,
			search: "",
			page: 1,
			sortBy: "name",
			sortOrder: "asc",
			selectedContexts: [],
			unselectedContextIds: [],
			// True once GridTable's own "select all" (its header checkbox, or
			// our Select All link below calling selectAll() on it) is active —
			// mirrors GridTable's internal selectAllLocal via the @select-all
			// event, so bulk actions know to target "everything except
			// unselectedContextIds" instead of just selectedContexts.
			selectAllMode: false,
			openRowMenuId: null,
			// Screen coordinates for the teleported row-action menu (see
			// toggleRowMenu) — computed fresh each time it opens, since it's
			// teleported to <body> and can't rely on relative positioning.
			rowMenuPosition: { top: "0px", right: "0px" },
			// fixed pins the column when GridTable's column-overflow scrolls horizontally.
			tableColumns: [
				{ key: "name", label: "Name", width: "13rem", fixed: true, sortable: true },
				{ key: "assigned_agents", label: "Assigned Agents", width: "12rem" },
				{ key: "owner", label: "Owner", width: "8rem" },
				{ key: "type", label: "Type", width: "8.85rem", sortable: true },
				{ key: "is_admin_manageable_only", label: "Admin Control Only", width: "16rem" },
				{ key: "content", label: "Content", width: "18rem" },
				{ key: "created_at", label: "Created", width: "6.5rem", sortable: true },
				{ key: "actions", label: "", width: "2rem", fixedRight: true }
			]
		}
	},
	computed: {
		totalContexts () {
			return this.contexts.length
		},
		totalPages () {
			return Math.max(1, Math.ceil(this.contexts.length / PAGE_SIZE))
		},
		pageStart () {
			return this.contexts.length === 0 ? 0 : (this.page - 1) * PAGE_SIZE + 1
		},
		pageEnd () {
			return Math.min(this.page * PAGE_SIZE, this.contexts.length)
		},
		// Sorting happens server-side (see _getContexts' Tiga-Pagination header) —
		// contexts already arrive in sortBy/sortOrder order, so this only paginates.
		pagedContexts () {
			return this.contexts.slice((this.page - 1) * PAGE_SIZE, this.page * PAGE_SIZE)
		},
		totalSelectedDisplay () {
			if (this.selectAllMode) {
				return this.totalContexts - (this.unselectedContextIds?.length || 0)
			}
			return this.selectedContexts?.length || 0
		},
		// The full context row for the toolbar's Add/Remove buttons — those open
		// AssignAgentContextModal/RemoveAgentContextModal, which only take one
		// context, so they only make sense when exactly one row is selected.
		singleSelectedContext () {
			if (this.totalSelectedDisplay !== 1) {
				return null
			}
			const id = this.selectAllMode
				? this.contexts.find(c => !this.unselectedContextIds.includes(c.id))?.id
				: this.selectedContexts[0]
			return this.contexts.find(c => c.id === id) || null
		}
	},
	watch: {
		// Snap back to the last real page if a refetch shrank the list.
		contexts () {
			if (this.page > this.totalPages) {
				this.page = this.totalPages
			}
		},
		search () {
			// TigaLabsSearchInput already debounces before updating this value,
			// so no extra debounce is needed here.
			this.page = 1
			this._getContexts()
		}
	},
	mounted () {
		// The agent-context API routes are gated by is_agent_admin server-side
		// (see pkg/handlers/agentcontext.go) — mirror that here so non-admins
		// redirect before hitting the API.
		if (!window.CurrentUser?.role?.permissions?.is_agent_admin) {
			this.$router.replace({ name: "Agents" })
			return
		}
		this._getContexts()
		document.addEventListener("click", this._closeRowMenu)
		// The row menu is teleported to <body> as a fixed-position element
		// positioned from a one-time getBoundingClientRect() snapshot, so it
		// would drift out of place if the table (or the page) scrolls under
		// it — just close it instead. capture:true because scroll doesn't bubble.
		window.addEventListener("scroll", this._closeRowMenuOnScroll, true)
	},
	beforeUnmount () {
		document.removeEventListener("click", this._closeRowMenu)
		window.removeEventListener("scroll", this._closeRowMenuOnScroll, true)
	},
	methods: {
		async _getContexts () {
			const filterHeader = {
				search_term: this.search.trim()
			}
			const paginationHeader = {
				sort_by: this.sortBy,
				sort_order: this.sortOrder
			}
			const config = {
				headers: {
					"Tiga-Filter": JSON.stringify(filterHeader),
					"Tiga-Pagination": JSON.stringify(paginationHeader)
				},
				loading: 250
			}
			const [err, res] = await aw(this.$http.get("/api/openhands/agent-context", config))
			if (err) {
				console.error("failed to load agent context | AgentContextManagementPage#_getContexts", err)
				return
			}
			this.contexts = (res?.data || []).map(this._mapContextFromApi)
		},
		_mapContextFromApi (raw) {
			return {
				id: raw.id,
				name: raw.name,
				slug: raw.slug,
				owner: raw.owner_name,
				type: raw.type,
				assignedAgents: raw.assigned_agents || [],
				content: raw.content,
				isAdminManageableOnly: !!raw.is_admin_manageable_only,
				// True for a skill an agent installed for itself that no admin has
				// added to the library yet (model.AgentContext.IsAgentOwned).
				isAgentOwned: !!raw.is_agent_owned,
				sourcePath: raw.source_path || "",
				// Files of the skill's folder other than SKILL.md, kept by the server.
				fileCount: raw.file_count || 0,
				filesTruncated: !!raw.files_truncated,
				createdAt: raw.created_at
			}
		},
		initials (name) {
			return (name || "").split(" ").map(p => p[0]).join("")
		},
		typeLabel (type) {
			return TYPE_LABEL[type] || type
		},
		typeIcon (type) {
			return TYPE_ICON[type] || "DocumentIcon"
		},
		typeIconClass (type) {
			return TYPE_ICON_CLASS[type] || "text-gray-600"
		},
		typeBadgeClass (type) {
			return TYPE_BADGE_CLASS[type] || "bg-gray-100 text-gray-600"
		},
		contentPreview (content) {
			const text = (content || "").replace(/\s+/g, " ").trim()
			if (!text) {
				return "--"
			}
			return text.length > 140 ? text.slice(0, 140) + "…" : text
		},
		contentSizeLabel (content) {
			const bytes = new Blob([content || ""]).size
			if (!bytes) {
				return "--"
			}
			return `${(bytes / 1024).toFixed(2)} KB`
		},
		sortChanged (config) {
			this.sortBy = config.sortBy
			this.sortOrder = config.sortOrder
			this.page = 1
			this._getContexts()
		},
		goToContext (row) {
			this.$router.push({ name: "AgentContextDetail", params: { id: row.id } })
		},
		toggleRowMenu (row, event) {
			if (this.openRowMenuId === row.id) {
				this.openRowMenuId = null
				return
			}
			// Anchored to the trigger's own right edge, not the viewport's.
			const rect = event.currentTarget.getBoundingClientRect()
			this.rowMenuPosition = {
				top: `${rect.bottom + 4}px`,
				right: `${window.innerWidth - rect.right}px`
			}
			this.openRowMenuId = row.id
		},
		_closeRowMenu (e) {
			// The menu itself is teleported to <body>, outside .agent-context-row-actions,
			// so both the trigger and the teleported menu must be checked here.
			if (!e.target.closest?.(".agent-context-row-actions, .agent-context-row-menu")) {
				this.openRowMenuId = null
			}
		},
		_closeRowMenuOnScroll () {
			if (this.openRowMenuId !== null) {
				this.openRowMenuId = null
			}
		},
		openCreateModal () {
			this.modalManager.showModal(NewAgentContextModal, {}, {
				created: this.handleContextCreated,
				closed: () => this.modalManager.hideModal()
			})
		},
		async handleContextCreated () {
			this.modalManager.hideModal()
			await this._getContexts()
		},
		openEditModal (row) {
			this.openRowMenuId = null
			this.modalManager.showModal(EditAgentContextModal, { context: row }, {
				updated: this.handleContextUpdated,
				closed: () => this.modalManager.hideModal()
			})
		},
		async handleContextUpdated () {
			this.modalManager.hideModal()
			await this._getContexts()
		},
		openAssignModal (row) {
			this.openRowMenuId = null
			this.modalManager.showModal(AssignAgentContextModal, { context: row }, {
				assigned: this.handleContextAssigned,
				closed: () => this.modalManager.hideModal()
			})
		},
		async handleContextAssigned () {
			this.modalManager.hideModal()
			await this._getContexts()
		},
		openRemoveModal (row) {
			this.openRowMenuId = null
			this.modalManager.showModal(RemoveAgentContextModal, { context: row }, {
				removed: this.handleContextRemoved,
				closed: () => this.modalManager.hideModal()
			})
		},
		async handleContextRemoved () {
			this.modalManager.hideModal()
			await this._getContexts()
		},
		// scanAgents has the server look in every running agent's sandbox for
		// skills the agent installed for itself, then reloads the list.
		async scanAgents () {
			if (this.scanning) {
				return
			}
			this.scanning = true
			const [err, res] = await aw(this.$http.post("/api/openhands/agent-context/scan-agents"))
			this.scanning = false
			if (err) {
				console.error("failed to scan agents for skills | AgentContextManagementPage#scanAgents", err)
				AlertManager.error("Couldn't scan the agents — try again")
				return
			}

			const { scanned = 0, failed = 0, detected = 0, removed = 0 } = res?.data || {}
			await this._getContexts()

			const agents = `${scanned} running agent${scanned === 1 ? "" : "s"}`
			const changes = []
			if (detected) {
				changes.push(`${detected} new skill${detected === 1 ? "" : "s"} found`)
			}
			if (removed) {
				changes.push(`${removed} removed by ${removed === 1 ? "its" : "their"} agent`)
			}
			AlertManager.success(changes.length
				? `Scanned ${agents}: ${changes.join(", ")}`
				: `Scanned ${agents}: nothing new`)
			if (failed) {
				AlertManager.error(`${failed} agent${failed === 1 ? "" : "s"} couldn't be scanned`)
			}
		},
		// addToLibrary turns a skill an agent installed for itself into an
		// ordinary library skill: editable here and attachable to other agents.
		// From then on the library's text replaces what that agent has on disk.
		async addToLibrary (row) {
			this.openRowMenuId = null
			if (!await $confirm({
				title: "Add Skill to Library?",
				message: `"${row.name}" will be managed here from now on: you can edit it and add it to other agents, with all of its files, and the agent that installed it can no longer change or remove it.${row.filesTruncated ? " Its folder holds more than is kept here, so it may not work on other agents." : ""}`,
				confirmButtonText: "Add to Library",
				style: "info"
			})) {
				return
			}

			const [err] = await aw(this.$http.patch(`/api/openhands/agent-context/${row.id}`, { is_agent_owned: false }))
			if (err) {
				console.error("failed to add skill to library | AgentContextManagementPage#addToLibrary", row.id, err)
				AlertManager.error(`Couldn't add "${row.name}" to the library — try again`)
				return
			}

			row.isAgentOwned = false
			AlertManager.success(`"${row.name}" added to the library`)
		},
		async toggleAdminManageableOnly (row) {
			this.openRowMenuId = null
			const nextValue = !row.isAdminManageableOnly

			const [err] = await aw(this.$http.patch(`/api/openhands/agent-context/${row.id}`, { is_admin_manageable_only: nextValue }))
			if (err) {
				console.error("failed to toggle is_admin_manageable_only | AgentContextManagementPage#toggleAdminManageableOnly", row.id, err)
				AlertManager.error(`Couldn't change who can manage "${row.name}" — try again`)
				return
			}

			row.isAdminManageableOnly = nextValue
			AlertManager.success(nextValue
				? `"${row.name}" is admin-only again — only agent admins can attach or detach it`
				: `"${row.name}" is now user-manageable — assigned users can attach or detach it on their own agents`)
		},
		async deleteSingle (row) {
			this.openRowMenuId = null
			if (!await $confirm({
				title: "Delete Agent Context?",
				message: row.isAgentOwned
					? `Deleting "${row.name}" removes the skill from the sandbox of the agent that installed it. This cannot be undone.`
					: `Deleting "${row.name}" removes it from every agent it's assigned to. This cannot be undone.`,
				confirmButtonText: "Delete",
				style: "danger"
			})) {
				return
			}

			const [err] = await aw(this.$http.delete(`/api/openhands/agent-context/${row.id}`))
			if (err) {
				console.error("failed to delete agent context | AgentContextManagementPage#deleteSingle", row.id, err)
				AlertManager.error(`Failed to delete ${row.name}`)
				return
			}

			this.contexts = this.contexts.filter(c => c.id !== row.id)
			AlertManager.success("Agent context deleted")
		},
		// GridTable owns selection state internally; these just mirror it into
		// our own selectedContexts/unselectedContextIds for the "N of M Entries
		// Selected" summary. Call this.$refs.AgentContextsGridTable.selectAll()
		// to select all. Mirrors handleSelected/handleUnselected in agentsManagementPage.vue.
		handleSelected (selectedConfig) {
			const { globalSelectedItems } = selectedConfig

			const newSelectedContexts = []
			for (const contextId in globalSelectedItems) {
				newSelectedContexts.push(contextId)
			}

			this.selectedContexts = newSelectedContexts
		},
		handleUnselected (data) {
			this.unselectedContextIds = []
			for (const contextId in data.globalUnselectedItems) {
				this.unselectedContextIds = [...this.unselectedContextIds, contextId]
			}
		},
		handleSelectAll (isSelectAllMode) {
			this.selectAllMode = isSelectAllMode
		},
		async deleteBulk () {
			this.openRowMenuId = null

			// Every matching context is already loaded client-side (see
			// _getContexts), so select-all mode just means "every id minus
			// whatever's been explicitly unselected" — no server-side
			// select_all/excluded_ids round trip needed here.
			const ids = this.selectAllMode
				? this.contexts.map(c => c.id).filter(id => !this.unselectedContextIds.includes(id))
				: [...this.selectedContexts]
			const count = ids.length
			if (!count) {
				return
			}

			const plural = count > 1
			if (!await $confirm({
				title: `Delete ${count} Agent Context${plural ? "s" : ""}?`,
				message: `Deleting removes ${plural ? "these entries" : "this entry"} from every agent ${plural ? "they're" : "it's"} assigned to. This cannot be undone.`,
				confirmButtonText: "Delete",
				style: "danger"
			})) {
				return
			}

			const results = await Promise.all(ids.map(id => aw(this.$http.delete(`/api/openhands/agent-context/${id}`))))
			const failedIds = ids.filter((id, i) => results[i][0])
			const deletedIds = ids.filter(id => !failedIds.includes(id))

			this.contexts = this.contexts.filter(c => !deletedIds.includes(c.id))
			this.selectAllMode = false
			this.selectedContexts = []
			this.unselectedContextIds = []

			if (deletedIds.length) {
				AlertManager.success(`${deletedIds.length} agent context${deletedIds.length > 1 ? "s" : ""} deleted`)
			}
			if (failedIds.length) {
				console.error("failed to bulk delete agent contexts | AgentContextManagementPage#deleteBulk", failedIds)
				AlertManager.error(`Failed to delete ${failedIds.length} agent context${failedIds.length > 1 ? "s" : ""}`)
			}
		}
	}
}
</script>

<style scoped>
</style>
