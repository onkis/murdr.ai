// formatSize renders a byte count as a short human-readable size (e.g. for
// an attachment chip). Pulled out into a plain .js module — rather than
// living only inside AttachmentTextarea.vue — because the esbuild plugin
// used for the production bundle only re-exports a .vue file's *default*
// export; a named export like this one would silently disappear from
// anything importing it from another .vue file.
export function formatSize (bytes) {
	if (bytes < 1024) { return `${bytes} B` }
	if (bytes < 1024 * 1024) { return `${(bytes / 1024).toFixed(1)} KB` }
	return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
}
