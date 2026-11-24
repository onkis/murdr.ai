// delegationSource reports whether a message row is a delegation prompt
// (a specialist's task, or a result posted back to the lead), which renders
// as a DelegationPromptCard instead of a user bubble. Kept out of the .vue
// file: the production esbuild Vue plugin can't import named SFC exports.
const SOURCES = new Set(["delegation_task", "delegation_result"])

export function delegationSource (message) {
	if (message?.kind !== "user_prompt") {
		return null
	}
	const source = message?.source_metadata?.source
	return SOURCES.has(source) ? source : null
}
