<template lang="pug">
#SettingsPage.flex.flex-col.gap-y-6.p-6.max-w-3xl
	.text-gray-800.text-2xl.font-bold.tracking-wide Settings

	.bg-white.rounded-xl.border.border-gray-200.p-6.text-sm.text-gray-600(
		v-if="!isAdmin"
	) Only team admins can change settings.

	template(v-else)
		//- Org credit budget
		section#BudgetSettings.bg-white.rounded-xl.border.border-gray-200.p-6.flex.flex-col.gap-y-4
			div
				.text-base.font-semibold.text-gray-800 Max credit budget
				.text-sm.text-gray-500.mt-1
					| The most credits your team can spend in total. Agents and users stop when it is reached. Set 0 for no cap.

			.flex.flex-col.gap-y-1(v-if="usage")
				.flex.items-baseline.gap-x-2
					span.text-xl.font-semibold.text-gray-800 {{ formatCredits(usage.spent) }}
					span.text-sm.text-gray-500(v-if="usage.max_credit_budget > 0")
						| of {{ formatCredits(usage.max_credit_budget) }} credits spent
					span.text-sm.text-gray-500(v-else) credits spent (no cap)
				.rounded-full.w-full.bg-gray-100.h-2(v-if="usage.max_credit_budget > 0")
					.rounded-full.h-2(
						:class="usage.budget_reached ? 'bg-red-600' : 'bg-blue-700'"
						:style="{ width: `${spentPct}%` }"
					)
				.text-sm.font-medium.text-red-600(v-if="usage.budget_reached")
					| Budget reached. Raise it to let agents run again.
			.text-sm.text-red-600(v-else-if="usageError") {{ usageError }}

			.flex.items-end.gap-x-3
				label.flex.flex-col.gap-y-1.text-sm.font-medium.text-gray-700(for="maxCreditBudget")
					| Budget (credits)
					input#maxCreditBudget.form-input.rounded-lg.border-gray-300.w-48(
						type="text"
						inputmode="numeric"
						:value="budgetInput"
						@input="onBudgetInput"
					)
				TgButton(
					type="primary"
					:disabled="savingBudget || !budgetChanged"
					@click="saveBudget"
				) {{ savingBudget ? "Saving…" : "Save" }}
			.text-sm.text-red-600(v-if="budgetError") {{ budgetError }}

		//- Sandbox maintenance
		section#MaintenanceSettings.bg-white.rounded-xl.border.border-gray-200.p-6.flex.flex-col.gap-y-4
			div
				.text-base.font-semibold.text-gray-800 Maintenance
				.text-sm.text-gray-500.mt-1
					| Queue a job across every agent sandbox.
			.flex.flex-col.gap-y-3
				.flex.items-center.justify-between.gap-x-4(
					v-for="job in maintenanceJobs"
					:key="job.path"
				)
					div
						.text-sm.font-medium.text-gray-800 {{ job.label }}
						.text-xs.text-gray-500 {{ job.description }}
					TgButton(
						type="standard"
						:disabled="runningJob === job.path"
						@click="runJob(job)"
					) {{ runningJob === job.path ? "Queuing…" : "Run" }}
</template>

<script>
const MAINTENANCE_JOBS = [
	{
		path: "/api/admin/update-opencode",
		label: "Update opencode",
		description: "Install the current opencode version in each sandbox."
	},
	{
		path: "/api/admin/update-sandbox-software",
		label: "Update sandbox software",
		description: "Upgrade system and language packages in each sandbox."
	},
	{
		path: "/api/admin/clean-sandbox-tmp",
		label: "Clean /tmp",
		description: "Remove temporary files from each sandbox."
	}
]

// errorText returns the server's plain-text error body, or fallback.
function errorText (err, fallback) {
	const body = err?.response?.data
	return typeof body === "string" && body.trim() ? body : fallback
}

export default {
	data () {
		return {
			isAdmin: !!window.CurrentUser?.role?.is_admin,
			orgId: window.CurrentUser?.role?.org_id,
			usage: null,
			usageError: "",
			budgetInput: "0",
			savedBudget: 0,
			savingBudget: false,
			budgetError: "",
			maintenanceJobs: MAINTENANCE_JOBS,
			runningJob: null
		}
	},
	computed: {
		budgetValue () {
			const digits = String(this.budgetInput).replace(/\D/g, "")
			return digits === "" ? 0 : parseInt(digits, 10)
		},
		budgetChanged () {
			return this.budgetValue !== this.savedBudget
		},
		spentPct () {
			if (!this.usage?.max_credit_budget) { return 0 }
			return Math.min(100, Math.round((this.usage.spent / this.usage.max_credit_budget) * 100))
		}
	},
	mounted () {
		if (this.isAdmin) {
			this._loadUsage()
		}
	},
	methods: {
		formatCredits (n) {
			return new Intl.NumberFormat("en-US").format(Number(n) || 0)
		},
		onBudgetInput (event) {
			const digits = event.target.value.replace(/\D/g, "")
			this.budgetInput = digits === "" ? "" : this.formatCredits(parseInt(digits, 10))
			event.target.value = this.budgetInput
			this.budgetError = ""
		},
		async _loadUsage () {
			const [err, res] = await window.aw(this.$http.get(`/api/org/${this.orgId}/credit-usage`))
			if (err) {
				this.usageError = errorText(err, "Could not load credit usage.")
				return
			}
			this.usage = res.data
			this.usageError = ""
			this.savedBudget = Number(res.data?.max_credit_budget) || 0
			this.budgetInput = this.formatCredits(this.savedBudget)
		},
		async saveBudget () {
			if (this.savingBudget) { return }
			this.savingBudget = true
			this.budgetError = ""
			const [err] = await window.aw(this.$http.put(`/api/org/${this.orgId}`, { max_credit_budget: this.budgetValue }))
			this.savingBudget = false
			if (err) {
				const status = err?.response?.status
				this.budgetError = status === 403
					? "Only team admins can change the budget."
					: errorText(err, "Could not save the budget.")
				return
			}
			window.AlertManager.success("Budget saved")
			await this._loadUsage()
		},
		async runJob (job) {
			const ok = await window.$confirm({
				title: job.label,
				message: `${job.description} This runs on every agent sandbox.`,
				confirmButtonText: "Run",
				style: "info"
			})
			if (!ok) { return }
			this.runningJob = job.path
			const [err] = await window.aw(this.$http.post(job.path))
			this.runningJob = null
			if (err) {
				window.AlertManager.error(errorText(err, `${job.label} failed`))
				return
			}
			window.AlertManager.success(`${job.label} queued`)
		}
	}
}
</script>
