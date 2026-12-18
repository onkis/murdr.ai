import { config } from "@vue/test-utils"
import { vi } from "vitest"

// The page components reach for these via the bare identifier (not this.*),
// expecting main.js to have attached them to window. Mirror that in tests.
// Override per-test with vi.spyOn where assertions are needed.
window.aw = async (promise) => {
	try {
		const res = await promise
		return [null, res]
	} catch (err) {
		return [err]
	}
}

window.AlertManager = {
	success: vi.fn(),
	error: vi.fn(),
	info: vi.fn(),
	warning: vi.fn()
}

// Pages call window.$confirm (ConfirmModal sets it in the app). Default to
// "yes" so tests that don't care about the prompt proceed; overridable per test.
window.$confirm = vi.fn(async () => true)

// happy-dom ships ResizeObserver — but be defensive for future env swaps.
if (typeof window.ResizeObserver === "undefined") {
	window.ResizeObserver = class {
		observe () {}
		unobserve () {}
		disconnect () {}
	}
}

// Global mixin shims. main.js registers these via app.mixin() (mixin.js); in
// tests we mount individual components so we inject them through
// config.global.mocks.
const $timeAgo = () => "just now"
const $formatDate = (date) => (date ? String(date) : "")
const $formatNumber = (n) => (n ? String(n) : "")
const $wait = () => Promise.resolve()

config.global.mocks = {
	$timeAgo,
	$formatDate,
	$formatNumber,
	$wait
}

// Stub base and headless components globally so the tests can
// mount pages without pulling real implementations. Individual tests can
// extend/override via `mount(Comp, { global: { stubs: {...} } })`.
config.global.stubs = {
	AppButton: {
		props: ["type", "disabled"],
		emits: ["click"],
		template: "<button :disabled=\"disabled\" @click=\"$emit('click', $event)\"><slot /></button>"
	},
	FormInput: {
		props: ["modelValue", "name", "label", "placeholder"],
		emits: ["update:modelValue"],
		template: "<input :value=\"modelValue\" :placeholder=\"placeholder\" @input=\"$emit('update:modelValue', $event.target.value)\" />"
	},
	LoadingSpinner: true,
	XCircleClose: true,
	BackToButton: true,
	PlusIcon: true,
	ArrowLeftIcon: true,
	HeadlessDialog: { template: "<div><slot /></div>" },
	DialogPanel: { template: "<div><slot /></div>" },
	DialogTitle: { template: "<div><slot /></div>" },
	TransitionRoot: { template: "<div><slot /></div>" },
	TransitionChild: { template: "<div><slot /></div>" },
	"router-link": { template: "<a><slot /></a>" }
}
