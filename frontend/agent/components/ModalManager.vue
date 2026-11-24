<template lang="pug">
teleport(to="body")
	component(
		v-for="modal in modalManager.modalStack"
		:key="modal.id"
		:is="modal.component"
		v-bind="modal.props"
		v-on="modal.events"
	)
</template>
<script>
import { inject } from "vue"

export default {
	name: "ModalManager",
	setup () {
		const modalManager = inject("modalManager")
		return { modalManager }
	}
}
</script>
