<template lang="pug">
#UsersPage.flex.flex-col.gap-y-6.p-8.max-w-5xl.text-murdr-bone
	.font-display.text-murdr-bone.font-bold.tracking-tight(class="text-[28px]") Users

	.bg-murdr-feather.rounded-2xl.border.border-murdr-border.p-6.text-sm.text-murdr-muted(
		v-if="!isAdmin"
	) Only team admins can manage users.

	template(v-else)
		//- Invite
		section#InviteUser.bg-murdr-feather.rounded-2xl.border.border-murdr-border.p-6.flex.flex-col.gap-y-4
			div
				.font-display.text-base.font-semibold.text-murdr-bone Invite a user
				.text-sm.text-murdr-muted.mt-1 They get an email with a link to sign in.
			form.flex.flex-wrap.items-end.gap-3(@submit.prevent="invite")
				label.flex.flex-col.gap-y-1.text-sm.font-medium.text-murdr-muted(for="inviteName")
					| Name
					input#inviteName.form-input.rounded-lg.border-murdr-border.bg-murdr-night.text-murdr-bone.w-56(
						v-model="inviteName"
						type="text"
						autocomplete="off"
					)
				label.flex.flex-col.gap-y-1.text-sm.font-medium.text-murdr-muted(for="inviteEmail")
					| Email
					input#inviteEmail.form-input.rounded-lg.border-murdr-border.bg-murdr-night.text-murdr-bone.w-72(
						v-model="inviteEmail"
						type="email"
						autocomplete="off"
					)
				AppButton(
					type="primary"
					:disabled="inviting || !canInvite"
					@click="invite"
				) {{ inviting ? "Sending…" : "Send invite" }}
			.text-sm.text-murdr-danger-ink#InviteError(v-if="inviteError" role="alert") {{ inviteError }}

		//- Members
		section#UserList.bg-murdr-feather.rounded-2xl.border.border-murdr-border.p-6.flex.flex-col.gap-y-4
			.font-display.text-base.font-semibold.text-murdr-bone Members
			.text-sm.text-murdr-danger-ink(v-if="loadError") {{ loadError }}
			table.w-full.text-sm(v-else)
				thead
					tr.text-left.text-xs.font-semibold.text-murdr-muted
						th.pr-2(class="py-2.5") Name
						th.px-2(class="py-2.5") Team admin
						th.px-2(class="py-2.5") Agent admin
						th.px-2(class="py-2.5") Spend limit
						th.pl-2(class="py-2.5")
				tbody
					tr.border-t.border-murdr-border(
						v-for="user in users"
						:key="user.role_id"
						:class="{ 'opacity-50': user.role_deleted_at }"
					)
						td.py-3.pr-2.font-semibold.text-murdr-bone {{ user.user_name }}
						td.py-3.px-2
							input.rounded.border-murdr-border-strong.bg-murdr-night.text-murdr-violet(
								type="checkbox"
								:checked="user.is_admin"
								:disabled="!!user.role_deleted_at"
								:aria-label="`Team admin: ${user.user_name}`"
								@change="toggleAdmin(user)"
							)
						td.py-3.px-2
							input.rounded.border-murdr-border-strong.bg-murdr-night.text-murdr-violet(
								type="checkbox"
								:checked="!!user.permissions?.is_agent_admin"
								:disabled="!!user.role_deleted_at"
								:aria-label="`Agent admin: ${user.user_name}`"
								@change="toggleAgentAdmin(user)"
							)
						td.py-3.px-2
							button.text-murdr-lavender.text-left(
								v-if="!user.role_deleted_at"
								type="button"
								class="hover:underline hover:text-murdr-violet-bright"
								@click="creditLimitsUser = user"
							)
								span {{ creditLimitLabel(user) }}
								span.text-xs.text-murdr-subtle.ml-1.font-mono(v-if="creditLimitCreditsLabel(user)")
									| ({{ creditLimitCreditsLabel(user) }})
							span.text-murdr-subtle(v-else) —
						td.py-3.pl-2.text-right
							AppButton(
								v-if="!user.role_deleted_at"
								type="dangerOutline"
								@click="disable(user)"
							) Disable
							AppButton(
								v-else
								type="standard"
								@click="reactivate(user)"
							) Re-enable

	UserCreditLimitsModal(
		v-if="creditLimitsUser"
		:user="creditLimitsUser"
		@close="creditLimitsUser = null"
		@saved="onCreditLimitsSaved"
	)
</template>

<script>
import UserCreditLimitsModal from "./UserCreditLimitsModal.vue"
import { formatCreditsCount, formatDollarsCompact } from "./credits.js"

// inviteErrorMessage turns a failed POST /api/user into text for the admin.
// The handler answers 409 (already a member) and 502 (invite email not sent,
// user not added) with a plain-text explanation, which is shown as is.
export function inviteErrorMessage (err) {
	const status = err?.response?.status
	const body = typeof err?.response?.data === "string" ? err.response.data.trim() : ""
	if ((status === 409 || status === 502) && body) {
		return body
	}
	if (status === 409) {
		return "A user with that email is already on this team."
	}
	if (status === 502) {
		return "Could not send the invite email. The user was not added; please try again."
	}
	if (status === 400) {
		return "Enter a name and an email address."
	}
	if (status === 403) {
		return "Only team admins can invite users."
	}
	return body || "Could not invite the user. Please try again."
}

function errorText (err, fallback) {
	const body = err?.response?.data
	return typeof body === "string" && body.trim() ? body : fallback
}

export default {
	components: { UserCreditLimitsModal },
	data () {
		return {
			isAdmin: !!window.CurrentUser?.role?.is_admin,
			users: [],
			loadError: "",
			inviteName: "",
			inviteEmail: "",
			inviting: false,
			inviteError: "",
			creditLimitsUser: null
		}
	},
	computed: {
		canInvite () {
			return !!this.inviteName.trim() && !!this.inviteEmail.trim()
		}
	},
	mounted () {
		if (this.isAdmin) {
			this.loadUsers()
		}
	},
	methods: {
		async loadUsers () {
			const [err, res] = await window.aw(this.$http.get("/api/users-roles"))
			if (err) {
				this.loadError = errorText(err, "Could not load users.")
				return
			}
			this.loadError = ""
			this.users = res?.data || []
		},
		async invite () {
			if (this.inviting || !this.canInvite) { return }
			this.inviting = true
			this.inviteError = ""
			const payload = { name: this.inviteName.trim(), email: this.inviteEmail.trim() }
			const [err] = await window.aw(this.$http.post("/api/user", payload))
			this.inviting = false
			if (err) {
				this.inviteError = inviteErrorMessage(err)
				return
			}
			window.AlertManager.success(`Invite sent to ${payload.email}`)
			this.inviteName = ""
			this.inviteEmail = ""
			await this.loadUsers()
		},
		creditLimitLabel (user) {
			const cl = user?.credit_limits || {}
			const daily = cl.daily_limit_enabled && cl.daily_limit > 0
			const weekly = cl.weekly_limit_enabled && cl.weekly_limit > 0
			const parts = []
			if (daily) { parts.push(`${formatDollarsCompact(cl.daily_limit)}/day`) }
			if (weekly) { parts.push(`${formatDollarsCompact(cl.weekly_limit)}/wk`) }
			return parts.length ? parts.join(" · ") : "Unlimited"
		},
		creditLimitCreditsLabel (user) {
			const cl = user?.credit_limits || {}
			const daily = cl.daily_limit_enabled && cl.daily_limit > 0
			const weekly = cl.weekly_limit_enabled && cl.weekly_limit > 0
			const parts = []
			if (daily) { parts.push(formatCreditsCount(cl.daily_limit)) }
			if (weekly) { parts.push(formatCreditsCount(cl.weekly_limit)) }
			return parts.length ? `${parts.join(" / ")} credits` : ""
		},
		onCreditLimitsSaved (limits) {
			if (this.creditLimitsUser) {
				this.creditLimitsUser.credit_limits = limits
			}
		},
		async _saveRole (user, next) {
			const [err] = await window.aw(this.$http.post(`/api/role/${user.role_id}`, next))
			if (err) {
				window.AlertManager.error(errorText(err, `Could not update ${user.user_name}`))
				await this.loadUsers()
				return
			}
			user.is_admin = next.is_admin
			user.permissions = next.permissions
			window.AlertManager.success(`${user.user_name} updated`)
		},
		async toggleAdmin (user) {
			const makeAdmin = !user.is_admin
			const isSelf = user.user_id === window.CurrentUser?.id
			if (!makeAdmin && isSelf) {
				const ok = await window.$confirm({
					title: "Remove your own admin access?",
					message: "You will no longer be able to manage users or settings.",
					confirmButtonText: "Remove",
					style: "danger"
				})
				if (!ok) {
					await this.loadUsers()
					return
				}
			}
			await this._saveRole(user, { is_admin: makeAdmin, permissions: { ...user.permissions } })
		},
		async toggleAgentAdmin (user) {
			const permissions = { ...user.permissions, is_agent_admin: !user.permissions?.is_agent_admin }
			await this._saveRole(user, { is_admin: user.is_admin, permissions })
		},
		async disable (user) {
			const ok = await window.$confirm({
				title: `Disable ${user.user_name}?`,
				message: `${user.user_name} will no longer be able to sign in to this team.`,
				confirmButtonText: "Disable",
				style: "danger"
			})
			if (!ok) { return }
			const [err] = await window.aw(this.$http.delete(`/api/user/${user.user_id}`))
			if (err) {
				const msg = err?.response?.status === 405
					? "You can't disable yourself."
					: errorText(err, `Could not disable ${user.user_name}`)
				window.AlertManager.error(msg)
				return
			}
			await this.loadUsers()
		},
		async reactivate (user) {
			const [err] = await window.aw(this.$http.post(`/api/user/${user.user_id}/reactivate`))
			if (err) {
				window.AlertManager.error(errorText(err, `Could not re-enable ${user.user_name}`))
				return
			}
			await this.loadUsers()
		}
	}
}
</script>
