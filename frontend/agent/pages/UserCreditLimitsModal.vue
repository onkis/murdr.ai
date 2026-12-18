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
				.text-xs.text-murdr-muted(
					class="mt-0.5"
				)
					template(v-if="isBulk")
						| {{ count }} user{{ count > 1 ? "s" : "" }} &middot; Apply replaces both limits for all of them
					template(v-else)
						| {{ user?.user_name }} &middot; {{ enabledCount ? `${enabledCount} of ${limitRows.length} enforced` : "Unlimited" }}
			XCircleClose(
				@click="close"
			)

		.text-xs.text-murdr-muted
			| Covers what {{ isBulk ? "each user" : "this user" }} spends directly and through every agent they own.

		.text-xs.font-medium.rounded-lg.bg-murdr-amber-wash.text-murdr-amber-ink(
			v-if="isBulk && mixed"
			class="px-2.5 py-1.5"
		)
			| The selected users have different limits. Apply sets all of them to what's shown here.

		.flex.flex-col(class="gap-y-5")
			.flex.flex-col(
				v-for="row in limitRows"
				:key="row.field"
				class="gap-y-1.5"
			)
				.flex.items-center.justify-between.gap-x-3
					label.font-semibold.uppercase(
						class="text-xs tracking-wide"
						:class="row.enabled ? 'text-murdr-muted' : 'text-murdr-subtle'"
					)
						| {{ row.label }}
					BaseToggle(
						:model-value="row.enabled"
						@changed="toggleField(row.field, $event)"
					)

				.flex.items-baseline.gap-x-1.border-b-2(
					class="pb-1"
					:style="{ borderColor: row.over ? 'rgb(var(--murdr-danger-ink))' : (row.enabled ? 'rgb(var(--murdr-border-strong))' : 'rgb(var(--murdr-border))') }"
				)
					span.credit-limit-input.flex-none.select-none(
						:style="{ color: row.over ? 'rgb(var(--murdr-danger-ink))' : (row.enabled ? 'rgb(var(--murdr-bone))' : 'rgb(var(--murdr-subtle))') }"
					) $
					input.credit-limit-input.flex-1.min-w-0.border-0.outline-none.bg-transparent(
						type="text"
						inputmode="decimal"
						class="focus:ring-0 focus:outline-0"
						:readonly="!row.enabled"
						:value="row.displayValue"
						:style="{ color: row.over ? 'rgb(var(--murdr-danger-ink))' : (row.enabled ? 'rgb(var(--murdr-bone))' : 'rgb(var(--murdr-subtle))') }"
						@keydown="onFieldKeydown"
						@input="onFieldInput(row.field, $event)"
					)
					span.flex-none.text-xs.font-mono.whitespace-nowrap(:class="row.enabled ? 'text-murdr-muted' : 'text-murdr-subtle'")
						| {{ row.unit }}
				.text-xs(
					v-if="row.enabled"
					:class="row.over ? 'text-murdr-danger-ink' : 'text-murdr-muted'"
				)
					| {{ row.statusLine }}
				.text-xs.text-murdr-subtle(v-else)
					| Not enforced &middot; Unlimited

		.flex.gap-x-2.border-t.border-murdr-border.pt-3
			AppButton.flex-1(
				type="standard"
				@click="close"
			)
				span Cancel
			AppButton.flex-1(
				type="primary"
				@click="handleSave"
				:disabled="submitting"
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
	onDollarKeydown,
	parseDollarInput,
	sanitizeDollarInput
} from "./credits.js"

dayjs.extend(utc)
dayjs.extend(timezone)

const { aw, AlertManager } = window

// Must mirror model.DefaultCreditWindowTimezone in pkg/model/agentconfig.go.
const CREDIT_WINDOW_TIMEZONE = "America/New_York"

export default {
	components: {
		ModalWrapper,
		AppButton,
		BaseToggle,
		XCircleClose
	},
	props: {
		// A row from GET /api/users-roles. Null means bulk mode: the page
		// passes count/initialLimits/mixed and sends the request itself.
		user: {
			type: Object,
			default: null
		},
		count: {
			type: Number,
			default: 0
		},
		// Starting values in bulk mode: the selected users' shared limits, or
		// null (start Unlimited) when they differ.
		initialLimits: {
			type: Object,
			default: null
		},
		mixed: {
			type: Boolean,
			default: false
		}
	},
	emits: ["close", "saved", "confirmed"],
	data () {
		const cl = this.user?.credit_limits || this.initialLimits || {}
		const dailyCredits = Number(cl.daily_limit) || 0
		const weeklyCredits = Number(cl.weekly_limit) || 0
		return {
			open: true,
			submitting: false,
			// Each field keeps its number while toggled off, so turning a limit
			// back on restores the last cap (UserCreditLimitSettings stores both).
			fields: {
				dailyLimit: { enabled: !!cl.daily_limit_enabled, input: formatDollarInput(dailyCredits), value: dailyCredits },
				weeklyLimit: { enabled: !!cl.weekly_limit_enabled, input: formatDollarInput(weeklyCredits), value: weeklyCredits }
			},
			nowTick: Date.now()
		}
	},
	computed: {
		isBulk () {
			return !this.user
		},
		enabledCount () {
			return Object.values(this.fields).filter(f => f.enabled && f.value > 0).length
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
		limitRows () {
			return [
				this._buildRow("dailyLimit", "Daily Limit", `Resets ${this.dailyResetLabel}`, this.user?.credits_spent_daily),
				this._buildRow("weeklyLimit", "Weekly Limit", `Resets ${this.weeklyResetLabel}`, this.user?.credits_spent_weekly)
			]
		}
	},
	mounted () {
		this._tickInterval = setInterval(() => {
			this.nowTick = Date.now()
		}, 60 * 1000)
	},
	beforeUnmount () {
		clearInterval(this._tickInterval)
	},
	methods: {
		_buildRow (field, label, window, used) {
			const f = this.fields[field]
			const cap = Number(f.value) || 0
			const hasUsage = typeof used === "number"
			return {
				field,
				label,
				unit: `${formatCreditsCount(cap)} credits`,
				enabled: f.enabled,
				displayValue: f.input,
				statusLine: hasUsage
					? `${formatDollars(used)} (${formatCreditsCount(used)} credits) used · ${window}`
					: window,
				over: hasUsage && f.enabled && cap > 0 && used >= cap
			}
		},
		toggleField (field, next) {
			this.fields[field].enabled = next
		},
		onFieldKeydown (event) {
			onDollarKeydown(event)
		},
		onFieldInput (field, event) {
			const sanitized = sanitizeDollarInput(event.target.value)
			this.fields[field].input = sanitized
			this.fields[field].value = parseDollarInput(sanitized)
			// Keep the DOM in sync even when the sanitized string doesn't change.
			event.target.value = sanitized
		},
		async handleSave () {
			if (this.submitting) {
				return
			}
			this.submitting = true

			// Numbers are always sent, on or off; *_enabled decides enforcement.
			const payload = {
				daily_limit: Number(this.fields.dailyLimit.value) || 0,
				daily_limit_enabled: this.fields.dailyLimit.enabled,
				weekly_limit: Number(this.fields.weeklyLimit.value) || 0,
				weekly_limit_enabled: this.fields.weeklyLimit.enabled
			}

			// Bulk mode: the page knows which roles are selected and sends the
			// bulk request (mirrors SetCreditLimitsModal/agentsManagementPage).
			if (this.isBulk) {
				this.$emit("confirmed", payload)
				this.close()
				return
			}

			const [err, res] = await aw(this.$http.put(`/api/role/${this.user.role_id}/credit-limits`, payload))
			this.submitting = false
			if (err) {
				AlertManager.error("Failed to save spending limits")
				return console.error("failed to save credit limits | UserCreditLimitsModal#handleSave", err)
			}

			AlertManager.success(`${this.user.user_name} spending limits updated`)
			this.$emit("saved", res?.data || payload)
			this.close()
		},
		close () {
			this.open = false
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

/* BaseToggle's headlessui Switch shows a blue focus ring on click by default. */
:deep(button[role="switch"]) {
	--tw-ring-shadow: 0 0 #0000 !important;
}
</style>
