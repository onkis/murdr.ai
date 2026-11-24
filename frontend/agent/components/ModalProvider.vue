<template lang="pug">
div#modal-provider
	slot
</template>

<script>
import { provide } from "vue"
import { modalManager } from "./modalManager.js"

export default {
	name: "ModalProvider",
	setup () {
		provide("modalManager", modalManager)
	}
}
</script>
