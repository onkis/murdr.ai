<template lang="pug">
ModalProvider
	#TigaBot.flex.overflow-hidden

		//- SIDE BAR
		#SideMenu.bg-white.relative.flex-none.h-screen.pt-1.box-border.flex.flex-col.border-r.border-gray-100.w-48(
			class="z-[4] lg:w-52 2xl:w-64"
		)
			#IconAndTitle.flex-none.w-full.mt-6.cursor-pointer.h-11.flex.items-center.justify-center.gap-x-2(
				@click.stop="goTo('/')"
			)
				img(
					src="/static/new_logo.png"
					alt="tiga-bot"
					class="w-9 h-auto"
				)
				span.font-logo.text-gray-600.font-bold(
					class="text-lg lg:text-xl xl:text-2xl"
				) tiga-bot

			nav#Navigation.flex.flex-col.flex-grow.mt-6
				router-link.main-nav.tracking-wide.text-slate-500.w-full.py-2.pl-8.box-border.cursor-pointer.border-l-4.border-transparent.flex.items-center.gap-x-3(
					v-for="item in navItems"
					:key="item.label"
					:to="item.to"
					class="hover:text-primary hover:bg-primary-active hover:border-primary"
					:class="{ 'active-menu': isMenuActive(item) }"
				)
					component.h-6.w-6.flex-none(:is="item.icon")
					span {{ item.label }}

			#BottomControls.flex-none.w-full
				.py-6.w-full.border-t.border-gray-300.px-2
					button.inline-flex.items-center.gap-x-2.font-normal.tracking-wide.text-red-500.cursor-pointer.h-11.px-2(
						type="button"
						class="hover:underline hover:text-red-700"
						@click="logout"
					)
						ArrowRightStartOnRectangleIcon.w-6.h-6
						span.select-none Logout

		//- Main Section
		#MainSection.flex.w-full.bg-gray-100.h-screen.overflow-y-hidden
			#TopBar.fixed.w-screen.h-1.box-border.top-0.left-0.bg-gradient-to-r.from-indigo-500.via-purple-500.to-pink-500(
				class="z-[5]"
			)

			AlertManager
			#MainContent.w-full.mt-1.relative
				#MainContentScrollable.h-full.overflow-y-scroll
					router-view

	ModalManager

ConfirmModal
</template>

<script>
import AlertManager from "./components/AlertManager.vue"
import ModalManager from "./components/ModalManager.vue"
import ModalProvider from "./components/ModalProvider.vue"
import ConfirmModal from "./components/ConfirmModal.vue"
import { markRaw } from "vue"
import {
	ArrowRightStartOnRectangleIcon,
	Cog6ToothIcon,
	CommandLineIcon,
	DocumentTextIcon,
	UserGroupIcon,
	UsersIcon
} from "@heroicons/vue/24/solid"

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
