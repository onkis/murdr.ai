<template lang="pug">
#SettingsPage.flex.flex-col.gap-y-6.p-8.bg-murdr-canvas.text-murdr-bone.min-h-full
	.font-display.text-murdr-bone.font-bold.tracking-tight(class="text-[28px]") Settings

	.bg-murdr-feather.rounded-2xl.border.border-murdr-border.p-6.text-sm.text-murdr-muted(
		v-if="!isAdmin"
	) Only team admins can change settings.

	template(v-else)
		//- Org spend budget
		section#BudgetSettings.bg-murdr-feather.rounded-2xl.border.border-murdr-border.p-6.flex.flex-col.gap-y-4
			div
				.font-display.text-base.font-semibold.text-murdr-bone Max spend budget
				.text-sm.text-murdr-muted.mt-1
					| The most your team can spend in total. Agents and users stop when it is reached. Set 0 for no cap.

			.flex.flex-col(v-if="usage" class="gap-y-1.5")
				.flex.items-baseline.gap-x-2.flex-wrap
					span.text-2xl.font-bold.text-murdr-bone {{ formatDollars(usage.spent) }}
					span.text-sm.text-murdr-muted(v-if="usage.max_credit_budget > 0")
						| of {{ formatDollars(usage.max_credit_budget) }} spent
					span.text-sm.text-murdr-muted(v-else) spent (no cap)
					span.text-xs.text-murdr-subtle.font-mono(v-if="usage.max_credit_budget > 0")
						| ({{ formatCreditsCount(usage.spent) }} of {{ formatCreditsCount(usage.max_credit_budget) }} credits)
					span.text-xs.text-murdr-subtle.font-mono(v-else)
						| ({{ formatCreditsCount(usage.spent) }} credits)
				.rounded-full.w-full.bg-murdr-border.h-2(v-if="usage.max_credit_budget > 0")
					.rounded-full.h-2(
						:class="usage.budget_reached ? 'bg-murdr-danger-ink' : 'bg-murdr-teal'"
						:style="{ width: `${spentPct}%` }"
					)
				.text-sm.font-medium.text-murdr-danger-ink(v-if="usage.budget_reached")
					| Budget reached. Raise it to let agents run again.
			.text-sm.text-murdr-danger-ink(v-else-if="usageError") {{ usageError }}

			.flex.items-end.gap-x-3.flex-wrap
				label.flex.flex-col.gap-y-1.text-sm.font-medium.text-murdr-muted(for="maxCreditBudget")
					| Budget (USD)
					.relative.w-48
						span.pointer-events-none.absolute.inset-y-0.left-0.flex.items-center.pl-3.text-sm.text-murdr-muted $
						input#maxCreditBudget.form-input.rounded-lg.border-murdr-border.bg-murdr-night.text-murdr-bone.w-full.pl-7(
							type="text"
							inputmode="decimal"
							:value="budgetInput"
							@keydown="onDollarKeydown"
							@input="onBudgetInput"
						)
				AppButton(
					type="primary"
					:disabled="savingBudget || !budgetChanged"
					@click="saveBudget"
				) {{ savingBudget ? "Saving…" : "Save" }}
				.text-xs.text-murdr-subtle.font-mono(class="pb-2.5")
					| {{ budgetValue > 0 ? `${formatCreditsCount(budgetValue)} credits` : "No cap" }}
			.text-sm.text-murdr-danger-ink(v-if="budgetError") {{ budgetError }}

		//- Provider keys: model providers and web search
		section#ProviderSettings.bg-murdr-feather.rounded-2xl.border.border-murdr-border.p-6.flex.flex-col.gap-y-4
			div
				.font-display.text-base.font-semibold.text-murdr-bone Provider keys
				.text-sm.text-murdr-muted.mt-1
					| The keys your team's agents use to call models and search the web. They are stored encrypted and never shown again. Agents cannot use a provider until its key is set.

			.text-sm.text-murdr-danger-ink(v-if="providersError") {{ providersError }}

			.flex.flex-col.divide-y.divide-murdr-border(v-else-if="providers")
				//- One row per provider: the model providers in the order the model
				//- pickers list them, then web search.
				.flex.flex-col.gap-y-3.py-4(
					v-for="p in providerRows"
					:key="p.name"
					:id="`${p.id}Provider`"
					class="first:pt-0 last:pb-0"
				)
					.flex.items-center.justify-between.gap-x-4
						div
							.text-sm.font-semibold.text-murdr-bone {{ p.title }}
							.text-xs.text-murdr-muted {{ p.description }}
						.flex.items-center.gap-x-3(v-if="isConfigured(p.name)")
							span.text-sm.text-murdr-muted.font-mono {{ providerHint(p.name) }}
							template(v-if="!editing[p.name]")
								AppButton(
									:id="`replace${p.id}${p.noun}`"
									type="standard"
									@click="startEditing(p.name)"
								) Replace
								AppButton(
									:id="`remove${p.id}${p.noun}`"
									type="dangerOutline"
									:disabled="savingProvider === p.name"
									@click="removeProvider(p.name)"
								) Remove
						span.text-xs.font-bold.py-1.rounded-full.bg-murdr-amber-wash.text-murdr-amber-ink(v-else class="px-2.5") Not set
					.flex.flex-wrap.items-end.gap-3(v-if="showForm(p.name)")
						//- AWS takes a key pair; the others take one API key.
						template(v-if="p.name === 'aws'")
							label.flex.flex-col.gap-y-1.text-sm.font-medium.text-murdr-muted(for="awsAccessKeyId")
								| Access key ID
								input#awsAccessKeyId.form-input.rounded-lg.border-murdr-border.bg-murdr-night.text-murdr-bone.w-72(
									type="text"
									autocomplete="off"
									spellcheck="false"
									v-model="awsForm.accessKeyId"
								)
							label.flex.flex-col.gap-y-1.text-sm.font-medium.text-murdr-muted(for="awsSecretAccessKey")
								| Secret access key
								input#awsSecretAccessKey.form-input.rounded-lg.border-murdr-border.bg-murdr-night.text-murdr-bone.w-96(
									type="password"
									autocomplete="new-password"
									v-model="awsForm.secretAccessKey"
								)
						label.flex.flex-col.gap-y-1.text-sm.font-medium.text-murdr-muted(
							v-else
							:for="`${p.name}ApiKey`"
						)
							| API key
							input.form-input.rounded-lg.border-murdr-border.bg-murdr-night.text-murdr-bone.w-96(
								:id="`${p.name}ApiKey`"
								type="password"
								autocomplete="new-password"
								v-model="apiKeyForms[p.name]"
							)
						AppButton(
							:id="`save${p.id}${p.noun}`"
							type="primary"
							:disabled="savingProvider === p.name || !formComplete(p.name)"
							@click="saveProvider(p.name)"
						) {{ savingProvider === p.name ? "Saving…" : "Save" }}
						AppButton(
							v-if="editing[p.name]"
							:id="`cancel${p.id}${p.noun}`"
							type="standard"
							@click="cancelEditing(p.name)"
						) Cancel
					.text-sm.text-murdr-danger-ink(v-if="providerErrors[p.name]") {{ providerErrors[p.name] }}

		//- Sandbox maintenance
		section#MaintenanceSettings.bg-murdr-feather.rounded-2xl.border.border-murdr-border.p-6.flex.flex-col.gap-y-4
			div
				.font-display.text-base.font-semibold.text-murdr-bone Maintenance
				.text-sm.text-murdr-muted.mt-1
					| Queue a job across every agent sandbox.
			.flex.flex-col.gap-y-3
				.flex.items-center.justify-between.gap-x-4(
					v-for="job in maintenanceJobs"
					:key="job.path"
				)
					div
						.text-sm.font-medium.text-murdr-bone {{ job.label }}
						.text-xs.text-murdr-muted {{ job.description }}
					AppButton(
						type="standard"
						:disabled="runningJob === job.path"
						@click="runJob(job)"
					) {{ runningJob === job.path ? "Queuing…" : "Run" }}
</template>

<script>
import {
	formatCreditsCount,
	formatDollarInput,
	formatDollars,
	onDollarKeydown,
	parseDollarInput,
	sanitizeDollarInput
} from "./credits.js"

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

// PROVIDER_ROWS are the providers a team can set keys for: the model providers
// in the order the model pickers list them (KEY_PROVIDERS in models.js), then
// ScrapingBee for web search. name is the API path segment and the key in the
// server's view; id and noun build the element ids (#OpenaiProvider,
// #saveOpenaiKey, #saveAwsKeys). removeMessage says what agents lose when the
// key is removed.
const PROVIDER_ROWS = [
	{
		name: "openai",
		id: "Openai",
		noun: "Key",
		title: "OpenAI",
		description: "API key for GPT models and scheduled-run summaries.",
		label: "OpenAI key",
		removeMessage: "Your team's agents will not be able to use OpenAI models until a new key is saved."
	},
	{
		name: "aws",
		id: "Aws",
		noun: "Keys",
		title: "AWS Bedrock",
		description: "AWS keys for Claude and Grok models.",
		label: "AWS keys",
		removeMessage: "Your team's agents will not be able to use Claude and Grok models until a new key is saved."
	},
	{
		name: "openrouter",
		id: "Openrouter",
		noun: "Key",
		title: "OpenRouter",
		description: "API key for the models listed under OpenRouter.",
		label: "OpenRouter key",
		removeMessage: "Your team's agents will not be able to use OpenRouter models until a new key is saved."
	},
	{
		name: "scrapingbee",
		id: "Scrapingbee",
		noun: "Key",
		title: "ScrapingBee",
		description: "API key for the agents' web search tool.",
		label: "ScrapingBee key",
		removeMessage: "Your team's agents will not be able to search the web until a new key is saved."
	}
]
const PROVIDERS = Object.fromEntries(PROVIDER_ROWS.map(p => [p.name, p]))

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
			providerRows: PROVIDER_ROWS,
			providerErrors: { aws: "", openai: "", openrouter: "", scrapingbee: "" },
			editing: { aws: false, openai: false, openrouter: false, scrapingbee: false },
			savingProvider: null,
			awsForm: { accessKeyId: "", secretAccessKey: "" },
			// apiKeyForms holds the typed key of each single-key provider.
			apiKeyForms: { openai: "", openrouter: "", scrapingbee: "" },
			maintenanceJobs: MAINTENANCE_JOBS,
			runningJob: null
		}
	},
	computed: {
		budgetValue () {
			return parseDollarInput(this.budgetInput)
		},
		budgetChanged () {
			return this.budgetValue !== this.savedBudget
		},
		awsFormComplete () {
			return this.awsForm.accessKeyId.trim() !== "" && this.awsForm.secretAccessKey.trim() !== ""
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
		formatDollars,
		formatCreditsCount,
		onDollarKeydown,
		onBudgetInput (event) {
			const sanitized = sanitizeDollarInput(event.target.value)
			this.budgetInput = sanitized
			event.target.value = sanitized
			this.budgetError = ""
		},
		async _loadUsage () {
			const [err, res] = await window.aw(this.$http.get(`/api/org/${this.orgId}/credit-usage`))
			if (err) {
				this.usageError = errorText(err, "Could not load spend usage.")
				return
			}
			this.usage = res.data
			this.usageError = ""
			this.savedBudget = Number(res.data?.max_credit_budget) || 0
			this.budgetInput = formatDollarInput(this.savedBudget)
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
		isConfigured (name) {
			return !!this.providers?.[name]?.configured
		},
		// providerHint is the masked form of a saved key: the last 4 characters.
		providerHint (name) {
			const view = this.providers[name]
			if (name === "aws") {
				return `${this.maskedHint(view.access_key_id_last4)} / ${this.maskedHint(view.secret_last4)}`
			}
			return this.maskedHint(view.last4)
		},
		// showForm: a provider's inputs show while its key is not set, or
		// after Replace.
		showForm (name) {
			return !this.isConfigured(name) || this.editing[name]
		},
		formComplete (name) {
			return name === "aws" ? this.awsFormComplete : this.apiKeyForms[name].trim() !== ""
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
				this.apiKeyForms[name] = ""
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
		saveProvider (name) {
			if (name === "aws") { return this.saveAwsKeys() }
			if (!this.formComplete(name)) { return }
			return this._saveProvider(name, { api_key: this.apiKeyForms[name].trim() })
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
				title: `Remove ${provider.label}`,
				message: provider.removeMessage,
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
