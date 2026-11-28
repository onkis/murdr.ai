# AGENTS.md

Context for AI code review on this repository (tiga-bot — a self-hosted harness for a team's custom agents, which run in gVisor sandboxes on the instance's own Docker engine).

## Architecture

Go backend split into two processes sharing one PostgreSQL database and one Redis instance:

- **Web server** (`cmd/server`) — Fiber HTTP server serving the agents Vue app (`frontend/agent`), Pug pages (`pkg/views`), the REST API and the LLM proxy (`/llm-proxy/*`, `pkg/llmproxy` with `tigabackend`).
- **Background service** (`cmd/service`) — runs `model.AutoMigrate`, then the agent workers (`pkg/agentruntime`), the scheduled-task runner (`pkg/agentscheduler`) and the cron jobs (`pkg/cronjobs`).
- `cmd/admin` holds instance commands (`admin bootstrap`); `cmd/llmproxy` is an optional standalone proxy with static tokens.

Request flow: Fiber middleware (`pkg/router/router.go`) → `middleware.RequiresUser` reads the session cookie and populates `c.Locals` with `user_id`, `org_id` and the role booleans → role middleware (`RequiresUserIsAdmin`, agent-admin checks) gates routes → handlers in `pkg/handlers/` query `database.DB` (package-level `*gorm.DB`).

Agent sandboxes call back to `/api/v1/agent/*` with their per-agent key in the `X-Tiga-Auth` header (`middleware.RequireApiKey`, restricted to the agent routes) and reach the LLM proxy with a token derived from `LLM_PROXY_TOKEN_SECRET`. Under docker compose a sandbox calls the server directly at `http://tiga-server:3000` over its own network; a server run outside compose is reached over the public URLs `HOST` and `LLM_PROXY_PUBLIC_URL` instead.

Async work flows through `pkg/queue/`: producers call `queue.PushJob(channelName, ...)`; consumers call `queue.Worker(channelName, pollInterval, numWorkers, workFunc)`, which claims rows via `SELECT ... FOR UPDATE SKIP LOCKED`. Workers must return `nil` (success), an error (failed), or `queue.ErrTryLater` (reset to pending for retry) — anything else is a bug.

## Tenancy and visibility — the most important thing to check

An instance has one team (one `orgs` row), but every query on org-owned data still scopes by `org_id` from the session or the agent key. **A query on org-owned data that is missing an `org_id` filter is a data leak — flag it as a high-severity bug, not a style nit.** Within the team, agents follow ownership and visibility rules (owner, agent admins, working-group sharing); a handler that skips those checks is also a high-severity bug.

Credit limits (per-user, per-agent, and the org's max credit budget) are checked as a running-sum crossing; a spend path that bypasses them is a bug.

## Sandboxes — do not regress

Sandbox lifecycle is in `pkg/agentruntime/dockersandbox.go`. Inside every sandbox runs `sandboxd` (`cmd/sandboxd`, `pkg/sandboxd`), our own daemon: it runs commands and reads and writes files for the server. The server's client for it is `pkg/agentruntime/sandboxclient.go`, a thin layer on resty. `pkg/sandboxd/api` holds the wire types both sides import; change the API there, and bump `APIVersion` and the image label (`tiga.sandboxd.api` in `infra/agent-base.Dockerfile`) when a change is not backward compatible.

- **One network per sandbox.** `sandboxd` has no authentication, so its network is its only guard. A change that puts two sandboxes on one network, or publishes port 8080 on anything but the engine's loopback, lets one agent run commands in another — flag it as high severity.
- **Fixed addresses** for the server, the service and the sandbox on each network, and the server's address passed to the sandbox as an extra hosts entry. Docker's name lookup does not work under gVisor, and Docker reassigns dynamic addresses after a restart.
- **DNS** is written by the image entrypoint from `SANDBOX_DNS` on every start; Docker rewrites `resolv.conf` each time.
- **The `runsc` runtime is registered with `--overlay2=none`** (`infra/gvisor/install.sh`); without it a sandbox loses its files when it stops.
- **`restart=always`** on every sandbox, and the server and service rejoin sandbox networks at startup (`ReconcileSandboxNetworks`), because `docker compose up` replaces their containers.
- **The reaper only deletes this instance's sandboxes** (the `tiga.instance` label) and nothing when the list of names in use cannot be read.
- A process that `sandboxd` no longer knows means the sandbox restarted (under gVisor, usually the memory limit); `finalizeExit` records that as a failed run. `sandboxd` keeps a finished process for a day for this reason.
- **A sandbox keeps the image it was created from**, and so the `sandboxd` it was created with. The server refuses an image without the `tiga.sandboxd.api` label, and the service replaces sandboxes that lack it at start (`RecreateLegacySandboxes`); their files are lost.
- **`sandboxd` uses only the Go standard library**, so the image build downloads nothing for it. Keep it that way.
- **Model provider keys are per org.** A team admin enters the AWS (Bedrock), OpenAI and OpenRouter keys on the Settings page; they are stored encrypted in `orgs.provider_credentials` (`pkg/model/orgcredentials.go`) and the proxy reads them for each request through `Backend.ProviderCredentials`. The server has no fallback keys: an org without a key gets a 403 that points at Settings. Flag as high severity a change that returns a key or its ciphertext from any API (the org JSON hides the column with `json:"-"`; the credentials routes return last-4 hints only), that lets a non-admin or another org reach the credentials routes, or that makes `tigabackend` fall back to the environment or the instance's AWS role. The shared Bedrock client is built with anonymous credentials for that last reason. `EnvCredentials` is for the standalone `cmd/llmproxy` only. S3 and SES still use the server's own AWS credentials. An `openrouter/<author>/<slug>` model goes to OpenRouter unchanged (`pkg/llmproxy/openrouter.go`) and is charged from the dollar cost OpenRouter reports (`Usage.CostUSD`, 1 USD = 1000 credits), not from the price table in `pkg/ai`; the model pickers head every model by whose key it uses (`KEY_PROVIDERS` in `frontend/agent/pages/models.js`).
- **The terminal.** `sandboxd` also holds one interactive shell per sandbox on a pseudo-terminal (`/v1/terminals`, `pkg/sandboxd/terminal.go`); it runs on with nobody attached, and attaching is an HTTP upgrade to raw bytes. The browser reaches it only through the WebSocket relay `handlers.OpenHandsAgentTerminal`, which is a root shell for whoever passes its checks. Flag as high severity a change that removes `loadOwnedAgent` or the origin check from the relay, or the periodic `canStillAccessAgent` check that ends a terminal whose user lost access. Nothing may log what is typed or printed: it contains credentials. The routes were added without a new `APIVersion`, so a sandbox created before them answers 404 and the page says so (`ErrTerminalUnsupported`).

Also: sandbox processes run with `Timeout=0`; `waitHealthy` is a fast retry, not a slow poll; BYOK base URLs go through `normalizeBYOKBaseURL`; the warm pool syncs image IDs. The web search tool id must stay `tiga_websearch`: the instructions and the credit records name it.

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
- A new background worker should: define a channel constant in `pkg/queue/queue.go`, call `queue.Worker(...)` from its package, and be launched as a goroutine in `cmd/service/service.go`.

## Tests

- Go: `make test` (sequential; Postgres test DB on :5444, Redis on :63333 — `make test-db` starts them). Sandbox integration tests need `-tags=sandbox_integration`, a prepared engine and the agent image (`make test-sandbox-integration`).
- Front end: `make test-js` (vitest in `frontend/agent`).
