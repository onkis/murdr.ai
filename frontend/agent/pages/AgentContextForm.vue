<template lang="pug">
.flex.flex-col.gap-y-3
	FormInput(
		name="agentContextName"
		v-model="form.name"
		label="Name"
		placeholder="outreach-skill"
		:err-message="displayNameError"
	)
	.text-xs.text-murdr-subtle(
		v-if="mode === 'create' && slugPreview"
		class="-mt-2"
	)
		span.font-mono {{ slugPreview }}

	.flex.flex-col.gap-y-1
		label.text-sm.font-medium.text-murdr-muted(for="agentContextType") Type
		select.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.py-2.px-4.text-murdr-bone(
			id="agentContextType"
			v-model="form.type"
		)
			option(value="skill") Skill
			option(value="system_prompt") Core Instructions

	.flex.flex-col.gap-y-1
		label.text-sm.font-medium.text-murdr-muted(for="agentContextContent") Content
		TextAreaAutoGrow.w-full.rounded-lg.border.border-murdr-border.bg-murdr-night.text-murdr-bone.font-mono.text-sm(
			class="py-2 px-4 placeholder:text-murdr-subtle focus:ring-0"
			:style="{ minHeight: contentMinHeight + 'px' }"
			name="agentContextContent"
			v-model="form.content"
			:min-height="contentMinHeight"
			:max-height="contentMaxHeight"
			placeholder="Markdown content for this skill / system prompt section"
		)
</template>

<script>
import FormInput from "../components/FormInput.vue"
import TextAreaAutoGrow from "../components/tg_base/TextAreaAutoGrow.vue"

const aw = window.aw

// Mirrors model.SlugifyAgentContextName (pkg/model/agentcontext.go): lowercase,
// collapse every run of non [a-z0-9] into a single hyphen, trim leading/trailing
// hyphens. Kept in sync by hand — there's no shared package between Go and Vue.
function slugify (name) {
	return (name || "")
		.toLowerCase()
		.replace(/[^a-z0-9]+/g, "-")
		.replace(/^-+|-+$/g, "")
}

export default {
	components: { FormInput, TextAreaAutoGrow },
	props: {
		mode: {
			type: String,
			default: "create",
			validator: (v) => ["create", "edit"].includes(v)
		},
		initial: {
			type: Object,
			default: null
		},
		contentMinHeight: {
			type: Number,
			default: 180
		},
		contentMaxHeight: {
			type: Number,
			default: 420
		}
	},
	data () {
		const init = this.initial || {}
		return {
			form: {
				name: init.name || "",
				type: init.type || "skill",
				content: init.content || ""
			},
			nameError: "",
			// {id, name, slug} for every existing context — only loaded on
			// create, to flag a colliding slug before submit (see slugCollision).
			// Edit mode never changes Slug (UpdateAgentContext/PatchAgentContext
			// only touch Name/Content/Type), so a rename can't collide on disk.
			existingSlugs: []
		}
	},
	computed: {
		slugPreview () {
			return slugify(this.form.name)
		},
		// The existing context (if any) whose slug this name's slug would
		// collide with. Excludes nothing by id since create mode has no
		// existing row of its own yet.
		slugCollision () {
			if (this.mode !== "create" || !this.slugPreview) {
				return null
			}
			return this.existingSlugs.find(e => e.slug === this.slugPreview) || null
		},
		displayNameError () {
			if (this.nameError) {
				return this.nameError
			}
			if (this.slugCollision) {
				return `"${this.slugCollision.name}" already uses this slug`
			}
			return ""
		}
	},
	mounted () {
		if (this.mode === "create") {
			this._loadExistingSlugs()
		}
	},
	methods: {
		async _loadExistingSlugs () {
			const [err, res] = await aw(this.$http.get("/api/openhands/agent-context/slugs"))
			if (err) {
				console.error("failed to load agent context slugs | AgentContextForm#_loadExistingSlugs", err)
				return
			}
			this.existingSlugs = res?.data || []
		},
		getPayload () {
			return {
				name: this.form.name.trim(),
				type: this.form.type,
				content: this.form.content
			}
		},
		isValid () {
			this.nameError = ""
			if (!this.form.name.trim()) {
				this.nameError = "Name is required"
				return false
			}
			if (this.slugCollision) {
				return false
			}
			return true
		},
		// Called by the parent modal when CreateAgentContext 409s — a real race
		// (another admin created the same slug after this form loaded
		// existingSlugs), not just the local check above.
		setServerError (message) {
			this.nameError = message
		}
	}
}
</script>
