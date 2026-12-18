<template lang="pug">
.font-display.font-semibold.text-murdr-bone
	| Usage Metrics

template(v-if="metrics")
	.flex.flex-col.gap-y-4
		.flex.flex-none.items-center.w-full(
			class="gap-x-4 md:gap-x-6 lg:gap-x-8"
		)
			.flex.flex-col
				.flex-none.text-sm.font-medium.text-murdr-bone.w-48
					| Daily Limit
				.flex-none.text-xs.w-48.text-murdr-muted
					| Resets {{ dailyResetLabel }}
			.flex-auto
				ProgressBar(
					class="h-2.5"
					:animateFill="true"
					fillColor="rgb(var(--murdr-teal))"
					backgroundColor="rgb(var(--murdr-border))"
					borderColor="rgb(var(--murdr-border))"
					:percentage="dailyPercentage"
				)
			.flex-none.text-right
				.text-sm.text-murdr-bone
					template(v-if="hasDailyLimitSummary")
						| {{ formatDollars(metrics.agent_daily_credits_spent) }} / {{ formatDollarsCompact(metrics.agent_daily_credits_limit) }} &middot; {{ (dailyPercentage * 100).toFixed(2) }}% used
					template(v-else)
						| {{ (dailyPercentage * 100).toFixed(2) }}% used
				.text-xs.font-mono.text-murdr-subtle(v-if="hasDailyLimitSummary")
					| {{ formatCreditsCount(metrics.agent_daily_credits_spent) }} / {{ formatCreditsCount(metrics.agent_daily_credits_limit) }} credits

		.grid.gap-3(
			class="grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6"
		)
			.p-3.rounded-xl.border.border-murdr-border.flex.flex-col.bg-murdr-night(
				v-for="(featureSpendItem, index) in metrics?.agent_credits_by_feature_daily"
				:key="index"
			)
				.text-xs.font-medium.text-murdr-muted
					| {{ (featureSpendItem?.feature) === "openhands_agent" ? "agent_tokens" : featureSpendItem?.feature }}
				.flex.flex-col.mt-1
					.text-xl.font-bold.text-murdr-bone
						| {{ formatDollars(featureSpendItem?.credits) }}
					.text-xs.font-mono.text-murdr-subtle
						| {{ formatCreditsCount(featureSpendItem?.credits) }} credits

	.flex.flex-col.gap-y-4
		.flex.flex-none.items-center.w-full(
			class="gap-x-4 md:gap-x-6 lg:gap-x-8"
		)
			.flex.flex-col
				.flex-none.text-sm.font-medium.text-murdr-bone.w-48
					| Weekly Limit
				.flex-none.text-xs.w-48.text-murdr-muted
					| Resets {{ weeklyResetLabel }}
			.flex-auto
				ProgressBar(
					class="h-2.5"
					:animateFill="true"
					fillColor="rgb(var(--murdr-teal))"
					backgroundColor="rgb(var(--murdr-border))"
					borderColor="rgb(var(--murdr-border))"
					:percentage="weeklyPercentage"
				)
			.flex-none.text-right
				.text-sm.text-murdr-bone
					template(v-if="hasWeeklyLimitSummary")
						| {{ formatDollars(metrics.agent_weekly_credits_spent) }} / {{ formatDollarsCompact(metrics.agent_weekly_credits_limit) }} &middot; {{ (weeklyPercentage * 100).toFixed(2) }}% used
					template(v-else-if="hasWeeklySpentSummary")
						| {{ formatDollars(metrics.agent_weekly_credits_spent) }} spent &middot; no limit
					template(v-else)
						| {{ (weeklyPercentage * 100).toFixed(2) }}% used
				.text-xs.font-mono.text-murdr-subtle(v-if="hasWeeklyLimitSummary")
					| {{ formatCreditsCount(metrics.agent_weekly_credits_spent) }} / {{ formatCreditsCount(metrics.agent_weekly_credits_limit) }} credits
				.text-xs.font-mono.text-murdr-subtle(v-else-if="hasWeeklySpentSummary")
					| {{ formatCreditsCount(metrics.agent_weekly_credits_spent) }} credits

		//- 📝 Breakdown Weekly
		.grid.gap-3(
			class="grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6"
		)
			.p-3.rounded-xl.border.border-murdr-border.flex.flex-col.bg-murdr-night(
				v-for="(featureSpendItem, index) in metrics?.agent_credits_by_feature_weekly"
				:key="index"
			)
				.text-xs.font-medium.text-murdr-muted
					| {{ (featureSpendItem?.feature) === "openhands_agent" ? "Agent Tokens" : featureSpendItem?.feature }}
				.flex.flex-col.mt-1
					.text-xl.font-bold.text-murdr-bone
						| {{ formatDollars(featureSpendItem?.credits) }}
					.text-xs.font-mono.text-murdr-subtle
						| {{ formatCreditsCount(featureSpendItem?.credits) }} credits

	.flex.flex-col.gap-y-4
		.flex.flex-none.items-center.w-full(
			class="gap-x-4 md:gap-x-6 lg:gap-x-8"
		)
			.flex.flex-col
				.flex-none.text-sm.font-medium.text-murdr-bone.w-48
					| Lifetime Usage
			.flex-auto.text-sm.text-murdr-bone
				| Total: {{ formatDollars(lifetimeTotalCredits) }}
				span.text-xs.font-mono.text-murdr-subtle.ml-1
					| ({{ formatCreditsCount(lifetimeTotalCredits) }} credits)

		//- 📝 Breakdown Lifetime
		.grid.gap-3(
			class="grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6"
		)
			.p-3.rounded-xl.border.border-murdr-border.flex.flex-col.bg-murdr-night(
				v-for="(featureSpendItem, index) in metrics?.agent_credits_by_feature_absolute"
				:key="index"
			)
				.text-xs.font-medium.text-murdr-muted
					| {{ (featureSpendItem?.feature) === "openhands_agent" ? "Agent Tokens" : featureSpendItem?.feature }}
				.flex.flex-col.mt-1
					.text-xl.font-bold.text-murdr-bone
						| {{ formatDollars(featureSpendItem?.credits) }}
					.text-xs.font-mono.text-murdr-subtle
						| {{ formatCreditsCount(featureSpendItem?.credits) }} credits

//- 📝 Skeleton shown until the first usage-metrics fetch resolves
template(v-else)
	.flex.flex-col.gap-y-4.animate-pulse(
		v-for="n in 3"
		:key="n"
	)
		.flex.flex-none.items-center.w-full(
			class="gap-x-4 md:gap-x-6 lg:gap-x-8"
		)
			.flex.flex-col.gap-y-2
				.h-4.w-24.rounded.bg-murdr-border
				.h-3.w-32.rounded.bg-murdr-active
			.flex-auto.rounded-full.bg-murdr-border(class="h-2.5")
			.flex-none.h-3.w-16.rounded.bg-murdr-border

		.grid.gap-3(
			class="grid-cols-3 md:grid-cols-4 lg:grid-cols-5 xl:grid-cols-6"
		)
			.p-3.rounded-xl.border.border-murdr-border.flex.flex-col.gap-y-2.bg-murdr-night(
				v-for="i in 5"
				:key="i"
			)
				.h-3.w-16.rounded.bg-murdr-border
				.h-5.w-12.rounded.bg-murdr-border
</template>

<script>
import dayjs from "dayjs"
import utc from "dayjs/plugin/utc"
import timezone from "dayjs/plugin/timezone"
import ProgressBar from "../components/ProgressBar.vue"
import { formatCreditsCount, formatDollars, formatDollarsCompact } from "./credits.js"

dayjs.extend(utc)
dayjs.extend(timezone)

// Must mirror model.DefaultCreditWindowTimezone in pkg/model/agentconfig.go —
// the credit window's calendar week resets at Sunday midnight in this zone.
const CREDIT_WINDOW_TIMEZONE = "America/New_York"

export default {
	components: { ProgressBar },

	props: {
		agentId: {
			type: String,
			required: true
		},
		active: {
			type: Boolean,
			required: false,
			default: false
		}
	},

	data () {
		return {
			metrics: null,
			nowTick: Date.now()
		}
	},

	computed: {
		dailyPercentage () {
			return this.metrics?.agent_daily_credits_used_percentage || 0
		},
		weeklyPercentage () {
			return this.metrics?.agent_weekly_credits_used_percentage || 0
		},
		hasDailyLimitSummary () {
			return typeof this.metrics?.agent_daily_credits_spent === "number" &&
				typeof this.metrics?.agent_daily_credits_limit === "number" &&
				this.metrics.agent_daily_credits_limit > 0
		},
		hasWeeklyLimitSummary () {
			return typeof this.metrics?.agent_weekly_credits_spent === "number" &&
				typeof this.metrics?.agent_weekly_credits_limit === "number" &&
				this.metrics.agent_weekly_credits_limit > 0
		},
		hasWeeklySpentSummary () {
			return typeof this.metrics?.agent_weekly_credits_spent === "number" &&
				(!this.metrics?.agent_weekly_credits_limit)
		},
		lifetimeTotalCredits () {
			return (this.metrics?.agent_credits_by_feature_absolute || [])
				.reduce((sum, item) => sum + (item?.credits || 0), 0)
		},
		// Countdown to the next daily reset — midnight in
		// CREDIT_WINDOW_TIMEZONE. Depends on nowTick (ticked every minute in
		// mounted()) so it counts down live rather than freezing at mount time.
		dailyResetLabel () {
			const nowInTz = dayjs(this.nowTick).tz(CREDIT_WINDOW_TIMEZONE)
			const reset = nowInTz.add(1, "day").startOf("day")
			const minutesLeft = reset.diff(nowInTz, "minute")
			const hours = Math.floor(minutesLeft / 60)
			const minutes = minutesLeft % 60
			if (hours > 0) {
				return `in ${hours} hr ${minutes} min`
			}
			return `in ${minutes} min`
		},
		// The next weekly reset — Sunday midnight in CREDIT_WINDOW_TIMEZONE —
		// rendered in the viewer's own local timezone.
		weeklyResetLabel () {
			const nowInTz = dayjs().tz(CREDIT_WINDOW_TIMEZONE)
			const daysUntilSunday = (7 - nowInTz.day()) % 7
			let reset = nowInTz.startOf("day").add(daysUntilSunday, "day")
			if (!reset.isAfter(nowInTz)) {
				reset = reset.add(7, "day")
			}
			return dayjs(reset.toDate()).format("dddd h:mma")
		}
	},

	watch: {
		agentId: {
			immediate: true,
			handler () {
				this._fetchUsageMetrics()
			}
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
		formatDollars,
		formatDollarsCompact,
		formatCreditsCount,

		async _fetchUsageMetrics () {
			if (!this.agentId) { return }
			const [err, res] = await aw(this.$http.get(
				`/api/openhands/agents/${this.agentId}/usage-metrics`
			))
			if (err) {
				AlertManager.error("Failed to load usage metrics")
				return
			}

			this.metrics = res?.data || null
		}
	}
}
</script>
