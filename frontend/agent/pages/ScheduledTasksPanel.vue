<template lang="pug">
.h-full.min-h-0.flex.flex-col.gap-y-4.text-murdr-bone
	.flex.items-center.justify-between.gap-x-3
		.font-display.text-base.font-semibold.text-murdr-bone Scheduled Tasks

	.grid.gap-4(
		class="xl:grid-cols-[minmax(0,1fr)_28rem]"
	)
		.flex.flex-col.rounded-xl.border.border-murdr-border.divide-y.divide-murdr-border.overflow-hidden.bg-murdr-night
			.text-center.text-murdr-subtle.text-sm.py-8(
				v-if="!loading && !tasks.length"
			) No scheduled tasks.
			.text-center.text-murdr-subtle.text-sm.py-8(
				v-else-if="loading && !tasks.length"
			) Loading scheduled tasks…
			.flex.flex-col.divide-y.divide-murdr-border(
				v-else
			)
				.scheduled-task-card.px-4(
					v-for="task in tasks"
					:key="task.id"
					class="py-3.5"
				)
					.flex.items-start.justify-between.gap-x-3
						.text-sm.font-semibold.text-murdr-bone.truncate.min-w-0 {{ task.name }}
						.scheduled-task-actions.flex-none.flex.items-center.gap-x-2
							TigaLabsToggle(
								size="small"
								:model-value="task.enabled"
								:is-enabled="!savingTaskId"
								@toggle-changed="toggleEnabled(task, $event)"
							)
							button.text-murdr-muted(
								title="Run now"
								class="hover:text-murdr-teal-ink disabled:opacity-40"
								:disabled="savingTaskId === task.id"
								@click="runNow(task)"
							)
								PlayIcon.w-5.h-5
							button.text-murdr-muted(
								title="Edit"
								class="hover:text-murdr-lavender"
								@click="startEdit(task)"
							)
								PencilSquareIcon.w-5.h-5
							button.text-murdr-muted(
								title="Delete"
								class="hover:text-murdr-danger-ink"
								@click="deleteTask(task)"
							)
								TrashIcon.w-5.h-5
					.scheduled-task-badges.flex.flex-wrap.items-center.gap-2.mt-2
						span.text-xs.font-bold.rounded-full.flex-none.whitespace-nowrap(
							class="px-2.5 py-0.5"
							:class="task.enabled ? 'bg-murdr-teal-wash text-murdr-teal-ink' : 'bg-murdr-active text-murdr-muted'"
						) {{ task.enabled ? "Enabled" : "Disabled" }}
						span.text-xs.font-semibold.rounded-full.flex-none.whitespace-nowrap(
							v-if="task.last_status"
							class="px-2.5 py-0.5"
							:class="statusClass(task.last_status)"
						) Latest run: {{ statusLabel(task.last_status) }}
						span.text-xs.font-medium.rounded-full.bg-murdr-violet-wash.text-murdr-violet-ink.max-w-full.truncate(
							v-if="task.notification?.enabled"
							class="px-2.5 py-0.5"
							:title="`Notify: ${notificationLabel(task.notification)}`"
						) Notify: {{ notificationLabel(task.notification) }}
					.text-xs.text-murdr-muted.mt-2 {{ cadenceLabel(task.schedule) }}
					.scheduled-task-metadata.grid.gap-x-4.gap-y-1.text-xs.text-murdr-muted.mt-2(
						class="grid-cols-[repeat(auto-fit,minmax(8rem,1fr))]"
					)
						div.whitespace-nowrap
							span.text-murdr-subtle Next:&nbsp;
							span {{ formatDateTime(task.next_run_at) }}
						div.whitespace-nowrap
							span.text-murdr-subtle Last:&nbsp;
							span {{ formatDateTime(task.last_run_at) }}
						div.truncate(
							:title="task.last_error"
						)
							span.text-murdr-subtle Error:&nbsp;
							span {{ task.last_error || "None" }}
					.flex.items-center.gap-x-3.mt-3
						button.inline-flex.items-center.gap-x-1.text-xs.font-medium.text-murdr-lavender(
							class="hover:text-murdr-violet-bright"
							@click="toggleRuns(task)"
						)
							ClockIcon.w-4.h-4.flex-none
							span {{ expandedTaskId === task.id ? "Hide Runs" : "Runs" }}
						button.inline-flex.items-center.gap-x-1.text-xs.font-medium.text-murdr-lavender(
							v-if="task.last_thread_id"
							class="hover:text-murdr-violet-bright"
							@click="$emit('select-thread', task.last_thread_id)"
						)
							ChatBubbleLeftRightIcon.w-4.h-4.flex-none
							span Thread
					.mt-3.rounded-lg.border.border-murdr-border.bg-murdr-feather.overflow-hidden(
						v-if="expandedTaskId === task.id"
					)
						.text-center.text-murdr-subtle.text-xs.py-4(
							v-if="loadingRunsId === task.id"
						) Loading runs…
						.text-center.text-murdr-subtle.text-xs.py-4(
							v-else-if="!(runsByTaskId[task.id] || []).length"
						) No runs yet.
						.divide-y.divide-murdr-border(
							v-else
						)
							.px-3.py-2.flex.items-center.gap-x-3.text-xs(
								v-for="run in runsByTaskId[task.id]"
								:key="run.id"
							)
								span.rounded-full.px-2.font-semibold.flex-none(
									class="py-0.5"
									:class="statusClass(run.status)"
								) {{ statusLabel(run.status) }}
								span.text-murdr-muted.flex-none {{ run.trigger }}
								span.text-murdr-muted.flex-auto.truncate {{ formatDateTime(run.scheduled_for) }}
								button.text-murdr-lavender.flex-none(
									v-if="run.agent_convo_thread_id"
									class="hover:text-murdr-violet-bright"
									@click="$emit('select-thread', run.agent_convo_thread_id)"
								)
									ChatBubbleLeftRightIcon.w-4.h-4

		form.rounded-xl.border.border-murdr-border.bg-murdr-night.p-4.flex.flex-col.gap-y-4(
			@submit.prevent="saveTask"
		)
			.flex.items-center.justify-between
				.font-display.text-sm.font-semibold.text-murdr-bone {{ editingTaskId ? "Edit Task" : "Create Task" }}
				button.text-xs.text-murdr-muted(
					v-if="editingTaskId"
					type="button"
					class="hover:text-murdr-bone"
					@click="resetForm"
				) Cancel
			div
				label.block.text-xs.font-medium.text-murdr-muted.mb-1 Name
				input.w-full.rounded-lg.border.border-murdr-border.bg-murdr-feather.text-murdr-bone.px-3.text-sm(
					class="py-1.5"
					v-model="form.name"
					type="text"
				)
			div
				label.block.text-xs.font-medium.text-murdr-muted.mb-1 Prompt
				textarea.w-full.rounded-lg.border.border-murdr-border.bg-murdr-feather.text-murdr-bone.px-3.py-2.text-sm.resize-y(
					v-model="form.prompt"
					rows="7"
				)
			.flex.items-center.justify-between
				label.text-xs.font-medium.text-murdr-muted Enabled
				TigaLabsToggle(
					size="small"
					v-model="form.enabled"
				)
			.rounded-xl.border.border-murdr-border.p-3.flex.flex-col.gap-y-3(class="bg-murdr-feather/60")
				.flex.items-center.justify-between
					label.text-xs.font-medium.text-murdr-muted Notify me when complete
					TigaLabsToggle(
						size="small"
						v-model="form.notification.enabled"
					)
				.text-xs.text-murdr-subtle One summary is sent after the run finishes.
				div(v-if="form.notification.enabled")
					label.block.text-xs.font-medium.text-murdr-muted.mb-1 Email address
					input.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.px-3.text-sm(class="py-1.5" v-model="form.notification.email_address" type="email")
			.grid.grid-cols-2.gap-3
				div
					label.block.text-xs.font-medium.text-murdr-muted.mb-1 Start date
					input.w-full.rounded-lg.border.border-murdr-border.bg-murdr-feather.text-murdr-bone.px-3.text-sm(
						class="py-1.5"
						v-model="form.schedule.start_date"
						type="date"
					)
				div
					label.block.text-xs.font-medium.text-murdr-muted.mb-1 Start time
					input.w-full.rounded-lg.border.border-murdr-border.bg-murdr-feather.text-murdr-bone.px-3.text-sm(
						class="py-1.5"
						v-model="form.schedule.start_time"
						type="time"
					)
				div.col-span-2
					label.block.text-xs.font-medium.text-murdr-muted.mb-1 Repeat
					SelectDropdown.w-full(
						v-model="form.schedule.repeat"
						@selected="handleRepeatChange"
						:options="repeatOptions"
						label-field="label"
						:no-min-width="true"
						:use-fixed="true"
					)
			TgButton.w-full(
				v-if="form.schedule.repeat === 'custom'"
				type="primaryOutline"
				@click.prevent="openCustomRecurrence"
			)
				.flex.w-full.items-center.justify-between.text-left.text-xs
					div
						.font-medium.text-murdr-lavender {{ customRecurrenceSummary }}
						.text-murdr-muted Edit custom recurrence
					PencilSquareIcon.h-4.w-4.text-murdr-lavender
			.grid.grid-cols-2.gap-3(v-if="form.schedule.repeat !== 'none' && form.schedule.repeat !== 'custom'")
				div
					label.block.text-xs.font-medium.text-murdr-muted.mb-1 Ends
					SelectDropdown.w-full(
						v-model="form.schedule.end_type"
						:options="endOptions"
						:no-min-width="true"
						:use-fixed="true"
					)
				div(v-if="form.schedule.end_type === 'on_date'")
					label.block.text-xs.font-medium.text-murdr-muted.mb-1 End date
					input.w-full.rounded-lg.border.border-murdr-border.bg-murdr-feather.text-murdr-bone.px-3.text-sm(class="py-1.5" type="date" v-model="form.schedule.end_date")
				div(v-if="form.schedule.end_type === 'after_count'")
					label.block.text-xs.font-medium.text-murdr-muted.mb-1 Occurrences
					input.w-full.rounded-lg.border.border-murdr-border.bg-murdr-feather.text-murdr-bone.px-3.text-sm(
						class="py-1.5"
						v-model.number="form.schedule.occurrence_limit"
						type="number"
						min="1"
					)
			.flex.items-center.justify-end.gap-x-2
				TgButton(
					type="standard"
					@click.prevent="resetForm"
				)
					span Reset
				TgButton(
					type="primary"
					:disabled="saving"
					@click.prevent="saveTask"
				)
					span {{ saving ? "Saving…" : (editingTaskId ? "Save Task" : "Create Task") }}
</template>

<script>
import {
	ChatBubbleLeftRightIcon,
	ClockIcon,
	PencilSquareIcon,
	PlayIcon,
	TrashIcon
} from "@heroicons/vue/24/outline"
import { inject } from "vue"
import SelectDropdown from "../components/SelectDropdown.vue"
import TigaLabsToggle from "../components/TigaLabsToggle.vue"
import TgButton from "../components/tg_base/TgButton.vue"
import CustomRecurrenceModal from "./CustomRecurrenceModal.vue"

export const SCHEDULE_POLL_INTERVAL_MS = 5000

const WEEKDAYS = [
	{ value: 0, label: "Sun" },
	{ value: 1, label: "Mon" },
	{ value: 2, label: "Tue" },
	{ value: 3, label: "Wed" },
	{ value: 4, label: "Thu" },
	{ value: 5, label: "Fri" },
	{ value: 6, label: "Sat" }
]

function blankForm () {
	const now = new Date(Date.now() + 60 * 60 * 1000)
	now.setMinutes(0, 0, 0)
	const timezone = window.CurrentUser?.timezone || Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC"
	const start = zonedStartParts(now, timezone)
	return {
		name: "",
		prompt: "",
		enabled: true,
		schedule: {
			...start,
			timezone,
			repeat: "none",
			custom_frequency: "weekly",
			interval: 1,
			days_of_week: [now.getDay()],
			monthly_mode: "day_of_month",
			day_of_month: now.getDate(),
			monthly_ordinal: Math.ceil(now.getDate() / 7),
			end_type: "never",
			end_date: "",
			occurrence_limit: 10
		},
		notification: {
			enabled: false,
			channel: "email",
			email_address: window.CurrentUser?.email || ""
		}
	}
}

function scheduleDate (schedule) {
	return new Date(`${schedule.start_date}T${schedule.start_time}:00`)
}

function zonedStartParts (value, timezone) {
	const date = new Date(value)
	const parts = Object.fromEntries(new Intl.DateTimeFormat("en-CA", {
		timeZone: timezone,
		year: "numeric",
		month: "2-digit",
		day: "2-digit",
		hour: "2-digit",
		minute: "2-digit",
		hourCycle: "h23"
	}).formatToParts(date).map((part) => [part.type, part.value]))
	return {
		start_date: `${parts.year}-${parts.month}-${parts.day}`,
		start_time: `${parts.hour}:${parts.minute}`
	}
}

function repeatForSchedule (schedule) {
	if (schedule.frequency === "once") { return "none" }
	if (schedule.interval !== 1) { return "custom" }
	if (schedule.frequency === "daily") { return "daily" }
	if (schedule.frequency === "yearly") { return "yearly" }
	if (schedule.frequency === "weekly") {
		if (JSON.stringify(schedule.days_of_week) === JSON.stringify([1, 2, 3, 4, 5])) { return "weekdays" }
		return (schedule.days_of_week || []).length === 1 ? "weekly" : "custom"
	}
	if (schedule.frequency === "monthly" && schedule.monthly_mode === "weekday") {
		return schedule.monthly_ordinal === -1 ? "monthly_last" : "monthly_ordinal"
	}
	return "custom"
}

export function buildSchedulePayload (form) {
	const source = form.schedule
	const start = scheduleDate(source)
	const weekday = start.getDay()
	const preset = source.repeat
	let frequency = "once"
	let interval = 1
	let daysOfWeek = []
	let monthlyMode = ""
	let dayOfMonth = 0
	let monthlyWeekday = 0
	let monthlyOrdinal = 0
	if (preset === "daily") {
		frequency = "daily"
	} else if (preset === "weekly") {
		frequency = "weekly"
		daysOfWeek = [weekday]
	} else if (preset === "weekdays") {
		frequency = "weekly"
		daysOfWeek = [1, 2, 3, 4, 5]
	} else if (preset === "monthly_ordinal" || preset === "monthly_last") {
		frequency = "monthly"
		monthlyMode = "weekday"
		monthlyWeekday = weekday
		monthlyOrdinal = preset === "monthly_last" ? -1 : Math.ceil(start.getDate() / 7)
	} else if (preset === "yearly") {
		frequency = "yearly"
	} else if (preset === "custom") {
		frequency = source.custom_frequency
		interval = Number(source.interval || 1)
		if (frequency === "weekly") {
			daysOfWeek = [...source.days_of_week].sort((a, b) => a - b)
		}
		if (frequency === "monthly") {
			monthlyMode = source.monthly_mode
			dayOfMonth = Number(source.day_of_month || start.getDate())
			monthlyWeekday = weekday
			monthlyOrdinal = Number(source.monthly_ordinal || 1)
		}
	}
	const schedule = {
		frequency,
		interval,
		starts_at: `${source.start_date}T${source.start_time}`,
		end_type: frequency === "once" ? "never" : source.end_type
	}
	if (daysOfWeek.length) {
		schedule.days_of_week = daysOfWeek
	}
	if (monthlyMode) {
		schedule.monthly_mode = monthlyMode
		if (monthlyMode === "day_of_month") {
			schedule.day_of_month = dayOfMonth || start.getDate()
		} else {
			schedule.monthly_weekday = monthlyWeekday
			schedule.monthly_ordinal = monthlyOrdinal
		}
	}
	if (schedule.end_type === "on_date") {
		schedule.end_date = source.end_date
	} else if (schedule.end_type === "after_count") {
		schedule.occurrence_limit = Number(source.occurrence_limit || 1)
	}
	return schedule
}

export function buildNotificationPayload (form) {
	return {
		enabled: Boolean(form.notification?.enabled),
		channel: "email",
		email_address: (form.notification?.email_address || "").trim()
	}
}

export function cadenceLabel (schedule = {}) {
	const interval = schedule.interval || 1
	const every = interval === 1 ? "Every" : `Every ${interval}`
	const time = new Date(schedule.starts_at)
	const at = Number.isNaN(time.getTime())
		? ""
		: ` at ${new Intl.DateTimeFormat(undefined, { hour: "numeric", minute: "2-digit", timeZone: schedule.timezone }).format(time)}`
	switch (schedule.frequency) {
		case "once":
			return `Does not repeat${at}`
		case "hourly":
			return `${every} hour${interval === 1 ? "" : "s"}`
		case "daily":
			return `${every} day${interval === 1 ? "" : "s"}${at}`
		case "weekly": {
			const days = (schedule.days_of_week || []).map((d) => WEEKDAYS.find((w) => w.value === d)?.label).filter(Boolean).join(", ")
			return `${every} week${interval === 1 ? "" : "s"} on ${days || "none"}${at}`
		}
		case "monthly": {
			const ordinal = { 1: "first", 2: "second", 3: "third", 4: "fourth", "-1": "last" }[schedule.monthly_ordinal]
			const rule = schedule.monthly_mode === "weekday"
				? `the ${ordinal} ${WEEKDAYS.find((w) => w.value === schedule.monthly_weekday)?.label || ""}`
				: `day ${schedule.day_of_month}`
			return `${every} month${interval === 1 ? "" : "s"} on ${rule}${at}`
		}
		case "yearly":
			return `${every} year${interval === 1 ? "" : "s"}${at}`
		default:
			return "Unknown cadence"
	}
}

export default {
	components: {
		ChatBubbleLeftRightIcon,
		ClockIcon,
		PencilSquareIcon,
		PlayIcon,
		SelectDropdown,
		TigaLabsToggle,
		TgButton,
		TrashIcon
	},
	props: {
		agent: {
			type: Object,
			required: true
		}
	},
	emits: ["select-thread", "refresh-threads"],
	setup () {
		const modalManager = inject("modalManager", {
			showModal: () => {},
			hideModal: () => {}
		})
		return { modalManager }
	},
	data () {
		return {
			tasks: [],
			runsByTaskId: {},
			loading: false,
			loadingRunsId: null,
			saving: false,
			savingTaskId: null,
			editingTaskId: null,
			expandedTaskId: null,
			pollHandle: null,
			lastRepeat: "none",
			form: blankForm(),
			endOptions: [
				{ value: "never", name: "Never" },
				{ value: "on_date", name: "On date" },
				{ value: "after_count", name: "After occurrences" }
			]
		}
	},
	computed: {
		customRecurrenceSummary () {
			const schedule = this.form.schedule
			const interval = Number(schedule.interval || 1)
			const units = {
				hourly: "hour",
				daily: "day",
				weekly: "week",
				monthly: "month",
				yearly: "year"
			}
			let summary = `Every ${interval === 1 ? "" : `${interval} `}${units[schedule.custom_frequency] || "week"}${interval === 1 ? "" : "s"}`
			if (schedule.custom_frequency === "weekly") {
				const labels = schedule.days_of_week.map((value) => WEEKDAYS.find((day) => day.value === value)?.label).filter(Boolean)
				summary += ` on ${labels.join(", ")}`
			}
			if (schedule.end_type === "on_date" && schedule.end_date) {
				summary += `, until ${schedule.end_date}`
			} else if (schedule.end_type === "after_count") {
				summary += `, ${schedule.occurrence_limit} occurrences`
			}
			return summary
		},
		repeatOptions () {
			const start = scheduleDate(this.form.schedule)
			const weekday = new Intl.DateTimeFormat(undefined, { weekday: "long" }).format(start)
			const monthDay = new Intl.DateTimeFormat(undefined, { month: "long", day: "numeric" }).format(start)
			const ordinal = ["first", "second", "third", "fourth", "fifth"][Math.ceil(start.getDate() / 7) - 1]
			return [
				{ value: "none", label: "Does not repeat" },
				{ value: "daily", label: "Daily" },
				{ value: "weekly", label: `Weekly on ${weekday}` },
				{ value: "monthly_ordinal", label: `Monthly on the ${ordinal} ${weekday}` },
				{ value: "monthly_last", label: `Monthly on the last ${weekday}` },
				{ value: "yearly", label: `Annually on ${monthDay}` },
				{ value: "weekdays", label: "Every weekday (Monday to Friday)" },
				{ value: "custom", label: "Custom…" }
			]
		},
		hasActiveRuns () {
			return this.tasks.some((task) =>
				["queued", "running"].includes(task.last_status)
			)
		}
	},
	watch: {
		hasActiveRuns: {
			immediate: true,
			handler (active) {
				if (active) {
					this.startPolling()
				} else {
					this.stopPolling()
				}
			}
		}
	},
	async mounted () {
		await this.fetchTasks()
	},
	beforeUnmount () {
		this.stopPolling()
	},
	methods: {
		cadenceLabel,
		notificationLabel (notification = {}) {
			return notification.email_address
		},
		async fetchTasks () {
			if (!this.agent?.id) { return }
			this.loading = true
			const [err, res] = await aw(this.$http.get(
				`/api/openhands/agents/${this.agent.id}/scheduled-tasks`
			))
			this.loading = false
			if (err) {
				AlertManager.error("Failed to load scheduled tasks")
				return
			}
			this.tasks = res?.data || []
		},
		async fetchRuns (taskId) {
			this.loadingRunsId = taskId
			const [err, res] = await aw(this.$http.get(
				`/api/openhands/agents/${this.agent.id}/scheduled-tasks/${taskId}/runs`
			))
			this.loadingRunsId = null
			if (err) {
				AlertManager.error("Failed to load scheduled task runs")
				return
			}
			this.runsByTaskId = { ...this.runsByTaskId, [taskId]: res?.data || [] }
		},
		async refreshActive () {
			await this.fetchTasks()
			if (this.expandedTaskId) {
				await this.fetchRuns(this.expandedTaskId)
			}
			const activeWithThread = Object.values(this.runsByTaskId).some((runs) =>
				(runs || []).some((r) => r.agent_convo_thread_id)
			)
			if (activeWithThread) {
				this.$emit("refresh-threads")
			}
		},
		startPolling () {
			if (this.pollHandle) { return }
			this.pollHandle = setInterval(() => {
				this.refreshActive()
			}, SCHEDULE_POLL_INTERVAL_MS)
		},
		stopPolling () {
			if (this.pollHandle) {
				clearInterval(this.pollHandle)
				this.pollHandle = null
			}
		},
		startEdit (task) {
			const timezone = task.schedule?.timezone || window.CurrentUser?.timezone || "UTC"
			const start = zonedStartParts(task.schedule?.starts_at || task.next_run_at, timezone)
			this.editingTaskId = task.id
			this.form = {
				name: task.name,
				prompt: task.prompt,
				enabled: task.enabled,
				schedule: {
					...start,
					timezone,
					repeat: repeatForSchedule(task.schedule || {}),
					custom_frequency: task.schedule?.frequency || "weekly",
					interval: task.schedule?.interval || 1,
					days_of_week: [...(task.schedule?.days_of_week || [1])],
					monthly_mode: task.schedule?.monthly_mode || "day_of_month",
					day_of_month: task.schedule?.day_of_month || Number(start.start_date.slice(-2)),
					monthly_ordinal: task.schedule?.monthly_ordinal || 1,
					end_type: task.schedule?.end_type || "never",
					end_date: task.schedule?.end_date || "",
					occurrence_limit: task.schedule?.occurrence_limit || 10
				},
				notification: {
					enabled: Boolean(task.notification?.enabled),
					channel: task.notification?.channel || "email",
					email_address: task.notification?.email_address || window.CurrentUser?.email || ""
				}
			}
			this.lastRepeat = this.form.schedule.repeat
		},
		resetForm () {
			this.editingTaskId = null
			this.form = blankForm()
			this.lastRepeat = "none"
		},
		handleRepeatChange () {
			if (this.form.schedule.repeat === "custom") {
				this.openCustomRecurrence()
				return
			}
			this.lastRepeat = this.form.schedule.repeat
		},
		openCustomRecurrence () {
			this.modalManager.showModal(CustomRecurrenceModal, {
				recurrence: { ...this.form.schedule, days_of_week: [...this.form.schedule.days_of_week] },
				startDate: this.form.schedule.start_date
			}, {
				applied: this.applyCustomRecurrence,
				closed: this.closeCustomRecurrence
			})
		},
		applyCustomRecurrence (recurrence) {
			this.form.schedule = {
				...this.form.schedule,
				...recurrence,
				days_of_week: [...recurrence.days_of_week],
				repeat: "custom"
			}
			this.lastRepeat = "custom"
			this.modalManager.hideModal()
		},
		closeCustomRecurrence () {
			if (this.lastRepeat !== "custom") {
				this.form.schedule.repeat = this.lastRepeat
			}
			this.modalManager.hideModal()
		},
		toggleWeekday (day) {
			const days = this.form.schedule.days_of_week
			if (days.includes(day)) {
				this.form.schedule.days_of_week = days.filter((d) => d !== day)
			} else {
				this.form.schedule.days_of_week = [...days, day].sort((a, b) => a - b)
			}
		},
		async saveTask () {
			if (this.saving) { return }
			this.saving = true
			const payload = {
				name: this.form.name,
				prompt: this.form.prompt,
				enabled: this.form.enabled,
				schedule: buildSchedulePayload(this.form),
				notification: buildNotificationPayload(this.form)
			}
			const url = `/api/openhands/agents/${this.agent.id}/scheduled-tasks${this.editingTaskId ? `/${this.editingTaskId}` : ""}`
			const request = this.editingTaskId ? this.$http.put(url, payload) : this.$http.post(url, payload)
			const [err] = await aw(request)
			this.saving = false
			if (err) {
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to save scheduled task"
				AlertManager.error(msg)
				return
			}
			AlertManager.success(this.editingTaskId ? "Scheduled task updated" : "Scheduled task created")
			this.resetForm()
			await this.fetchTasks()
		},
		async toggleEnabled (task, enabled) {
			this.savingTaskId = task.id
			const [err] = await aw(this.$http.put(
				`/api/openhands/agents/${this.agent.id}/scheduled-tasks/${task.id}`,
				{ enabled }
			))
			this.savingTaskId = null
			if (err) {
				AlertManager.error("Failed to update scheduled task")
			}
			await this.fetchTasks()
		},
		async deleteTask (task) {
			const ok = await window.$confirm({
				title: "Delete Scheduled Task?",
				message: "This will stop future runs for this task.",
				confirmButtonText: "Delete",
				cancelButtonText: "Cancel",
				style: "danger"
			})
			if (!ok) { return }
			const [err] = await aw(this.$http.delete(
				`/api/openhands/agents/${this.agent.id}/scheduled-tasks/${task.id}`
			))
			if (err) {
				AlertManager.error("Failed to delete scheduled task")
				return
			}
			if (this.editingTaskId === task.id) { this.resetForm() }
			if (this.expandedTaskId === task.id) { this.expandedTaskId = null }
			AlertManager.success("Scheduled task deleted")
			await this.fetchTasks()
		},
		async runNow (task) {
			this.savingTaskId = task.id
			const [err] = await aw(this.$http.post(
				`/api/openhands/agents/${this.agent.id}/scheduled-tasks/${task.id}/run-now`
			))
			this.savingTaskId = null
			if (err) {
				AlertManager.error("Failed to run scheduled task")
				return
			}
			this.$emit("refresh-threads")
			AlertManager.success("Scheduled task queued")
			await this.fetchTasks()
			await this.fetchRuns(task.id)
		},
		async toggleRuns (task) {
			if (this.expandedTaskId === task.id) {
				this.expandedTaskId = null
				return
			}
			this.expandedTaskId = task.id
			await this.fetchRuns(task.id)
		},
		formatDateTime (value) {
			if (!value) { return "None" }
			const d = new Date(value)
			if (Number.isNaN(d.getTime())) { return "None" }
			return new Intl.DateTimeFormat(undefined, {
				month: "short",
				day: "numeric",
				hour: "numeric",
				minute: "2-digit"
			}).format(d)
		},
		statusClass (status) {
			switch (status) {
				case "completed": return "bg-murdr-teal-wash text-murdr-teal-ink"
				case "needs_input": return "bg-murdr-amber-wash text-murdr-amber-ink"
				case "failed": return "bg-murdr-danger-wash text-murdr-danger-ink"
				case "skipped": return "bg-murdr-active text-murdr-muted"
				case "running": return "bg-murdr-violet-wash text-murdr-violet-ink"
				default: return "bg-murdr-amber-wash text-murdr-amber-ink"
			}
		},
		statusLabel (status) {
			return String(status || "").replaceAll("_", " ")
		}
	}
}
</script>
