<template lang="pug">
#SettingsPage.flex.flex-col.gap-y-6.p-6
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

		//- Model provider keys
		section#ProviderSettings.bg-white.rounded-xl.border.border-gray-200.p-6.flex.flex-col.gap-y-4
			div
				.text-base.font-semibold.text-gray-800 Model providers
				.text-sm.text-gray-500.mt-1
					| The keys your team's agents use to call models. They are stored encrypted and never shown again. Agents cannot use a provider until its key is set.

			.text-sm.text-red-600(v-if="providersError") {{ providersError }}

			.flex.flex-col.divide-y.divide-gray-100(v-else-if="providers")
				//- Amazon Bedrock
				#AwsProvider.flex.flex-col.gap-y-3.pb-4
					.flex.items-center.justify-between.gap-x-4
						div
							.text-sm.font-medium.text-gray-800 Amazon Bedrock
							.text-xs.text-gray-500 AWS keys for Claude and Grok models.
						.flex.items-center.gap-x-3(v-if="providers.aws.configured")
							span.text-sm.text-gray-600.font-mono {{ maskedHint(providers.aws.access_key_id_last4) }} / {{ maskedHint(providers.aws.secret_last4) }}
							template(v-if="!editing.aws")
								TgButton#replaceAwsKeys(
									type="standard"
									@click="startEditing('aws')"
								) Replace
								TgButton#removeAwsKeys(
									type="dangerOutline"
									:disabled="savingProvider === 'aws'"
									@click="removeProvider('aws')"
								) Remove
						span.text-sm.font-medium.text-amber-700(v-else) Not set
					.flex.flex-wrap.items-end.gap-3(v-if="showForm('aws')")
						label.flex.flex-col.gap-y-1.text-sm.font-medium.text-gray-700(for="awsAccessKeyId")
							| Access key ID
							input#awsAccessKeyId.form-input.rounded-lg.border-gray-300.w-72(
								type="text"
								autocomplete="off"
								spellcheck="false"
								v-model="awsForm.accessKeyId"
							)
						label.flex.flex-col.gap-y-1.text-sm.font-medium.text-gray-700(for="awsSecretAccessKey")
							| Secret access key
							input#awsSecretAccessKey.form-input.rounded-lg.border-gray-300.w-96(
								type="password"
								autocomplete="new-password"
								v-model="awsForm.secretAccessKey"
							)
						TgButton#saveAwsKeys(
							type="primary"
							:disabled="savingProvider === 'aws' || !awsFormComplete"
							@click="saveAwsKeys"
						) {{ savingProvider === "aws" ? "Saving…" : "Save" }}
						TgButton#cancelAwsKeys(
							v-if="editing.aws"
							type="standard"
							@click="cancelEditing('aws')"
						) Cancel
					.text-sm.text-red-600(v-if="providerErrors.aws") {{ providerErrors.aws }}

				//- OpenAI
				#OpenaiProvider.flex.flex-col.gap-y-3.pt-4
					.flex.items-center.justify-between.gap-x-4
						div
							.text-sm.font-medium.text-gray-800 OpenAI
							.text-xs.text-gray-500 API key for GPT models and scheduled-run summaries.
						.flex.items-center.gap-x-3(v-if="providers.openai.configured")
							span.text-sm.text-gray-600.font-mono {{ maskedHint(providers.openai.last4) }}
							template(v-if="!editing.openai")
								TgButton#replaceOpenaiKey(
									type="standard"
									@click="startEditing('openai')"
								) Replace
								TgButton#removeOpenaiKey(
									type="dangerOutline"
									:disabled="savingProvider === 'openai'"
									@click="removeProvider('openai')"
								) Remove
						span.text-sm.font-medium.text-amber-700(v-else) Not set
					.flex.flex-wrap.items-end.gap-3(v-if="showForm('openai')")
						label.flex.flex-col.gap-y-1.text-sm.font-medium.text-gray-700(for="openaiApiKey")
							| API key
							input#openaiApiKey.form-input.rounded-lg.border-gray-300.w-96(
								type="password"
								autocomplete="new-password"
								v-model="openaiForm.apiKey"
							)
						TgButton#saveOpenaiKey(
							type="primary"
							:disabled="savingProvider === 'openai' || !openaiFormComplete"
							@click="saveOpenaiKey"
						) {{ savingProvider === "openai" ? "Saving…" : "Save" }}
						TgButton#cancelOpenaiKey(
							v-if="editing.openai"
							type="standard"
							@click="cancelEditing('openai')"
						) Cancel
					.text-sm.text-red-600(v-if="providerErrors.openai") {{ providerErrors.openai }}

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
		path: "/api/admin/update-sandbox-software",
		label: "Update sandbox software",
		description: "Upgrade system and language packages, and the pi agent, in each sandbox."
	},
	{
		path: "/api/admin/clean-sandbox-tmp",
		label: "Clean /tmp",
		description: "Remove temporary files from each sandbox."
	}
]

// PROVIDERS names each provider for messages and its API path segment.
const PROVIDERS = {
	aws: { label: "AWS keys", confirmTitle: "Remove AWS keys", models: "Claude and Grok" },
	openai: { label: "OpenAI key", confirmTitle: "Remove OpenAI key", models: "GPT" }
}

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
			// providers is the server's view of the keys: which are set, with
			// last-4 hints. It never holds a key.
			providers: null,
			providersError: "",
			providerErrors: { aws: "", openai: "" },
			editing: { aws: false, openai: false },
			savingProvider: null,
			awsForm: { accessKeyId: "", secretAccessKey: "" },
			openaiForm: { apiKey: "" },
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
		awsFormComplete () {
			return this.awsForm.accessKeyId.trim() !== "" && this.awsForm.secretAccessKey.trim() !== ""
		},
		openaiFormComplete () {
			return this.openaiForm.apiKey.trim() !== ""
		},
		spentPct () {
			if (!this.usage?.max_credit_budget) { return 0 }
			return Math.min(100, Math.round((this.usage.spent / this.usage.max_credit_budget) * 100))
		}
	},
	mounted () {
		if (this.isAdmin) {
			this._loadUsage()
			this._loadProviders()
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
		maskedHint (last4) {
			return `••••${last4 || ""}`
		},
		// showForm: a provider's inputs show while its key is not set, or
		// after Replace.
		showForm (name) {
			return !this.providers[name].configured || this.editing[name]
		},
		startEditing (name) {
			this.editing[name] = true
			this.providerErrors[name] = ""
		},
		cancelEditing (name) {
			this.editing[name] = false
			this.providerErrors[name] = ""
			this._clearForm(name)
		},
		_clearForm (name) {
			if (name === "aws") {
				this.awsForm = { accessKeyId: "", secretAccessKey: "" }
			} else {
				this.openaiForm = { apiKey: "" }
			}
		},
		async _loadProviders () {
			const [err, res] = await window.aw(this.$http.get(`/api/org/${this.orgId}/provider-credentials`))
			if (err) {
				this.providersError = errorText(err, "Could not load provider keys.")
				return
			}
			this.providers = res.data
			this.providersError = ""
		},
		saveAwsKeys () {
			if (!this.awsFormComplete) { return }
			return this._saveProvider("aws", {
				access_key_id: this.awsForm.accessKeyId.trim(),
				secret_access_key: this.awsForm.secretAccessKey.trim()
			})
		},
		saveOpenaiKey () {
			if (!this.openaiFormComplete) { return }
			return this._saveProvider("openai", { api_key: this.openaiForm.apiKey.trim() })
		},
		async _saveProvider (name, body) {
			if (this.savingProvider) { return }
			this.savingProvider = name
			this.providerErrors[name] = ""
			const [err, res] = await window.aw(this.$http.put(`/api/org/${this.orgId}/provider-credentials/${name}`, body))
			this.savingProvider = null
			if (err) {
				this.providerErrors[name] = errorText(err, `Could not save the ${PROVIDERS[name].label}.`)
				return
			}
			this.providers = res.data
			this.editing[name] = false
			this._clearForm(name)
			window.AlertManager.success(`${PROVIDERS[name].label} saved`)
		},
		async removeProvider (name) {
			const provider = PROVIDERS[name]
			const ok = await window.$confirm({
				title: provider.confirmTitle,
				message: `Your team's agents will not be able to use ${provider.models} models until a new key is saved.`,
				confirmButtonText: "Remove",
				style: "danger"
			})
			if (!ok || this.savingProvider) { return }
			this.savingProvider = name
			this.providerErrors[name] = ""
			const [err, res] = await window.aw(this.$http.delete(`/api/org/${this.orgId}/provider-credentials/${name}`))
			this.savingProvider = null
			if (err) {
				this.providerErrors[name] = errorText(err, `Could not remove the ${provider.label}.`)
				return
			}
			this.providers = res.data
			window.AlertManager.success(`${provider.label} removed`)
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
