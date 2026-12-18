<template lang="pug">
#AgentsManagementPage.flex.flex-col.gap-y-4.h-full.pb-6.bg-murdr-canvas.text-murdr-bone
	.sticky.z-10.w-full.flex.flex-col.gap-y-4.bg-murdr-canvas.border-b.border-murdr-border(
		class="top-0 px-8 py-6"
	)
		.flex.items-center.gap-x-3.flex-wrap
			.font-display.text-murdr-bone.font-bold.tracking-tight(
				class="text-[28px] leading-tight"
			)
				| Agent Fleet
			.font-bold.text-murdr-muted.border.border-murdr-border.rounded-full.uppercase(
				class="px-2.5 py-1 text-[11px] tracking-[0.08em]"
			)
				| Org admin
			.text-sm.text-murdr-muted
				| {{ orgName }} · {{ statCounts.total }} agents · {{ statCounts.owners }} owners
			.flex-1
			TgButton(
				type="primary"
				@click="openCreateModal"
			)
				.flex.items-center.gap-x-2(class="py-0.5")
					PlusIcon.w-4.h-4
					span.select-none
						| New Agent

		//- Stat cards — rotates between the Status trio and the Spend trio
		.relative
			div(class="min-h-[82px]")
				transition(name="stat-fade" mode="out-in")
					.flex(v-if="statGroup === 'status'" key="status" class="gap-x-3.5")
						transition(appear name="stat-pop")
							.flex-1.bg-murdr-feather.border.border-murdr-border.rounded-2xl.flex.flex-col(
								class="gap-y-1.5 px-4 py-3.5"
								style="transition-delay: 0ms"
							)
								.font-bold.text-murdr-muted.uppercase(class="text-[11px] tracking-[0.08em]")
									| Running
								.flex.items-baseline.gap-x-2
									.w-2.h-2.rounded-full.bg-murdr-teal.animate-pulse.self-center
									.font-bold.text-murdr-bone(class="text-[26px] leading-none")
										AnimatedIncrementingNumber(:value="statCounts.running")
									.text-xs.text-murdr-muted
										| of {{ statCounts.total }}

						transition(appear name="stat-pop")
							.flex-1.bg-murdr-feather.border.border-murdr-border.rounded-2xl.flex.flex-col(
								class="gap-y-1.5 px-4 py-3.5"
								style="transition-delay: 90ms"
							)
								.font-bold.uppercase(
									class="text-[11px] tracking-[0.08em]"
									:class="statCounts.errored > 0 ? 'text-murdr-danger-ink' : 'text-murdr-muted'"
								)
									| Errored
								.flex.items-baseline.gap-x-2
									.font-bold(
										class="text-[26px] leading-none"
										:class="statCounts.errored > 0 ? 'text-murdr-danger-ink' : 'text-murdr-bone'"
									)
										AnimatedIncrementingNumber(:value="statCounts.errored")
									.text-xs.text-murdr-danger-ink(v-if="statCounts.unattended > 0")
										| {{ statCounts.unattended }} unattended &gt; 24h

						transition(appear name="stat-pop")
							.flex-1.bg-murdr-feather.border.border-murdr-border.rounded-2xl.flex.flex-col(
								class="gap-y-1.5 px-4 py-3.5"
								style="transition-delay: 180ms"
							)
								.font-bold.uppercase(
									class="text-[11px] tracking-[0.08em]"
									:class="statCounts.starting > 0 ? 'text-murdr-amber-ink' : 'text-murdr-muted'"
								)
									| Starting
								.flex.items-baseline.gap-x-2
									.font-bold.text-murdr-bone(class="text-[26px] leading-none")
										AnimatedIncrementingNumber(:value="statCounts.starting")
									.text-xs.text-murdr-muted
										| provisioning

					.flex(v-else key="spend" class="gap-x-3.5")
						transition(appear name="stat-pop")
							.flex-1.bg-murdr-feather.border.border-murdr-border.rounded-2xl.flex.flex-col(
								class="gap-y-1.5 px-4 py-3.5"
								style="transition-delay: 0ms"
							)
								.font-bold.text-murdr-muted.uppercase(class="text-[11px] tracking-[0.08em]")
									| Remaining Budget
								template(v-if="spendCounts.budget > 0")
									.flex.items-baseline.gap-x-2
										.font-bold.text-murdr-bone(class="text-[26px] leading-none")
											AnimatedIncrementingNumber(:value="spendCounts.remaining" :format="formatDollarsAbbreviated")
										.text-xs.text-murdr-muted
											| of {{ formatDollarsAbbreviated(spendCounts.budget) }}
									.text-murdr-subtle.tabular-nums(class="text-[11px]")
										| {{ formatCreditsCount(spendCounts.remaining) }} of {{ formatCreditsCount(spendCounts.budget) }} credits
								.flex.items-baseline.gap-x-2(v-else)
									.font-bold.text-murdr-bone(class="text-[26px] leading-none") No cap

						transition(appear name="stat-pop")
							.bg-murdr-feather.border.border-murdr-border.rounded-2xl.flex.flex-col(
								class="flex-[1.2] px-4 py-3.5 gap-y-1.5"
								style="transition-delay: 90ms"
							)
								.flex.items-baseline.gap-x-2
									.font-bold.text-murdr-muted.uppercase(class="text-[11px] tracking-[0.08em]")
										| Spend Today
									.flex-1
									.text-xs.text-murdr-muted
										| {{ todaySpendPct }}% of {{ formatDollarsCompact(spendCounts.todayCap) }}
								.flex.items-center(class="gap-x-2.5")
									.font-bold.text-murdr-bone(class="text-[26px] leading-none")
										AnimatedIncrementingNumber(:value="spendCounts.todaySpend" :format="formatDollars")
									AnimatedProgressBar.flex-1(
										:pct="Math.min(todaySpendPct, 100)"
										bar-class="bg-murdr-teal"
										class="h-1.5"
									)
								.text-murdr-subtle.tabular-nums(class="text-[11px]")
									| {{ formatCreditsCount(spendCounts.todaySpend) }} / {{ formatCreditsCount(spendCounts.todayCap) }} credits

						transition(appear name="stat-pop")
							.flex-1.bg-murdr-feather.border.border-murdr-border.rounded-2xl.flex.flex-col(
								class="gap-y-1.5 px-4 py-3.5"
								style="transition-delay: 180ms"
							)
								.font-bold.text-murdr-muted.uppercase(class="text-[11px] tracking-[0.08em]")
									| Total Agent Spend
								.flex.items-baseline.gap-x-2
									.font-bold.text-murdr-bone(class="text-[26px] leading-none")
										AnimatedIncrementingNumber(:value="spendCounts.lifetime" :format="formatDollarsAbbreviated")
									.text-xs.text-murdr-muted
										| all time
								.text-murdr-subtle.tabular-nums(class="text-[11px]")
									| {{ formatCreditsCount(spendCounts.lifetime) }} credits

			.flex.items-center.justify-center(class="gap-x-1.5 mt-2.5")
				button.rounded-full(
					v-for="g in ['status', 'spend']"
					:key="g"
					class="w-1.5 h-1.5 transition-colors"
					:class="statGroup === g ? 'bg-murdr-violet-bright' : 'bg-murdr-border'"
					@click="_setStatGroup(g)"
				)

	//- Table (search, bulk-selection bar, and the table itself — all scroll
	//- with the page now, only the header above stays pinned)
	.flex-auto.min-h-0.px-8.flex.flex-col.gap-y-2
		//- Owner + status filters, and Search
		.flex.items-center.justify-between.gap-x-3.flex-wrap
			.flex.items-center.gap-x-3
				SelectDropdown.w-64(
					v-model="selectedUserId"
					@selected="_onOwnerChange"

					:options="users"
					value-field="id"
					label-field="name"
					placeholder="All Owners"
					:searchable="true"
					:use-fixed="true"
				)
				SelectDropdown.w-48(
					v-model="selectedStatus"
					@selected="_onStatusChange"

					:options="statusOptions"
					value-field="id"
					label-field="name"
					placeholder="All Statuses"
					:use-fixed="true"
				)
					template(#option="{ item, active }")
						li.relative.select-none.py-2.pl-4.pr-4.cursor-pointer(
							:class="{ 'bg-murdr-active': active }"
						)
							span.inline-flex.items-center.rounded-full.text-xs.font-bold(
								v-if="item.key"
								class="px-2.5 py-0.5"
								:class="badgeClass(item.key)"
							)
								| {{ item.name }}
							span.text-sm.text-murdr-bone(v-else)
								| {{ item.name }}
			TigaLabsSearchInput(
				v-model="search"
				class="sm:w-80 lg:w-96"
				placeholder="Search agents, owners, models"
			)

		//- Selection summary
		.flex-none.flex.h-10.items-center.gap-x-4
			.flex.items-center.gap-x-2.text-murdr-muted
				.flex.items-center.justify-between
					span.text-sm.font-bold.text-murdr-bone( v-if="totalSelectedDisplay" )
						| {{ totalSelectedDisplay?.toLocaleString() }}&nbsp;
					span.text-sm(
						v-if="totalSelectedDisplay"
					) of&nbsp;
					span.text-sm.font-bold.text-murdr-bone {{ totalAgents?.toLocaleString() }}&nbsp;
					span.text-sm Agents&nbsp;
					span.text-sm(
						v-if="totalSelectedDisplay"
					) Selected

				.text-sm.font-medium.text-murdr-lavender.rounded.cursor-pointer.select-none(
					v-if="(totalSelectedDisplay && totalSelectedDisplay < totalAgents)"
					@click="$refs.AgentsGridTable.selectAll()"
					class="px-1.5 py-0.5 hover:bg-murdr-violet-wash transition-colors duration-100"
				) Select All

				TgButton(
					v-if="totalSelectedDisplay"
					type="standard"
					@click="openBulkSetModelModal"
				) Set Model

				TgButton(
					v-if="totalSelectedDisplay"
					type="standard"
					@click="openCreditLimitsModal()"
				) Spending Limits

				TgButton(
					v-if="totalSelectedDisplay"
					type="standard"
					@click="openAssignOwnerModal()"
				) Assign Owner

				TgButton(
					v-if="totalSelectedDisplay"
					type="dangerOutline"
					@click="deleteBulk"
				) Delete Selected

		//- Same user-picker modal AccountsTable.vue uses for bulk owner reassignment.
		AssignOwnerModal(
			v-if="showAssignOwnerModal"
			@close="closeAssignOwnerModal"
			@confirmed="assignOwner"
		)

		BulkSetModelModal(
			v-if="showBulkSetModelModal"
			:count="totalSelectedDisplay"
			@close="showBulkSetModelModal = false"
			@confirmed="bulkSetModel"
		)

		//- Shared by the row menu's "Credit Limits" item and this bulk toolbar
		//- button — creditLimitsRow set means single-agent mode, unset means bulk.
		SetCreditLimitsModal(
			v-if="showCreditLimitsModal"
			:agent="creditLimitsRow"
			:count="totalSelectedDisplay"
			@close="closeCreditLimitsModal"
			@confirmed="saveCreditLimits"
		)

		.min-h-0.max-h-full.flex.flex-col.border.border-murdr-border.rounded-2xl.bg-murdr-feather.overflow-hidden
			.text-center.text-murdr-muted.py-10(
				v-if="agents.length === 0"
			)
				| No agents match these filters.

			GridTable(
				v-else
				ref="AgentsGridTable"
				@items-select="handleSelected"
				@items-unselect="handleUnselected"
				@select-all="handleSelectAll"
				@sort-changed="sortChanged"

				:columns="tableColumns"
				:rows="pagedAgents || []"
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
					.flex.flex-col.cursor-pointer.w-fit(
						@click="goToAgent(row)"
						class="transition-opacity duration-150 hover:opacity-85"
					)
						.text-sm.font-bold.text-murdr-bone(
							class="hover:underline"
						)
							| {{ row?.name || "--" }}
						.text-xs.font-mono.text-murdr-muted {{ row.slug }}

				template(#owner="{ row }")
					.flex.items-center.gap-x-2
						.w-7.h-7.rounded-full.bg-murdr-teal-wash.text-murdr-teal-ink.font-bold.flex.items-center.justify-center.flex-none(
							class="text-[11px]"
						)
							| {{ initials(row.owner) || "--" }}
						.text-sm.text-murdr-bone.truncate {{ row?.owner }}

				template(#status="{ row }")
					span.inline-flex.items-center.rounded-full.text-xs.font-bold(
						class="px-2.5 py-1"
						:class="badgeClass(row.status)"
					)
						| {{ statusLabel(row.status) || "--" }}

				template(#model="{ row }")
					.font-normal.select-none.text-murdr-subtle(
						v-if="!row?.model?.length"
					)
						| --
					.flex.flex-col.min-w-0(v-else)
						.text-sm.font-semibold.text-murdr-bone.truncate
							| {{ modelName(row) || "--" }}
						.text-xs.font-mono.text-murdr-muted.truncate(
							v-if="modelProvider(row)"
						)
							| {{ modelProvider(row) }}

				template(#credits="{ row }")
					.flex.flex-col(class="gap-y-1.5")
						.flex.items-baseline.gap-x-1.text-xs
							span.font-bold(:class="usedTextClass(row)")
								AnimatedIncrementingNumber(:value="row.used" :format="formatDollars")
							span.text-murdr-muted / {{ formatDollarsCompact(row.cap) }}
							.flex-1
							LockClosedIcon.flex-none.cursor-pointer.text-murdr-lavender(
								v-if="row.lockedByAdmin"
								class="w-3.5 h-3.5 hover:text-murdr-violet-bright transition-colors"
								title="Locked by Admin — click to unlock"
								@click.stop="toggleCreditLimitsLock(row)"
							)
							LockOpenIcon.flex-none.cursor-pointer.text-murdr-subtle(
								v-else
								class="w-3.5 h-3.5 hover:text-murdr-muted transition-colors"
								title="Click to lock spending limits"
								@click.stop="toggleCreditLimitsLock(row)"
							)
						AnimatedProgressBar(
							:pct="Math.max(barPct(row), 4)"
							:bar-class="barColorClass(row)"
							class="h-1.5"
						)
						.text-murdr-subtle.tabular-nums(class="text-[11px]")
							| {{ formatCreditsCount(row.used) }} / {{ formatCreditsCount(row.cap) }} cr

				template(#compliance="{ row }")
					span(v-if="complianceFlag(row).key === ''" class="text-xs text-murdr-subtle")
						| On standard
					span.inline-flex.items-center.rounded.text-xs.font-medium(
						v-else
						class="px-2 py-0.5"
						:class="complianceFlag(row).class"
					)
						| {{ complianceFlag(row).text }}

				template(#created_at="{ row }")
					.flex.flex-col(v-if="row.createdAt")
						.text-sm.font-semibold.text-murdr-bone
							| {{ $formatDate(row.createdAt, 'YYYY-MM-DD') }}
						.text-xs.text-murdr-muted
							| {{ $formatDate(row.createdAt, 'ddd, MMM D') }}
					.text-sm.text-murdr-subtle(v-else) --

				template(#actions="{ row }")
					.relative.w-full.pr-2.agent-row-actions
						EllipsisVerticalIcon.w-5.h-5.text-murdr-muted.cursor-pointer.inline-block.rounded-full(
							class="hover:bg-murdr-active hover:text-murdr-bone transition-colors duration-150"
							@click.stop="toggleRowMenu(row, $event)"
						)

						//- Teleported so GridTable's own overflow scroll container can't clip the menu.
						teleport(to="body")
							.fixed.z-20.bg-murdr-feather.border.border-murdr-border.rounded-xl.shadow-2xl.text-left.agent-row-menu(
								v-if="openRowMenuId === row.id"
								:style="{ top: rowMenuPosition.top, right: rowMenuPosition.right }"
								class="w-44 py-1"
							)
								button.w-full.text-left.text-sm.text-murdr-bone(
									class="px-3 py-1.5 hover:bg-murdr-active transition-colors duration-100"
									@click="openSetModelModal(row)"
								)
									.flex.items-center.gap-x-2
										CpuChipIcon.w-4.h-4.flex-none.text-murdr-muted
										span.select-none Set Model
								button.w-full.text-left.text-sm.text-murdr-bone(
									class="px-3 py-1.5 hover:bg-murdr-active transition-colors duration-100"
									@click="openCreditLimitsModal(row)"
								)
									.flex.items-center.gap-x-2
										BanknotesIcon.w-4.h-4.flex-none.text-murdr-muted
										span.select-none Spending Limits
								button.w-full.text-left.text-sm.text-murdr-bone(
									class="px-3 py-1.5 hover:bg-murdr-active transition-colors duration-100"
									@click="openAssignOwnerModal(row)"
								)
									.flex.items-center.gap-x-2
										UsersIcon.w-4.h-4.flex-none.text-murdr-muted
										span.select-none Assign Owner
								button.w-full.text-left.text-sm.text-murdr-danger-ink(
									class="px-3 py-1.5 hover:bg-murdr-danger-wash transition-colors duration-100"
									@click="deleteSingle(row)"
								)
									.flex.items-center.gap-x-2
										TrashIcon.w-4.h-4.flex-none
										span.select-none Delete

			.flex-none.border-t.border-murdr-border.flex.items-center.justify-between(
				class="px-4 py-3"
			)
				.text-xs.text-murdr-muted
					| Showing {{ pageStart }} – {{ pageEnd }} of {{ agents.length }} agents
				TigaLabsPagination(
					@page-changed="page = $event"

					:current-page="page"
					:page-size="PAGE_SIZE"
					:total="agents.length"
				)
</template>

<script>
import { inject } from "vue"
import {
	PlusIcon,
	EllipsisVerticalIcon,
	TrashIcon,
	UsersIcon,
	CpuChipIcon,
	BanknotesIcon,
	LockClosedIcon,
	LockOpenIcon
} from "@heroicons/vue/20/solid"

import TgButton from "../components/tg_base/TgButton.vue"
import TigaLabsSearchInput from "../components/TigaLabsSearchInput.vue"
import SelectDropdown from "../components/SelectDropdown.vue"
import GridTable from "../components/tg_base/GridTable.vue"
import TigaLabsPagination from "../components/TigaLabsPagination.vue"
import AnimatedIncrementingNumber from "./AnimatedIncrementingNumber.vue"
import AnimatedProgressBar from "./AnimatedProgressBar.vue"
import NewAgentModal from "./NewAgentModal.vue"
import SetModelModal from "./SetModelModal.vue"
import BulkSetModelModal from "./BulkSetModelModal.vue"
import SetCreditLimitsModal from "./SetCreditLimitsModal.vue"
import AssignOwnerModal from "../components/AssignOwnerModal.vue"
import {
	formatCreditsCount,
	formatDollars,
	formatDollarsAbbreviated,
	formatDollarsCompact
} from "./credits.js"

const { $confirm } = window

const STATUS_LABEL = {
	notfound: "Not Found",
	starting: "Starting…",
	running: "Running",
	errored: "Errored",
	deleting: "Deleting",
	terminated: "Terminated",
	deactivated: "Deactivated"
}

const STATUS_BADGE_CLASS = {
	running: "bg-murdr-teal-wash text-murdr-teal-ink",
	starting: "bg-murdr-amber-wash text-murdr-amber-ink",
	deleting: "bg-murdr-amber-wash text-murdr-amber-ink",
	errored: "bg-murdr-danger-wash text-murdr-danger-ink",
	terminated: "bg-murdr-danger-wash text-murdr-danger-ink",
	deactivated: "bg-murdr-active text-murdr-muted",
	notfound: "bg-murdr-active text-murdr-muted"
}

// The model an agent should be on unless the admin has intentionally moved
// it off — anything else surfaces as an "Off-standard model" compliance flag.
const ORG_STANDARD_MODEL = "Claude Sonnet 5"
const PAGE_SIZE = 50

// Mirrors the Go status enum in pkg/model/agentconfig.go (OH_AGENT_STATUS_*)
// — index in this array is the numeric status GET /api/openhands/agents
// returns, value is the string key this page's STATUS_LABEL/STATUS_BADGE_CLASS
// already use.
const STATUS_KEY_BY_CODE = ["notfound", "starting", "running", "errored", "deleting", "terminated", "deactivated"]

// Display order for the status filter dropdown — running first (the state
// admins care about most), unrelated to STATUS_KEY_BY_CODE's index-is-the-code
// ordering above.
const STATUS_FILTER_ORDER = ["running", "errored", "deactivated", "starting", "deleting", "terminated", "notfound"]

// Matches model.DefaultAgentDailyCreditLimit — applied when an agent has no
// daily_limit configured, same fallback the backend uses.
const DEFAULT_DAILY_CREDIT_LIMIT = 35000

export default {
	components: {
		PlusIcon,
		EllipsisVerticalIcon,
		TrashIcon,
		UsersIcon,
		CpuChipIcon,
		BanknotesIcon,
		LockClosedIcon,
		LockOpenIcon,
		TgButton,
		TigaLabsSearchInput,
		SelectDropdown,
		GridTable,
		TigaLabsPagination,
		AnimatedIncrementingNumber,
		AnimatedProgressBar,
		AssignOwnerModal,
		BulkSetModelModal,
		SetCreditLimitsModal
	},
	setup () {
		const modalManager = inject("modalManager")
		return { modalManager }
	},
	data () {
		return {
			PAGE_SIZE,
			orgName: window.CurrentUser?.org_name || "Your org",
			agents: [],
			// Org-wide status/owner counts for the stat cards (see statCounts).
			summary: null,
			spendSummary: null,
			statGroup: "status",
			statGroupTimer: null,
			search: "",
			users: [],
			selectedUserId: null,
			selectedStatus: null,
			selectedAgents: [],
			unselectedAgentIds: [],
			// True once GridTable's own "select all" (its header checkbox, or
			// our Select All link below calling selectAll() on it) is active —
			// mirrors GridTable's internal selectAllLocal via the @select-all
			// event, so bulk actions know to target "everything except
			// unselectedAgentIds" instead of just selectedAgents.
			selectAllMode: false,
			showBulkSetModelModal: false,
			showAssignOwnerModal: false,
			// Set when Assign Owner is opened from a row's menu — assignOwner
			// then targets just this agent instead of the current selection.
			assignOwnerRow: null,
			showCreditLimitsModal: false,
			// Set (to a full agent config, fetched fresh) when Credit Limits is
			// opened from a row's menu — SetCreditLimitsModal switches into
			// single-agent mode and saveCreditLimits targets just this agent
			// instead of the current selection.
			creditLimitsRow: null,
			openRowMenuId: null,
			// Screen coordinates for the teleported row-action menu (see
			// toggleRowMenu) — computed fresh each time it opens, since it's
			// teleported to <body> and can't rely on relative positioning.
			rowMenuPosition: { top: "0px", right: "0px" },
			page: 1,
			sortBy: "name",
			sortOrder: "asc",
			// fixed/fixedRight pin these columns when GridTable's column-overflow scrolls horizontally.
			tableColumns: [
				{ key: "name", label: "Agent", width: "16rem", fixed: true, sortable: true },
				{ key: "owner", label: "Owner", width: "11rem", sortable: true },
				{ key: "status", label: "Status", width: "8rem", sortable: true },
				{ key: "model", label: "Model", width: "10rem", sortable: true },
				{ key: "credits", label: "Spend today", width: "12rem" },
				{ key: "created_at", label: "Created", width: "8rem", sortable: true },
				{ key: "actions", label: "", width: "2rem", fixedRight: true }
			]
		}
	},
	computed: {
		ownerNames () {
			return [...new Set(this.agents.map(a => a.owner))].sort()
		},
		// id is the numeric status code the backend's ?status= param expects
		// (see STATUS_KEY_BY_CODE) — id: null means "All Statuses" (no filter).
		// key carries the STATUS_LABEL/STATUS_BADGE_CLASS lookup key so the
		// dropdown's option slot can render the same pill the table uses.
		statusOptions () {
			return [
				{ name: "All Statuses", id: null, key: null },
				...STATUS_FILTER_ORDER.map(key => ({ name: STATUS_LABEL[key] || key, id: STATUS_KEY_BY_CODE.indexOf(key), key }))
			]
		},
		// Falls back to counting the loaded agents client-side until summary loads.
		statCounts () {
			const running = this.summary ? this.summary.running : this.agents.filter(a => a.status === "running").length
			const errored = this.summary ? this.summary.errored : this.agents.filter(a => a.status === "errored").length
			const starting = this.summary ? this.summary.starting : this.agents.filter(a => a.status === "starting").length
			const total = this.summary ? this.summary.total : this.agents.length
			const owners = this.summary ? this.summary.owners : this.ownerNames.length
			const unattended = this.agents.filter(a => a.status === "errored" && a.lastHours > 24).length

			return { running, errored, starting, total, owners, unattended }
		},
		spendCounts () {
			if (this.spendSummary) {
				return {
					remaining: this.spendSummary.remaining_budget,
					budget: this.spendSummary.max_credit_budget,
					todaySpend: this.spendSummary.today_spend,
					todayCap: this.spendSummary.today_cap,
					lifetime: this.spendSummary.lifetime_agent_spend
				}
			}
			// Fallback until spendSummary loads: derive today's usage from agents already fetched.
			const todaySpend = this.agents.reduce((t, a) => t + a.used, 0)
			const todayCap = this.agents.reduce((t, a) => t + a.cap, 0)
			return { remaining: 0, budget: 0, todaySpend, todayCap, lifetime: todaySpend }
		},
		todaySpendPct () {
			if (!this.spendCounts.todayCap) {
				return 0
			}
			return Math.round((this.spendCounts.todaySpend / this.spendCounts.todayCap) * 100)
		},
		totalPages () {
			return Math.max(1, Math.ceil(this.agents.length / PAGE_SIZE))
		},
		pageStart () {
			return this.agents.length === 0 ? 0 : (this.page - 1) * PAGE_SIZE + 1
		},
		pageEnd () {
			return Math.min(this.page * PAGE_SIZE, this.agents.length)
		},
		// Sorting happens server-side (see _getAgents' Tiga-Pagination header) —
		// agents already arrive in sortBy/sortOrder order, so this only paginates.
		pagedAgents () {
			return this.agents.slice((this.page - 1) * PAGE_SIZE, this.page * PAGE_SIZE)
		},
		totalAgents () {
			return this.agents.length
		},
		totalSelectedDisplay () {
			if (this.selectAllMode) {
				return this.totalAgents - (this.unselectedAgentIds?.length || 0)
			}
			return this.selectedAgents?.length || 0
		}
	},
	watch: {
		// Snap back to the last real page if a delete/refetch shrank the list.
		agents () {
			if (this.page > this.totalPages) {
				this.page = this.totalPages
			}
		},
		search () {
			// TigaLabsSearchInput already debounces before updating this value,
			// so no extra debounce is needed here.
			this.page = 1
			this._getAgents()
		}
	},
	mounted () {
		// Agent admins get the fleet console; plain org admins do NOT qualify.
		if (!window.CurrentUser?.role?.permissions?.is_agent_admin) {
			this.$router.replace({ name: "Agents" })
			return
		}
		this._getUsers()
		this._getAgents()
		this._getSummary()
		this._getSpendSummary()
		this._startStatRotation()
		document.addEventListener("click", this._closeRowMenu)
		// The row menu is teleported to <body> as a fixed-position element
		// positioned from a one-time getBoundingClientRect() snapshot, so it
		// would drift out of place if the table (or the page) scrolls under
		// it — just close it instead. capture:true because scroll doesn't bubble.
		window.addEventListener("scroll", this._closeRowMenuOnScroll, true)
	},
	beforeUnmount () {
		this._stopStatRotation()
		document.removeEventListener("click", this._closeRowMenu)
		window.removeEventListener("scroll", this._closeRowMenuOnScroll, true)
	},
	methods: {
		// Returns every org agent (not just the caller's own) for an agent admin.
		async _getAgents () {
			const filterHeader = {
				search_term: this.search.trim()
			}
			const paginationHeader = {
				sort_by: this.sortBy,
				sort_order: this.sortOrder
			}
			const config = {
				params: {
					include_spend: true,
					...(this.selectedUserId ? { user_id: this.selectedUserId } : {}),
					...(this.selectedStatus !== null ? { status: this.selectedStatus } : {})
				},
				headers: {
					"Tiga-Filter": JSON.stringify(filterHeader),
					"Tiga-Pagination": JSON.stringify(paginationHeader)
				},
				loading: 250
			}
			const [err, res] = await aw(this.$http.get("/api/openhands/agents", config))
			if (err) {
				console.error("failed to load agents | agentsManagementPage#_getAgents", err)
				return
			}
			this.agents = (res?.data || []).map(this._mapAgentFromApi)
		},
		async _getUsers () {
			const [err, res] = await aw(this.$http.get("/api/users"))
			if (err) {
				console.error("failed to load users | agentsManagementPage#_getUsers", err)
				return
			}
			this.users = [{ name: "All Owners", id: null }, ...(res?.data || [])]
		},
		_onOwnerChange () {
			this._onFilterChange()
		},
		_onStatusChange () {
			this._onFilterChange()
		},
		// Spread into every select_all bulk-action payload so "select all"
		// resolves against the same owner/status filters the list is
		// currently showing, instead of every org agent matching search_term.
		_selectAllFilters () {
			return {
				...(this.selectedUserId ? { user_id: this.selectedUserId } : {}),
				...(this.selectedStatus !== null ? { status: this.selectedStatus } : {})
			}
		},
		_onFilterChange () {
			this.page = 1
			// The current selection can reference agents that fall outside the
			// new filter, so clear it rather than carry a stale/misleading
			// selection across filters.
			this.$refs.AgentsGridTable?.unselectAll()
			this.selectedAgents = []
			this.unselectedAgentIds = []
			this.selectAllMode = false
			this._getAgents()
		},
		_mapAgentFromApi (raw) {
			const updatedAt = raw?.updated_at ? new Date(raw.updated_at) : null
			const creditLimits = raw.agent_credit_limits || {}
			return {
				id: raw.id,
				name: raw.name,
				slug: `agent-${String(raw.id).slice(0, 8)}`,
				owner: raw.owner_name || "Unassigned",
				status: STATUS_KEY_BY_CODE[raw.status] || "notfound",
				model: raw?.settings?.model,
				used: raw.credits_used_today || 0,
				cap: (creditLimits.daily_limit_enabled && creditLimits.daily_limit) || DEFAULT_DAILY_CREDIT_LIMIT,
				// Raw agent_credit_limits, kept alongside the derived fields above so
				// toggleCreditLimitsLock can round-trip the other limit fields
				// unchanged when it flips just the lock (the backend replaces the
				// whole credit_limits object on save, not a per-field patch).
				creditLimits,
				lockedByAdmin: !!creditLimits.is_credit_limit_locked_by_admin,
				lastHours: updatedAt ? (Date.now() - updatedAt.getTime()) / 3600000 : 0,
				createdAt: raw.created_at,
				shell: false
			}
		},
		async _getSummary () {
			const [err, res] = await aw(this.$http.get("/api/openhands/admin/agents/summary"))
			if (err) {
				console.error("failed to load agent summary | agentsManagementPage#_getSummary", err)
				return
			}
			this.summary = res?.data || null
		},
		async _getSpendSummary () {
			const [err, res] = await aw(this.$http.get("/api/openhands/admin/agents/spend-summary"))
			if (err) {
				console.error("failed to load agent spend summary | agentsManagementPage#_getSpendSummary", err)
				return
			}
			this.spendSummary = res?.data || null
		},
		formatDollars,
		formatDollarsCompact,
		formatDollarsAbbreviated,
		formatCreditsCount,
		_setStatGroup (g) {
			this.statGroup = g
			// Manual selection restarts the timer so it doesn't flip right back.
			this._startStatRotation()
		},
		_startStatRotation () {
			this._stopStatRotation()
			this.statGroupTimer = setInterval(() => {
				this.statGroup = this.statGroup === "status" ? "spend" : "status"
			}, 5000)
		},
		_stopStatRotation () {
			if (this.statGroupTimer) {
				clearInterval(this.statGroupTimer)
				this.statGroupTimer = null
			}
		},
		statusLabel (s) {
			return STATUS_LABEL[s] || "Unknown"
		},
		badgeClass (s) {
			return STATUS_BADGE_CLASS[s] || "bg-murdr-active text-murdr-muted"
		},
		initials (name) {
			return (name || "").split(" ").map(p => p[0]).join("")
		},
		modelProvider (row) {
			const model = row?.model || ""
			const idx = model.indexOf("/")
			return idx === -1 ? null : model.slice(0, idx)
		},
		modelName (row) {
			const model = row?.model || ""
			const idx = model.indexOf("/")
			return idx === -1 ? model : model.slice(idx + 1)
		},
		barPct (row) {
			return row.cap ? Math.min(100, Math.round((row.used / row.cap) * 100)) : 0
		},
		// Thresholds: <=70% teal, 70-85% amber, >85% (or over cap) red.
		barColorClass (row) {
			if (row.used > row.cap || this.barPct(row) > 85) {
				return "bg-murdr-danger-ink"
			}
			return this.barPct(row) > 70 ? "bg-murdr-amber-ink" : "bg-murdr-teal"
		},
		usedTextClass (row) {
			if (row.used > row.cap || this.barPct(row) > 85) {
				return "text-murdr-danger-ink"
			}
			return this.barPct(row) > 70 ? "text-murdr-amber-ink" : "text-murdr-bone"
		},
		// Picks the single most important compliance flag for a row, highest
		// priority first, mirroring the design's one-flag-per-row layout.
		complianceFlag (row) {
			if (row.used > row.cap) {
				return { key: "over-cap", text: "Over spend cap", class: "bg-murdr-danger-wash text-murdr-danger-ink" }
			}
			if (this.barPct(row) >= 85) {
				return { key: "near-cap", text: `${this.barPct(row)}% of cap`, class: "bg-murdr-amber-wash text-murdr-amber-ink" }
			}
			if (row.model !== ORG_STANDARD_MODEL) {
				return { key: "off-model", text: "Off-standard model", class: "bg-murdr-amber-wash text-murdr-amber-ink" }
			}
			if (row.shell) {
				return { key: "shell", text: "Shell tools enabled", class: "bg-murdr-amber-wash text-murdr-amber-ink" }
			}
			if (row.status === "running" && row.used === 0 && row.lastHours >= 24) {
				return { key: "idle", text: `Idle ${Math.floor(row.lastHours / 24)}d`, class: "bg-murdr-active text-murdr-muted" }
			}
			return { key: "", text: "On standard", class: "" }
		},
		// GridTable owns selection state internally; these just mirror it into
		// our own selectedAgents/unselectedAgentIds for the "N of M Agents
		// Selected" summary. Call this.$refs.AgentsGridTable.selectAll() to
		// select all.
		handleSelected (selectedConfig) {
			const { globalSelectedItems } = selectedConfig

			const newSelectedAgents = []
			for (const agentId in globalSelectedItems) {
				newSelectedAgents.push(agentId)
			}

			this.selectedAgents = newSelectedAgents
		},
		handleUnselected (data) {
			this.unselectedAgentIds = []
			for (const agentId in data.globalUnselectedItems) {
				this.unselectedAgentIds = [...this.unselectedAgentIds, agentId]
			}
		},
		handleSelectAll (isSelectAllMode) {
			this.selectAllMode = isSelectAllMode
		},
		sortChanged (config) {
			this.sortBy = config.sortBy
			this.sortOrder = config.sortOrder
			this.page = 1
			this._getAgents()
		},
		goToAgent (row) {
			this.$router.push({ name: "Agent", params: { id: row.id } })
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
			// The menu itself is teleported to <body>, outside .agent-row-actions,
			// so both the trigger and the teleported menu must be checked here.
			if (!e.target.closest?.(".agent-row-actions, .agent-row-menu")) {
				this.openRowMenuId = null
			}
		},
		_closeRowMenuOnScroll () {
			if (this.openRowMenuId !== null) {
				this.openRowMenuId = null
			}
		},
		// row is set when triggered from a single agent's row menu; omitted
		// when triggered from the bulk-selection toolbar.
		// Bulk-only — a single row's own model is already set via the row
		// menu's "Set Model" item (openSetModelModal), which fetches the
		// full agent config for its api_key/base_url fields. Bulk only ever
		// touches the model field itself (see BulkSetAgentsModel), so this
		// modal has nothing to load per-agent and can just open directly.
		openBulkSetModelModal () {
			this.openRowMenuId = null
			this.showBulkSetModelModal = true
		},
		openAssignOwnerModal (row = null) {
			this.openRowMenuId = null
			this.assignOwnerRow = row
			this.showAssignOwnerModal = true
		},
		closeAssignOwnerModal () {
			this.showAssignOwnerModal = false
			this.assignOwnerRow = null
		},
		openCreateModal () {
			this.modalManager.showModal(NewAgentModal, {}, {
				created: this.handleAgentCreated,
				closed: () => this.modalManager.hideModal()
			})
		},
		// This page's rows are flattened by _mapAgentFromApi (no settings.base_url,
		// api_key, etc.), so SetModelModal needs the full agent config — fetch it
		// fresh rather than passing the row.
		async openSetModelModal (row) {
			this.openRowMenuId = null
			const [err, res] = await aw(this.$http.get(`/api/openhands/agents/${row.id}`, { loading: 250 }))
			if (err) {
				console.error("failed to load agent | agentsManagementPage#openSetModelModal", row.id, err)
				AlertManager.error("Failed to load agent")
				return
			}
			this.modalManager.showModal(SetModelModal, { agent: res?.data }, {
				updated: this.handleModelUpdated,
				closed: () => this.modalManager.hideModal()
			})
		},
		async handleModelUpdated () {
			this.modalManager.hideModal()
			await this._getAgents()
		},
		// row set → single-agent mode: fetch the full config (this page's
		// rows are flattened, no agent_credit_limits) and pass it to
		// SetCreditLimitsModal. row omitted → bulk mode, targeting the
		// current selection instead (see saveCreditLimits).
		async openCreditLimitsModal (row = null) {
			this.openRowMenuId = null
			if (!row) {
				this.creditLimitsRow = null
				this.showCreditLimitsModal = true
				return
			}

			const [err, res] = await aw(this.$http.get(`/api/openhands/agents/${row.id}`, { loading: 250 }))
			if (err) {
				console.error("failed to load agent | agentsManagementPage#openCreditLimitsModal", row.id, err)
				AlertManager.error("Failed to load agent")
				return
			}
			this.creditLimitsRow = res?.data || null
			this.showCreditLimitsModal = true
		},
		closeCreditLimitsModal () {
			this.showCreditLimitsModal = false
			this.creditLimitsRow = null
		},
		async handleAgentCreated () {
			this.modalManager.hideModal()
			await this._getAgents()
			await this._getSummary()
			await this._getSpendSummary()
		},
		// Table-level quick toggle alongside SetCreditLimitsModal's own "Locked
		// by Admin" toggle — saves opening the modal just to unlock an agent.
		// Sends row.creditLimits back unchanged apart from the flipped flag,
		// since the backend replaces the whole credit_limits object on save
		// (see UpdateOpenHandsAgent) rather than patching a single field.
		async toggleCreditLimitsLock (row) {
			this.openRowMenuId = null
			const nextValue = !row.lockedByAdmin

			if (!await $confirm({
				title: nextValue ? "Lock Spending Limits?" : "Unlock Spending Limits?",
				message: nextValue
					? `"${row.name}"'s owner will no longer be able to change its spending limits — only agent admins can.`
					: `"${row.name}"'s owner will be able to change its spending limits again.`,
				confirmButtonText: nextValue ? "Lock" : "Unlock",
				style: nextValue ? "danger" : "info"
			})) {
				return
			}

			const [err] = await aw(this.$http.put(`/api/openhands/agents/${row.id}`, {
				agent_credit_limits: {
					...row.creditLimits,
					is_credit_limit_locked_by_admin: nextValue
				}
			}))
			if (err) {
				console.error("failed to toggle credit limits lock | agentsManagementPage#toggleCreditLimitsLock", row.id, err)
				AlertManager.error(`Couldn't ${nextValue ? "lock" : "unlock"} spending limits for "${row.name}" — try again`)
				return
			}

			row.creditLimits = { ...row.creditLimits, is_credit_limit_locked_by_admin: nextValue }
			row.lockedByAdmin = nextValue
			AlertManager.success(nextValue
				? `Spending limits locked for "${row.name}" — only agent admins can change them now`
				: `Spending limits unlocked for "${row.name}" — its owner can change them again`)
		},
		async deleteSingle (row) {
			this.openRowMenuId = null
			const label = row.name || row.slug
			if (!await $confirm({
				title: "Delete Agent?",
				message: `Deleting "${label}" stops the container (if running) and removes the config. This cannot be undone.`,
				confirmButtonText: "Delete",
				style: "danger"
			})) {
				return
			}

			const [err] = await aw(this.$http.delete(`/api/openhands/agents/${row.id}`))
			if (err) {
				console.error("failed to delete agent | agentsManagementPage#deleteSingle", row.id, err)
				AlertManager.error(`Failed to delete ${label}`)
				return
			}

			this.agents = this.agents.filter(a => a.id !== row.id)
			this.selectedAgents = this.selectedAgents.filter(id => id !== row.id)
			AlertManager.success("Agent deleted")

			await this._getSummary()
			await this._getSpendSummary()
		},
		async deleteBulk () {
			this.openRowMenuId = null

			// In select-all mode, selectedAgents only ever holds the ids GridTable
			// has actually seen (the currently loaded page) — the true target set
			// is "every agent minus whatever's been explicitly unselected," which
			// is exactly what select_all + excluded_agent_ids tells the backend.
			const ids = [...this.selectedAgents]
			const excludedIds = [...this.unselectedAgentIds]
			const count = this.totalSelectedDisplay
			if (!count) {
				return
			}

			const plural = count > 1
			if (!await $confirm({
				title: `Delete ${count} Agent${plural ? "s" : ""}?`,
				message: `Deleting stops the container${plural ? "s" : ""} (if running) and removes the config${plural ? "s" : ""}. This cannot be undone.`,
				confirmButtonText: "Delete",
				style: "danger"
			})) {
				return
			}

			const payload = this.selectAllMode
				? { select_all: true, excluded_agent_ids: excludedIds, search_term: this.search.trim(), ...this._selectAllFilters() }
				: { agent_ids: ids, select_all: false }

			const [err, res] = await aw(this.$http.delete("/api/openhands/agents/bulk-delete", { data: payload }))
			if (err) {
				console.error("failed to bulk delete agents | agentsManagementPage#deleteBulk", err)
				AlertManager.error("Failed to delete agents")
				return
			}

			const deletedCount = res?.data?.deleted || 0

			if (this.selectAllMode) {
				// The target set was "everything minus excluded," so there's no
				// concrete id list to reconcile locally — just reload.
				this.selectAllMode = false
				this.selectedAgents = []
				this.unselectedAgentIds = []
				await this._getAgents()
			} else {
				this.agents = this.agents.filter((a) => !ids.includes(a.id))
				this.selectedAgents = this.selectedAgents.filter((id) => !ids.includes(id))
			}

			if (deletedCount) {
				AlertManager.success(`${deletedCount} agent${deletedCount > 1 ? "s" : ""} deleted`)
			}
			if (deletedCount < count) {
				AlertManager.error(`Failed to delete ${count - deletedCount} agent${count - deletedCount > 1 ? "s" : ""}`)
			}

			await this._getSummary()
			await this._getSpendSummary()
		},
		// A single row's menu targets just that agent (assignOwnerRow); otherwise
		// this falls back to the same select-all/explicit-ids branching as
		// deleteBulk — see its comment for why.
		async assignOwner (newOwnerId) {
			const singleRow = this.assignOwnerRow
			const ids = singleRow ? [singleRow.id] : [...this.selectedAgents]
			const excludedIds = [...this.unselectedAgentIds]
			const count = singleRow ? 1 : this.totalSelectedDisplay
			if (!count) {
				this.closeAssignOwnerModal()
				return
			}

			const payload = (!singleRow && this.selectAllMode)
				? { select_all: true, excluded_agent_ids: excludedIds, search_term: this.search.trim(), new_owner_id: newOwnerId, ...this._selectAllFilters() }
				: { agent_ids: ids, select_all: false, new_owner_id: newOwnerId }

			const [err, res] = await aw(this.$http.put("/api/openhands/agents/bulk-assign-owner", payload))
			this.closeAssignOwnerModal()
			if (err) {
				console.error("failed to assign agent owner | agentsManagementPage#assignOwner", err)
				AlertManager.error("Failed to assign owner")
				return
			}

			const updatedCount = res?.data?.updated || 0
			if (!singleRow) {
				this.selectAllMode = false
				this.selectedAgents = []
				this.unselectedAgentIds = []
			}

			if (updatedCount) {
				AlertManager.success(`Owner assigned to ${updatedCount} agent${updatedCount > 1 ? "s" : ""}`)
			}
			if (updatedCount < count) {
				AlertManager.error(`Failed to assign owner on ${count - updatedCount} agent${count - updatedCount > 1 ? "s" : ""}`)
			}

			// Owner names changed rather than rows disappearing, so a refetch
			// (not a local filter, like deleteBulk does) is what reflects it.
			await this._getAgents()
		},
		// Bulk-only (see openBulkSetModelModal) — same select-all/explicit-ids
		// branching as deleteBulk/assignOwner, minus the single-row case.
		// { apiKey, baseUrl } are optional BYOK overrides applied to every
		// targeted agent alongside the model (see BulkSetAgentsModel).
		async bulkSetModel ({ model: newModel, apiKey, baseUrl }) {
			const ids = [...this.selectedAgents]
			const excludedIds = [...this.unselectedAgentIds]
			const count = this.totalSelectedDisplay
			if (!count) {
				this.showBulkSetModelModal = false
				return
			}

			const payload = {
				...(this.selectAllMode
					? { select_all: true, excluded_agent_ids: excludedIds, search_term: this.search.trim(), ...this._selectAllFilters() }
					: { agent_ids: ids, select_all: false }),
				model: newModel,
				...(apiKey ? { api_key: apiKey } : {}),
				...(baseUrl ? { base_url: baseUrl } : {})
			}

			const [err, res] = await aw(this.$http.put("/api/openhands/agents/bulk-set-model", payload))
			this.showBulkSetModelModal = false
			if (err) {
				console.error("failed to bulk set agent model | agentsManagementPage#bulkSetModel", err)
				const msg = err?.response?.data
				AlertManager.error(typeof msg === "string" && msg ? msg : "Failed to set model")
				return
			}

			const updatedCount = res?.data?.updated || 0
			this.selectAllMode = false
			this.selectedAgents = []
			this.unselectedAgentIds = []

			if (updatedCount) {
				AlertManager.success(`Model updated on ${updatedCount} agent${updatedCount > 1 ? "s" : ""}`)
			}
			if (updatedCount < count) {
				AlertManager.error(`Failed to set model on ${count - updatedCount} agent${count - updatedCount > 1 ? "s" : ""}`)
			}

			await this._getAgents()
		},
		// SetCreditLimitsModal hands back only the fields it actually touched
		// (wire keys: daily_limit/weekly_limit/absolute_limit) — single-agent
		// mode always touches all three, bulk mode only the ones its
		// checkboxes had checked. creditLimitsRow set means the former; unset
		// means the latter, same select-all/explicit-ids branching as
		// bulkSetModel.
		async saveCreditLimits (fieldPayload) {
			if (this.creditLimitsRow) {
				await this._saveSingleCreditLimits(fieldPayload)
			} else {
				await this._saveBulkCreditLimits(fieldPayload)
			}
		},
		async _saveSingleCreditLimits (fieldPayload) {
			const row = this.creditLimitsRow
			const [err] = await aw(this.$http.put(`/api/openhands/agents/${row.id}`, {
				agent_credit_limits: {
					// Not editable in this modal — preserved as-is (see
					// SetCreditLimitsModal's limitRows comment for why).
					session_limit: row.agent_credit_limits?.session_limit || 0,
					...fieldPayload
				}
			}, { loading: 250 }))
			this.closeCreditLimitsModal()
			if (err) {
				console.error("failed to update agent credit limits | agentsManagementPage#_saveSingleCreditLimits", row.id, err)
				const msg = err?.response?.data
				AlertManager.error(typeof msg === "string" && msg ? msg : "Failed to update spending limits")
				return
			}

			AlertManager.success("Spending limits updated")
			await this._getAgents()
		},
		async _saveBulkCreditLimits (fieldPayload) {
			const ids = [...this.selectedAgents]
			const excludedIds = [...this.unselectedAgentIds]
			const count = this.totalSelectedDisplay
			if (!count || Object.keys(fieldPayload).length === 0) {
				this.closeCreditLimitsModal()
				return
			}

			const payload = {
				...(this.selectAllMode
					? { select_all: true, excluded_agent_ids: excludedIds, search_term: this.search.trim(), ...this._selectAllFilters() }
					: { agent_ids: ids, select_all: false }),
				...fieldPayload
			}

			const [err, res] = await aw(this.$http.put("/api/openhands/agents/bulk-set-credit-limits", payload))
			this.closeCreditLimitsModal()
			if (err) {
				console.error("failed to bulk set agent credit limits | agentsManagementPage#_saveBulkCreditLimits", err)
				const msg = err?.response?.data
				AlertManager.error(typeof msg === "string" && msg ? msg : "Failed to set spending limits")
				return
			}

			const updatedCount = res?.data?.updated || 0
			this.selectAllMode = false
			this.selectedAgents = []
			this.unselectedAgentIds = []

			if (updatedCount) {
				AlertManager.success(`Spending limits updated on ${updatedCount} agent${updatedCount > 1 ? "s" : ""}`)
			}
			if (updatedCount < count) {
				AlertManager.error(`Failed to set spending limits on ${count - updatedCount} agent${count - updatedCount > 1 ? "s" : ""}`)
			}

			await this._getAgents()
		}
	}
}
</script>

<style scoped>
/* The outgoing group of 3 cards fades out as a whole. No enter classes here
   on purpose — the incoming group's entrance is handled per-card below, via
   .stat-pop, so the two don't double up. */
.stat-fade-leave-active {
	transition: opacity 0.25s ease;
}
.stat-fade-leave-to {
	opacity: 0;
}

/* Each card pops in on its own, staggered via the inline transition-delay
   set on each card (0ms, 90ms, 180ms) so they animate in as 1, 2, 3. */
.stat-pop-enter-active {
	transition: opacity 0.35s ease, transform 0.35s ease;
}
.stat-pop-enter-from {
	opacity: 0;
	transform: translateY(6px);
}
</style>
