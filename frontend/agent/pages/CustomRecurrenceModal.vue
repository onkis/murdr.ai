<template lang="pug">
ModalWrapper(
	:modal-open="open"
	@close-dialog="close"
	panel-size-classes="my-8 w-full max-w-md"
)
	.flex.flex-col.gap-y-6.p-2
		h2.font-display.text-lg.font-bold.text-murdr-bone Custom recurrence

		.grid.items-center.gap-x-4.gap-y-4(
			class="grid-cols-[5.75rem_minmax(0,1fr)]"
		)
			label.text-sm.text-murdr-muted Repeat every
			.flex.items-center.gap-x-3
				input.w-16.rounded-lg.border.border-murdr-border.bg-murdr-night.px-3.py-2.text-sm.text-murdr-bone(
					v-model.number="form.interval"
					type="number"
					min="1"
					aria-label="Repeat interval"
				)
				SelectDropdown.flex-auto(
					v-model="form.custom_frequency"
					:options="frequencyOptions"
					:no-min-width="true"
					:use-fixed="true"
				)

			label.self-start.pt-1.text-sm.text-murdr-muted(
				v-if="form.custom_frequency === 'weekly'"
			) Repeat on
			.flex.items-center.justify-between(
				v-if="form.custom_frequency === 'weekly'"
			)
				AppButton.h-7.w-7(
					v-for="day in days"
					:key="day.value"
					:type="form.days_of_week.includes(day.value) ? 'primary' : 'standard'"
					:aria-label="day.long"
					class="!rounded-full !px-1 !py-0 text-xs"
					@click="toggleDay(day.value)"
				) {{ day.short }}

			label.text-sm.text-murdr-muted(
				v-if="form.custom_frequency === 'monthly'"
			) Repeat on
			SelectDropdown(
				v-if="form.custom_frequency === 'monthly'"
				v-model="form.monthly_mode"
				:options="monthlyOptions"
				:no-min-width="true"
				:use-fixed="true"
			)

			label.self-start.pt-1.text-sm.text-murdr-muted Ends
			.flex.flex-col.gap-y-3
				label.flex.items-center.gap-x-3.text-sm.text-murdr-bone
					input.h-5.w-5.border-murdr-border-strong.bg-murdr-night.text-murdr-violet(
						type="radio"
						value="never"
						v-model="form.end_type"
					)
					span Never
				label.flex.items-center.gap-x-3.text-sm.text-murdr-bone
					input.h-5.w-5.border-murdr-border-strong.bg-murdr-night.text-murdr-violet(
						type="radio"
						value="on_date"
						v-model="form.end_type"
					)
					span.w-16 On
					input.flex-auto.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.px-3.py-2.text-sm(
						type="date"
						v-model="form.end_date"
						:disabled="form.end_type !== 'on_date'"
					)
				label.flex.items-center.gap-x-3.text-sm.text-murdr-bone
					input.h-5.w-5.border-murdr-border-strong.bg-murdr-night.text-murdr-violet(
						type="radio"
						value="after_count"
						v-model="form.end_type"
					)
					span.w-16 After
					.flex.flex-auto.items-center.rounded-lg.border.border-murdr-border.bg-murdr-night
						input.w-16.border-0.bg-transparent.text-murdr-bone.px-3.py-2.text-sm(
							type="number"
							min="1"
							v-model.number="form.occurrence_limit"
							:disabled="form.end_type !== 'after_count'"
						)
						span.text-sm.text-murdr-subtle occurrences

		.flex.justify-end.gap-x-3.pt-1
			AppButton(
				type="standard"
				@click="close"
			) Cancel
			AppButton(
				type="primary"
				:disabled="!isValid"
				@click="apply"
			) Done
</template>

<script>
import ModalWrapper from "../components/ModalWrapper.vue"
import SelectDropdown from "../components/SelectDropdown.vue"
import AppButton from "../components/base/AppButton.vue"

const DAYS = [
	{ value: 0, short: "S", long: "Sunday" },
	{ value: 1, short: "M", long: "Monday" },
	{ value: 2, short: "T", long: "Tuesday" },
	{ value: 3, short: "W", long: "Wednesday" },
	{ value: 4, short: "T", long: "Thursday" },
	{ value: 5, short: "F", long: "Friday" },
	{ value: 6, short: "S", long: "Saturday" }
]

export default {
	components: { ModalWrapper, SelectDropdown, AppButton },
	props: {
		recurrence: {
			type: Object,
			required: true
		},
		startDate: {
			type: String,
			required: true
		}
	},
	emits: ["applied", "closed"],
	data () {
		const start = new Date(`${this.startDate}T12:00:00`)
		return {
			open: true,
			days: DAYS,
			frequencyOptions: [
				{ value: "hourly", name: "hour" },
				{ value: "daily", name: "day" },
				{ value: "weekly", name: "week" },
				{ value: "monthly", name: "month" },
				{ value: "yearly", name: "year" }
			],
			startDay: start.getDate(),
			startWeekday: start.getDay(),
			form: {
				custom_frequency: this.recurrence.custom_frequency || "weekly",
				interval: Number(this.recurrence.interval || 1),
				days_of_week: [...(this.recurrence.days_of_week || [start.getDay()])],
				monthly_mode: this.recurrence.monthly_mode || "day_of_month",
				monthly_ordinal: Number(this.recurrence.monthly_ordinal || Math.ceil(start.getDate() / 7)),
				end_type: this.recurrence.end_type || "never",
				end_date: this.recurrence.end_date || "",
				occurrence_limit: Number(this.recurrence.occurrence_limit || 10)
			}
		}
	},
	computed: {
		monthlyOptions () {
			return [
				{ value: "day_of_month", name: `Day ${this.startDay}` },
				{ value: "weekday", name: `The ${this.ordinalLabel} ${this.weekdayLabel}` }
			]
		},
		isValid () {
			if (this.form.interval < 1) { return false }
			if (this.form.custom_frequency === "weekly" && !this.form.days_of_week.length) { return false }
			if (this.form.end_type === "on_date" && !this.form.end_date) { return false }
			if (this.form.end_type === "after_count" && this.form.occurrence_limit < 1) { return false }
			return true
		},
		weekdayLabel () {
			return DAYS.find((day) => day.value === this.startWeekday)?.long || ""
		},
		ordinalLabel () {
			return ["first", "second", "third", "fourth", "fifth"][this.form.monthly_ordinal - 1] || "last"
		}
	},
	methods: {
		toggleDay (day) {
			if (this.form.days_of_week.includes(day)) {
				this.form.days_of_week = this.form.days_of_week.filter((value) => value !== day)
			} else {
				this.form.days_of_week = [...this.form.days_of_week, day].sort((a, b) => a - b)
			}
		},
		apply () {
			if (!this.isValid) { return }
			this.$emit("applied", {
				...this.form,
				days_of_week: [...this.form.days_of_week],
				day_of_month: this.startDay,
				monthly_weekday: this.startWeekday
			})
		},
		async close () {
			this.open = false
			await this.$wait(500)
			this.$emit("closed")
		}
	}
}
</script>
