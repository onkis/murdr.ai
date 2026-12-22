# AGENTS.md

Context for AI code review on this repository (murdr.ai — a self-hosted team AI workspace where custom agents run in gVisor sandboxes on the instance's own Docker engine).

## Architecture

Go backend in one process (`cmd/server`) on one SQLite file (`$MURDR_DATA_DIR/murdr.db`, opened by `database.OpenSQLite`; pure-Go driver, CGO off). At start it runs `model.AutoMigrate`, recovers the runs a previous process left behind, and then starts:

- **Web server** — Fiber HTTP server serving the agents Vue app (`frontend/agent`), Pug pages (`pkg/views`), the REST API and the LLM proxy (`/llm-proxy/*`, `pkg/llmproxy` with `murdrbackend`).
- **Background work**, as goroutines — the agent workers (`pkg/agentruntime`), the scheduled-task runner (`pkg/agentscheduler`) and the cron jobs (`pkg/cronjobs`).
- `server admin ...` holds instance commands (`cmd/server/admin.go`: `bootstrap`, and `backup PATH` for a consistent copy of the database).

There is no Redis and no second process. State that used to live there is in the process or the database: live thread events go through the in-memory bus in `pkg/agentruntime/eventbus.go` (best effort; the SSE handler's catch-up query covers a dropped event), short-lived cached answers are in `pkg/cache` (always recomputable from the database; keep each cache's invalidation call when changing what it caches), and browser sessions and OIDC transactions are database rows (`pkg/middleware/sessionstore.go`, `pkg/oidcauth/store.go`). Do not add a design that needs a second server process: these three assume one.

Request flow: Fiber middleware (`pkg/router/router.go`) → `middleware.RequiresUser` reads the session cookie and populates `c.Locals` with `user_id`, `org_id` and the role booleans → role middleware (`RequiresUserIsAdmin`, agent-admin checks) gates routes → handlers in `pkg/handlers/` query `database.DB` (package-level `*gorm.DB`).

Agent sandboxes call back to `/api/v1/agent/*` with their per-agent key in the `X-Murdr-Auth` header (`middleware.RequireApiKey`, restricted to the agent routes) and reach the LLM proxy with a token derived from `LLM_PROXY_TOKEN_SECRET`. Under docker compose (`make dev`) a sandbox calls the server directly at `http://murdr-server:3000` over its own network; a server run outside compose (production, under systemd) is reached over the public URLs `HOST` and `LLM_PROXY_PUBLIC_URL` instead.

Async work flows through `pkg/queue/`: producers call `queue.PushJob(channelName, ...)`; consumers call `queue.Worker(channelName, pollInterval, numWorkers, workFunc)`, which claims a row with one `UPDATE ... RETURNING` statement (SQLite runs one write statement at a time, so two workers cannot claim the same row). Workers must return `nil` (success), an error (failed), or `queue.ErrTryLater` (reset to pending for retry) — anything else is a bug.

## Tenancy and visibility — the most important thing to check

An instance has one team (one `orgs` row), but every query on org-owned data still scopes by `org_id` from the session or the agent key. **A query on org-owned data that is missing an `org_id` filter is a data leak — flag it as a high-severity bug, not a style nit.** Within the team, agents follow ownership and visibility rules (owner, agent admins, working-group sharing); a handler that skips those checks is also a high-severity bug.

Credit limits (per-user, per-agent, and the org's max credit budget) are checked as a running-sum crossing; a spend path that bypasses them is a bug.

## Sandboxes — do not regress

Sandbox lifecycle is in `pkg/agentruntime/dockersandbox.go`. Inside every sandbox runs `sandboxd` (`cmd/sandboxd`, `pkg/sandboxd`), our own daemon: it runs commands and reads and writes files for the server. The server's client for it is `pkg/agentruntime/sandboxclient.go`, a thin layer on resty. `pkg/sandboxd/api` holds the wire types both sides import; change the API there, and bump `APIVersion` and the image label (`murdr.sandboxd.api` in `infra/agent-base.Dockerfile`) when a change is not backward compatible.

- **One network per sandbox.** `sandboxd` has no authentication, so its network is its only guard. A change that puts two sandboxes on one network, or publishes port 8080 on anything but the engine's loopback, lets one agent run commands in another — flag it as high severity.
- **Fixed addresses** for the server and the sandbox on each network (host number 3 is reserved: older networks gave it to the former background service), and the server's address passed to the sandbox as an extra hosts entry. Docker's name lookup does not work under gVisor, and Docker reassigns dynamic addresses after a restart.
- **DNS** is written by the image entrypoint from `SANDBOX_DNS` on every start; Docker rewrites `resolv.conf` each time.
- **The `runsc` runtime is registered with `--overlay2=none`** (`infra/gvisor/install.sh`); without it a sandbox loses its files when it stops.
- **`restart=always`** on every sandbox, and the server rejoins sandbox networks at startup (`ReconcileSandboxNetworks`), because `docker compose up` replaces its container.
- **The reaper only deletes this instance's sandboxes** (the `murdr.instance` label) and nothing when the list of names in use cannot be read.
- A process that `sandboxd` no longer knows means the sandbox restarted (under gVisor, usually the memory limit); `finalizeExit` records that as a failed run. `sandboxd` keeps a finished process for a day for this reason.
- **A sandbox keeps the image it was created from**, and so the `sandboxd` it was created with. The server refuses an image without the `murdr.sandboxd.api` label, and at start it replaces sandboxes that lack it (`RecreateLegacySandboxes`); their files are lost.
- **`sandboxd` uses only the Go standard library**, so the image build downloads nothing for it. Keep it that way.
- **Model provider keys are per org.** A team admin enters the AWS (Bedrock), OpenAI and OpenRouter keys on the Settings page; they are stored encrypted in `orgs.provider_credentials` (`pkg/model/orgcredentials.go`) and the proxy reads them for each request through `Backend.ProviderCredentials`. The server has no fallback keys: an org without a key gets a 403 that points at Settings. Flag as high severity a change that returns a key or its ciphertext from any API (the org JSON hides the column with `json:"-"`; the credentials routes return last-4 hints only), that lets a non-admin or another org reach the credentials routes, or that makes `murdrbackend` fall back to the environment or the instance's AWS role. The shared Bedrock client is built with anonymous credentials for that last reason. The server itself reads no AWS credentials from its environment: email goes through Resend (`pkg/mailer`, `RESEND_API_KEY`). An `openrouter/<author>/<slug>` model goes to OpenRouter unchanged (`pkg/llmproxy/openrouter.go`) and is charged from the dollar cost OpenRouter reports (`Usage.CostUSD`, 1 USD = 1000 credits), not from the price table in `pkg/ai`; the model pickers head every model by whose key it uses (`KEY_PROVIDERS` in `frontend/agent/pages/models.js`).
- **The terminal.** `sandboxd` also holds one interactive shell per sandbox on a pseudo-terminal (`/v1/terminals`, `pkg/sandboxd/terminal.go`); it runs on with nobody attached, and attaching is an HTTP upgrade to raw bytes. The browser reaches it only through the WebSocket relay `handlers.OpenHandsAgentTerminal`, which is a root shell for whoever passes its checks. Flag as high severity a change that removes `loadOwnedAgent` or the origin check from the relay, or the periodic `canStillAccessAgent` check that ends a terminal whose user lost access. Nothing may log what is typed or printed: it contains credentials. The routes were added without a new `APIVersion`, so a sandbox created before them answers 404 and the page says so (`ErrTerminalUnsupported`).

- **Skills.** Skills are managed in one place, the Contexts library (`model.AgentContext`, type `skill`; `/agents/context-admin`, agent admins only). `agentruntime.ReconcileAgentSkills` makes one sandbox agree with it: it writes the attached skills, removes the detached and deleted ones, and adds a skill the agent installed for itself (a folder with a `SKILL.md` at any depth below one of `sandboxSkillRoots`, the directories pi loads; the walk matches pi's) to the library as an agent-owned entry. It runs after every run, after a library change (`AGENT_CONTEXT_SYNC`) and from the Contexts page. For a library skill the library is the truth and the sandbox file is overwritten; for an agent-owned entry (`IsAgentOwned`) the sandbox is the truth. Flag as high severity a change that lets an agent-owned entry be attached to another agent, or that copies sandbox content into an entry that is not agent-owned: either lets one agent write instructions for the others. Only an agent admin ends agent ownership (`PatchAgentContext`, `is_agent_owned: false`). A skill is its whole folder: the files beside `SKILL.md` are `model.AgentContextFile` rows (`skillfiles.go`), read from the sandbox only while the entry is agent-owned and written, never deleted, in the sandboxes a library skill is attached to. Their bytes are in no API response, and no request names a file path. A sandbox path that is deleted must pass `inSkillRoots`, and `AgentContext.SourcePath` is set only by the server.

- **Platform access.** An agent admin can give one agent the platform tools (`AgentSettings.PlatformAccess`, the Customize tab, `PUT /api/openhands/agents/:id/platform-access`). `prepareSandboxEnv` then writes `murdr_platform.ts`, whose tools call `/api/v1/agent/platform/*` (`pkg/handlers/api_agent_platform.go`) to list and create agents and to manage working groups. The agent acts with its owner's rights: the key carries the owner's id and role, a created agent belongs to the owner, and the working-group routes and agent roles need the owner to be an agent admin, as on the pages. `PlatformAccess` and `CreatedByAgentId` live in the settings JSON, which the browser sends on create and update, so `createOpenHandsAgentForUser` clears them and `UpdateOpenHandsAgent` keeps the stored values. Flag as high severity: a platform route that skips `loadPlatformAgent` (the `PlatformAccess` check) or, for groups and roles, the agent-admin check; any path that lets an agent, an owner or client-sent settings set `platform_access` or `created_by_agent_id`; a created agent that starts with platform access or with its creator's BYOK key; a platform route that deletes anything or touches secrets or credit limits; and a change that removes the per-agent creation cap (`platformAgentCreateLimit`). `RequireApiKey` caches the owner's role for 5 minutes, so an owner who loses agent-admin rights keeps them through an agent's key for that long; this holds for every agent route.

Also: sandbox processes run with `Timeout=0`; `waitHealthy` is a fast retry, not a slow poll; BYOK base URLs go through `normalizeBYOKBaseURL`; the warm pool syncs image IDs. The web search tool id must stay `murdr_websearch`: the instructions and the credit records name it.

## Style conventions to enforce

- **gorm chains:** each `.Where()` call on its own line, chained via `.` at line-end:
  ```go
  db.
    Where("org_id = ?", orgId).
    Where("created_at >= ?", startDate)
  ```
  `.Where()` calls should not share logic between them (an inline condition folding two filters into one `.Where()` is a style issue) — except where genuinely needed for complex logic, which is fine.

## General review priorities

- Don't flag missing error handling/validation for cases that can't occur — trust internal code and framework guarantees; only validate at real system boundaries (user input, external APIs, sandbox callbacks).
- Prefer flagging correctness bugs, tenancy/visibility gaps, credit-limit bypasses and job-queue return-value misuse over style nits.
- A new handler belongs in its own file under `pkg/handlers/` with its route registered in `pkg/router/router.go` — flag handlers added elsewhere or left unregistered.
- A new background worker should: define a channel constant in `pkg/queue/queue.go`, call `queue.Worker(...)` from its package, and be launched as a goroutine in `cmd/server/server.go` (`cmd/server/server_test.go` lists the workers that must start).

## Database rules (SQLite)

- **One writer.** Every transaction is `BEGIN IMMEDIATE`: it holds the write lock from its first line to commit. That is what serialises "check, then insert" code; there are no row locks and no advisory locks. Do not add `clause.Locking`.
- **Keep transactions short and local.** Never call a sandbox, an LLM, email or any other network service inside `db.Transaction`: every other writer waits (up to 10s, then fails with "database is locked"). Do the call after commit and undo on failure (see `CreateUserForOrg`).
- **Inside a transaction use only `tx`.** A statement on `database.DB` from inside the closure runs on another connection: a write waits for the lock the closure holds and then fails, and a read does not see the closure's uncommitted rows.
- **A lock that must outlive a transaction** is an in-process lock from `pkg/keylock` (see the run-launch lock in `pkg/agentruntime/stop.go`).
- **Times** are stored as UTC text and compared as text. Bind `time.Time` values (the driver converts them to UTC); do not use `now()` or build time strings by hand.
- **JSON columns** are `type:text`. Read with `col ->> 'key'`, write with `json_set` / `json_patch` / `json_remove`. A JSON boolean reads as 1 or 0; write one with `json(?)` and `"true"`/`"false"`, never a bound Go bool. Postgres operators (`::`, `||` on JSON, `- 'key'`, `ILIKE`, `DISTINCT ON`) do not exist; `-` on a JSON column silently does arithmetic.
- **Column types**: use `type:text` for strings and UUIDs. An unknown type name such as `string` gets numeric affinity and turns `"007"` into `7`. An auto-increment key must have no `type:` tag.
- **Duplicates**: detect with `database.IsUniqueViolation(err, "column", ...)`, not by matching error text.
- **Conversation search** (`pkg/model/agentmessagesearch.go`) is an FTS5 trigram index over prompts and finished assistant text, kept current by triggers on `agent_message_logs` and created by raw SQL in `MigrateAgentMessageSearch`. Its rows are keyed by `agent_message_search_docs.id`, never by the rowid of `agent_message_logs`, which a backup (`VACUUM INTO`) may renumber. Flag as high severity a change that indexes tool rows (their titles can hold secrets, and the page hides them), or a search that skips `loadOwnedAgent` or drops the agent or org filter.
- **Imported threads** (`pkg/model/agentthreadimport.go`, `POST /api/openhands/agents/:id/threads/import`): the page reads a claude.ai export in the browser (`frontend/agent/pages/claudeExport.js`) and sends conversations in batches; the server writes them as finished turns. Flag as high severity an import that writes a `pending` or `running` row (the run workers would pick it up), or that skips `loadOwnedAgent`. pi has no session for imported messages, so the first run in such a thread carries them in the prompt (`agentruntime.importedTranscriptPrompt`, cleared by `ImportContextPending`); keep that under the cap, because the prompt travels in one environment variable.
- `pkg/database/sqlite_test.go` pins the driver behaviour all of this relies on; run it after a driver upgrade.

## Tests

- Go: `make test`. Each package opens its own temporary SQLite file (`testhelper.InitializeTestDatabase`), so nothing needs to be started and packages run in parallel. Do not use `t.Parallel()` inside a package: tests share the global `database.DB`. Sandbox integration tests need `-tags=sandbox_integration`, a prepared engine and the agent image (`make test-sandbox-integration`).
- Front end: `make test-js` (vitest in `frontend/agent`).
