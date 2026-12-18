<template lang="pug">
.flex.flex-col.gap-y-4.text-murdr-bone
	//- Composer
	.bg-murdr-feather.rounded-2xl.border.border-murdr-border.p-4.flex.flex-col.gap-y-2
		.flex.items-center.gap-x-2
			select.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.text-sm(
				v-model="kind"
				data-test="post-kind"
			)
				option(v-for="k in KINDS" :key="k" :value="k") {{ k }}
			.flex-auto
			.text-xs.font-mono(:class="body.length > BODY_MAX ? 'text-murdr-danger-ink' : 'text-murdr-subtle'")
				| {{ body.length }} / {{ BODY_MAX }}
		textarea.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.text-sm(
			v-model="body"
			rows="3"
			placeholder="Share an update, decision, claim, or warning with the group"
			data-test="post-body"
		)
		.flex.justify-end
			AppButton(
				type="primary"
				:disabled="!canSubmit"
				@click="submit"
			)
				span Post

	//- Pinned
	.flex.flex-col.gap-y-2(v-if="pinned.length")
		.text-xs.font-bold.text-murdr-muted.uppercase.tracking-wider Pinned
		.rounded-xl.border.p-3.flex.items-start.gap-x-3(
			v-for="p in pinned"
			:key="'pin-' + p.id"
			class="bg-murdr-amber-wash/60 border-murdr-amber-ink/30"
		)
			.flex-auto.min-w-0
				BoardPostRow(:post="p")
			.flex.items-center.gap-x-2.flex-none(v-if="canModerate")
				.text-xs.font-medium.text-murdr-lavender.cursor-pointer(
					data-test="unpin-pinned"
					class="hover:underline"
					@click="togglePin(p)"
				) Unpin
				.text-xs.font-medium.text-murdr-danger-ink.cursor-pointer(
					data-test="delete-pinned"
					class="hover:underline"
					@click="deletePost(p)"
				) Delete

	//- Feed
	.flex.flex-col.gap-y-2
		.text-xs.font-bold.text-murdr-muted.uppercase.tracking-wider Recent
		.text-center.text-murdr-subtle.text-sm.py-6(v-if="loaded && !posts.length")
			| No posts yet.
		.bg-murdr-feather.rounded-xl.border.border-murdr-border.p-3.flex.items-start.gap-x-3(
			v-for="p in posts"
			:key="p.id"
		)
			.flex-auto.min-w-0
				BoardPostRow(:post="p")
			.flex.items-center.gap-x-2.flex-none(v-if="canModerate")
				.text-xs.font-medium.text-murdr-lavender.cursor-pointer(
					data-test="pin-post"
					class="hover:underline"
					@click="togglePin(p)"
				) {{ p.pinned_at ? "Unpin" : "Pin" }}
				.text-xs.font-medium.text-murdr-danger-ink.cursor-pointer(
					data-test="delete-post"
					class="hover:underline"
					@click="deletePost(p)"
				) Delete
		.flex.justify-center(v-if="nextBefore")
			AppButton(type="standard" @click="loadOlder")
				span Load older
</template>

<script>
import { h } from "vue"
import AppButton from "../components/base/AppButton.vue"

const { $confirm } = window

export const POLL_INTERVAL_MS = 30000
const KINDS = ["update", "decision", "claim", "warning"]
const BODY_MAX = 2000
const KIND_CLASSES = {
	update: "bg-murdr-active text-murdr-muted",
	decision: "bg-murdr-teal-wash text-murdr-teal-ink",
	claim: "bg-murdr-violet-wash text-murdr-violet-ink",
	warning: "bg-murdr-amber-wash text-murdr-amber-ink"
}

// One post: kind chip, author, time, body. Render function keeps it local.
const BoardPostRow = {
	props: { post: { type: Object, required: true } },
	render () {
		const p = this.post
		const who = p.author_kind === "user"
			? `${p.author_name} (user)`
			: (p.author_role_name ? `${p.author_name} · ${p.author_role_name}` : p.author_name)
		return h("div", { class: "flex flex-col gap-y-1" }, [
			h("div", { class: "flex items-center gap-x-2 text-xs text-murdr-subtle" }, [
				h("span", { class: `rounded-full px-2 py-0.5 font-bold ${KIND_CLASSES[p.kind] || ""}` }, p.kind),
				h("span", { class: "font-medium text-murdr-bone" }, who),
				h("span", this.$timeAgo ? this.$timeAgo(p.created_at) : p.created_at)
			]),
			h("div", { class: "text-sm text-murdr-bone whitespace-pre-wrap break-words" }, p.body)
		])
	}
}

function errorText (err, fallback) {
	const msg = err?.response?.data
	return typeof msg === "string" && msg ? msg : fallback
}

export default {
	components: { AppButton, BoardPostRow },
	props: {
		groupId: { type: String, required: true }
	},
	emits: ["loaded", "not-found"],
	data () {
		return {
			KINDS,
			BODY_MAX,
			posts: [],
			pinned: [],
			nextBefore: null,
			canModerate: false,
			loaded: false,
			kind: "update",
			body: "",
			submitting: false,
			pollTimer: null,
			// Set in beforeUnmount; mounted() awaits the first load, so it can
			// resume after the component is gone and must not start polling.
			isUnmounted: false
		}
	},
	computed: {
		base () {
			return `/api/openhands/working-groups/${this.groupId}/board`
		},
		canSubmit () {
			const len = this.body.trim().length
			return !this.submitting && len > 0 && this.body.length <= BODY_MAX
		}
	},
	async mounted () {
		const found = await this._loadInitial()
		if (!found || this.isUnmounted) {
			return
		}
		this.pollTimer = setInterval(() => {
			if (typeof document === "undefined" || !document.hidden) {
				this.poll()
			}
		}, POLL_INTERVAL_MS)
	},
	beforeUnmount () {
		this.isUnmounted = true
		clearInterval(this.pollTimer)
	},
	methods: {
		// quiet suppresses the error alert so poll() can retry every interval
		// without stacking alerts during an outage.
		async _loadInitial ({ quiet = false } = {}) {
			const [[pErr, pRes], [fErr, fRes]] = await Promise.all([
				aw(this.$http.get(this.base, { params: { pinned: 1, limit: 50 } })),
				aw(this.$http.get(this.base))
			])
			const err = pErr || fErr
			if (err) {
				if (err?.response?.status === 404) {
					clearInterval(this.pollTimer)
					this.$emit("not-found")
					return false
				}
				// Other failures keep polling; poll() retries this until it succeeds.
				if (!quiet) {
					AlertManager.error(errorText(err, "Failed to load the board"))
				}
				return true
			}
			this.pinned = pRes.data.posts || []
			this.posts = fRes.data.posts || []
			this.nextBefore = fRes.data.next_before
			this.canModerate = !!fRes.data.can_moderate
			this.loaded = true
			this.$emit("loaded", { name: fRes.data.group?.name || "" })
			return true
		},
		// Fetch the newest page and the pins; merge new posts in by id.
		async poll () {
			if (!this.loaded) {
				await this._loadInitial({ quiet: true })
				return
			}
			const [[pErr, pRes], [fErr, fRes]] = await Promise.all([
				aw(this.$http.get(this.base, { params: { pinned: 1, limit: 50 } })),
				aw(this.$http.get(this.base))
			])
			if (!pErr) {
				this.pinned = pRes.data.posts || []
			}
			if (fErr) {
				return
			}
			const page = fRes.data.posts || []
			const known = new Set(this.posts.map(p => p.id))
			// No overlap means more posts arrived than one page holds, so there
			// may be a gap: replace the feed and its cursor together.
			if (!page.some(p => known.has(p.id))) {
				this.posts = page
				this.nextBefore = fRes.data.next_before
				return
			}
			const fresh = page.filter(p => !known.has(p.id))
			if (fresh.length) {
				this.posts = [...fresh, ...this.posts]
			}
		},
		async loadOlder () {
			if (!this.nextBefore) {
				return
			}
			const [err, res] = await aw(this.$http.get(this.base, { params: { before: this.nextBefore } }))
			if (err) {
				AlertManager.error(errorText(err, "Failed to load older posts"))
				return
			}
			const known = new Set(this.posts.map(p => p.id))
			this.posts = [...this.posts, ...(res.data.posts || []).filter(p => !known.has(p.id))]
			this.nextBefore = res.data.next_before
		},
		async submit () {
			if (!this.canSubmit) {
				return
			}
			this.submitting = true
			const [err, res] = await aw(this.$http.post(this.base, { kind: this.kind, body: this.body.trim() }))
			this.submitting = false
			if (err) {
				AlertManager.error(errorText(err, "Failed to post"))
				return
			}
			this.posts = [res.data, ...this.posts.filter(p => p.id !== res.data.id)]
			this.body = ""
		},
		_replacePost (updated) {
			this.posts = this.posts.map(p => (p.id === updated.id ? updated : p))
			this.pinned = updated.pinned_at
				? [updated, ...this.pinned.filter(p => p.id !== updated.id)]
				: this.pinned.filter(p => p.id !== updated.id)
		},
		async togglePin (post) {
			const url = `${this.base}/${post.id}/pin`
			const [err, res] = await aw(post.pinned_at ? this.$http.delete(url) : this.$http.put(url))
			if (err) {
				AlertManager.error(errorText(err, "Failed to update pin"))
				return
			}
			this._replacePost(res.data)
		},
		async deletePost (post) {
			const ok = await $confirm({ title: "Delete this post?", message: "It disappears from the board and from every agent's digest." })
			if (!ok) {
				return
			}
			const [err] = await aw(this.$http.delete(`${this.base}/${post.id}`))
			if (err) {
				AlertManager.error(errorText(err, "Failed to delete post"))
				return
			}
			this.posts = this.posts.filter(p => p.id !== post.id)
			this.pinned = this.pinned.filter(p => p.id !== post.id)
		}
	}
}
</script>
