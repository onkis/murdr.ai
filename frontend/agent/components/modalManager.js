import { reactive, markRaw } from "vue"

let modalIdCounter = 0

export const modalManager = reactive({
	modalStack: [],
	get currentModal () {
		const topModal = this.modalStack[this.modalStack.length - 1]
		return topModal ? topModal.component : null
	},
	set currentModal (modalComponent) {
		if (!modalComponent) {
			this.hideAllModals()
			return
		}
		this.showModal(modalComponent)
	},
	get modalProps () {
		const topModal = this.modalStack[this.modalStack.length - 1]
		return topModal ? topModal.props : {}
	},
	set modalProps (props) {
		const topModal = this.modalStack[this.modalStack.length - 1]
		if (!topModal) { return }
		topModal.props = props || {}
	},
	get modalEvents () {
		const topModal = this.modalStack[this.modalStack.length - 1]
		return topModal ? topModal.events : {}
	},
	set modalEvents (events) {
		const topModal = this.modalStack[this.modalStack.length - 1]
		if (!topModal) { return }
		topModal.events = events || {}
	},
	_createModalEntry (modalComponent, props = {}, events = {}) {
		modalIdCounter += 1
		return {
			id: `modal-${modalIdCounter}`,
			component: markRaw(modalComponent),
			props,
			events
		}
	},
	/**
	 * Shows a modal
	 * @param {any} modalComponent - The modal component to show
	 * @param {object} props - The props to pass to the modal component
	 * @param {object} events - The events to pass to the modal
	 * @param {object} options - Rendering behavior options
	 */
	showModal (modalComponent, props = {}, events = {}, options = {}) {
		const { stack = false } = options
		const entry = this._createModalEntry(modalComponent, props, events)
		if (stack) {
			this.modalStack.push(entry)
		} else {
			this.modalStack = [entry]
		}
		return entry.id
	},
	showStackedModal (modalComponent, props = {}, events = {}) {
		return this.showModal(modalComponent, props, events, { stack: true })
	},
	hideModal (modalId = null) {
		if (!this.modalStack.length) { return }
		if (!modalId) {
			this.modalStack.pop()
			return
		}
		const modalIndex = this.modalStack.findIndex((modal) => modal.id === modalId)
		if (modalIndex === -1) { return }
		this.modalStack.splice(modalIndex, 1)
	},
	hideAllModals () {
		this.modalStack = []
	}
})
