<template lang="pug">
#AgentWorkingGroupsPage.flex.flex-col.gap-y-4.h-full.pb-6.bg-murdr-canvas.text-murdr-bone
	.sticky.z-10.w-full.flex.flex-col.gap-y-3.bg-murdr-canvas.border-b.border-murdr-border(
		class="top-0 px-8 py-6"
	)
		.flex.items-center.gap-x-3
			.font-display.text-murdr-bone.font-bold.tracking-tight(class="text-[28px]")
				| Working Groups
			.font-bold.text-murdr-muted.border.border-murdr-border.rounded-full.uppercase(
				class="px-2.5 py-1 text-[11px] tracking-[0.08em]"
			)
				| Org admin
			.flex-auto
			TgButton(type="primary" @click="openGroupModal(null)")
				.flex.items-center(class="gap-x-1.5 py-0.5")
					PlusIcon.w-4.h-4
					span New Group

	.flex-auto.min-h-0.overflow-y-auto.thin-scrollbar.px-8.flex.flex-col.gap-y-4
		.text-center.text-murdr-muted.py-10(v-if="loaded && !groups.length")
			| No working groups yet. Create one to team up a lead with specialists.

		.w-full.bg-murdr-feather.rounded-2xl.border.border-murdr-border.p-5(
			v-for="group in groups"
			:key="group.id"
		)
			.flex.items-start.gap-x-3.mb-3
				.flex-auto.min-w-0
					.flex.items-center.gap-x-2
						.font-display.text-base.font-semibold.text-murdr-bone.truncate {{ group.name }}
						span.text-xs.font-bold.rounded-full(
							class="px-2.5 py-0.5"
							:class="toneClasses[groupStatus(group).tone]"
						) {{ groupStatus(group).label }}
					.text-sm.text-murdr-muted(v-if="group.description") {{ group.description }}
				TgButton(type="standard" @click="$router.push({ name: 'AgentGroupBoard', params: { id: group.id } })")
					.flex.items-center.gap-x-1
						ChatBubbleLeftRightIcon.w-4.h-4
						span Board
				TgButton(type="standard" @click="openMemberModal(group)")
					.flex.items-center.gap-x-1
						UserPlusIcon.w-4.h-4
						span Add Agent
				TgButton(type="standard" @click="openGroupModal(group)")
					PencilSquareIcon.w-4.h-4
				TgButton(type="dangerOutline" @click="deleteGroup(group)")
					TrashIcon.w-4.h-4

			.flex.flex-col.rounded-xl.border.border-murdr-border.divide-y.divide-murdr-border.overflow-hidden
				.text-center.text-murdr-subtle.text-sm.py-6.bg-murdr-night(v-if="!group.members.length")
					| No agents in this group yet.
				.flex.items-center.gap-x-4.px-4.py-3(
					v-for="member in group.members"
					:key="member.id"
					:class="member.is_active ? 'bg-murdr-night/60' : 'bg-murdr-night opacity-60'"
				)
					span.text-xs.font-bold.rounded-full.flex-none(
						class="px-2.5 py-0.5"
						:class="member.role === 'lead' ? 'bg-murdr-violet-wash text-murdr-violet-ink' : 'bg-murdr-active text-murdr-muted'"
					) {{ member.role === "lead" ? "Lead" : "Specialist" }}
					.flex-auto.min-w-0
						.text-sm.font-semibold.text-murdr-bone.truncate {{ member.agent_name }}
						.text-xs.text-murdr-muted.truncate
							| {{ member.role_name || "No role set" }}
					.text-sm.font-medium.text-murdr-lavender.cursor-pointer.flex-none(
						class="hover:underline"
						@click="openRoleModal(member)"
					) Edit role
					.text-sm.font-medium.flex-none(
						v-if="member.role !== 'lead'"
						:class="hasLead(group) ? 'text-murdr-subtle cursor-not-allowed' : 'text-murdr-lavender cursor-pointer hover:underline'"
						:title="hasLead(group) ? 'Remove or demote the current lead first' : ''"
						@click="!hasLead(group) && setLead(group, member)"
					) Make lead
					.text-sm.font-medium.text-murdr-lavender.cursor-pointer.flex-none(
						v-else
						class="hover:underline"
						@click="demote(group, member)"
					) Make specialist
					TigaLabsToggle.flex-none(
						:model-value="member.is_active"
						:is-enabled="busyMemberId !== member.id"
						@toggle-changed="toggleActive(group, member, $event)"
					)
					XMarkIcon.w-5.h-5.flex-none.text-murdr-subtle.cursor-pointer(
						class="hover:text-murdr-danger-ink"
						title="Remove from group"
						@click="removeMember(group, member)"
					)

	WorkingGroupFormModal(
		v-if="showGroupModal"
		:group="editGroup"
		@confirmed="saveGroup"
		@closed="showGroupModal = false"
	)
	AddWorkingGroupMemberModal(
		v-if="memberGroup"
		:group="memberGroup"
		:agents="availableAgents"
		@confirmed="addMember"
		@closed="memberGroup = null"
	)
	EditAgentRoleModal(
		v-if="roleMember"
		:member="roleMember"
		@confirmed="saveRole"
		@closed="roleMember = null"
	)
</template>

<script>
import { ChatBubbleLeftRightIcon, PencilSquareIcon, PlusIcon, TrashIcon, UserPlusIcon, XMarkIcon } from "@heroicons/vue/20/solid"
import TgButton from "../components/tg_base/TgButton.vue"
import TigaLabsToggle from "../components/TigaLabsToggle.vue"
import WorkingGroupFormModal from "./WorkingGroupFormModal.vue"
import AddWorkingGroupMemberModal from "./AddWorkingGroupMemberModal.vue"
import EditAgentRoleModal from "./EditAgentRoleModal.vue"

const { $confirm } = window
const BASE = "/api/openhands/working-groups"

function errorText (err, fallback) {
	const msg = err?.response?.data
	return typeof msg === "string" && msg ? msg : fallback
}

export default {
	components: {
		ChatBubbleLeftRightIcon,
		PencilSquareIcon,
		PlusIcon,
		TrashIcon,
		UserPlusIcon,
		XMarkIcon,
		TgButton,
		TigaLabsToggle,
		WorkingGroupFormModal,
		AddWorkingGroupMemberModal,
		EditAgentRoleModal
	},
	data () {
		return {
			groups: [],
			agents: [],
			loaded: false,
			busyMemberId: null,
			showGroupModal: false,
			// null = creating; a group = editing it.
			editGroup: null,
			// The group the Add Agent modal adds to.
			memberGroup: null,
			// The member whose role is being edited.
			roleMember: null,
			toneClasses: {
				green: "bg-murdr-teal-wash text-murdr-teal-ink",
				amber: "bg-murdr-amber-wash text-murdr-amber-ink",
				gray: "bg-murdr-active text-murdr-muted"
			}
		}
	},
	computed: {
		availableAgents () {
			const taken = new Set(this.groups.flatMap(g => g.members.map(m => m.agent_config_id)))
			return this.agents.filter(a => !taken.has(a.id))
		}
	},
	mounted () {
		if (!window.CurrentUser?.role?.permissions?.is_agent_admin) {
			this.$router.replace({ name: "Agents" })
			return
		}
		this._load()
	},
	methods: {
		async _load () {
			const [[gErr, gRes], [aErr, aRes]] = await Promise.all([
				aw(this.$http.get(BASE)),
				aw(this.$http.get("/api/openhands/agents"))
			])
			if (gErr) {
				console.error("failed to load working groups | AgentWorkingGroupsPage#_load", gErr)
				AlertManager.error("Failed to load working groups")
			} else {
				this.groups = gRes?.data || []
			}
			if (aErr) {
				console.error("failed to load agents | AgentWorkingGroupsPage#_load", aErr)
			} else {
				this.agents = (aRes?.data || []).map(a => ({ id: a.id, name: a.name }))
			}
			this.loaded = true
		},
		// Every mutation returns the whole group; swap its card in place.
		_replaceGroup (group) {
			const i = this.groups.findIndex(g => g.id === group.id)
			if (i === -1) {
				this.groups = [...this.groups, group].sort((a, b) => a.name.localeCompare(b.name))
			} else {
				this.groups.splice(i, 1, group)
			}
		},
		hasLead (group) {
			return group.members.some(m => m.role === "lead")
		},
		groupStatus (group) {
			const lead = group.members.find(m => m.role === "lead")
			if (!lead) {
				return { label: "No lead", tone: "gray" }
			}
			if (!lead.is_active) {
				return { label: "Lead off", tone: "amber" }
			}
			return { label: "Active", tone: "green" }
		},
		openGroupModal (group) {
			this.editGroup = group
			this.showGroupModal = true
		},
		openMemberModal (group) {
			this.memberGroup = group
		},
		openRoleModal (member) {
			this.roleMember = member
		},
		async saveGroup ({ name, description }) {
			const req = this.editGroup
				? this.$http.put(`${BASE}/${this.editGroup.id}`, { name, description })
				: this.$http.post(BASE, { name, description })
			const [err, res] = await aw(req)
			if (err) {
				AlertManager.error(errorText(err, "Failed to save working group"))
				return
			}
			this._replaceGroup(res.data)
			this.showGroupModal = false
			AlertManager.success("Working group saved")
		},
		async deleteGroup (group) {
			const ok = await $confirm({
				title: `Delete ${group.name}?`,
				message: "Its agents leave the group. The agents themselves are not deleted."
			})
			if (!ok) {
				return
			}
			const [err] = await aw(this.$http.delete(`${BASE}/${group.id}`))
			if (err) {
				AlertManager.error(errorText(err, "Failed to delete working group"))
				return
			}
			this.groups = this.groups.filter(g => g.id !== group.id)
		},
		async addMember ({ agent_id, role }) {
			const group = this.memberGroup
			const [err, res] = await aw(this.$http.post(`${BASE}/${group.id}/members`, { agent_id, role }))
			if (err) {
				AlertManager.error(errorText(err, "Failed to add agent"))
				return
			}
			this._replaceGroup(res.data)
			this.memberGroup = null
		},
		async _patchMember (group, member, body, fallback) {
			this.busyMemberId = member.id
			const [err, res] = await aw(this.$http.patch(`${BASE}/${group.id}/members/${member.id}`, body))
			this.busyMemberId = null
			if (err) {
				AlertManager.error(errorText(err, fallback))
				return
			}
			this._replaceGroup(res.data)
		},
		toggleActive (group, member, value) {
			return this._patchMember(group, member, { is_active: value }, "Failed to update agent")
		},
		setLead (group, member) {
			return this._patchMember(group, member, { role: "lead" }, "Failed to set lead")
		},
		demote (group, member) {
			return this._patchMember(group, member, { role: "specialist" }, "Failed to update role")
		},
		async removeMember (group, member) {
			const ok = await $confirm({
				title: `Remove ${member.agent_name}?`,
				message: `It leaves ${group.name}. The agent itself is not deleted.`
			})
			if (!ok) {
				return
			}
			const [err, res] = await aw(this.$http.delete(`${BASE}/${group.id}/members/${member.id}`))
			if (err) {
				AlertManager.error(errorText(err, "Failed to remove agent"))
				return
			}
			this._replaceGroup(res.data)
		},
		async saveRole ({ role_name, role_description }) {
			const member = this.roleMember
			const [err] = await aw(this.$http.put(`/api/openhands/agents/${member.agent_config_id}/role`, { role_name, role_description }))
			if (err) {
				AlertManager.error(errorText(err, "Failed to save role"))
				return
			}
			for (const g of this.groups) {
				for (const m of g.members) {
					if (m.agent_config_id === member.agent_config_id) {
						m.role_name = role_name
						m.role_description = role_description
					}
				}
			}
			this.roleMember = null
			AlertManager.success("Role saved")
		}
	}
}
</script>
