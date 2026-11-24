// Replaces real components during testing so we don't pull cross-app deps.
// Tests that care about these components stub them further via
// config.global.stubs in setup.js.
export default {
	name: "EmptyShim",
	render () { return null }
}
