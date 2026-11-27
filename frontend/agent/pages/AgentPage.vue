<template lang="pug">
#AgentPage.relative.flex.flex-col.h-full.bg-slate-50
	AgentThreadSidebar.absolute.inset-y-0.left-0.z-20(
		:agents="agents"
		:active-agent-id="agent?.id || null"
		:active-thread-id="selectedThreadId"
		:expanded-agent-ids="expandedAgentIds"
		:threads-by-agent-id="threadsByAgentId"
		:loading-thread-agent-ids="loadingThreadAgentIds"
		:loaded-thread-agent-ids="loadedThreadAgentIds"
		:loading="loadingAgents"

		@close-all-agents="closeAllAgentDisclosures"
		@new-agent="openCreateModal"
		@toggle-agent="toggleAgentDisclosure"
		@new-thread="handleNewThreadForAgent"
		@select-thread="handleSidebarThreadSelection"
		@delete-thread="handleSidebarThreadDelete"
	)
	//- Header follows the lighter AgentCreatePage treatment while retaining
	//- the controls for an already-created agent.
	.sticky.top-0.z-10.ml-72.flex.flex-col.gap-y-3.bg-slate-50.shadow.px-6.pt-4
		BackToButton(
			v-if="isAgentAdmin"
			default-path="/agents/admin"
			default-label="Back to Agents"
		)

		.flex.items-center.justify-between.gap-x-4
			.agent-header-identity.flex.items-center.gap-x-3.min-w-0
				template(v-if="agent")
					.text-gray-800.text-xl.font-semibold.tracking-wide.truncate(:title="agent.name")
						| {{ agent.name }}
					.text-xs.px-2.rounded-full.flex.items-center.gap-x-1.flex-none(
						class="py-0.5"
						:class="badgeClass(agent.status)"
					)
						.w-2.h-2.rounded-full.bg-current.animate-pulse(
							v-if="isTransitioning(agent.status)"
						)
						| {{ statusLabel(agent.status) }}

			.flex.items-center.gap-x-3(
				v-if="agent"
			)
				//- Keep Stop reachable from every tab, even when the UI has not yet
				//- observed the running turn.
				//- TgButton(
				//- 	type="dangerOutline"
				//- 	:disabled="stopping"
				//- 	@click="handleStop"
				//- )
				//- 	span {{ stopping ? 'Stopping…' : 'Stop' }}
				TgButton(
					type="standard"
					@click="shellSheetOpen = !shellSheetOpen"
				)
					span Run Command
				TgButton(
					type="standard"
					:disabled="isDraft"
					@click="handleClearHistory"
				)
					span Clear History
				TgButton(
					v-if="_canManage(agent)"
					type="standard"
					@click="openEditModal(agent)"
				)
					span Edit Agent
				TgButton(
					v-if="_canManage(agent)"
					type="standard"
					@click="handleDestroyAgent(agent.id)"
				)
					span.text-red-700 Delete

		.agent-header-tabs.flex.items-end(
			v-if="agent"
		)
			.flex.items-center.flex-wrap.justify-start.gap-6(role="tablist")
				button.pb-2.text-center.text-base.font-medium.leading-normal.cursor-pointer.border-b-4.transition-colors.duration-200(
					type="button"
					role="tab"
					:class="activeTab === 'messages' ? 'text-blue-700 border-blue-700' : 'text-slate-500 border-slate-50 hover:text-blue-700 hover:border-blue-700'"
					:aria-selected="activeTab === 'messages'"
					@click="activeTab = 'messages'"
				) Messages
				button.pb-2.text-center.text-base.font-medium.leading-normal.cursor-pointer.border-b-4.transition-colors.duration-200(
					type="button"
					role="tab"
					:class="activeTab === 'customize' ? 'text-blue-700 border-blue-700' : 'text-slate-500 border-slate-50 hover:text-blue-700 hover:border-blue-700'"
					:aria-selected="activeTab === 'customize'"
					@click="activeTab = 'customize'"
				) Customize
				button.pb-2.text-center.text-base.font-medium.leading-normal.cursor-pointer.border-b-4.transition-colors.duration-200(
					type="button"
					role="tab"
					:class="activeTab === 'memory' ? 'text-blue-700 border-blue-700' : 'text-slate-500 border-slate-50 hover:text-blue-700 hover:border-blue-700'"
					:aria-selected="activeTab === 'memory'"
					@click="activeTab = 'memory'"
				) Memory
				button.pb-2.text-center.text-base.font-medium.leading-normal.cursor-pointer.border-b-4.transition-colors.duration-200(
					type="button"
					role="tab"
					:class="activeTab === 'scheduled' ? 'text-blue-700 border-blue-700' : 'text-slate-500 border-slate-50 hover:text-blue-700 hover:border-blue-700'"
					:aria-selected="activeTab === 'scheduled'"
					@click="activeTab = 'scheduled'"
				) Scheduled Tasks
				button.pb-2.text-center.text-base.font-medium.leading-normal.cursor-pointer.border-b-4.transition-colors.duration-200(
					type="button"
					role="tab"
					:class="activeTab === 'usage' ? 'text-blue-700 border-blue-700' : 'text-slate-500 border-slate-50 hover:text-blue-700 hover:border-blue-700'"
					:aria-selected="activeTab === 'usage'"
					@click="activeTab = 'usage'"
				) Usage

	.flex-auto.ml-72.flex.items-center.justify-center.p-6(
		v-if="!loadingAgents && !agents.length"
	)
		.text-center
			.text-3xl.font-semibold.text-gray-800 No agents yet
			.text-sm.text-gray-500.mt-2 Create your first agent to start a conversation.
			TgButton.mt-5(type="primary" @click="openCreateModal")
				span New Agent

	.flex-auto.ml-72.min-h-0.overflow-hidden.flex.flex-col(
		v-else-if="agent"
	)
		//- Messages tab — thread sidebar + conversation pane. Kept mounted
		//- across tab switches to preserve input state and so that hiding
		//- doesn't remount / re-run focus logic.
		.flex-auto.min-h-0.flex.bg-slate-50(
			:class="{ hidden: activeTab !== 'messages' }"
		)
			//- Conversation pane
			.flex-auto.min-h-0.flex.flex-col
				AgentSetupBanner(:agent="agent")
				.messages-scroll.flex-auto.min-h-0.overflow-y-auto.p-4.flex.flex-col.gap-y-3(
					ref="messagesScroll"
				)
					//- Older turns load as this nears the top of the scroll area (see
					//- _observeHistorySentinel). Fixed height so swapping the label
					//- doesn't move the transcript while the scroll offset is restored.
					.history-sentinel.h-6.shrink-0.flex.items-center.justify-center.text-xs.text-gray-400(
						ref="historySentinel"
						v-show="messages.length && hasOlderMessages"
					)
						| {{ loadingOlderMessages ? "Loading earlier messages…" : "" }}
					.flex-auto.flex.items-center.justify-center(
						v-if="!messages.length"
					)
						.w-full.max-w-3xl.px-4(class="-translate-y-8")
							.text-4xl.font-semibold.text-center.text-gray-800.mb-10
								| Hi {{ userFirstName }}!
							AttachmentTextarea(
								v-model="input"

								:disabled="agent.status !== STATUS.RUNNING || submitting || isRunning"
								:placeholder="agent.status === STATUS.STARTING ? 'The agent is being set up…' : agent.status !== STATUS.RUNNING ? 'Start the agent to send messages.' : isRunning ? 'Finishing the current response…' : 'How can I help you today?'"
								:credits-label="creditsSpentTodayLabel"
								:can-display-stop-button="isRunning"

								@submit="handleSubmit"
								@attachment-count-change="attachmentCount = $event"
								@stop="handleStop"

								ref="inputBox"
							)
							.flex.flex-col.gap-y-3.mt-4
								button.suggested-prompt-card.w-full.rounded-xl.border.border-gray-300.bg-white.px-4.py-3.text-left.text-sm.text-gray-700.shadow-sm.transition-all.duration-200(
									v-for="prompt in suggestedPrompts"
									:key="prompt"
									type="button"
									:disabled="agent.status !== STATUS.RUNNING || submitting"
									@click="applySuggestedPrompt(prompt)"
									class="hover:border-blue-300 hover:bg-blue-50 hover:shadow disabled:cursor-not-allowed disabled:opacity-50"
								)
									| {{ prompt }}
					template(
						v-for="m in conversationItems"
						:key="m.id"
					)
						//- User bubble. A cancelled turn keeps a compact outcome; ordinary
						//- running state is represented by the single activity row below.
						//- Delegation prompts (a specialist's task, or a result posted to
						//- the lead) render as cards instead of user bubbles.
						DelegationPromptCard.w-full.max-w-3xl.mx-auto(
							v-if="delegationSource(m)"
							:message="m"
						)
						.flex.flex-col.items-end.w-full.max-w-3xl.mx-auto(
							v-else-if="m.kind === 'user_prompt' || (!m.kind && m.role === 'user')"
						)
							.max-w-3xl.rounded-lg.px-3.py-2.bg-blue-500.text-white.whitespace-pre-wrap.text-sm
								| {{ m?.content }}
								.text-xs.opacity-75.mt-1(
									v-if="m.status === 'cancelled'"
								) Stopped
							time.message-time.text-gray-400.mt-1.px-1(
								v-if="m.created_at"
								class="text-[11px]"
								:datetime="m.created_at"
								:title="messageTimeTitle(m.created_at)"
							) {{ messageTimeLabel(m.created_at) }}
						//- assistant_text bubble — file paths in the body become
						//- inline download links. With streaming, multiple of these
						//- can arrive for a single user_prompt (one per claude turn).
						.flex.flex-col.items-start.w-full.max-w-3xl.mx-auto(
							v-else-if="m.kind === 'assistant_text' || (!m.kind && m.role === 'assistant')"
						)
							.max-w-3xl.rounded-lg.px-3.py-2.bg-gray-100.text-gray-800.whitespace-pre-wrap.text-sm
								template(
									v-for="(seg, i) in splitContentByPaths(m.content)"
									:key="i"
								)
									a.text-blue-600.underline.inline-flex.items-center.gap-x-1(
										v-if="seg.type === 'path'"
										class="hover:text-blue-800"
										:href="downloadHref(seg.resolved)"
										:download="basename(seg.resolved)"
									)
										ArrowDownTrayIcon.w-3.h-3.flex-none
										| {{ seg.value }}
									a.text-blue-600.underline.break-all(
										v-else-if="seg.type === 'url'"
										class="hover:text-blue-800"
										:href="seg.href"
										target="_blank"
										rel="noopener noreferrer"
									) {{ seg.value }}
									template(v-else)
										| {{ seg.value }}
							time.message-time.text-gray-400.mt-1.px-1(
								v-if="m.created_at"
								class="text-[11px]"
								:datetime="m.created_at"
								:title="messageTimeTitle(m.created_at)"
							) {{ messageTimeLabel(m.created_at) }}
						//- Internal step/tool/result rows collapse into one turn-level
						//- activity item. A real activity event reveals it immediately;
						//- otherwise a short delay provides a generic fallback. Once
						//- complete, tool rows sit behind a quiet, sanitized disclosure.
						template(v-else-if="m.kind === 'turn_activity'")
							.flex.justify-start.w-full.max-w-3xl.mx-auto(
								v-if="m._turn.isRunning && (m._turn.hasLiveActivity || activityVisibleTurnId === m._turn.id)"
							)
								.flex.items-center.gap-x-2.text-xs.text-gray-500.italic.px-2.py-1(
									role="status"
									aria-live="polite"
									aria-atomic="true"
								)
									CpuChipIcon.w-3.h-3.flex-none.animate-pulse(class="motion-reduce:animate-none")
									span {{ liveActivityLabel(m._turn) }}
							.w-full.max-w-3xl.mx-auto.px-2(
								v-else-if="!m._turn.isRunning && m._turn.activityRows.length"
							)
								button.text-xs.text-gray-400.flex.items-center.gap-x-1.rounded(
									type="button"
									class="hover:text-gray-600 focus:outline-none focus:ring-2 focus:ring-blue-500 focus:ring-offset-2"
									:aria-expanded="isActivityExpanded(m._turn.id)"
									:aria-controls="`turn-activity-details-${m._turn.id}`"
									@click="toggleActivity(m._turn.id)"
								)
									span {{ activityDisclosureLabel(m._turn) }}
								ul.mt-2.ml-1.flex.flex-col.gap-y-1.text-xs.text-gray-500(
									v-if="isActivityExpanded(m._turn.id)"
									:id="`turn-activity-details-${m._turn.id}`"
								)
									li.flex.items-center.gap-x-2(
										v-for="action in m._turn.activityRows"
										:key="action.id"
									)
										span.text-green-600(aria-hidden="true") ✓
										span {{ completedActivityLabel(action) }}
						//- file_upload chip — a file the user dragged into the chat box.
						//- Payload is {file_name,file_size,path,is_missing} (see
						//- model.FileUploadPayload). is_missing means the upload
						//- failed server-side, so there's no path to download from.
						.flex.flex-col.items-end.w-full.max-w-3xl.mx-auto(
							v-else-if="m.kind === 'file_upload'"
						)
							//- Normal chip: filename + size + download icon.
							.max-w-3xl.rounded-md.px-2.text-xs.flex.items-center.gap-x-2.bg-gray-100.border.border-gray-200.text-gray-700(
								v-if="!toolPayload(m).is_missing"
								class="py-1.5"
							)
								DocumentIcon.w-4.h-4.flex-none
								span.truncate(class="max-w-[14rem]" :title="toolPayload(m).file_name") {{ toolPayload(m).file_name }}
								span.text-gray-400
									| ({{ formatSize(toolPayload(m).file_size) }})
								a.text-blue-600.underline.inline-flex.items-center.gap-x-1.flex-none(
									class="hover:text-blue-800"
									:href="downloadHref(toolPayload(m).path)"
									:download="basename(toolPayload(m).path)"
									@click="checkFileStillThere(m)"
								)
									LoadingSpinner.w-3.h-3.flex-none(
										v-if="m._checkingDownload"
										thickness="thin"
										base-color="transparent"
										top-color="#2563eb"
									)
									ArrowDownTrayIcon.w-3.h-3.flex-none(v-else)
							//- Missing: just a warning icon + tiny caption underneath,
							//- instead of the chip layout above — there's nothing to
							//- click, so it shouldn't look like an actionable control.
							.flex.flex-col.items-center(
								v-else
								class="gap-y-0.5"
								:title="toolPayload(m).file_name"
							)
								ExclamationTriangleIcon.w-5.h-5.text-red-500.flex-none
								span.text-red-500(class="text-[10px]") File missing
							time.message-time.text-gray-400.mt-1.px-1(
								v-if="m.created_at"
								class="text-[11px]"
								:datetime="m.created_at"
								:title="messageTimeTitle(m.created_at)"
							) {{ messageTimeLabel(m.created_at) }}
						//- error bubble
						.flex.flex-col.items-center.w-full.max-w-3xl.mx-auto(
							v-else-if="m.kind === 'error' || (!m.kind && m.role === 'error')"
						)
							.max-w-3xl.rounded-lg.px-3.py-2.bg-red-50.border.border-red-200.text-red-700.text-sm
								span.font-medium Error:&nbsp;
								span.whitespace-pre-wrap {{ m.content }}
							time.message-time.text-gray-400.mt-1.px-1(
								v-if="m.created_at"
								class="text-[11px]"
								:datetime="m.created_at"
								:title="messageTimeTitle(m.created_at)"
							) {{ messageTimeLabel(m.created_at) }}
						//- Application-owned scheduled-run outcome. This is separate from
						//- assistant prose because it is guaranteed by the scheduler, not
						//- generated by the model.
						.flex.flex-col.items-start.w-full.max-w-3xl.mx-auto(
							v-else-if="m.kind === 'scheduled_task_outcome'"
						)
							.scheduled-task-outcome.inline-flex.items-center.gap-x-2.rounded-full.border.px-3.text-xs.font-medium(
								class="py-1.5"
								role="status"
								aria-live="polite"
								:class="outcomeClass(m)"
							)
								span(aria-hidden="true") {{ toolPayload(m).status === "completed" ? "✓" : (toolPayload(m).status === "failed" ? "!" : "–") }}
								span {{ m.content }}
							time.message-time.text-gray-400.mt-1.px-1(
								v-if="m.created_at"
								class="text-[11px]"
								:datetime="m.created_at"
								:title="messageTimeTitle(m.created_at)"
							) {{ messageTimeLabel(m.created_at) }}

				//- Once a conversation has messages, keep the same composer pinned
				//- below the scroll area rather than centered in the empty state.
				.flex-none.px-4.pb-4.pt-2.w-full(
					v-if="messages.length"
				)
					.w-full.max-w-3xl.mx-auto
						AttachmentTextarea(
							v-model="input"
							:disabled="agent.status !== STATUS.RUNNING || submitting || isRunning"
							:placeholder="agent.status === STATUS.STARTING ? 'The agent is being set up…' : agent.status !== STATUS.RUNNING ? 'Start the agent to send messages.' : isRunning ? 'Finishing the current response…' : 'How can Tiga help you?'"
							:credits-label="creditsSpentTodayLabel"
							:can-display-stop-button="isRunning"

							@submit="handleSubmit"
							@attachment-count-change="attachmentCount = $event"
							@stop="handleStop"

							ref="inputBox"
						)

		//- Customize tab — Skills (plugins) + MCP. Kept mounted alongside the
		//- Messages pane; hidden rather than unmounted so toggle state and the
		//- loaded skill list survive tab switches.
		#CustomizeTab.flex-auto.min-h-0.overflow-y-auto.bg-slate-50.p-6.flex.flex-col.items-center.gap-y-6(
			:class="{ hidden: activeTab !== 'customize' }"
		)
			//- Agent details
			.agent-tab-card.w-full.max-w-5xl.bg-white.rounded-2xl.border.border-gray-200.shadow-sm.p-6
				.font-semibold.text-gray-800.mb-1
					| Agent Details
				.text-sm.text-gray-500.mb-3
					| Update how this agent is identified throughout Tiga.
				.max-w-xl
					label.block.text-xs.font-medium.text-gray-500.mb-1(for="agent-name") Name
					input.w-full.rounded-md.border.border-gray-300.px-3.text-sm(
						id="agent-name"
						name="agent-name"
						type="text"
						v-model="agentName"
						class="py-1.5 focus:border-blue-500 focus:ring-blue-500"
					)

			//- Skills section
			.agent-tab-card.w-full.max-w-5xl.bg-white.rounded-2xl.border.border-gray-200.shadow-sm.p-6
				.flex.items-start.justify-between.gap-x-4.mb-3
					div
						.text-base.font-semibold.text-gray-800 Skills
						.text-sm.text-gray-500 Enable plugins to add their skills to this agent.
					TgButton(
						type="primaryOutline"
						:disabled="agent.status !== STATUS.RUNNING || uploadingSkill"
						@click="triggerSkillUpload"
					)
						span {{ uploadingSkill ? 'Uploading…' : 'Upload A Skill' }}
					input.hidden(
						ref="skillUpload"
						type="file"
						accept=".zip,.skill,.md,.txt"
						@change="handleSkillUpload"
					)
				.text-xs.text-amber-600.mb-2(
					v-if="agent.status !== STATUS.RUNNING"
				) Start the agent to enable, disable, or upload skills.
				.flex.flex-col.rounded-xl.border.divide-y.divide-gray-100.overflow-hidden
					.text-center.text-gray-400.text-sm.py-6(
						v-if="!skills.length"
					) No skills available.
					.flex.items-center.gap-x-4.px-4.py-3.transition-colors.duration-200(
						v-for="skill in skills"
						:key="skill.slug"
						:class="skill.is_enabled ? 'bg-white' : 'opacity-60'"
					)
						.flex-auto.min-w-0
							.flex.items-center.gap-x-2
								.text-sm.font-medium.text-gray-800.truncate {{ skill.name }}
								.text-xs.px-2.rounded-full.bg-gray-100.text-gray-500.flex-none(
									class="py-0.5"
								) {{ skill.is_system ? skill.publisher : 'You' }}
							.text-xs.text-gray-500.truncate {{ skill.description }}
						ArrowPathIcon.w-5.h-5.flex-none.text-blue-500.animate-spin(
							v-if="togglingSlug === skill.slug"
						)
						TigaLabsToggle.flex-none(
							v-else
							:model-value="skill.is_enabled"
							:is-enabled="agent.status === STATUS.RUNNING && !togglingSlug"
							@toggle-changed="handleToggleSkill(skill, $event)"
						)

			//- Working group — read-only here; agent admins manage groups on
			//- /agents/groups-admin.
			#WorkingGroupCard.agent-tab-card.w-full.max-w-5xl.bg-white.rounded-2xl.border.border-gray-200.shadow-sm.p-6
				.flex.items-center.justify-between
					.text-base.font-semibold.text-gray-800 Working Group
					RouterLink.text-sm.font-medium.text-blue-600(
						v-if="isAgentAdmin"
						to="/agents/groups-admin"
						class="hover:underline"
					) Manage groups
				.text-sm.text-gray-500.mt-1(v-if="!workingGroup")
					| Not in a working group.
				.flex.items-center.gap-x-2.mt-2.text-sm.text-gray-800(v-else)
					span.font-medium {{ workingGroup.name }}
					span.text-gray-300 &middot;
					span {{ workingGroup.member_role === "lead" ? "Lead" : "Specialist" }}
					span.text-gray-300 &middot;
					span(:class="workingGroup.is_active ? 'text-green-700' : 'text-gray-500'")
						| {{ workingGroup.is_active ? "Active" : "Off" }}
					template(v-if="agent.role_name")
						span.text-gray-300 &middot;
						span {{ agent.role_name }}
					RouterLink.text-sm.font-medium.text-blue-600.ml-auto(
						:to="`/agents/groups/${workingGroup.id}/board`"
						class="hover:underline"
					) Open board

			//- Sub-agents — specialists the primary agent delegates to. These are
			//- configuration rather than installed files, so unlike skills they
			//- need no running sandbox: the choice applies on the next message.
			#SubagentsCard.agent-tab-card.w-full.max-w-5xl.bg-white.rounded-2xl.border.border-gray-200.shadow-sm.p-6
				.text-base.font-semibold.text-gray-800 Sub-Agents
				.text-sm.text-gray-500.mb-3 Specialists this agent can delegate to. Changes apply on its next message.
				.flex.flex-col.rounded-xl.border.divide-y.divide-gray-100.overflow-hidden
					.text-center.text-gray-400.text-sm.py-6(
						v-if="!subagents.length"
					) No sub-agents available.
					.flex.items-center.gap-x-4.px-4.py-3.transition-colors.duration-200(
						v-for="subagent in subagents"
						:key="subagent.name"
						:class="subagent.is_enabled ? 'bg-white' : 'opacity-60'"
					)
						.flex-auto.min-w-0
							.text-sm.font-medium.text-gray-800.truncate {{ subagent.label }}
							.text-xs.text-gray-500.truncate {{ subagent.description }}
						ArrowPathIcon.w-5.h-5.flex-none.text-blue-500.animate-spin(
							v-if="togglingSubagent === subagent.name"
						)
						TigaLabsToggle.flex-none(
							v-else
							:model-value="subagent.is_enabled"
							:is-enabled="!togglingSubagent"
							@toggle-changed="handleToggleSubagent(subagent, $event)"
						)
			//- Secrets — credentials the agent uses, such as API keys. Values are
			//- write-only: the API returns names and a last-4 hint, never a value.
			//- A save writes /home/workspace/.env in the sandbox at once, so editing
			//- needs a running agent, like Skills.
			#SecretsCard.agent-tab-card.w-full.max-w-5xl.bg-white.rounded-2xl.border.border-gray-200.shadow-sm.p-6
				.text-base.font-semibold.text-gray-800 Secrets
				.text-sm.text-gray-500.mb-3
					| API keys and credentials this agent can use, as environment variables and in
					code.mx-1.text-xs /home/workspace/.env
					| . Values are encrypted and can't be viewed after saving.
				.text-xs.text-amber-600.mb-2(
					v-if="agent.status !== STATUS.RUNNING"
				) Start the agent to add, replace, or delete secrets.
				.flex.flex-col.rounded-xl.border.divide-y.divide-gray-100.overflow-hidden.mb-4
					.text-center.text-gray-400.text-sm.py-6(
						v-if="!secrets.length"
					) No secrets yet.
					.flex.items-center.gap-x-4.px-4.py-3(
						v-for="secret in secrets"
						:key="secret.name"
					)
						.flex-auto.min-w-0
							.flex.items-center.gap-x-2
								.text-sm.font-mono.font-medium.text-gray-800.truncate {{ secret.name }}
								.text-xs.font-mono.text-gray-400.flex-none(v-if="secret.last4") ••••{{ secret.last4 }}
							.text-xs.text-gray-500.truncate(v-if="secret.description") {{ secret.description }}
						.text-xs.text-gray-400.flex-none(
							v-if="secret.updated_at"
							:title="secretUpdatedTitle(secret)"
						) Updated {{ secretUpdatedLabel(secret) }}
						ArrowPathIcon.w-5.h-5.flex-none.text-blue-500.animate-spin(
							v-if="deletingSecret === secret.name"
						)
						template(v-else)
							TgButton(
								type="primaryOutline"
								:disabled="!canEditSecrets"
								@click="startReplaceSecret(secret)"
							)
								span Replace
							TgButton(
								type="dangerOutline"
								:disabled="!canEditSecrets"
								@click="handleDeleteSecret(secret)"
							)
								span Delete
				//- Not a <form>: TgButton renders a plain <button>, which would submit
				//- the form on Cancel too. Enter in a field saves instead.
				.flex.flex-col.gap-y-3(@keydown.enter.prevent="handleSaveSecret")
					.text-sm.font-medium.text-gray-800 {{ secretFormIsReplace ? `Replace ${secretForm.name}` : "Add Secret" }}
					.grid.gap-3(class="sm:grid-cols-2")
						div
							label.block.text-xs.font-medium.text-gray-500.mb-1(for="secret-name") Name
							input.w-full.rounded-md.border.border-gray-300.px-3.text-sm.font-mono(
								id="secret-name"
								name="secret-name"
								type="text"
								placeholder="GITHUB_TOKEN"
								maxlength="64"
								autocomplete="off"
								spellcheck="false"
								:value="secretForm.name"
								:readonly="secretFormIsReplace"
								:disabled="!canEditSecrets"
								class="py-1.5 focus:border-blue-500 focus:ring-blue-500"
								@input="handleSecretNameInput"
							)
						div
							label.block.text-xs.font-medium.text-gray-500.mb-1(for="secret-value") Value
							input.w-full.rounded-md.border.border-gray-300.px-3.text-sm.font-mono(
								id="secret-value"
								name="secret-value"
								type="password"
								autocomplete="new-password"
								spellcheck="false"
								:placeholder="secretFormIsReplace ? 'Leave blank to keep the current value' : ''"
								v-model="secretForm.value"
								:disabled="!canEditSecrets"
								class="py-1.5 focus:border-blue-500 focus:ring-blue-500"
							)
					div
						label.block.text-xs.font-medium.text-gray-500.mb-1(for="secret-description") Description (optional)
						input.w-full.rounded-md.border.border-gray-300.px-3.text-sm(
							id="secret-description"
							name="secret-description"
							type="text"
							maxlength="200"
							placeholder="What this key is for, e.g. GitHub fine-grained token (read-only)"
							v-model="secretForm.description"
							:disabled="!canEditSecrets"
							class="py-1.5 focus:border-blue-500 focus:ring-blue-500"
						)
					.flex.items-center.gap-x-2
						TgButton(
							type="primary"
							:disabled="!canSubmitSecret"
							@click="handleSaveSecret"
						)
							span {{ savingSecret ? "Saving…" : (secretFormIsReplace ? "Save" : "Add Secret") }}
						TgButton(
							v-if="secretFormIsReplace"
							type="secondary"
							:disabled="savingSecret"
							@click="resetSecretForm"
						)
							span Cancel
			//- //- MCP section
			//- div
			//- 	.text-base.font-semibold.text-gray-800.mb-1 MCP
			//- 	.text-sm.text-gray-500.mb-3 Connect Model Context Protocol servers to extend your agent.
			//- 	.rounded-xl.border.border-dashed.border-gray-300.p-8.text-center.text-gray-400.text-sm Coming soon
		//- Memory tab — mounted lazily on first visit (the memories GET syncs
		//- the sandbox disk, so it shouldn't fire on page load), then kept
		//- mounted (hidden) so unsaved edits survive tab switches.
		#MemoryTab.flex-auto.min-h-0.flex.bg-slate-50.p-6(
			:class="{ hidden: activeTab !== 'memory' }"
		)
			.agent-tab-card.w-full.max-w-7xl.mx-auto.min-h-0.flex.bg-white.rounded-2xl.border.border-gray-200.shadow-sm.overflow-hidden
				AgentMemoryTab(
					v-if="memoryTabOpened"
					:agent-id="agent.id"
				)
		#ScheduledTab.flex-auto.min-h-0.overflow-y-auto.bg-slate-50.p-6(
			:class="{ hidden: activeTab !== 'scheduled' }"
		)
			.agent-tab-card.w-full.max-w-7xl.mx-auto.bg-white.rounded-2xl.border.border-gray-200.shadow-sm.p-6
				ScheduledTasksPanel(
					v-if="activeTab === 'scheduled'"
					:agent="agent"
					@select-thread="handleScheduledTaskThread"
					@refresh-threads="_fetchThreads"
				)
		#UsageTab.flex-auto.min-h-0.overflow-y-auto.bg-slate-50.p-6(
			:class="{ hidden: activeTab !== 'usage' }"
		)
			.agent-tab-card.w-full.max-w-6xl.mx-auto.bg-white.rounded-2xl.border.border-gray-200.shadow-sm.p-6.flex.flex-col.gap-y-8
				UsageMetrics(
					v-if="activeTab === 'usage'"
					:agent-id="agent.id"
				)
	AgentShellSheet(
		v-if="agent"
		:agent-id="agent.id"
		:open="shellSheetOpen"
		@close="shellSheetOpen = false"
	)
</template>

<script>
import { inject, nextTick } from "vue"
import {
	ArrowDownTrayIcon,
	CpuChipIcon,

	DocumentIcon,
	ExclamationTriangleIcon,
	ArrowPathIcon

} from "@heroicons/vue/24/outline"
import AttachmentTextarea from "./AttachmentTextarea.vue"
import AgentShellSheet from "./AgentShellSheet.vue"
import AgentThreadSidebar from "./AgentThreadSidebar.vue"
import EditAgentModal from "./EditAgentModal.vue"
import { formatSize } from "./fileSize.js"
import NewAgentModal from "./NewAgentModal.vue"
import AgentSetupBanner from "./AgentSetupBanner.vue"
import TigaLabsToggle from "../components/TigaLabsToggle.vue"
import UsageMetrics from "./UsageMetrics.vue"
import AgentMemoryTab from "./AgentMemoryTab.vue"
import DelegationPromptCard from "./DelegationPromptCard.vue"
import { delegationSource } from "./delegation.js"
import ScheduledTasksPanel from "./ScheduledTasksPanel.vue"

export const AGENT_NAME_SAVE_DEBOUNCE_MS = 600
export const CREDIT_LIMITS_SAVE_DEBOUNCE_MS = 600
export const ACTIVITY_DELAY_MS = 700
export const PROMPT_TYPE_INTERVAL_MS = 40
export const AGENT_TABS = ["messages", "customize", "memory", "scheduled", "usage"]
export const SUGGESTED_PROMPTS = [
	"Schedule a weekly summary of release notes for the tools we use, every Monday at 9am, and flag anything that needs action",
	"Research the three most popular open-source vector databases and compare them in a table",
	"Read this CSV, clean up the duplicate rows, and give me back a summary of what you changed"
]

export function normalizeAgentTab (tab) {
	return AGENT_TABS.includes(tab) ? tab : "messages"
}

const INTERNAL_ACTIVITY_KINDS = new Set(["step_start", "tool_use", "result"])
const RUNNING_MESSAGE_STATUSES = new Set(["pending", "running"])

// These labels deliberately ignore tool input, content, and title. Those
// fields can contain commands, paths, URLs, and credentials; the conversation
// UI only needs a safe, high-level account of the work being performed.
const TOOL_ACTIVITY_LABELS = {
	memory: { running: "Checking memory…", completed: "Checked memory" },
	skill: { running: "Loading a capability…", completed: "Loaded a capability" },
	read: { running: "Reading context…", completed: "Read context" },
	glob: { running: "Searching files…", completed: "Searched files" },
	webfetch: { running: "Fetching information…", completed: "Fetched information" },
	bash: { running: "Working…", completed: "Ran an operation" }
}
const DEFAULT_ACTIVITY_LABEL = { running: "Working…", completed: "Completed an operation" }

function messagePayload (message) {
	try {
		return typeof message?.payload === "string"
			? (JSON.parse(message.payload) || {})
			: (message?.payload || {})
	} catch (e) {
		return {}
	}
}

export function scheduledTaskOutcomeClass (message) {
	switch (messagePayload(message).status) {
		case "completed": return "border-green-200 bg-green-50 text-green-700"
		case "needs_input": return "border-amber-200 bg-amber-50 text-amber-700"
		case "failed": return "border-red-200 bg-red-50 text-red-700"
		case "skipped": return "border-amber-200 bg-amber-50 text-amber-700"
		default: return "border-gray-200 bg-gray-50 text-gray-600"
	}
}

function isUserPrompt (message) {
	return message?.kind === "user_prompt" || (!message?.kind && message?.role === "user")
}

function isSubagentAssistantText (message) {
	const isAssistantText = message?.kind === "assistant_text" ||
		(!message?.kind && message?.role === "assistant")
	return isAssistantText && messagePayload(message).subagent === true
}

// groupMessagesIntoTurns projects the append-only event log into user turns.
// All source rows remain untouched in messages/messagesById for polling and
// SSE reconciliation. Orphaned/legacy rows stay in chronological order as
// standalone groups, while current rows are attached by parent_user_message_id.
export function groupMessagesIntoTurns (messages = []) {
	const promptTurns = new Map()
	for (const message of messages) {
		if (!isUserPrompt(message)) { continue }
		promptTurns.set(message.id, {
			id: message.id,
			prompt: message,
			rows: [message],
			activityRows: [],
			hasLiveActivity: false,
			isRunning: RUNNING_MESSAGE_STATUSES.has(message.status)
		})
	}

	for (const message of messages) {
		if (isUserPrompt(message)) { continue }
		const turn = promptTurns.get(message.parent_user_message_id)
		if (turn) { turn.rows.push(message) }
	}

	const turns = []
	for (const message of messages) {
		if (isUserPrompt(message)) {
			const turn = promptTurns.get(message.id)
			turn.activityRows = turn.rows.filter(row => row.kind === "tool_use")
			turn.hasLiveActivity = turn.rows.some(row => row.kind === "step_start" || row.kind === "tool_use")
			turns.push(turn)
			continue
		}
		if (promptTurns.has(message.parent_user_message_id)) { continue }
		turns.push({
			id: `standalone-${message.id}`,
			prompt: null,
			rows: [message],
			activityRows: [],
			hasLiveActivity: false,
			isRunning: false
		})
	}
	return turns
}

// buildConversationItems removes internal events and delegated-agent prose from
// the flat transcript, then inserts one synthetic activity item per applicable
// turn. Delegated tool rows remain in the turn, so they can drive the live
// status and completed activity disclosure. The synthetic item keeps a stable
// id as the underlying SSE rows arrive, so Vue updates it in place.
//
// liveText maps a running turn's id to assistant text that is still streaming
// (see _ingestDelta). It renders as an ordinary assistant bubble at the end of
// the turn until the stored row arrives and replaces it.
export function buildConversationItems (messages = [], liveText = {}) {
	const items = []
	for (const turn of groupMessagesIntoTurns(messages)) {
		const outcomeRows = []
		for (const row of turn.rows) {
			if (row.kind === "scheduled_task_outcome") {
				outcomeRows.push(row)
			} else if (!INTERNAL_ACTIVITY_KINDS.has(row.kind) && !isSubagentAssistantText(row)) {
				items.push(row)
			}
		}
		if (turn.prompt && turn.isRunning && liveText[turn.id]) {
			items.push({
				id: `live-text-${turn.id}`,
				kind: "assistant_text",
				content: liveText[turn.id],
				_live: true
			})
		}
		if (turn.prompt && (turn.isRunning || turn.activityRows.length)) {
			items.push({
				id: `turn-activity-${turn.id}`,
				kind: "turn_activity",
				_turn: turn
			})
		}
		// The guaranteed terminal event belongs after the collapsed activity
		// disclosure, even though that disclosure is a synthetic UI row.
		items.push(...outcomeRows)
	}
	return items
}

// applyLiveDelta folds one streamed text delta (an SSE "delta" event) into the
// live text of its turn. state is { text, seq } for that turn, or undefined.
// Deltas of a run are numbered from 1; a gap with no text yet means this
// client joined mid-answer, so the text starts with an ellipsis instead of
// pretending to be the beginning.
export function applyLiveDelta (state, delta) {
	let text = state?.text || ""
	if (!text && delta.seq !== (state?.seq || 0) + 1) { text = "…" }
	return { text: text + (delta.text || ""), seq: delta.seq }
}

export function activityLabelForTurn (turn) {
	for (let i = turn?.rows?.length - 1; i >= 0; i--) {
		const row = turn.rows[i]
		if (row.kind === "tool_use") {
			const tool = String(messagePayload(row).tool || "").toLowerCase()
			return (TOOL_ACTIVITY_LABELS[tool] || DEFAULT_ACTIVITY_LABEL).running
		}
	}
	return DEFAULT_ACTIVITY_LABEL.running
}

export function completedActivityLabel (message) {
	const tool = String(messagePayload(message).tool || "").toLowerCase()
	return (TOOL_ACTIVITY_LABELS[tool] || DEFAULT_ACTIVITY_LABEL).completed
}

// messageTimeLabel shows when a row entered the transcript: "3:42 PM" for
// today, "Oct 1, 3:42 PM" for anything older.
export function messageTimeLabel (createdAt, now = new Date()) {
	if (!createdAt) { return "" }
	const date = new Date(createdAt)
	if (Number.isNaN(date.getTime())) { return "" }
	const sameDay = date.toDateString() === now.toDateString()
	return new Intl.DateTimeFormat(undefined, sameDay
		? { hour: "numeric", minute: "2-digit" }
		: { month: "short", day: "numeric", hour: "numeric", minute: "2-digit" }
	).format(date)
}

export function messageTimeTitle (createdAt) {
	if (!createdAt) { return "" }
	const date = new Date(createdAt)
	return Number.isNaN(date.getTime()) ? "" : date.toLocaleString()
}

import {
	STATUS,
	statusLabel,
	badgeClass,
	isTransitioning,
	POLL_INTERVAL_MS,
	MESSAGE_POLL_INTERVAL_MS
} from "./models.js"

const { $confirm } = window

// Tick-up duration for the "Agent's Credits Use Today" counter — must stay
// comfortably under MESSAGE_POLL_INTERVAL_MS (3000ms) so an animation always
// resolves before the next poll could start a new one.
const CREDITS_TICK_DURATION_MS = 900

// formatCompactCredits renders counts >= 1000 as "1k"/"1.05k"/"15.43k" —
// rounded to the nearest ten, expressed in thousands to hundredths precision,
// with trailing zero decimals dropped (parseFloat undoes toFixed's padding).
// Returns null for smaller counts so the caller falls back to $formatNumber.
export function formatCompactCredits (n) {
	if (n < 1000) { return null }
	const thousands = Math.round(n / 10) / 100
	return `${parseFloat(thousands.toFixed(2))}k`
}

// The sandbox always runs with HOME=/root and CWD=/home/workspace, so
// resolving `~`/`./`/`../`/bare-relative references is a deterministic string
// transformation — no per-agent lookup needed. Kept as exported constants so
// tests pin the assumption.
export const OPENHANDS_HOME = "/root"
export const OPENHANDS_CWD = "/home/workspace"

// DOWNLOADABLE_EXTS anchors the bare-relative alternation of FILE_PATH_RE.
// Longer overlapping extensions first so leftmost-first alternation picks the whole
// extension (html before htm, xlsx before xls, jpeg before jpg).
export const DOWNLOADABLE_EXTS = [
	"csv", "tsv", "txt", "md", "json", "pdf",
	"html", "htm", "xlsx", "xls", "docx", "doc",
	"zip", "png", "jpeg", "jpg", "gif", "svg",
	"mp4", "webm", "mov"
]

// FILE_PATH_RE detects file paths in agent message text. Five alternations:
//
//   1. backtick-delimited:  `…`        (allows spaces inside)
//   2. double-quoted:       "…"
//   3. single-quoted:       '…'
//   4. bare token:          /…, ~…, ~/…, ./…, ../…
//   5. bare relative:       uploads/report.csv  (allows spaces inside)
//
// Alternations 1–4 require the path body to begin with one of: `/`, `~`, `./`,
// `../`. Bare tokens additionally require a left boundary (start-of-string or
// after whitespace/open-bracket) to avoid matching mid-word substrings like
// the `/foo` in `users/foo`. Bare tokens stop at whitespace and common
// terminator punctuation so prose like `wrote /tmp/foo.csv.` excludes the
// trailing sentence period (stripped post-match).
//
// Alternation 5 handles the common case of the agent naming a file relative to
// its CWD — `uploads/NY Trimmed - founders.csv`. It has no leading anchor to
// key off, so instead of stopping at whitespace it stops at a known
// downloadable extension (DOWNLOADABLE_EXTS); that extension is what
// disambiguates where the filename ends, and it is the same trick the server
// uses in outboundFileRegex. It must come last so a leading `/`, `~`, or `./`
// is always claimed by the stricter alternations above.
//
// Alternation 5 requires at least one `/` — a bare `report.csv` with no
// directory is left as text, because unlike the server (which stats a list of
// candidate directories) the client has no way to guess where it lives.
//
// Known limitation: because the span before the extension may contain spaces,
// prose can be over-captured — `see uploads/foo and also bar.csv` matches the
// whole run. The interior class excludes quotes, brackets and sentence
// punctuation to bound this, but it cannot be eliminated; a wrong match
// degrades to a link that 404s, not to lost text.
//
// The regex uses lookbehind (`(?<=…)`) which is supported in all modern
// browsers (Chrome/Edge/Safari/Firefox) and in the V8 jsdom used by vitest.
// The `i` flag exists only for alternation 5's extension list — alternations
// 1–4 contain no letters, so it is inert for them.
// Exported for unit tests.
export const FILE_PATH_RE = new RegExp(
	"`((?:/|~(?=/|`)|\\.\\.?/)[^`]*)`" +
	"|" +
	"\"((?:/|~(?=/|\")|\\.\\.?/)[^\"]*)\"" +
	"|" +
	"'((?:/|~(?=/|')|\\.\\.?/)[^']*)'" +
	"|" +
	"(?<=^|[\\s(\\[{<>])(?:/|~(?:/|(?=$|[\\s)\\]}'\"`,;:!?]))|\\.\\.?/)[^\\s`'\"<>(),;:!?\\[\\]{}]*" +
	"|" +
	"(?<=^|[\\s(\\[{<>])[A-Za-z0-9_+=@-][A-Za-z0-9._+=@-]*" +
	"/[^\\n`'\"<>()\\[\\]{};:!?]*?" +
	"\\.(?:" + DOWNLOADABLE_EXTS.join("|") + ")" +
	"(?=$|[\\s)\\]}'\"`,;:!?.])",
	"gi"
)

// resolvePath turns a detected path (which may be relative, tilde-prefixed,
// or already absolute) into a canonical absolute path the backend will
// accept. The backend's strict "must be absolute, must be canonical"
// invariant is preserved by doing this conversion client-side.
export function resolvePath (raw) {
	if (raw == null) { return raw }
	let abs
	if (raw === "~") {
		abs = OPENHANDS_HOME
	} else if (raw.startsWith("~/")) {
		abs = OPENHANDS_HOME + raw.slice(1)
	} else if (raw.startsWith("./")) {
		abs = joinAbs(OPENHANDS_CWD, raw.slice(2))
	} else if (raw.startsWith("../")) {
		abs = joinAbs(OPENHANDS_CWD, raw)
	} else if (raw.startsWith("/")) {
		abs = raw
	} else {
		// Bare relative ref (alternation 5) — same rule the server applies in
		// resolveOutboundRef: join it onto the agent CWD.
		abs = joinAbs(OPENHANDS_CWD, raw)
	}
	return normalizePath(abs)
}

function joinAbs (base, rel) {
	if (base === "/") { return "/" + rel }
	return base + "/" + rel
}

function normalizePath (p) {
	if (!p.startsWith("/")) { return p }
	const parts = p.split("/")
	const out = []
	for (const part of parts) {
		if (part === "" || part === ".") { continue }
		if (part === "..") { out.pop(); continue }
		out.push(part)
	}
	return "/" + out.join("/")
}

// URL_RE finds absolute http(s) URLs in agent message text. It stops at
// whitespace and at the delimiters that usually wrap a URL in prose; trailing
// sentence punctuation is trimmed afterwards by trimUrlTail. Exported for
// unit tests.
export const URL_RE = /https?:\/\/[^\s<>"'`]+/g

// trimUrlTail drops sentence punctuation from the end of a URL match, and a
// closing bracket only when the URL did not open it — so "…/Foo_(bar)" keeps
// its parenthesis while "(https://…)" loses the wrapping one.
function trimUrlTail (url) {
	let end = url.length
	while (end > 0) {
		const ch = url[end - 1]
		if (".,;:!?".includes(ch)) { end--; continue }
		const open = { ")": "(", "]": "[", "}": "{" }[ch]
		if (open) {
			const head = url.slice(0, end)
			if (head.split(ch).length > head.split(open).length) { end--; continue }
		}
		break
	}
	return url.slice(0, end)
}

// splitContentByPaths walks the message body and splits it into an array of
// segments — text, url, or path — so the assistant bubble can render URLs as
// links and paths as download anchors while keeping surrounding prose verbatim.
//
// URLs are extracted first so FILE_PATH_RE never sees one; each run of text
// between URLs then goes through splitTextByPaths.
//
// URL segments: { type: "url", value, href } — value is the trimmed match.
// Path segments include three fields:
//   - type:     "path"
//   - value:    the literal matched text, including any backticks/quotes
//               (so the rendered bubble preserves the agent's formatting)
//   - resolved: the canonical absolute path used to construct the download
//               URL and the suggested basename
export function splitContentByPaths (content) {
	if (!content) { return [] }
	const out = []
	const re = new RegExp(URL_RE.source, URL_RE.flags)
	let lastIndex = 0
	let match
	while ((match = re.exec(content)) !== null) {
		const href = trimUrlTail(match[0])
		if (match.index > lastIndex) {
			out.push(...splitTextByPaths(content.slice(lastIndex, match.index)))
		}
		out.push({ type: "url", value: href, href })
		lastIndex = match.index + href.length
		re.lastIndex = lastIndex
	}
	if (lastIndex < content.length) {
		out.push(...splitTextByPaths(content.slice(lastIndex)))
	}
	return out
}

// splitTextByPaths splits a URL-free run of text into text and path segments.
function splitTextByPaths (content) {
	if (!content) { return [] }
	const out = []
	// Clone so this call owns its own lastIndex — FILE_PATH_RE is global and
	// the template re-invokes this on every render. Flags are carried over so
	// the extension list stays case-insensitive.
	const re = new RegExp(FILE_PATH_RE.source, FILE_PATH_RE.flags)
	let lastIndex = 0
	let match
	while ((match = re.exec(content)) !== null) {
		// One of groups 1/2/3 is set for delimited matches; otherwise it's
		// a bare match and we strip a trailing sentence period.
		const inner = match[1] ?? match[2] ?? match[3]
		let raw, value, consumed
		if (inner != null) {
			raw = inner
			value = match[0]
			consumed = match[0].length
		} else {
			raw = match[0]
			if (raw.length > 1 && raw.endsWith(".")) {
				raw = raw.slice(0, -1)
			}
			value = raw
			consumed = raw.length
		}
		if (match.index > lastIndex) {
			out.push({ type: "text", value: content.slice(lastIndex, match.index) })
		}
		out.push({ type: "path", value, resolved: resolvePath(raw) })
		lastIndex = match.index + consumed
		// Keep the regex engine in sync when we shortened the match.
		if (consumed !== match[0].length) {
			re.lastIndex = lastIndex
		}
	}
	if (lastIndex < content.length) {
		out.push({ type: "text", value: content.slice(lastIndex) })
	}
	return out
}

export default {

	components: {
		AgentSetupBanner,
		DelegationPromptCard,
		AgentMemoryTab,
		AgentShellSheet,
		AgentThreadSidebar,
		TigaLabsToggle,
		UsageMetrics,
		ScheduledTasksPanel,

		// Solid Icon(s)
		ArrowDownTrayIcon,
		ArrowPathIcon,
		AttachmentTextarea,
		CpuChipIcon,
		DocumentIcon,
		ExclamationTriangleIcon,
	},
	setup () {
		const modalManager = inject("modalManager", null)
		return { modalManager }
	},

	data () {
		const isAgentAdmin = !!window.CurrentUser?.role?.permissions?.is_agent_admin
		const requestedTab = this.$route?.query?.tab
		const activeTab = normalizeAgentTab(requestedTab)
		return {
			agent: null,
			agents: [],
			// shellSheetOpen shows the bottom sheet for running a shell command
			// in the agent's container.
			shellSheetOpen: false,
			loadingAgent: false,
			loadingAgents: true,
			agentLoadToken: 0,
			agentsPoll: null,
			expandedAgentIds: {},
			threadsByAgentId: {},
			loadingThreadAgentIds: {},
			loadedThreadAgentIds: {},
			threadFetchPromises: {},
			isAgentAdmin,
			currentUserId: window.CurrentUser?.id || null,
			agentName: "",
			savingAgentName: false,
			agentNameSaveTimer: null,
			pendingAgentNameSave: false,
			STATUS,

			// Customize tab — credit limits form, seeded once from the agent on
			// initial load (see mounted) so background status polling doesn't
			// clobber in-progress edits.
			creditLimits: { daily_limit: 0, weekly_limit: 0, absolute_limit: 0 },
			savedCreditLimits: { daily_limit: 0, weekly_limit: 0, absolute_limit: 0 },
			savingCreditLimits: false,
			creditLimitsSaveTimer: null,
			pendingCreditLimitsSave: false,
			// Whether an agent admin has locked this agent's credit limits from
			// being changed by the agent's own owner (see isCreditLimitsLocked).
			lockedByAdmin: false,

			// Customize tab — plugin list + in-flight flags. skills is the merged
			// catalog from GET /skills; togglingSlug gates concurrent toggles.
			skills: [],
			togglingSlug: null,
			uploadingSkill: false,

			// Customize tab — sub-agent list from GET /subagents, merged
			// server-side from the registry defaults and this agent's choices.
			// togglingSubagent gates concurrent toggles.
			subagents: [],
			togglingSubagent: null,
			// Customize tab — secrets from GET /secrets (names + last-4 hint,
			// never values). secretForm.value is cleared right after each save.
			secrets: [],
			secretForm: { name: "", value: "", description: "" },
			secretFormIsReplace: false,
			savingSecret: false,
			deletingSecret: null,
			// Only GET /agents/:id fills working_group; PUT /agents/:id and the
			// agents list serialize it as null, so it lives apart from `agent`
			// (which those responses overwrite) and is set only from the GET.
			workingGroup: null,

			// threads — null selectedThreadId means "draft mode": no thread
			// exists yet; the first message posted creates one server-side.
			threads: [],
			selectedThreadId: null,
			// tabs + messages. memoryTabOpened flips true (and stays true) the
			// first time the memory tab is visited — see the activeTab watcher.
			activeTab,
			memoryTabOpened: activeTab === "memory",
			messages: [],
			messagesById: {},
			// Only one turn can run in a thread. Its activity indicator is delayed
			// to avoid flashing for quick answers; completed tool rows remain
			// collapsed unless the user explicitly opens their disclosure.
			activityDelayTimer: null,
			promptTypingTimer: null,
			// What the animation has typed so far: any other value in the composer
			// means the user edited it, which stops the animation.
			promptTypingExpected: "",
			promptTypingFull: "",
			promptTypingRequest: 0,
			activityVisibleTurnId: null,
			expandedActivityTurnIds: {},
			input: "",
			suggestedPrompts: SUGGESTED_PROMPTS,
			submitting: false,
			// stopping gates the Stop control between the click and the
			// server's answer, so a second click can't fire a second request.
			stopping: false,
			// attachmentCount mirrors AttachmentTextarea's internal attachment
			// list (via the attachment-count-change event) so canSubmit can
			// allow sending a file with no typed text.
			attachmentCount: 0,
			messagesPoll: null,
			messagesEventSource: null,
			// Assistant text that is streaming for a running turn, keyed by the
			// turn's user_prompt id: { [id]: { text, seq } }. Never persisted;
			// the stored assistant_text row replaces it.
			liveTurnText: {},
			// History is paged by turns from the bottom up: the newest page loads
			// with the thread, older pages as the user scrolls to the top.
			hasOlderMessages: false,
			loadingOlderMessages: false,
			historyObserver: null,

			// Agent's Credits Use Today — refreshed by piggybacking on
			// messagesPoll (see _startMessagesPolling) rather than a
			// dedicated interval. null = not yet loaded.
			dailyCreditsSpent: null,
			// displayedCreditsSpent is what's actually rendered — it ticks
			// toward dailyCreditsSpent via _animateCreditsSpentTo rather than
			// snapping straight to it (see the dailyCreditsSpent watcher).
			displayedCreditsSpent: null,
			creditsAnimFrame: null,

			// status lifecycle: poll GET /agents/:id while transitioning
			statusPoll: null
		}
	},
	computed: {
		canEditSecrets () {
			return this.agent?.status === STATUS.RUNNING && !this.savingSecret && !this.deletingSecret
		},
		canSubmitSecret () {
			if (!this.canEditSecrets) { return false }
			if (!/^[A-Z][A-Z0-9_]{0,63}$/.test(this.secretForm.name)) { return false }
			return this.secretFormIsReplace || Boolean(this.secretForm.value)
		},
		userFirstName () {
			return window.CurrentUser?.name?.split(" ")?.[0] || window.CurrentUser?.name || "there"
		},
		hasUnsavedAgentName () {
			const name = this.agentName.trim()
			return Boolean(name) && name !== this.agent?.name
		},
		hasUnsavedCreditLimits () {
			return ["daily_limit", "weekly_limit", "absolute_limit"].some(
				key => this.creditLimits[key] !== this.savedCreditLimits[key]
			)
		},
		// An agent admin can still edit a locked agent's own limits (they're
		// the one who locked it); only a non-admin owner is blocked.
		isCreditLimitsLocked () {
			return this.lockedByAdmin && !this.isAgentAdmin
		},
		canSubmit () {
			return this.agent?.status === STATUS.RUNNING &&
				!this.submitting &&
				!this.isRunning &&
				(this.input.trim().length > 0 || this.attachmentCount > 0)
		},
		isDraft () {
			return !this.selectedThreadId
		},
		conversationItems () {
			const liveText = {}
			for (const id in this.liveTurnText) { liveText[id] = this.liveTurnText[id].text }
			return buildConversationItems(this.messages, liveText)
		},
		activeTurnId () {
			for (let i = this.messages.length - 1; i >= 0; i--) {
				const message = this.messages[i]
				if (isUserPrompt(message) && RUNNING_MESSAGE_STATUSES.has(message.status)) {
					// Persisted rows always have an id. The fallback preserves the
					// running gate for legacy/in-memory rows that do not.
					return message.id || "__running_turn__"
				}
			}
			return null
		},
		// isRunning is true while the current turn is still producing rows. The
		// most recent user_prompt row drives turn state (pending/running →
		// active). The activity presentation uses activeTurnId for its delayed row.
		isRunning () {
			return this.activeTurnId != null
		},
		// creditsSpentTodayLabel formats displayedCreditsSpent (the animated
		// value, see the dailyCreditsSpent watcher) for the footer line —
		// "…" before the first fetch resolves, "0" for a real zero (since
		// $formatNumber(0) returns "" via its falsy short-circuit), compact
		// "1k"/"1.1k"/"15k" at 1000+ (see formatCompactCredits), otherwise
		// $formatNumber's comma-separated digits.
		creditsSpentTodayLabel () {
			if (this.displayedCreditsSpent == null) {
				return null
			}
			if (this.displayedCreditsSpent === 0) {
				return "0"
			}
			return formatCompactCredits(this.displayedCreditsSpent) || this.$formatNumber(this.displayedCreditsSpent)
		}
	},
	watch: {
		agentName () {
			this._scheduleAgentNameSave()
		},
		input (newVal) {
			if (this.promptTypingTimer && newVal !== this.promptTypingExpected) {
				this._cancelPromptTyping()
			}
		},
		creditLimits: {
			deep: true,
			handler () {
				this._scheduleCreditLimitsSave()
			}
		},
		activeTurnId: {
			immediate: true,
			handler (turnId) {
				this._scheduleActivityVisibility(turnId)
			}
		},
		activeTab (newVal) {
			if (newVal === "memory") {
				this.memoryTabOpened = true
			}
			this._syncActiveTabQuery(newVal)
		},
		"$route.query.tab" (newVal) {
			const tab = normalizeAgentTab(newVal)
			if (tab !== this.activeTab) { this.activeTab = tab }
		},
		"$route.params.id" (newVal, oldVal) {
			if (newVal === oldVal) { return }
			this._activateAgentRoute(newVal)
		},
		"$route.query.thread" (newVal) {
			if (!this.agent || newVal == null) { return }
			if (newVal === "new") {
				this.handleNewThread()
				return
			}
			if (this.threads.some(thread => thread.id === newVal)) {
				this.selectThread(newVal)
			}
		},
		// The first value ever received just appears (nothing to tick up
		// from); every later change animates displayedCreditsSpent toward it.
		dailyCreditsSpent (newVal, oldVal) {
			if (newVal == null) { return }
			if (oldVal == null) {
				this.displayedCreditsSpent = newVal
				return
			}
			this._animateCreditsSpentTo(newVal)
		}
	},
	async mounted () {
		// Agent admins land on the fleet console instead — mirrors
		// agentsManagementPage.vue's own redirect back here for everyone
		// else. Only for the plain list route: a direct link to a specific
		// agent's detail page (:id present) still opens normally.
		if (!this.$route.params.id) {
			if (this.isAgentAdmin) {
				this.$router.replace({ name: "AgentsManagement" })
				return
			}
		}
		await this._getAgents({ loadThreads: true })
		this._startAgentsPollingIfNeeded()
		await this._activateAgentRoute(this.$route?.params?.id)
	},
	beforeUnmount () {
		if (this.agentNameSaveTimer) { clearTimeout(this.agentNameSaveTimer) }
		if (this.creditLimitsSaveTimer) { clearTimeout(this.creditLimitsSaveTimer) }
		if (this.activityDelayTimer) { clearTimeout(this.activityDelayTimer) }
		this._cancelPromptTyping()
		this._stopStatusPolling()
		this._stopAgentsPolling()
		this._stopMessagesPolling()
		this._stopMessagesStream()
		if (this.historyObserver) { this.historyObserver.disconnect() }
		if (this.creditsAnimFrame) { cancelAnimationFrame(this.creditsAnimFrame) }
	},
	methods: {
		// Template access to the module helper: delegated tasks and results
		// render as DelegationPromptCard instead of a user bubble.
		delegationSource (m) {
			return delegationSource(m)
		},
		_syncActiveTabQuery (tab) {
			if (this.$route?.query?.tab === tab) { return }
			this.$router.replace({
				query: {
					...this.$route.query,
					tab
				}
			})
		},

		statusLabel,
		badgeClass,
		isTransitioning,
		completedActivityLabel,
		messageTimeLabel,
		messageTimeTitle,
		liveActivityLabel (turn) {
			return this.stopping ? "Stopping…" : activityLabelForTurn(turn)
		},

		_scheduleActivityVisibility (turnId) {
			if (this.activityDelayTimer) {
				clearTimeout(this.activityDelayTimer)
				this.activityDelayTimer = null
			}
			this.activityVisibleTurnId = null
			if (!turnId) { return }
			this.activityDelayTimer = setTimeout(async () => {
				this.activityDelayTimer = null
				if (this.activeTurnId !== turnId) { return }
				this.activityVisibleTurnId = turnId
				await nextTick()
				this._scrollMessagesToBottom()
			}, ACTIVITY_DELAY_MS)
		},
		_resetActivityPresentation () {
			if (this.activityDelayTimer) {
				clearTimeout(this.activityDelayTimer)
				this.activityDelayTimer = null
			}
			this.activityVisibleTurnId = null
			this.expandedActivityTurnIds = {}
		},
		isActivityExpanded (turnId) {
			return !!this.expandedActivityTurnIds[turnId]
		},
		toggleActivity (turnId) {
			this.expandedActivityTurnIds = {
				...this.expandedActivityTurnIds,
				[turnId]: !this.expandedActivityTurnIds[turnId]
			}
		},
		activityDisclosureLabel (turn) {
			const count = turn.activityRows.length
			const verb = this.isActivityExpanded(turn.id) ? "Hide" : "View"
			return `${verb} activity · ${count} ${count === 1 ? "action" : "actions"}`
		},

		threadTitle (t) {
			return t.title || "(untitled)"
		},

		_canManage (agent) {
			return this.isAgentAdmin || agent?.user_id === this.currentUserId || !agent?.user_id
		},
		openCreateModal () {
			this.modalManager?.showModal(NewAgentModal, {}, {
				created: this.handleAgentCreated,
				closed: () => this.modalManager?.hideModal()
			})
		},
		openEditModal (agent) {
			this.modalManager?.showModal(EditAgentModal, { agent }, {
				updated: this.handleAgentUpdated,
				closed: () => this.modalManager?.hideModal()
			})
		},
		async handleAgentCreated (createdAgent) {
			this.modalManager?.hideModal()
			if (!createdAgent?.id) {
				await this._getAgents({ loadThreads: true })
				return
			}
			this._mergeAgentIntoSidebar(createdAgent)
			this.expandedAgentIds = { ...this.expandedAgentIds, [createdAgent.id]: true }
			await this.$router.push({
				name: "Agent",
				params: { id: createdAgent.id },
				query: { tab: "messages", thread: "new" }
			})
		},
		async handleAgentUpdated (updatedAgent) {
			this.modalManager?.hideModal()
			if (updatedAgent?.id) {
				this._mergeAgentIntoSidebar(updatedAgent)
				if (this.agent?.id === updatedAgent.id) {
					this.agent = { ...this.agent, ...updatedAgent }
					this.agentName = this.agent.name || ""
					this._seedCreditLimits(this.agent)
				}
			}
			await this._getAgents()
		},
		async handleDestroyAgent (id) {
			if (!await $confirm({
				title: "Delete Agent?",
				message: "Deleting stops the container (if running) and removes the config. This cannot be undone.",
				confirmButtonText: "Delete",
				style: "danger"
			})) {
				return
			}

			const [err] = await aw(this.$http.delete(`/api/openhands/agents/${id}`, { loading: 250 }))
			if (err) {
				AlertManager.error("Failed to delete agent")
				return
			}

			const deletedActiveAgent = this.agent?.id === id
			this.agents = this.agents.filter(agent => agent.id !== id)
			const threadsByAgentId = { ...this.threadsByAgentId }
			const expandedAgentIds = { ...this.expandedAgentIds }
			delete threadsByAgentId[id]
			delete expandedAgentIds[id]
			this.threadsByAgentId = threadsByAgentId
			this.expandedAgentIds = expandedAgentIds
			AlertManager.success("Agent deleted")

			await this._getAgents({ loadThreads: true })
			if (!deletedActiveAgent) { return }

			this._resetActiveAgentState()
			const nextAgent = this.agents[0]
			if (nextAgent) {
				this.expandedAgentIds = { ...this.expandedAgentIds, [nextAgent.id]: true }
				await this.$router.replace({
					name: "Agent",
					params: { id: nextAgent.id },
					query: { tab: "messages" }
				})
			} else {
				await this.$router.replace({ name: "Agents" })
			}
		},

		toggleAgentDisclosure (sidebarAgent) {
			const isNavigation = sidebarAgent.id !== this.agent?.id
			// Clicking another agent is primarily navigation. Keep that agent
			// expanded even when its threads were already disclosed; only the
			// active agent's row should toggle closed.
			const willExpand = isNavigation || !this.expandedAgentIds[sidebarAgent.id]
			this.expandedAgentIds = {
				...this.expandedAgentIds,
				[sidebarAgent.id]: willExpand
			}
			if (!willExpand) { return }
			this._fetchThreadsForAgent(sidebarAgent.id)
			if (isNavigation) {
				this.$router.push({
					name: "Agent",
					params: { id: sidebarAgent.id },
					query: { tab: "messages" }
				})
			}
		},
		closeAllAgentDisclosures () {
			this.expandedAgentIds = {}
		},
		async handleNewThreadForAgent (sidebarAgent) {
			this.expandedAgentIds = { ...this.expandedAgentIds, [sidebarAgent.id]: true }
			if (sidebarAgent.id === this.agent?.id) {
				this.activeTab = "messages"
				await this.handleNewThread()
				return
			}
			await this.$router.push({
				name: "Agent",
				params: { id: sidebarAgent.id },
				query: { tab: "messages", thread: "new" }
			})
		},
		async handleSidebarThreadSelection ({ agent: sidebarAgent, thread }) {
			this.expandedAgentIds = { ...this.expandedAgentIds, [sidebarAgent.id]: true }
			if (sidebarAgent.id === this.agent?.id) {
				this.activeTab = "messages"
				await this.selectThread(thread.id)
				await this.$router.replace({
					query: { ...this.$route.query, tab: "messages", thread: thread.id }
				})
				return
			}
			await this.$router.push({
				name: "Agent",
				params: { id: sidebarAgent.id },
				query: { tab: "messages", thread: thread.id }
			})
		},
		async handleSidebarThreadDelete ({ agent: sidebarAgent, thread }) {
			if (sidebarAgent.id === this.agent?.id) {
				await this.handleDeleteThread(thread)
				return
			}
			const ok = await this._confirmDeleteThread()
			if (!ok) { return }
			const [err] = await aw(this.$http.delete(`/api/openhands/thread/${thread.id}`))
			if (err) {
				AlertManager.error("Failed to delete thread")
				return
			}
			await this._fetchThreadsForAgent(sidebarAgent.id, true)
			AlertManager.success("Thread deleted")
		},

		// toolPayload parses a tool_use row's structured Payload once and caches
		// it on the row. payload may arrive as a JSON string or an object
		// depending on the transport; both are handled. Returns {} on any
		// parse failure so the template stays safe.
		toolPayload (m) {
			if (m._toolPayload !== undefined) { return m._toolPayload }
			m._toolPayload = messagePayload(m)
			return m._toolPayload
		},
		outcomeClass (m) {
			return scheduledTaskOutcomeClass(m)
		},

		// --- Customize: agent details ---
		_scheduleAgentNameSave (delay = AGENT_NAME_SAVE_DEBOUNCE_MS) {
			if (this.agentNameSaveTimer) {
				clearTimeout(this.agentNameSaveTimer)
				this.agentNameSaveTimer = null
			}
			if (!this.agent || !this.hasUnsavedAgentName) { return }
			this.agentNameSaveTimer = setTimeout(() => {
				this.agentNameSaveTimer = null
				this.handleSaveAgentName()
			}, delay)
		},
		async handleSaveAgentName () {
			const name = this.agentName.trim()
			if (!name || name === this.agent?.name) { return }
			if (this.savingAgentName) {
				this.pendingAgentNameSave = true
				return
			}
			this.savingAgentName = true
			const [err, res] = await aw(this.$http.put(
				`/api/openhands/agents/${this.agent.id}`,
				{ name }
			))
			this.savingAgentName = false
			if (err) {
				const hasNewerName = Boolean(this.agentName.trim()) && this.agentName.trim() !== name
				this.pendingAgentNameSave = false
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to update agent name"
				AlertManager.error(msg)
				if (hasNewerName) { this._scheduleAgentNameSave() }
				return
			}
			this.agent = res?.data || { ...this.agent, name }
			this._mergeAgentIntoSidebar(this.agent)
			if (this.agentName.trim() === name) {
				this.agentName = this.agent.name
			}
			if (this.pendingAgentNameSave || this.hasUnsavedAgentName) {
				this.pendingAgentNameSave = false
				this._scheduleAgentNameSave(0)
			} else {
				AlertManager.success("Agent name updated")
			}
		},

		// --- Customize: credit limits ---
		_scheduleCreditLimitsSave (delay = CREDIT_LIMITS_SAVE_DEBOUNCE_MS) {
			if (this.creditLimitsSaveTimer) {
				clearTimeout(this.creditLimitsSaveTimer)
				this.creditLimitsSaveTimer = null
			}
			if (!this.agent || !this.hasUnsavedCreditLimits || this.isCreditLimitsLocked) { return }
			this.creditLimitsSaveTimer = setTimeout(() => {
				this.creditLimitsSaveTimer = null
				this.handleSaveCreditLimits()
			}, delay)
		},
		async handleSaveCreditLimits () {
			if (!this.hasUnsavedCreditLimits || this.isCreditLimitsLocked) { return }
			if (this.savingCreditLimits) {
				this.pendingCreditLimitsSave = true
				return
			}
			const creditLimits = { ...this.creditLimits }
			this.savingCreditLimits = true
			const [err, res] = await aw(this.$http.put(
				`/api/openhands/agents/${this.agent.id}`,
				{ agent_credit_limits: creditLimits }
			))
			this.savingCreditLimits = false
			if (err) {
				const hasNewerLimits = Object.keys(creditLimits).some(
					key => this.creditLimits[key] !== creditLimits[key]
				)
				this.pendingCreditLimitsSave = false
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to update credit limits"
				AlertManager.error(msg)
				if (hasNewerLimits) { this._scheduleCreditLimitsSave() }
				return
			}
			this.savedCreditLimits = { ...creditLimits }
			this.agent = res?.data || this.agent
			if (this.pendingCreditLimitsSave || this.hasUnsavedCreditLimits) {
				this.pendingCreditLimitsSave = false
				this._scheduleCreditLimitsSave(0)
			} else {
				AlertManager.success("Credit limits updated")
			}
		},

		// --- Customize: skills (plugins) ---
		async _fetchSkills () {
			if (!this.agent?.id) { return }
			const [err, res] = await aw(this.$http.get(
				`/api/openhands/agents/${this.agent.id}/skills`
			))
			if (err) { return }
			this.skills = res?.data || []
		},

		// handleToggleSkill PUTs the new state; the server reconciles the sandbox
		// and returns the refreshed list. On failure we re-fetch so the toggle
		// snaps back to server truth.
		async handleToggleSkill (skill, newVal) {
			if (this.togglingSlug) { return }
			this.togglingSlug = skill.slug
			const [err, res] = await aw(this.$http.put(
				`/api/openhands/agents/${this.agent.id}/skills/${skill.slug}`,
				{ is_enabled: newVal }
			))
			this.togglingSlug = null
			if (err) {
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to update skill"
				AlertManager.error(msg)
				await this._fetchSkills()
				return
			}
			this.skills = res?.data || this.skills
			AlertManager.success(`${skill.name} ${newVal ? "enabled" : "disabled"}`)
		},

		// --- Customize: sub-agents ---
		async _fetchSubagents () {
			if (!this.agent?.id) { return }
			const [err, res] = await aw(this.$http.get(
				`/api/openhands/agents/${this.agent.id}/subagents`
			))
			if (err) { return }
			this.subagents = res?.data || []
		},

		// handleToggleSubagent PUTs the new state; the server returns the
		// refreshed list. Unlike a skill this needs no running sandbox — the
		// choice reaches opencode.json when the agent next runs.
		async handleToggleSubagent (subagent, newVal) {
			if (this.togglingSubagent) { return }
			this.togglingSubagent = subagent.name
			const [err, res] = await aw(this.$http.put(
				`/api/openhands/agents/${this.agent.id}/subagents/${subagent.name}`,
				{ is_enabled: newVal }
			))
			this.togglingSubagent = null
			if (err) {
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to update sub-agent"
				AlertManager.error(msg)
				await this._fetchSubagents()
				return
			}
			this.subagents = res?.data || this.subagents
			AlertManager.success(`${subagent.label} ${newVal ? "enabled" : "disabled"}`)
		},

		// --- Customize: secrets ---
		async _fetchSecrets () {
			if (!this.agent?.id) { return }
			const [err, res] = await aw(this.$http.get(
				`/api/openhands/agents/${this.agent.id}/secrets`
			))
			if (err) { return }
			this.secrets = res?.data || []
		},

		resetSecretForm () {
			this.secretForm = { name: "", value: "", description: "" }
			this.secretFormIsReplace = false
		},

		// Names are UPPER_SNAKE_CASE; normalize as the user types.
		handleSecretNameInput (event) {
			const name = event.target.value.toUpperCase().replace(/[^A-Z0-9_]/g, "_")
			this.secretForm.name = name
			event.target.value = name
		},

		startReplaceSecret (secret) {
			this.secretForm = { name: secret.name, value: "", description: secret.description || "" }
			this.secretFormIsReplace = true
		},

		secretUpdatedLabel (secret) {
			const date = new Date(secret.updated_at)
			return Number.isNaN(date.getTime()) ? "" : date.toLocaleDateString()
		},

		secretUpdatedTitle (secret) {
			return messageTimeTitle(secret.updated_at)
		},

		// handleSaveSecret PUTs the secret. A replace with a blank value keeps
		// the stored value and changes only the description. The value is
		// dropped from component state whatever the result.
		async handleSaveSecret () {
			if (!this.canSubmitSecret) { return }
			const { name, value, description } = this.secretForm
			const body = { description: description.trim() }
			if (value) { body.value = value }
			this.secretForm.value = ""
			this.savingSecret = true
			const [err, res] = await aw(this.$http.put(
				`/api/openhands/agents/${this.agent.id}/secrets/${encodeURIComponent(name)}`,
				body
			))
			this.savingSecret = false
			if (err) {
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to save secret"
				AlertManager.error(msg)
				return
			}
			this.secrets = res?.data || this.secrets
			AlertManager.success(`${name} ${this.secretFormIsReplace ? "updated" : "added"}`)
			this.resetSecretForm()
		},

		async handleDeleteSecret (secret) {
			if (this.deletingSecret) { return }
			const ok = await $confirm({
				title: `Delete ${secret.name}?`,
				message: "The agent loses access to this secret on its next command. This cannot be undone.",
				confirmButtonText: "Delete",
				cancelButtonText: "Cancel",
				style: "danger"
			})
			if (!ok) { return }
			this.deletingSecret = secret.name
			const [err, res] = await aw(this.$http.delete(
				`/api/openhands/agents/${this.agent.id}/secrets/${encodeURIComponent(secret.name)}`
			))
			this.deletingSecret = null
			if (err) {
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to delete secret"
				AlertManager.error(msg)
				await this._fetchSecrets()
				return
			}
			this.secrets = res?.data || this.secrets.filter(s => s.name !== secret.name)
			if (this.secretFormIsReplace && this.secretForm.name === secret.name) { this.resetSecretForm() }
			AlertManager.success(`${secret.name} deleted`)
		},

		triggerSkillUpload () {
			this.$refs.skillUpload?.click()
		},

		async handleSkillUpload (event) {
			const file = event.target.files?.[0]
			// Reset so re-selecting the same file fires change again.
			event.target.value = ""
			if (!file) { return }
			this.uploadingSkill = true
			const form = new FormData()
			form.append("file", file)
			const [err, res] = await aw(this.$http.post(
				`/api/openhands/agents/${this.agent.id}/skills`,
				form,
				{ headers: { "Content-Type": "multipart/form-data" } }
			))
			this.uploadingSkill = false
			if (err) {
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to upload skill"
				return AlertManager.error(msg)
			}
			this.skills = res?.data || this.skills
			AlertManager.success("Skill uploaded")
		},

		async handleClearHistory () {
			if (!this.selectedThreadId) { return }
			const ok = await $confirm({
				title: "Clear History?",
				message: "This will permanently delete all messages in this thread. This cannot be undone.",
				confirmButtonText: "Clear History",
				cancelButtonText: "Cancel",
				style: "danger"
			})
			if (!ok) { return }
			const [err] = await aw(this.$http.delete(
				`/api/openhands/thread/${this.selectedThreadId}/messages`
			))
			if (err) {
				AlertManager.error("Failed to clear history")
				return
			}
			this.messages = []
			this.messagesById = {}
			this.liveTurnText = {}
			this.hasOlderMessages = false
			this.loadingOlderMessages = false
			this._resetActivityPresentation()
			AlertManager.success("History cleared")
			await this._fetchMessages(true)
		},

		// --- agent collection + active-agent loading ---
		async _activateAgentRoute (routeAgentId) {
			const agentId = routeAgentId || this.agents[0]?.id
			if (!agentId) { return }

			this.expandedAgentIds = { ...this.expandedAgentIds, [agentId]: true }
			if (!routeAgentId) {
				await this.$router.replace({
					name: "Agent",
					params: { id: agentId },
					query: this.$route?.query || {}
				})
				// A real router updates the route and invokes this method again via
				// the id watcher. Test doubles do not, so fall through only when a
				// watcher-driven load has not already started or completed.
				if (this.loadingAgent || this.agent?.id === agentId) { return }
			}
			await this._loadAgent(agentId, this.$route?.query?.thread)
		},
		async _getAgents ({ loadThreads = false } = {}) {
			const firstLoad = this.loadingAgents
			const [err, res] = await aw(this.$http.get("/api/openhands/agents", { params: {} }))
			if (firstLoad) { this.loadingAgents = false }
			if (err) {
				AlertManager.error("Failed to load agents")
				return
			}
			if (!Array.isArray(res?.data)) { return }

			this.agents = res.data.map(sidebarAgent => {
				if (sidebarAgent.id === this.agent?.id) {
					return { ...this.agent, ...sidebarAgent }
				}
				return sidebarAgent
			})
			const activeSidebarAgent = this.agents.find(sidebarAgent => sidebarAgent.id === this.agent?.id)
			if (activeSidebarAgent) {
				this.agent = { ...this.agent, ...activeSidebarAgent }
			}

			if (loadThreads) {
				for (const sidebarAgent of this.agents) {
					this._fetchThreadsForAgent(sidebarAgent.id)
				}
			}
		},
		_mergeAgentIntoSidebar (updatedAgent) {
			const index = this.agents.findIndex(sidebarAgent => sidebarAgent.id === updatedAgent.id)
			if (index === -1) {
				this.agents = [updatedAgent, ...this.agents]
				return
			}
			this.agents = this.agents.map(sidebarAgent => (
				sidebarAgent.id === updatedAgent.id
					? { ...sidebarAgent, ...updatedAgent }
					: sidebarAgent
			))
		},
		_startAgentsPollingIfNeeded () {
			if (this.agentsPoll || !this.agents.some(sidebarAgent => isTransitioning(sidebarAgent.status))) {
				return
			}
			this.agentsPoll = setInterval(async () => {
				await this._getAgents()
				if (!this.agents.some(sidebarAgent => isTransitioning(sidebarAgent.status))) {
					this._stopAgentsPolling()
				}
			}, POLL_INTERVAL_MS)
		},
		_stopAgentsPolling () {
			if (!this.agentsPoll) { return }
			clearInterval(this.agentsPoll)
			this.agentsPoll = null
		},
		_seedCreditLimits (agent) {
			const creditLimits = {
				daily_limit: agent?.agent_credit_limits?.daily_limit ?? 0,
				weekly_limit: agent?.agent_credit_limits?.weekly_limit ?? 0,
				absolute_limit: agent?.agent_credit_limits?.absolute_limit ?? 0
			}
			this.creditLimits = { ...creditLimits }
			this.savedCreditLimits = { ...creditLimits }
			this.lockedByAdmin = !!agent?.agent_credit_limits?.is_credit_limit_locked_by_admin
		},
		_resetActiveAgentState () {
			this._cancelPromptTyping()
			this._resetActivityPresentation()
			if (this.agentNameSaveTimer) {
				clearTimeout(this.agentNameSaveTimer)
				this.agentNameSaveTimer = null
			}
			if (this.creditLimitsSaveTimer) {
				clearTimeout(this.creditLimitsSaveTimer)
				this.creditLimitsSaveTimer = null
			}
			this._stopStatusPolling()
			this._stopMessagesPolling()
			this._stopMessagesStream()
			if (this.creditsAnimFrame) {
				cancelAnimationFrame(this.creditsAnimFrame)
				this.creditsAnimFrame = null
			}
			this.agent = null
			this.workingGroup = null
			this.agentName = ""
			this.skills = []
			this.subagents = []
			this.togglingSubagent = null
			this.secrets = []
			this.resetSecretForm()
			this.savingSecret = false
			this.deletingSecret = null
			this.threads = []
			this.selectedThreadId = null
			this.messages = []
			this.messagesById = {}
			this.liveTurnText = {}
			this.hasOlderMessages = false
			this.loadingOlderMessages = false
			this.input = ""
			this.attachmentCount = 0
			this.dailyCreditsSpent = null
			this.displayedCreditsSpent = null
			this.creditLimits = { daily_limit: 0, weekly_limit: 0, absolute_limit: 0 }
			this.savedCreditLimits = { daily_limit: 0, weekly_limit: 0, absolute_limit: 0 }
			this.lockedByAdmin = false
		},
		async _loadAgent (id, preferredThreadId = null) {
			if (!id) { return }
			if (this.agent?.id === id && !this.loadingAgent) {
				if (preferredThreadId === "new") {
					await this.handleNewThread()
				} else if (preferredThreadId && this.threads.some(thread => thread.id === preferredThreadId)) {
					await this.selectThread(preferredThreadId)
				}
				return
			}

			const loadToken = ++this.agentLoadToken
			this.loadingAgent = true
			this._resetActiveAgentState()
			const loadedAgent = await this._getAgent(id)
			if (!loadedAgent || loadToken !== this.agentLoadToken) {
				if (loadToken === this.agentLoadToken) { this.loadingAgent = false }
				return
			}

			this.agent = loadedAgent
			this.workingGroup = loadedAgent.working_group || null
			this._mergeAgentIntoSidebar(loadedAgent)
			this.expandedAgentIds = { ...this.expandedAgentIds, [id]: true }
			this.agentName = loadedAgent.name || ""
			this._seedCreditLimits(loadedAgent)
			this.memoryTabOpened = this.activeTab === "memory"
			this._fetchDailyCreditsSpent()
			await this._fetchSkills()
			await this._fetchSubagents()
			await this._fetchSecrets()
			await this._fetchThreads()
			if (loadToken !== this.agentLoadToken) { return }

			if (preferredThreadId === "new") {
				await this.handleNewThread()
			} else {
				const selectedThread = this.threads.find(thread => thread.id === preferredThreadId) || this.threads[0]
				if (selectedThread) { await this.selectThread(selectedThread.id) }
			}
			if (this.activeTab === "messages" && loadedAgent.status === STATUS.RUNNING) {
				await nextTick()
				this.$refs.inputBox?.focus()
			}
			if (isTransitioning(loadedAgent.status)) { this._startStatusPolling() }
			this.loadingAgent = false
		},
		async _getAgent (id = this.agent?.id || this.$route?.params?.id) {
			if (!id) { return null }
			const [err, res] = await aw(this.$http.get(`/api/openhands/agents/${id}`))
			if (err) {
				AlertManager.error("Failed to load agent")
				return null
			}
			const loadedAgent = res?.data
			if (this.agent?.id === id && loadedAgent) {
				this.agent = { ...this.agent, ...loadedAgent }
				this.workingGroup = loadedAgent.working_group || null
			}
			if (loadedAgent) { this._mergeAgentIntoSidebar(loadedAgent) }
			return loadedAgent
		},
		// _fetchDailyCreditsSpent refreshes the "Agent's Credits Use Today"
		// figure. Called once from mounted() and then piggybacked onto the
		// existing messagesPoll interval (see _startMessagesPolling) rather
		// than running its own timer. Fails silently — this is a decorative
		// number refreshed every few seconds, and toasting on every failed
		// background tick would spam the user.
		async _fetchDailyCreditsSpent () {
			if (!this.agent?.id) { return }
			const [err, res] = await aw(this.$http.get(
				`/api/openhands/agents/${this.agent.id}/usage-metrics`
			))
			if (err) { return }
			this.dailyCreditsSpent = res?.data?.agent_daily_credits_spent ?? 0
		},
		// _animateCreditsSpentTo ticks displayedCreditsSpent from its current
		// value up to target over CREDITS_TICK_DURATION_MS — well under
		// MESSAGE_POLL_INTERVAL_MS so an animation always finishes before the
		// next poll tick could retrigger it. Cancels any in-flight tween first
		// so back-to-back updates don't fight over the frame.
		_animateCreditsSpentTo (target) {
			if (this.creditsAnimFrame) {
				cancelAnimationFrame(this.creditsAnimFrame)
				this.creditsAnimFrame = null
			}
			const start = this.displayedCreditsSpent ?? target
			if (start === target) { return }
			const startTime = performance.now()
			const tick = (now) => {
				const t = Math.min(1, (now - startTime) / CREDITS_TICK_DURATION_MS)
				this.displayedCreditsSpent = Math.round(start + (target - start) * t)
				this.creditsAnimFrame = t < 1 ? requestAnimationFrame(tick) : null
			}
			this.creditsAnimFrame = requestAnimationFrame(tick)
		},
		_startStatusPolling () {
			if (this.statusPoll || !isTransitioning(this.agent?.status)) { return }
			this.statusPoll = setInterval(async () => {
				await this._getAgent()
				if (!isTransitioning(this.agent?.status)) {
					this._stopStatusPolling()
				}
			}, POLL_INTERVAL_MS)
		},
		_stopStatusPolling () {
			if (this.statusPoll) {
				clearInterval(this.statusPoll)
				this.statusPoll = null
			}
		},

		// --- threads ---
		async _fetchThreadsForAgent (agentId, force = false) {
			if (!agentId) { return [] }
			if (this.threadFetchPromises[agentId]) {
				return this.threadFetchPromises[agentId]
			}
			if (!force && this.loadedThreadAgentIds[agentId]) {
				return this.threadsByAgentId[agentId] || []
			}

			this.loadingThreadAgentIds = { ...this.loadingThreadAgentIds, [agentId]: true }
			const request = (async () => {
				const [err, res] = await aw(this.$http.get(
					`/api/openhands/agents/${agentId}/threads`
				))
				const rows = !err && Array.isArray(res?.data) ? res.data : (this.threadsByAgentId[agentId] || [])
				if (!err) {
					this.threadsByAgentId = { ...this.threadsByAgentId, [agentId]: rows }
					this.loadedThreadAgentIds = { ...this.loadedThreadAgentIds, [agentId]: true }
					if (this.agent?.id === agentId) { this.threads = rows }
				}
				this.loadingThreadAgentIds = { ...this.loadingThreadAgentIds, [agentId]: false }
				delete this.threadFetchPromises[agentId]
				return rows
			})()
			this.threadFetchPromises[agentId] = request
			return request
		},
		async _fetchThreads () {
			if (!this.agent?.id) { return }
			this.threads = await this._fetchThreadsForAgent(this.agent.id, true)
		},
		// selectThread is the single switch routine: tear down the old
		// thread's stream/poll FIRST so late events can't land in the new
		// thread's pane, then load the new thread (or draft state on null).
		async selectThread (threadId) {
			if (threadId === this.selectedThreadId) { return }
			this._cancelPromptTyping()
			this._stopMessagesStream()
			this._stopMessagesPolling()
			this._resetActivityPresentation()
			this.selectedThreadId = threadId
			this.messages = []
			this.messagesById = {}
			this.liveTurnText = {}
			this.hasOlderMessages = false
			this.loadingOlderMessages = false
			if (!threadId) { return }
			await this._fetchMessages(true)
			this._startMessagesStream()
			this._startMessagesPolling()
		},
		// Draft mode: nothing hits the server until the first message is
		// posted — SubmitOpenHandsMessage creates and titles the thread.
		async handleNewThread () {
			await this.selectThread(null)
			if (this.$route?.query?.thread !== "new") {
				await this.$router.replace({
					query: { ...this.$route.query, tab: "messages", thread: "new" }
				})
			}
			await nextTick()
			this.$refs.inputBox?.focus()
		},
		_confirmDeleteThread () {
			return $confirm({
				title: "Delete Thread?",
				message: "This will permanently delete this thread and all of its messages. This cannot be undone.",
				confirmButtonText: "Delete Thread",
				cancelButtonText: "Cancel",
				style: "danger"
			})
		},
		async handleDeleteThread (thread) {
			const ok = await this._confirmDeleteThread()
			if (!ok) { return }
			const [err] = await aw(this.$http.delete(`/api/openhands/thread/${thread.id}`))
			if (err) {
				AlertManager.error("Failed to delete thread")
				return
			}
			const wasSelected = thread.id === this.selectedThreadId
			await this._fetchThreads()
			if (wasSelected) {
				await this.selectThread(this.threads[0]?.id ?? null)
				await this.$router.replace({
					query: {
						...this.$route.query,
						tab: "messages",
						thread: this.selectedThreadId || "new"
					}
				})
			}
			AlertManager.success("Thread deleted")
		},
		async handleScheduledTaskThread (threadId) {
			this.activeTab = "messages"
			await this._fetchThreads()
			await this.selectThread(threadId)
			await this.$router.replace({
				query: { ...this.$route.query, tab: "messages", thread: threadId }
			})
		},

		// --- messages ---
		_startMessagesPolling () {
			if (this.messagesPoll) { return }
			this.messagesPoll = setInterval(() => {
				this._fetchMessages(false)
				this._fetchDailyCreditsSpent()
			}, MESSAGE_POLL_INTERVAL_MS)
		},
		_stopMessagesPolling () {
			if (this.messagesPoll) {
				clearInterval(this.messagesPoll)
				this.messagesPoll = null
			}
		},
		// EventSource subscription to /stream gives us sub-second arrival of
		// streamed claude turns (assistant_text, tool_use). The browser
		// automatically reconnects on transport hiccups and replays via the
		// Last-Event-ID header — the server consults that to push any rows
		// the client missed before re-attaching to live pub/sub.
		_startMessagesStream () {
			if (this.messagesEventSource || !this.selectedThreadId) { return }
			// Resume after the newest loaded row; without a cursor the server
			// replays the whole thread from its first message.
			let url = `/api/openhands/thread/${this.selectedThreadId}/stream`
			const newest = this.messages[this.messages.length - 1]
			if (newest?.created_at) {
				const since = new Date(new Date(newest.created_at).getTime() - 1).toISOString()
				url += `?since=${encodeURIComponent(since)}`
			}
			let es
			try {
				es = new EventSource(url, { withCredentials: true })
			} catch (e) {
				// EventSource not supported / blocked — fall back to polling.
				return
			}
			es.onmessage = (event) => {
				if (!event?.data) { return }
				let row
				try { row = JSON.parse(event.data) } catch (e) { return }
				if (!row?.id) { return }
				this._ingestMessageRow(row)
			}
			// Streamed assistant text for a running turn (pi runner). The event
			// has no id, so a reconnect never replays one.
			es.addEventListener("delta", (event) => {
				let delta
				try { delta = JSON.parse(event.data) } catch (e) { return }
				if (delta?.parent_user_message_id) { this._ingestDelta(delta) }
			})
			es.onerror = () => {
				// Browser will auto-retry. No-op; polling catches anything missed.
			}
			this.messagesEventSource = es
		},
		_stopMessagesStream () {
			if (this.messagesEventSource) {
				this.messagesEventSource.close()
				this.messagesEventSource = null
			}
		},
		// _ingestMessageRow merges a single row into messages + messagesById.
		// Idempotent so it's safe whether the row arrives via SSE, polling,
		// or both. Rows for other threads (e.g. from a stale stream during a
		// rapid thread switch) are dropped — this is the single chokepoint.
		async _ingestMessageRow (row) {
			if (row.agent_convo_thread_id && row.agent_convo_thread_id !== this.selectedThreadId) { return }
			const stick = this._isNearBottom()
			if (this._mergeMessageRows([row]) && stick) {
				await nextTick()
				this._scrollMessagesToBottom()
			}
		},
		// _ingestDelta appends streamed text to its turn's live bubble. Text for
		// a turn this client has not loaded is dropped: its row will arrive.
		async _ingestDelta (delta) {
			const id = delta.parent_user_message_id
			if (!this.messagesById[id]) { return }
			const stick = this._isNearBottom()
			this.liveTurnText[id] = applyLiveDelta(this.liveTurnText[id], delta)
			if (stick) {
				await nextTick()
				this._scrollMessagesToBottom()
			}
		},
		// _settleLiveText drops a turn's live text once the stored row that
		// carries the same text arrives, or the turn ends. The sequence number
		// stays, so the next text block of the run is not mistaken for a
		// mid-answer join.
		_settleLiveText (m) {
			const isText = m.kind === "assistant_text" || m.kind === "error"
			const turnId = isText ? m.parent_user_message_id : m.id
			const live = this.liveTurnText[turnId]
			if (!live) { return }
			if (isText) {
				live.text = ""
			} else if (m.kind === "user_prompt" && !RUNNING_MESSAGE_STATUSES.has(m.status)) {
				delete this.liveTurnText[turnId]
			}
		},
		// _mergeMessageRows adds unseen rows and updates known ones in place.
		// Returns whether any row was new.
		_mergeMessageRows (rows) {
			let appended = false
			for (const m of rows) {
				const prev = this.messagesById[m.id]
				// Only a row seen for the first time settles live text: a poll
				// re-delivers older text rows while the next block is streaming.
				if (!prev || m.kind === "user_prompt") { this._settleLiveText(m) }
				if (!prev) {
					this.messages.push(m)
					this.messagesById[m.id] = m
					appended = true
				} else {
					Object.assign(prev, m)
				}
			}
			return appended
		},
		_sortMessages () {
			this.messages.sort((a, b) => new Date(a.created_at) - new Date(b.created_at))
		},
		// _fetchMessages(true) loads the newest page of turns; older pages
		// arrive through _loadOlderMessages. _fetchMessages(false) is the poll:
		// it re-reads a short tail so in-place status changes are picked up.
		async _fetchMessages (full) {
			// Capture the thread id so a slow response for a thread the user
			// has already switched away from is discarded, not merged.
			const tid = this.selectedThreadId
			if (!tid) { return }
			if (full) {
				const [err, res] = await aw(this.$http.get(`/api/openhands/thread/${tid}/messages/history`))
				if (err || this.selectedThreadId !== tid) { return }
				this.hasOlderMessages = !!res?.data?.has_more
				this._mergeMessageRows(res?.data?.messages || [])
				this._sortMessages()
				await nextTick()
				this._scrollMessagesToBottom()
				this._observeHistorySentinel()
				return
			}
			const params = {}
			if (this.messages.length) {
				// While a turn is active, anchor the poll at its user_prompt so its
				// in-place status transition (running → completed/errored/cancelled)
				// cannot fall behind a long stream of child/subagent rows. Once idle,
				// return to the smaller tail window used for ordinary catch-up.
				let anchor
				if (this.isRunning) {
					for (let i = this.messages.length - 1; i >= 0; i--) {
						const m = this.messages[i]
						if (m.kind === "user_prompt" || (!m.kind && m.role === "user")) {
							anchor = m
							break
						}
					}
				}
				if (!anchor) { anchor = this.messages[Math.max(0, this.messages.length - 20)] }
				if (anchor) { params.since = new Date(new Date(anchor.created_at).getTime() - 1).toISOString() }
			}
			const [err, res] = await aw(this.$http.get(`/api/openhands/thread/${tid}/messages`, { params }))
			if (err || this.selectedThreadId !== tid) { return }
			const stick = this._isNearBottom()
			if (this._mergeMessageRows(res?.data || []) && stick) {
				await nextTick()
				this._scrollMessagesToBottom()
			}
		},
		// _loadOlderMessages prepends the page of turns before the oldest
		// loaded prompt, then shifts scrollTop by the added height so the
		// rows the user is reading stay put.
		async _loadOlderMessages () {
			const tid = this.selectedThreadId
			if (!tid || !this.hasOlderMessages || this.loadingOlderMessages) { return }
			const oldest = this.messages.find(isUserPrompt)
			if (!oldest) {
				this.hasOlderMessages = false
				return
			}
			this.loadingOlderMessages = true
			const [err, res] = await aw(this.$http.get(
				`/api/openhands/thread/${tid}/messages/history`,
				{ params: { before: oldest.id } }
			))
			// A thread switch already reset the paging state.
			if (this.selectedThreadId !== tid) { return }
			const el = this.$refs.messagesScroll
			const prevHeight = el?.scrollHeight || 0
			this.loadingOlderMessages = false
			if (err) { return }
			this.hasOlderMessages = !!res?.data?.has_more
			this._mergeMessageRows(res?.data?.messages || [])
			this._sortMessages()
			await nextTick()
			if (el) { el.scrollTop += el.scrollHeight - prevHeight }
			this._observeHistorySentinel()
		},
		// _observeHistorySentinel loads older turns when the sentinel at the
		// top of the transcript comes within 300px of view. Re-observing
		// reports the current intersection, so a page too short to push the
		// sentinel out of view keeps loading until it does.
		_observeHistorySentinel () {
			const root = this.$refs.messagesScroll
			const sentinel = this.$refs.historySentinel
			if (!root || !sentinel || typeof IntersectionObserver === "undefined") { return }
			if (this.historyObserver?.root !== root) {
				this.historyObserver?.disconnect()
				this.historyObserver = new IntersectionObserver((entries) => {
					if (entries.some(e => e.isIntersecting)) { this._loadOlderMessages() }
				}, { root, rootMargin: "300px 0px 0px 0px" })
			}
			this.historyObserver.unobserve(sentinel)
			this.historyObserver.observe(sentinel)
		},
		// _isNearBottom reports whether the transcript is scrolled to (or
		// close to) the end. Live rows only auto-scroll in that case, so a
		// user reading older history isn't pulled back down.
		_isNearBottom () {
			const el = this.$refs.messagesScroll
			return !el || el.scrollHeight - el.scrollTop - el.clientHeight < 120
		},
		_scrollMessagesToBottom () {
			const el = this.$refs.messagesScroll
			if (el) { el.scrollTop = el.scrollHeight }
		},
		formatSize,
		async applySuggestedPrompt (prompt) {
			if (this.agent?.status !== STATUS.RUNNING || this.submitting) { return }
			this._cancelPromptTyping()
			const request = this.promptTypingRequest
			this.input = ""
			await nextTick()
			this.$refs.inputBox?.focus()
			// A newer click, an edit, or navigation may have happened while awaiting
			if (request !== this.promptTypingRequest || this.input !== "") { return }

			// Type the prompt in one word at a time. Splitting on the
			// whitespace boundary keeps the spaces attached to each word.
			const words = prompt.match(/\S+\s*/g) || []
			let i = 0
			this.promptTypingFull = prompt
			this.promptTypingExpected = ""
			this.promptTypingTimer = setInterval(() => {
				if (this.agent?.status !== STATUS.RUNNING) {
					this._cancelPromptTyping()
					return
				}
				this.promptTypingExpected += words[i]
				this.input = this.promptTypingExpected
				i++
				if (i >= words.length) { this._cancelPromptTyping() }
			}, PROMPT_TYPE_INTERVAL_MS)
		},
		_cancelPromptTyping () {
			if (this.promptTypingTimer) {
				clearInterval(this.promptTypingTimer)
				this.promptTypingTimer = null
			}
			this.promptTypingExpected = ""
			this.promptTypingFull = ""
			this.promptTypingRequest++
		},
		// Stop the animation and jump to the full suggestion
		_finishPromptTyping () {
			if (!this.promptTypingTimer) { return }
			this.input = this.promptTypingFull
			this._cancelPromptTyping()
		},

		// --- file download (path links in assistant messages) ---
		splitContentByPaths,
		downloadHref (path) {
			return `/api/openhands/thread/${this.selectedThreadId}/files?path=${encodeURIComponent(path)}`
		},
		basename (path) {
			return path.split("/").pop()
		},
		// checkFileStillThere runs alongside a file_upload chip's click — it
		// does NOT call preventDefault, so the anchor's native href/download
		// attributes still do the actual download (that's what keeps the
		// browser from showing its "download multiple files" permission
		// prompt). This is just a side request to see if the file is still
		// there; on any error we flip the row's cached payload to is_missing
		// so the chip switches to the "Upload failed" state on the next
		// render. While the check is in flight, m._checkingDownload swaps
		// the download icon for a LoadingSpinner.
		async checkFileStillThere (m) {
			m._checkingDownload = true
			const payload = this.toolPayload(m)
			const [err] = await aw(this.$http.get(this.downloadHref(payload.path)))
			if (err) { payload.is_missing = true }
			m._checkingDownload = false
		},
		// Stop is always visible. Idle threads and the short window before the
		// sandbox process starts tell the user to try again.
		async handleStop () {
			if (this.stopping) { return }
			if (!this.selectedThreadId) {
				AlertManager.error("Nothing to stop yet. Try again.")
				return
			}
			this.stopping = true
			const [err] = await aw(this.$http.post(
				`/api/openhands/thread/${this.selectedThreadId}/stop`
			))
			this.stopping = false
			if (err) {
				if (err.response?.status === 409) {
					AlertManager.error(err.response?.data || "Nothing to stop yet. Try again.")
					return
				}
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to stop the agent"
				AlertManager.error(msg)
				return
			}
			await this._fetchMessages(false)
		},
		async handleSubmit () {
			// Submitting mid-animation sends the whole suggestion, not the words typed so far
			this._finishPromptTyping()
			if (!this.canSubmit) { return }
			const files = this.$refs.inputBox?.getFiles() || []
			// The server still requires non-empty content — if the user sent
			// only file(s) with no typed text, caption it with the filenames
			// instead of failing the "content is required" check.
			const content = this.input.trim() || `Sent file(s): ${files.map((f) => f.name).join(", ")}`
			// Capture the thread at send time: an empty thread_id tells the
			// server to create a new thread titled from this message.
			const threadId = this.selectedThreadId
			this.submitting = true
			let err, res
			try {
				// Plain JSON when there's nothing attached (matches the existing
				// API shape); multipart form data when there are files, so they
				// ride along in the same request instead of a separate upload.
				let body
				if (files.length) {
					body = new FormData()
					body.append("content", content)
					body.append("thread_id", threadId || "")
					for (const file of files) { body.append("files", file) }
				} else {
					body = { content, thread_id: threadId || "" }
				}
				[err, res] = await aw(this.$http.post(
					`/api/openhands/agents/${this.agent.id}/messages`,
					body
				))
			} finally {
				// Always clear the submitting flag, then restore focus to the
				// textarea. Disabling the textarea during submit blurs it, and
				// browsers don't auto-refocus when it re-enables — without this
				// the user's keystrokes don't land anywhere and `input` stays
				// empty, which keeps canSubmit false and the Send button stuck
				// disabled.
				this.submitting = false
				await nextTick()
				this.$refs.inputBox?.focus()
			}
			if (err) {
				const msg = (typeof err.response?.data === "string" && err.response.data)
					? err.response.data
					: "Failed to send message"
				AlertManager.error(msg)
				return
			}
			this.input = ""
			this.$refs.inputBox?.clearAttachments()
			const row = res?.data
			// Draft send: adopt the server-created thread — unless the user
			// already switched to another thread while the POST was in flight.
			if (!threadId && row?.agent_convo_thread_id && !this.selectedThreadId) {
				this.selectedThreadId = row.agent_convo_thread_id
				this._startMessagesStream()
				this._startMessagesPolling()
				await this.$router.replace({
					query: { ...this.$route.query, tab: "messages", thread: row.agent_convo_thread_id }
				})
			}
			if (row && row.agent_convo_thread_id === this.selectedThreadId && !this.messagesById[row.id]) {
				this.messages.push(row)
				this.messagesById[row.id] = row
				await nextTick()
				this._scrollMessagesToBottom()
			}
			// Refresh the sidebar so new threads appear, blank titles fill in,
			// and ordering tracks recent activity.
			await this._fetchThreads()
		}
	}
}
</script>

<style scoped>
/* Long threads render hundreds of bubbles; let the browser skip layout and
   paint for the ones scrolled out of view. `auto` remembers each item's last
   rendered height so the scroll height stays stable. */
.messages-scroll > :not(.history-sentinel) {
	content-visibility: auto;
	contain-intrinsic-size: auto 120px;
}
</style>
