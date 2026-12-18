<template lang="pug">
#AgentGroupBoardPage.flex.flex-col.gap-y-4.h-full.pb-6.bg-murdr-canvas.text-murdr-bone
	.sticky.z-10.w-full.flex.items-center.gap-x-3.bg-murdr-canvas.border-b.border-murdr-border(
		class="top-0 px-8 py-6"
	)
		.font-display.text-murdr-bone.font-bold.tracking-tight(class="text-[28px]")
			| {{ groupName ? `${groupName} · Board` : "Board" }}
	.flex-auto.min-h-0.overflow-y-auto.thin-scrollbar.px-8
		.text-center.text-murdr-muted.py-10(v-if="notFound")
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
