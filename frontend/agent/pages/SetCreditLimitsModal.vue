<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col(class="gap-y-5")
		.flex.items-start.justify-between.gap-x-2
			div
				.font-display.text-lg.font-semibold.text-murdr-bone
					| Spending Limits
				.text-xs.font-normal.text-murdr-muted(
					class="mt-0.5"
				)
					template(v-if="isBulk")
						| {{ count }} agent{{ count > 1 ? "s" : "" }} &middot; toggle a limit to change it for all of them
					template(v-else)
						| {{ agent.name }} &middot; {{ enabledCount }} of {{ limitRows.length }} enforced
			XCircleClose(
				@click="close"
			)

		.flex.items-center.justify-between.gap-x-3.rounded-xl.border.border-murdr-border.bg-murdr-night(
			class="px-3.5 py-2.5"
		)
			div
				.text-xs.font-semibold.uppercase.tracking-wide.text-murdr-bone
					| Locked by Admin
				.text-xs.text-murdr-muted
					template(v-if="isBulk")
						| Toggle to lock or unlock spending limits for all selected agents
					template(v-else)
						| Only agent admins can change these limits while locked
			BaseToggle(
				:model-value="locked"
				@changed="toggleLocked($event)"
			)

		.flex.flex-col(class="gap-y-5")
			.flex.flex-col(
				v-for="row in limitRows"
				:key="row.field"
				class="gap-y-1.5"
			)
				.flex.items-center.justify-between.gap-x-3
					label.font-semibold.uppercase(
						class="text-xs tracking-wide"
						:style="{ color: row.labelColor }"
					)
						| {{ row.label }}
					BaseToggle(
						:model-value="row.enabled"
						@changed="toggleField(row.field, $event)"
					)

				.flex.items-baseline.gap-x-1.border-b-2(
					class="pb-1"
					:style="{ borderColor: row.underline }"
				)
					span.credit-limit-input.flex-none.select-none(
						:style="{ color: row.valueColor }"
					) $
					input.credit-limit-input.flex-1.min-w-0.border-0.outline-none.bg-transparent(
						type="text"
						inputmode="decimal"
						class="focus:ring-0 focus:outline-0"
						:readonly="!row.enabled"
						:value="row.displayValue"
						:style="{ color: row.valueColor }"
						@keydown="onFieldKeydown"
						@input="onFieldInput(row.field, $event)"
					)
					span.flex-none.text-xs.font-mono.whitespace-nowrap(:style="{ color: row.unitColor }")
						| {{ row.unit }}
				.text-xs(
					v-if="row.enabled"
					:style="{ color: row.metaColor }"
				)
					| {{ row.statusLine }}
				.text-xs.text-murdr-subtle(v-else)
					| Not enforced &middot; {{ row.offNote }}
				.text-xs.font-medium.rounded-lg.bg-murdr-amber-wash.text-murdr-amber-ink(
					v-if="row.over"
					class="px-2.5 py-1.5"
				)
					| {{ row.belowText }}

		.flex.gap-x-2.border-t.border-murdr-border.pt-3
			AppButton.flex-1(
				type="standard"
				@click="close"
			)
				span Cancel
			AppButton.flex-1(
				type="primary"
				@click="handleSave"
				:disabled="!canSave || submitting"
			)
				span Apply
</template>

<script>
import dayjs from "dayjs"
import utc from "dayjs/plugin/utc"
import timezone from "dayjs/plugin/timezone"

import ModalWrapper from "../components/ModalWrapper.vue"
import AppButton from "../components/base/AppButton.vue"
import BaseToggle from "../components/base/BaseToggle.vue"
import XCircleClose from "../components/base/XCircleClose.vue"
import {
	formatCreditsCount,
	formatDollarInput,
	formatDollars,
	formatDollarsCompact,
	onDollarKeydown,
	parseDollarInput,
	sanitizeDollarInput
} from "./credits.js"

dayjs.extend(utc)
dayjs.extend(timezone)

const aw = window.aw

// Must mirror model.DefaultCreditWindowTimezone in pkg/model/agentconfig.go —
// same zone UsageMetrics.vue uses for its daily/weekly reset countdowns.
const CREDIT_WINDOW_TIMEZONE = "America/New_York"

// Mirrors model.DefaultAgentDailyCreditLimit — applied when daily_limit is 0.
const DEFAULT_DAILY_CREDIT_LIMIT = 35000

// Single-agent mode always touches all three fields (mirrors the full
// agent_credit_limits replace EditAgentModal already sends) — enabled seeds
// from the agent's own daily/weekly/absolute_limit_enabled flag (not from
// whether the number happens to be nonzero), and value seeds from whatever
// number is on record even when disabled, since AgentCreditLimitSettings
// keeps it around specifically so re-enabling restores the last configured
// cap. Bulk mode starts every toggle off and untouched instead — nothing
// should change until the admin actually flips a toggle (see toggleField):
// bulk-editing a limit is opt-in per field, not a default.
function initField (stored, enabledStored, fallbackWhenOff, isBulk) {
	if (isBulk) {
		return { touched: false, enabled: false, input: formatDollarInput(fallbackWhenOff), value: fallbackWhenOff }
	}
	const n = Number(stored) || 0
	const credits = n > 0 ? n : fallbackWhenOff
	return { touched: true, enabled: !!enabledStored, input: formatDollarInput(credits), value: credits }
}

export default {
	components: {
		ModalWrapper,
		AppButton,
		BaseToggle,
		XCircleClose
	},
	props: {
		// Present for the single-agent row menu; omitted for the bulk toolbar
		// button, which passes count instead (see isBulk).
		agent: {
			type: Object,
			default: null
		},
		count: {
			type: Number,
			default: 0
		}
	},
	emits: ["close", "confirmed"],
	data () {
		const cl = this.agent?.agent_credit_limits || {}
		const isBulk = !this.agent
		return {
			open: true,
			submitting: false,
			// Each field keeps its typed value even while toggled off — turning a
			// limit back on restores the last cap instead of starting from zero.
			// The number and the enabled flag both get saved (see handleSave), so
			// the backend (AgentCreditLimitSettings) can honor that even after a
			// full page reload, not just within one open-modal session.
			fields: {
				dailyLimit: initField(cl.daily_limit, cl.daily_limit_enabled, DEFAULT_DAILY_CREDIT_LIMIT, isBulk),
				weeklyLimit: initField(cl.weekly_limit, cl.weekly_limit_enabled, 0, isBulk),
				absoluteLimit: initField(cl.absolute_limit, cl.absolute_limit_enabled, 0, isBulk)
			},
			// Fixed once fetched in mounted() (single-agent mode only — a bulk
			// selection has no one "used so far" number to show). Doesn't change
			// as the fields above are edited; only used to flag an already-
			// exceeded cap.
			usage: {
				dailySpent: 0,
				weeklySpent: 0,
				lifetimeSpent: 0
			},
			nowTick: Date.now(),
			// Whether an agent admin has locked these limits from the agent's
			// own owner editing them (EditAgentModal / AgentPage's
			// Customize tab). Single-agent mode is always "touched" (mirrors
			// how it already always sends daily/weekly/absolute); bulk mode
			// starts untouched so the lock is opt-in per the toggle, like the
			// fields above (see toggleLocked).
			locked: !isBulk && !!cl.is_credit_limit_locked_by_admin,
			lockedTouched: !isBulk
		}
	},
	computed: {
		isBulk () {
			return !this.agent
		},
		canSave () {
			return this.isBulk ? (Object.values(this.fields).some(f => f.touched) || this.lockedTouched) : true
		},
		enabledCount () {
			return Object.values(this.fields).filter(f => f.enabled).length
		},
		dailyResetLabel () {
			const nowInTz = dayjs(this.nowTick).tz(CREDIT_WINDOW_TIMEZONE)
			const reset = nowInTz.add(1, "day").startOf("day")
			const minutesLeft = reset.diff(nowInTz, "minute")
			const hours = Math.floor(minutesLeft / 60)
			const minutes = minutesLeft % 60
			return hours > 0 ? `in ${hours} hr ${minutes} min` : `in ${minutes} min`
		},
		weeklyResetLabel () {
			const nowInTz = dayjs(this.nowTick).tz(CREDIT_WINDOW_TIMEZONE)
			const daysUntilSunday = (7 - nowInTz.day()) % 7
			let reset = nowInTz.startOf("day").add(daysUntilSunday, "day")
			if (!reset.isAfter(nowInTz)) {
				reset = reset.add(7, "day")
			}
			return dayjs(reset.toDate()).format("dddd h:mma")
		},
		// No Session Limit row — pkg/model/agentconfig.go's spending-limit check
		// only ever looks at daily/weekly/absolute, so there's no usage to show
		// against it. agentsManagementPage preserves it unedited on save.
		limitRows () {
			return [
				this._buildRow({
					field: "dailyLimit",
					label: "Daily Limit",
					window: `Resets ${this.dailyResetLabel}`,
					offNote: `Falls back to the ${formatDollarsCompact(DEFAULT_DAILY_CREDIT_LIMIT)}/day (${formatCreditsCount(DEFAULT_DAILY_CREDIT_LIMIT)} credits) org default`,
					used: this.usage.dailySpent
				}),
				this._buildRow({
					field: "weeklyLimit",
					label: "Weekly Limit",
					window: `Resets ${this.weeklyResetLabel}`,
					offNote: "No cap",
					used: this.usage.weeklySpent
				}),
				this._buildRow({
					field: "absoluteLimit",
					label: "Lifetime Limit",
					window: "Lifetime, never resets",
					offNote: "No cap, never resets",
					used: this.usage.lifetimeSpent
				})
			]
		}
	},
	mounted () {
		this._tickInterval = setInterval(() => {
			this.nowTick = Date.now()
		}, 60 * 1000)
		// A bulk selection has no single agent to fetch usage for.
		if (!this.isBulk) {
			this._fetchUsage()
		}
	},
	beforeUnmount () {
		clearInterval(this._tickInterval)
	},
	methods: {
		_buildRow ({ field, label, window, offNote, used }) {
			const f = this.fields[field]
			const capValue = Number(f.value) || 0
			const over = !this.isBulk && f.enabled && capValue > 0 && used > capValue
			return {
				field,
				label,
				unit: `${formatCreditsCount(capValue)} credits`,
				touched: f.touched,
				enabled: f.enabled,
				displayValue: f.input,
				statusLine: this.isBulk
					? window
					: `${formatDollars(used)} (${formatCreditsCount(used)} credits) used · ${window}`,
				offNote,
				over,
				belowText: over
					? `Already ${formatDollars(used)} (${formatCreditsCount(used)} credits) used against a ${formatDollarsCompact(capValue)} cap`
					: "",
				underline: over ? "rgb(var(--murdr-danger-ink))" : (f.enabled ? "rgb(var(--murdr-border-strong))" : "rgb(var(--murdr-border))"),
				valueColor: over ? "rgb(var(--murdr-danger-ink))" : (f.enabled ? "rgb(var(--murdr-bone))" : "rgb(var(--murdr-subtle))"),
				labelColor: !f.touched ? "rgb(var(--murdr-subtle))" : (f.enabled ? "rgb(var(--murdr-muted))" : "rgb(var(--murdr-subtle))"),
				unitColor: f.enabled ? "rgb(var(--murdr-muted))" : "rgb(var(--murdr-subtle))",
				metaColor: over ? "rgb(var(--murdr-danger-ink))" : "rgb(var(--murdr-muted))"
			}
		},
		// In bulk mode, the mere act of flipping a toggle is what marks that
		// field for the request (see canSave/handleSave) — there's no
		// separate checkbox. It starts off/untouched, so an admin who wants
		// to explicitly disable a limit for the whole selection flips it on
		// then off; that's still "touched" either way.
		toggleField (field, next) {
			this.fields[field].touched = true
			this.fields[field].enabled = next
		},
		toggleLocked (next) {
			this.lockedTouched = true
			this.locked = next
		},
		// Blocks a non-numeric keystroke before it ever reaches the input, so
		// typing a letter doesn't even flash on screen — onFieldInput below is
		// still the real guard (it also has to handle paste).
		onFieldKeydown (event) {
			onDollarKeydown(event)
		},
		onFieldInput (field, event) {
			const sanitized = sanitizeDollarInput(event.target.value)
			this.fields[field].input = sanitized
			this.fields[field].value = parseDollarInput(sanitized)
			// Force the DOM back in sync even when the sanitized string doesn't
			// change — Vue's :value binding only touches the DOM when the bound
			// string actually differs.
			event.target.value = sanitized
		},
		async _fetchUsage () {
			const [err, res] = await aw(this.$http.get(`/api/openhands/agents/${this.agent.id}/usage-metrics`))
			if (err) {
				console.error("failed to load usage metrics | SetCreditLimitsModal#_fetchUsage", this.agent.id, err)
				return
			}
			const data = res?.data || {}
			this.usage = {
				dailySpent: data.agent_daily_credits_spent || 0,
				weeklySpent: data.agent_weekly_credits_spent || 0,
				lifetimeSpent: (data.agent_credits_by_feature_absolute || [])
					.reduce((sum, item) => sum + (item?.credits || 0), 0)
			}
		},
		// Both modes just hand the resolved field values up to
		// agentsManagementPage, which knows whether to PUT a single agent or
		// PUT the bulk-set-credit-limits route (with select-all/explicit-ids)
		// — this modal has no idea which agents are actually targeted.
		async handleSave () {
			if (this.submitting || !this.canSave) {
				return
			}
			this.submitting = true

			const keyByField = { dailyLimit: "daily_limit", weeklyLimit: "weekly_limit", absoluteLimit: "absolute_limit" }
			const enabledKeyByField = {
				dailyLimit: "daily_limit_enabled",
				weeklyLimit: "weekly_limit_enabled",
				absoluteLimit: "absolute_limit_enabled"
			}
			const payload = {}
			for (const field in this.fields) {
				const f = this.fields[field]
				if (!f.touched) {
					continue
				}
				// The number is always sent, on or off — AgentCreditLimitSettings
				// keeps it either way so re-enabling later restores this same cap;
				// *_enabled is what actually decides whether it's enforced.
				payload[keyByField[field]] = Number(f.value) || 0
				payload[enabledKeyByField[field]] = f.enabled
			}
			// Single-agent mode is always touched; bulk mode only when the
			// admin actually flipped the toggle (see toggleLocked/lockedTouched).
			if (this.lockedTouched) {
				payload.is_credit_limit_locked_by_admin = this.locked
			}

			this.open = false
			await this.$wait(500)
			this.$emit("confirmed", payload)
		},
		async close () {
			this.open = false
			await this.$wait(500)
			this.$emit("close")
		}
	}
}
</script>

<style scoped>
.credit-limit-input {
	font-size: 34px;
	line-height: 42px;
	font-weight: 600;
	letter-spacing: -0.02em;
	font-variant-numeric: tabular-nums;
}

/* BaseToggle's headlessui Switch shows a blue focus ring on click by default —
   drop it here rather than in the shared component, which other pages may
   still want it on. */
:deep(button[role="switch"]) {
	--tw-ring-shadow: 0 0 #0000 !important;
}
</style>
