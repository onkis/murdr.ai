<template lang="pug">
#AgentGroupBoardPage.flex.flex-col.gap-y-4.h-full.pb-4
	.sticky.z-10.w-full.flex.items-center.gap-x-3.bg-slate-50.shadow(
		class="top-0 px-6 pt-4 pb-3 md:px-6 lg:px-4"
	)
		.text-gray-800.text-2xl.font-bold.tracking-wide
			| {{ groupName ? `${groupName} · Board` : "Board" }}
	.flex-auto.min-h-0.overflow-y-auto.px-4
		.text-center.text-gray-400.py-10(v-if="notFound")
			| This working group doesn't exist or you don't have access to it.
		.max-w-3xl.mx-auto(v-else)
			GroupBoard(
				:key="groupId"
				:group-id="groupId"
				@loaded="groupName = $event.name"
				@not-found="notFound = true"
			)
</template>

<script>
import GroupBoard from "./GroupBoard.vue"

export default {
	components: { GroupBoard },
	data () {
		return { groupName: "", notFound: false }
	},
	computed: {
		groupId () {
			return String(this.$route.params.id || "")
		}
	}
}
</script>
