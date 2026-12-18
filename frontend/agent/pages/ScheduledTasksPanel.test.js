import { describe, it, expect, beforeEach, afterEach, vi } from "vitest"
import { flushPromises, mount } from "@vue/test-utils"
import ScheduledTasksPanel, { buildSchedulePayload, buildNotificationPayload, cadenceLabel, SCHEDULE_POLL_INTERVAL_MS } from "./ScheduledTasksPanel.vue"
import CustomRecurrenceModal from "./CustomRecurrenceModal.vue"

function makeHttp ({ tasks = [], runs = [] } = {}) {
	return {
		get: vi.fn((url) => Promise.resolve({ data: url.includes("/runs") ? runs : tasks })),
		post: vi.fn().mockResolvedValue({ data: {} }),
		put: vi.fn().mockResolvedValue({ data: {} }),
		delete: vi.fn().mockResolvedValue({ data: {} })
	}
}

async function mountPanel (http, modalManager = { showModal: vi.fn(), hideModal: vi.fn() }) {
	const wrapper = mount(ScheduledTasksPanel, {
		props: { agent: { id: "agent-1", name: "Scout" } },
		global: {
			mocks: { $http: http },
			provide: { modalManager }
		}
	})
	await flushPromises()
	return wrapper
}

function scheduleForm (overrides = {}) {
	return {
		start_date: "2026-07-27",
		start_time: "09:00",
		timezone: "America/New_York",
		repeat: "none",
		custom_frequency: "weekly",
		interval: 1,
		days_of_week: [1],
		monthly_mode: "day_of_month",
		day_of_month: 27,
		monthly_ordinal: 4,
		end_type: "never",
		end_date: "",
		occurrence_limit: 10,
		...overrides
	}
}

describe("ScheduledTasksPanel", () => {
	beforeEach(() => {
		window.AlertManager.success.mockClear()
		window.AlertManager.error.mockClear()
		window.$confirm.mockResolvedValue(true)
	})
	afterEach(() => vi.useRealTimers())

	it("renders the schedule and Google-style repeat choices", async () => {
		vi.useFakeTimers()
		vi.setSystemTime(new Date("2026-07-27T13:00:00Z"))
		const task = {
			id: "task-1",
			name: "Biweekly scan",
			prompt: "Scan.",
			enabled: true,
			next_run_at: "2026-08-10T13:00:00Z",
			schedule: {
				frequency: "weekly",
				interval: 2,
				timezone: "America/New_York",
				starts_at: "2026-07-27T13:00:00Z",
				days_of_week: [1],
				end_type: "never"
			}
		}
		const wrapper = await mountPanel(makeHttp({ tasks: [task] }))
		expect(wrapper.text()).toContain("Biweekly scan")
		expect(wrapper.text()).toContain("Every 2 weeks on Mon")
		expect(wrapper.text()).toContain("Does not repeat")
		expect(wrapper.vm.repeatOptions.some((option) => option.label.startsWith("Monthly on the fourth"))).toBe(true)
		expect(wrapper.vm.repeatOptions.map((option) => option.label)).toContain("Every weekday (Monday to Friday)")
	})

	it("keeps task details readable when the task column is narrow", async () => {
		const task = {
			id: "task-1",
			name: "Weekly account research",
			prompt: "Research accounts.",
			enabled: true,
			last_status: "completed",
			next_run_at: "2026-08-19T16:00:00Z",
			last_run_at: "2026-08-12T16:01:00Z",
			last_error: "",
			notification: { enabled: true, channel: "email", email_address: "owner@example.com" },
			schedule: {
				frequency: "weekly",
				interval: 1,
				timezone: "America/New_York",
				starts_at: "2026-08-19T16:00:00Z",
				days_of_week: [3],
				end_type: "never"
			}
		}
		const wrapper = await mountPanel(makeHttp({ tasks: [task] }))
		const card = wrapper.get(".scheduled-task-card")
		const badges = card.get(".scheduled-task-badges")
		const metadata = card.get(".scheduled-task-metadata")

		expect(card.get(".scheduled-task-actions").exists()).toBe(true)
		expect(badges.classes()).toContain("flex-wrap")
		expect(badges.get("span:nth-child(1)").classes()).toContain("whitespace-nowrap")
		expect(badges.get("span:nth-child(2)").classes()).toContain("whitespace-nowrap")
		expect(badges.get("span:nth-child(3)").classes()).toContain("truncate")
		expect(metadata.classes()).toContain("grid-cols-[repeat(auto-fit,minmax(8rem,1fr))]")
		expect(metadata.findAll(":scope > div")).toHaveLength(3)
	})

	it("shows needs-input runs as attention states instead of success", async () => {
		const task = {
			id: "task-1",
			name: "Bulk list update",
			prompt: "Add everyone to New List.",
			enabled: true,
			last_status: "needs_input",
			schedule: {
				frequency: "daily",
				interval: 1,
				timezone: "UTC",
				starts_at: "2026-09-22T13:00:00Z",
				end_type: "never"
			}
		}
		const wrapper = await mountPanel(makeHttp({ tasks: [task] }))
		const status = wrapper.get(".scheduled-task-badges span:nth-child(2)")

		expect(status.text()).toBe("Latest run: needs input")
		expect(status.classes()).toContain("text-murdr-amber-ink")
	})

	it("creates a custom weekly task with an explicit local start", async () => {
		const http = makeHttp()
		const wrapper = await mountPanel(http)
		wrapper.vm.form = {
			name: "Monday scan",
			prompt: "Find target accounts.",
			enabled: true,
			schedule: scheduleForm({
				repeat: "custom",
				custom_frequency: "weekly",
				interval: 2,
				days_of_week: [1, 3],
				end_type: "after_count",
				occurrence_limit: 5
			}),
			notification: { enabled: false, channel: "email", email_address: "" }
		}
		await wrapper.vm.saveTask()
		await flushPromises()
		expect(http.post).toHaveBeenCalledWith(
			"/api/openhands/agents/agent-1/scheduled-tasks",
			expect.objectContaining({
				schedule: {
					frequency: "weekly",
					interval: 2,
					starts_at: "2026-07-27T09:00",
					end_type: "after_count",
					occurrence_limit: 5,
					days_of_week: [1, 3]
				}
			})
		)
	})

	it("offers only email notifications", async () => {
		const http = makeHttp()
		const wrapper = await mountPanel(http)

		wrapper.vm.form = {
			...wrapper.vm.form,
			notification: { ...wrapper.vm.form.notification, enabled: true }
		}
		await wrapper.vm.$nextTick()

		expect(wrapper.text()).toContain("Email address")
		expect(wrapper.text()).not.toContain("Slack")
		expect(http.get.mock.calls.map(([url]) => url)).not.toContain("/api/slack/install_status")
	})

	it("opens Custom through modalManager and applies or cancels atomically", async () => {
		const modalManager = { showModal: vi.fn(), hideModal: vi.fn() }
		const wrapper = await mountPanel(makeHttp(), modalManager)
		wrapper.vm.lastRepeat = "daily"
		wrapper.vm.form.schedule.repeat = "custom"
		wrapper.vm.handleRepeatChange()

		expect(modalManager.showModal).toHaveBeenCalledTimes(1)
		const [component, props, events] = modalManager.showModal.mock.calls[0]
		expect(component).toBe(CustomRecurrenceModal)
		expect(props.startDate).toBe(wrapper.vm.form.schedule.start_date)

		events.closed()
		expect(wrapper.vm.form.schedule.repeat).toBe("daily")

		wrapper.vm.form.schedule.repeat = "custom"
		wrapper.vm.handleRepeatChange()
		const applyEvents = modalManager.showModal.mock.calls[1][2]
		applyEvents.applied({
			custom_frequency: "weekly",
			interval: 2,
			days_of_week: [1, 3],
			monthly_mode: "day_of_month",
			monthly_ordinal: 1,
			end_type: "never",
			end_date: "",
			occurrence_limit: 10
		})
		expect(wrapper.vm.form.schedule.repeat).toBe("custom")
		expect(wrapper.vm.form.schedule.days_of_week).toEqual([1, 3])
		expect(modalManager.hideModal).toHaveBeenCalled()
	})

	it("edits, toggles, deletes, and runs now", async () => {
		const task = {
			id: "task-1",
			name: "Daily scan",
			prompt: "Scan.",
			enabled: true,
			schedule: {
				frequency: "daily",
				interval: 1,
				timezone: "America/New_York",
				starts_at: "2026-07-28T13:00:00Z",
				end_type: "never"
			}
		}
		const http = makeHttp({ tasks: [task], runs: [] })
		const wrapper = await mountPanel(http)
		wrapper.vm.startEdit(task)
		expect(wrapper.vm.form.schedule.start_date).toBe("2026-07-28")
		expect(wrapper.vm.form.schedule.start_time).toBe("09:00")
		wrapper.vm.form.prompt = "Updated."
		await wrapper.vm.saveTask()
		expect(http.put).toHaveBeenCalledWith(
			"/api/openhands/agents/agent-1/scheduled-tasks/task-1",
			expect.objectContaining({ prompt: "Updated." })
		)
		await wrapper.vm.toggleEnabled(task, false)
		await wrapper.vm.runNow(task)
		await wrapper.vm.deleteTask(task)
		expect(http.post).toHaveBeenCalledWith("/api/openhands/agents/agent-1/scheduled-tasks/task-1/run-now")
		expect(http.delete).toHaveBeenCalledWith("/api/openhands/agents/agent-1/scheduled-tasks/task-1")
	})

	it("polls while there are active runs", async () => {
		vi.useFakeTimers()
		const http = makeHttp({
			tasks: [{
				id: "task-1",
				name: "Daily",
				enabled: true,
				last_status: "running",
				schedule: { frequency: "daily", interval: 1, timezone: "UTC", starts_at: "2026-07-28T09:00:00Z" }
			}]
		})
		const wrapper = await mountPanel(http)
		expect(wrapper.vm.pollHandle).not.toBeNull()
		await vi.advanceTimersByTimeAsync(SCHEDULE_POLL_INTERVAL_MS)
		await flushPromises()
		expect(http.get.mock.calls.filter((call) => call[0].endsWith("/scheduled-tasks")).length).toBeGreaterThan(1)
		wrapper.unmount()
	})
})

describe("schedule helpers", () => {
	it("builds one-time and preset schedules", () => {
		expect(buildSchedulePayload({ schedule: scheduleForm() })).toEqual({
			frequency: "once",
			interval: 1,
			starts_at: "2026-07-27T09:00",
			end_type: "never"
		})
		expect(buildSchedulePayload({ schedule: scheduleForm({ repeat: "weekdays" }) }).days_of_week).toEqual([1, 2, 3, 4, 5])
	})

	it("builds ordinal and last-weekday monthly schedules", () => {
		const fourth = buildSchedulePayload({ schedule: scheduleForm({ repeat: "monthly_ordinal" }) })
		expect(fourth).toEqual(expect.objectContaining({
			frequency: "monthly", monthly_mode: "weekday", monthly_weekday: 1, monthly_ordinal: 4
		}))
		const last = buildSchedulePayload({ schedule: scheduleForm({ repeat: "monthly_last" }) })
		expect(last.monthly_ordinal).toBe(-1)
	})

	it("formats monthly cadence", () => {
		expect(cadenceLabel({
			frequency: "monthly",
			interval: 1,
			timezone: "America/New_York",
			starts_at: "2026-07-27T13:00:00Z",
			monthly_mode: "weekday",
			monthly_weekday: 1,
			monthly_ordinal: -1
		})).toContain("Every month on the last Mon")
	})

	it("trims notification fields and always sends the email channel", () => {
		expect(buildNotificationPayload({
			notification: {
				enabled: true,
				channel: "webhook",
				email_address: " owner@example.com "
			}
		})).toEqual({
			enabled: true,
			channel: "email",
			email_address: "owner@example.com"
		})
	})
})
