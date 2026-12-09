// splitHighlights cuts text into parts for showing where a search matched:
// [{ text, match }], in order, where match is true for each place one of the
// query's terms appears, whatever its case. A query's terms are its words;
// the server matches a message that contains all of them.
export function splitHighlights (text, query) {
	const source = text || ""
	const terms = (query || "").trim().split(/\s+/).filter(Boolean)
	if (!source || !terms.length) { return source ? [{ text: source, match: false }] : [] }

	// Longest first, so a term that starts another does not win over it.
	const pattern = terms
		.sort((a, b) => b.length - a.length)
		.map(term => term.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"))
		.join("|")
	// With one capture group, split puts the matches at the odd positions.
	return source
		.split(new RegExp(`(${pattern})`, "giu"))
		.map((part, i) => ({ text: part, match: i % 2 === 1 }))
		.filter(part => part.text)
}
