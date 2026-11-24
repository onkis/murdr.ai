// TigaLabsToggle's own shim. It can't share empty-component.js with TgButton:
// test-utils matches stubs by component identity, so a page importing both
// would render every toggle with TgButton's stub.
export default {
	name: "EmptyToggleShim",
	render () { return null }
}
