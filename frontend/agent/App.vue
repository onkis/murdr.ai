<template lang="pug">
ModalProvider
	#MurdrApp.flex.overflow-hidden.bg-murdr-canvas.text-murdr-bone

		//- SIDE BAR
		#SideMenu.bg-murdr-night.relative.flex-none.h-screen.px-4.py-7.box-border.flex.flex-col.border-r.border-murdr-border(
			class="z-[4] w-[220px] 2xl:w-60"
		)
			#IconAndTitle.flex-none.w-full.pb-6.cursor-pointer.flex.items-center(
				class="px-1.5"
				@click.stop="goTo('/')"
			)
				MurdrLogo(
					variant="crow"
					:size="34"
				)

			nav#Navigation.flex.flex-col.flex-grow(aria-label="Main" class="gap-y-1.5")
				router-link.main-nav.text-murdr-muted.w-full.rounded-lg.box-border.cursor-pointer.flex.items-center.gap-x-3.font-medium.transition-colors.duration-150(
					v-for="item in navItems"
					:key="item.label"
					:to="item.to"
					class="px-3.5 py-2.5 text-[15px] hover:text-murdr-bone hover:bg-murdr-active/60"
					:class="{ 'active-menu': isMenuActive(item) }"
				)
					component.h-5.w-5.flex-none(:is="item.icon")
					span {{ item.label }}

			#BottomControls.flex-none.w-full.pt-4.border-t.border-murdr-border.flex.flex-col.gap-y-2
				ThemeToggle
				button.w-full.inline-flex.items-center.gap-x-3.font-medium.text-murdr-muted.cursor-pointer.rounded-lg.transition-colors.duration-150(
					type="button"
					class="px-3.5 py-2.5 text-[14px] hover:text-murdr-danger-ink hover:bg-murdr-danger-wash/60"
					@click="logout"
				)
					ArrowRightStartOnRectangleIcon.w-5.h-5.flex-none
					span.select-none Logout

		//- Main Section
		#MainSection.flex.w-full.bg-murdr-canvas.h-screen.overflow-y-hidden
			AlertManager
			#MainContent.w-full.relative
				#MainContentScrollable.h-full.overflow-y-scroll.thin-scrollbar
					router-view

	ModalManager

ConfirmModal
</template>

<script>
import AlertManager from "./components/AlertManager.vue"
import ModalManager from "./components/ModalManager.vue"
import ModalProvider from "./components/ModalProvider.vue"
import ConfirmModal from "./components/ConfirmModal.vue"
import MurdrLogo from "./components/MurdrLogo.vue"
import ThemeToggle from "./components/ThemeToggle.vue"
import { markRaw } from "vue"
import {
	ArrowRightStartOnRectangleIcon,
	Cog6ToothIcon,
	CommandLineIcon,
	DocumentTextIcon,
	UserGroupIcon,
	UsersIcon
} from "@heroicons/vue/24/outline"

// buildNavItems lists the sidebar entries the current user may open. Agent
// admins land on the fleet console and see the context and working-group
// admin pages; team admins see Settings and Users.
export function buildNavItems (currentUser) {
	const role = currentUser?.role || {}
	const isAgentAdmin = !!role.permissions?.is_agent_admin
	const isAdmin = !!role.is_admin

	const items = [
		{ label: "Agents", to: isAgentAdmin ? "/agents/admin" : "/agents", match: ["/agents"], exclude: ["/agents/context-admin", "/agents/groups"], icon: CommandLineIcon }
	]
	if (isAgentAdmin) {
		items.push({ label: "Contexts", to: "/agents/context-admin", match: ["/agents/context-admin"], icon: DocumentTextIcon })
		items.push({ label: "Working Groups", to: "/agents/groups-admin", match: ["/agents/groups-admin", "/agents/groups/"], icon: UserGroupIcon })
	}
	if (isAdmin) {
		items.push({ label: "Settings", to: "/settings", match: ["/settings"], icon: Cog6ToothIcon })
		items.push({ label: "Users", to: "/users", match: ["/users"], icon: UsersIcon })
	}
	// Icons are components; keep Vue from wrapping them in reactive proxies.
	return items.map(item => ({ ...item, icon: markRaw(item.icon) }))
}

export default {
	components: {
		AlertManager,
		ConfirmModal,
		ModalManager,
		ModalProvider,
		MurdrLogo,
		ThemeToggle,
		ArrowRightStartOnRectangleIcon
	},

	data () {
		return {
			navItems: buildNavItems(window.CurrentUser)
		}
	},

	methods: {
		logout () {
			window.location.assign("/logout")
		},

		goTo (path) {
			this.$router.push({ path })
		},

		isMenuActive (item) {
			const path = this.$route.path
			if ((item.exclude || []).some(prefix => path.startsWith(prefix))) {
				return false
			}
			return item.match.some(prefix => path.startsWith(prefix))
		}
	}
}
</script>
