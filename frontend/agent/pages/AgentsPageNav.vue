<template lang="pug">
.justify-start.items-start.gap-6.inline-flex.text-slate-500
	RouterLink.pb-2.text-center.text-base.font-medium.leading-normal.cursor-pointer(
		to="/agents/admin"
		active-class="text-blue-700 border-b-4 border-blue-700"
		class="hover:text-blue-700 hover:border-b-4 hover:border-blue-700"
	)
		.flex.items-center(class="gap-x-1.5")
			CpuChipIcon.w-4.h-4
			span Agents

	RouterLink.pb-2.text-center.text-base.font-medium.leading-normal.cursor-pointer(
		to="/agents/context-admin"
		active-class="text-blue-700 border-b-4 border-blue-700"
		class="hover:text-blue-700 hover:border-b-4 hover:border-blue-700"
	)
		.flex.items-center(class="gap-x-1.5")
			DocumentTextIcon.w-4.h-4
			span Agent Context

	RouterLink.pb-2.text-center.text-base.font-medium.leading-normal.cursor-pointer(
		to="/agents/groups-admin"
		active-class="text-blue-700 border-b-4 border-blue-700"
		class="hover:text-blue-700 hover:border-b-4 hover:border-blue-700"
	)
		.flex.items-center(class="gap-x-1.5")
			UserGroupIcon.w-4.h-4
			span Working Groups
</template>

<script>
import {
	CpuChipIcon,
	DocumentTextIcon,
	UserGroupIcon
} from "@heroicons/vue/24/outline"

export default {
	components: {
		CpuChipIcon,
		DocumentTextIcon,
		UserGroupIcon
	}
}
</script>
