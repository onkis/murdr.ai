<template lang="pug">
ModalWrapper(
  @close-dialog="close"
  :modal-open="open"
)
  .flex.flex-col.gap-y-2
    //- HEADER
    .flex.justify-between.items-center.gap-x-2
      .flex.items-center.gap-x-2
        .font-display.font-semibold.text-murdr-bone
          | Assign Owner
      XCircleClose(
        @click="close"
      )

    //- BODY
    .flex.flex-col
      .overflow-y-auto.rounded-xl.border.border-murdr-border.bg-murdr-night.thin-scrollbar(
        class="max-h-72 lg:max-h-80 xl:max-h-96"
      )
        ul.divide-y.divide-murdr-border( role="list" )
          li.flex.items-center.transition-colors.duration-150.select-none.cursor-pointer(
            v-for="user in users"
            @click="toggleUserSelect(user)"
            class="p-2.5 hover:bg-murdr-active/60"
            :class=`[
              user.id === selectedUserId && 'bg-murdr-active',
            ]`
            :key="user.id"
          )
            .flex-none.w-5.h-5.mr-1.relative
              transition(
                enter-active-class='transition ease-out duration-200'
                enter-from-class='-translate-y-2'
                enter-to-class=''
                leave-active-class=''
                leave-from-class=''
                leave-to-class=''
              )
                CheckIcon.absolute.top-0.left-0.w-full.h-full.text-murdr-teal(
                  v-if="user.id === selectedUserId"
                )
            .flex-auto
              span.font-medium.text-sm.text-murdr-bone
                | {{ user.name }}

    .flex.flex-items.gap-x-2
      AppButton.w-full.text-center(
        @click="close"
        type="standard"
      ) Cancel
      AppButton.w-full.text-center(
        @click="handleAssignClick"
        :disabled="!selectedUserId"
        type="primary"
      ) Assign
</template>
<script>
import ModalWrapper from "./ModalWrapper.vue"
import AppButton from "./base/AppButton.vue"
import {
	CheckIcon,
	UsersIcon
} from "@heroicons/vue/24/outline"
const { aw } = window

export default {
	components: {
		ModalWrapper,
		AppButton,

		// Outline Icons
		CheckIcon,
		UsersIcon
	},
	props: {},
	emits: ["close", "confirmed"],
	data () {
		return {
			selectedUserId: null,
			open: true,
			users: []
		}
	},
	mounted () {
		this._getUsers()
	},
	methods: {
		async handleAssignClick () {
			if (!this.selectedUserId) {
				return
			}

			this.open = false
			// ⏳ wait close animation then emit to parent
			await this.$wait(500)
			this.$emit("confirmed", this.selectedUserId)
		},
		toggleUserSelect (user) {
			if (this.selectedUserId === user.id) {
				this.selectedUserId = null
			} else {
				this.selectedUserId = user.id
			}
		},
		async _getUsers () {
			const endpoint = "/api/users"
			const [err, res] = await aw(this.$http.get(endpoint))
			if (err) {
				return console.error(err)
			}

			this.users = res.data
		},
		async close () {
			this.open = false

			// ⏳ wait close animation then emit to parent
			await this.$wait(500)
			this.$emit("close")
		}
	}
}
</script>
<style scoped>
</style>
