# tiga-bot

tiga-bot is a self-hosted harness for a team's custom agents. An admin sets up one instance, invites teammates, and everyone creates and runs agents from a web UI. Each agent is [pi](https://pi.dev) running in its own sandbox: a container on your own Docker engine, isolated with [gVisor](https://gvisor.dev/). tiga-bot provides:

- agent sandbox lifecycle: provision, warm pool, run, stop, recover, software updates
- delegation between agents, working groups with a shared board, agent memory and contexts
- per-agent secrets, bring-your-own-key models, a shared library of skills and instructions (Contexts) that also picks up the skills agents install for themselves, scheduled tasks and a shell
- an LLM proxy that keeps provider keys out of the sandboxes and records credit use with per-model pricing
- per-user and per-agent credit limits and a team-wide credit budget
- a web search tool (`tiga_websearch`, ScrapingBee; optional)

This revision runs locally with Docker Compose and uses Resend for email. Everything it stores is on local disk.

## Prerequisites

- **A machine for the stack and the sandboxes.** Everything runs on one Docker engine.
  - **Linux**: Docker Engine in its normal root mode (not rootless) with Compose v2. `make sandbox-host` installs gVisor into it.
  - **macOS**: [Lima](https://lima-vm.io/) (`brew install lima`) and the `docker` command-line client. gVisor needs Linux, so `make sandbox-host` creates a Lima VM with Docker and gVisor in it, and `make up` runs the stack there. The VM takes 4 CPUs, 12 GB of memory and up to 60 GB of disk by default (`LIMA_CPUS`, `LIMA_MEMORY_GB`, `LIMA_DISK_GB`).
  - Plan for up to 4 GB of memory per running agent.
- **LLM credentials**: an OpenAI API key for OpenAI models, and an AWS access key with Bedrock model access for Anthropic and xAI (Grok) models, which go through AWS Bedrock. Its IAM user needs `bedrock:InvokeModel` and `bedrock:InvokeModelWithResponseStream`. An OpenRouter API key is optional and adds the models listed under OpenRouter. You enter these in the app after you log in (step 8), not in `.env`.
- **[Resend](https://resend.com)** for email: an API key (`RESEND_API_KEY`) and a sender address on a domain verified in Resend (`EMAIL_SENDER`). Login codes and invites are emailed from it. Without a key, or when a send fails, the email is printed to the server log instead.
- **An https URL for the server** (`HOST`). People sign in through it: the stack runs in production mode, where the session cookie needs https. For a local install use a Cloudflare tunnel (below). Agent sandboxes do not use this URL; they call the server directly over a private network.
- **The agent image** (built once with `make build-agent-image`; no registry needed):
  - `make`
- Optional: a [ScrapingBee](https://www.scrapingbee.com/) key for web search (added in Settings, see step 8); Google or Microsoft OIDC clients for single sign-on.

## Quickstart

### 1. Configure

```bash
git clone <this repo> tiga-bot && cd tiga-bot
cp .env.example .env
```

Fill in the **Required** section of `.env`. Generate the three secrets:

```bash
openssl rand -base64 32   # COOKIE_SECRET
openssl rand -hex 16      # AES_SECRET
openssl rand -hex 32      # LLM_PROXY_TOKEN_SECRET
```

### 2. Get an https URL (Cloudflare tunnel)

The server listens on `127.0.0.1:3000`. Point an https URL at it and set `HOST` to that URL.

**Quick tunnel** (no Cloudflare account; the URL changes every time you restart it):

```bash
brew install cloudflared            # or see Cloudflare's docs for your OS
cloudflared tunnel --url http://localhost:3000
# prints https://<random-words>.trycloudflare.com -> put it in HOST
```

**Named tunnel** (stable hostname on a domain in your Cloudflare account):

```bash
cloudflared tunnel login
cloudflared tunnel create tiga-bot
cloudflared tunnel route dns tiga-bot bot.example.com
```

`~/.cloudflared/tiga-bot.yml`:

```yaml
tunnel: tiga-bot
credentials-file: /Users/you/.cloudflared/<tunnel-id>.json
ingress:
  - hostname: bot.example.com
    service: http://localhost:3000
  - service: http_status:404
```

Then run it with `make tunnel` (or `cloudflared tunnel --config ~/.cloudflared/tiga-bot.yml run tiga-bot`) and set `HOST` to `https://bot.example.com`.

If you change `.env` while the stack runs, apply it by running `make up` again.

### 3. Prepare the sandbox host

```bash
make sandbox-host
```

This installs a pinned gVisor release and registers it with Docker as the `runsc` runtime (`infra/gvisor/install.sh`). On Linux it asks for `sudo` and restarts Docker, which stops running containers. On macOS it first creates a Lima VM named `tiga-bot` with Docker in it, and installs gVisor there. It is safe to run again.

On a host with SELinux enforcing (Fedora, RHEL), also set `SANDBOX_SELINUX_DISABLE=true` in `.env`.

### 4. Build the agent image

Set `AGENT_IMAGE` in `.env` (the example value `tiga-bot-agent:v1` is fine), then:

```bash
make build-agent-image
```

This builds `infra/agent-base.Dockerfile` straight into the sandbox engine, for that engine's architecture. The server creates every sandbox from `AGENT_IMAGE` and finds the image there. To share an image through a registry instead, `make push-agent-image` pushes it for that one architecture, and `make push-agent-image-multiarch TAG=<tag>` pushes it for both amd64 and arm64 (slow; half the build runs under emulation). An engine that lacks the image pulls it by name. An image built for another architecture than the engine's is refused when a sandbox is created.

### 5. Start the stack

```bash
make up
```

This starts the server, on the sandbox engine. It is one process: it runs the database migrations, then the web server, the agent workers, the scheduler and the cron jobs. All data is in the `tigadata` volume, one SQLite file (see [Data and backups](#data-and-backups)). The server refuses to start if the engine has no gVisor runtime, and logs a warning if `AGENT_IMAGE` is missing. `make down` stops the stack; agent sandboxes keep running.

On macOS these commands run against the Lima VM. To use `docker` yourself against it, set `DOCKER_HOST=unix://$HOME/.lima/tiga-bot/sock/docker.sock`.

### 6. Create the first admin

Either set `BOOTSTRAP_ADMIN_EMAIL` (and optionally `BOOTSTRAP_ADMIN_NAME`, `BOOTSTRAP_ORG_NAME`) in `.env` before starting — the server creates the team and its admin on first start — or run:

```bash
docker compose exec server tiga-bot-server admin bootstrap --email you@example.com --name "Your Name" --org-name "My Team"
```

Bootstrap runs once; it refuses when the instance already has a team.

### 7. Log in

Open `HOST` (the public https URL, not `http://localhost:3000`: the containers run with `RUN_ENV=PRODUCTION`, so session cookies are `Secure` and need https). Enter your email; tiga-bot emails a login code from `EMAIL_SENDER`. Enter the code.

### 8. Add your provider keys

As an admin, open **Settings** and fill in **Provider keys**: the AWS access key ID and secret access key for Bedrock (Claude and Grok models), the OpenAI API key (GPT models and scheduled-run summaries), and optionally an OpenRouter API key (the models listed under OpenRouter in the model pickers). You only need the keys for the providers whose models you use. The keys are stored encrypted with `AES_SECRET` and are never shown again. Agents cannot call a provider until its key is set; a model call without one fails with a message that points here.

Web search is optional. To give agents the `tiga_websearch` tool, add a ScrapingBee API key in the same section. Agents get the tool from their next message; without the key they do not have it.

### 9. Invite a teammate

As an admin, open **Users** and use **Invite a user**. The invitee gets an email and signs in with their address and an emailed login code.

### 10. Create an agent

Open **Agents** and click **New Agent**, pick a model, and send it a prompt. Creating the agent starts its sandbox from `AGENT_IMAGE`.

## Manual end-to-end checklist

There is no automated end-to-end test of a real install. After setting one up, check each of these by hand:

- [ ] **Create an agent**: New Agent → it appears in the list and its page opens.
- [ ] **Run a prompt**: send a prompt; the reply streams into the thread and the agent's Usage tab shows credits.
- [ ] **Delegate**: in **Working Groups**, create a group with a lead and a specialist (give the specialist a role). Ask the lead to hand a task to the specialist; the specialist gets a "Task from …" thread and the lead's thread receives the result.
- [ ] **Board post**: in the group's board, post an update by hand, and ask an agent in the group to post one; both show on the board.
- [ ] **Scheduled task, run now**: on an agent's **Scheduled Tasks** tab, create a task and click its **Run now** (play) button; a run starts and finishes in a new thread.
- [ ] **Import conversations**: on an agent's **Customize** tab, choose the `conversations-000.zip` of a claude.ai export and click **Import**; the conversations appear as threads, and choosing the file again imports nothing new. Send a message in one and check the agent knows what was said before.

## How sandboxes are isolated

- Each sandbox is a container run by gVisor, which puts its own kernel between the agent's code and the host kernel.
- Each sandbox has its own network. The server joins every sandbox network; sandboxes cannot reach each other.
- A sandbox reaches the internet, the server's API and the LLM proxy. `sandboxd`, the daemon inside it that the server drives, has no password of its own, so that private network is what protects it.
- The server holds the Docker socket, which is full control of the engine. Do not share the engine with unrelated workloads.
- When a sandbox hits its 4 GB memory limit, gVisor stops and restarts the whole sandbox. Its files are kept; a run in progress fails with a message saying so.
- `SANDBOX_RUNTIME=runc` in `.env` runs sandboxes as plain containers, without gVisor. That is a weaker boundary; use it only where gVisor cannot run.

## Configuration

`.env.example` lists every variable the code reads, grouped as required, optional, and development/test, with what each one does. Docker Compose sets `RUN_ENV`, `TIGA_DATA_DIR` and `PORT` for the container itself.

## Data and backups

Everything tiga-bot stores is in the directory `TIGA_DATA_DIR` (`/data` in the container, on the `tigadata` volume; `./data` for a host run):

- `tiga.db`, one SQLite file with all the records. Two more files sit next to it while the server runs, `tiga.db-wal` and `tiga.db-shm`.

Back up with the server's own command, which is safe while it is running:

```bash
docker compose exec server tiga-bot-server admin backup /data/backup-$(date +%F).db
docker compose cp server:/data/backup-$(date +%F).db .
```

Do not copy `tiga.db` from a running server: recent writes are still in the `-wal` file and the copy can be inconsistent. To restore, stop the server, replace `tiga.db` with a backup, delete `tiga.db-wal` and `tiga.db-shm`, and start again. Sandboxes belong to the instance id stored in the database, so they stay attached after a restore.

### Upgrading from a version that used Postgres

Earlier versions stored data in a Postgres container. There is no import: this version starts with an empty database, and you create the first admin again (step 6). After upgrading:

- `make up` and `make dev` remove the old `postgres` container. Its volume (`tiga-bot_pgdata`) is kept; delete it with `docker volume rm tiga-bot_pgdata` once you no longer need the old data.
- Sandboxes created by the old version are not known to the new database and are not cleaned up. List them with `docker ps -a --filter label=tiga.sandbox` and remove them and their `tiga-sbx-*` networks by hand.
- `PG_CONN`, `POSTGRES_*`, `PG_MAX_CONN`, `PG_TEST_CONN` and `PG_TEST_ADMIN_CONN` in `.env` are no longer read.

## The daemon inside a sandbox

Every sandbox runs `sandboxd` (`cmd/sandboxd`), which the server uses to run commands and to read and write files there. It is built from this repository into the agent image, and the image carries a `tiga.sandboxd.api` label that says which version of its API it speaks.

A sandbox keeps the image it was created from. After an update of tiga-bot that changes that API, rebuild the image with `make build-agent-image` before starting the stack. The server refuses to create a sandbox from an image without the right label. At start, the server replaces existing sandboxes whose image lacks it with new ones from the current image: **the files in a replaced sandbox are lost**. A sandbox whose own image is still the old one is left in place, and its runs fail with a message that names the image, until the image is rebuilt.

## The agent program: pi

Every agent runs on [pi](https://pi.dev). A reply appears in the web UI while it is written. The image installs a pinned version (`PI_VERSION` in `infra/agent-base.Dockerfile`, which must equal `PiVersion` in `pkg/agentruntime/pirun.go`); to move to a new pi release, change both and rebuild the image.

A sandbox keeps the image it was created from. A sandbox whose image has no pi, or an older one, is brought up to date in place:

- A sandbox with no pi installs the pinned version at the start of its next run. That run takes some seconds longer, once.
- **Update sandbox software** under **Settings** (admin) installs the pinned version in every sandbox, along with system and language package upgrades.

The image also carries a headless Chromium and the Playwright CLI (`playwright-cli`), which an agent uses through the `playwright-cli` skill. Existing sandboxes get the browser only by being rebuilt.

### Upgrading from a version that ran opencode

- Conversations that ran on opencode continue on pi. Their messages stay in the UI, but the agent does not remember the earlier turns of that conversation. Agent memory files are unaffected.
- The Sub-Agents card is gone; pi has no subagents. Delegation between agents in a working group is unchanged.
- The image no longer contains opencode, the Claude Code CLI or the OpenHands CLI. Existing sandboxes keep whatever their image had.
- `OPENCODE_FORK_DIR` in `.env` and the `opencode-linux-*` binaries in `infra/dist/` are no longer used and can be deleted.

## Development

### The stack with live reload

```bash
make dev                          # the stack, with the server under air
make logs                         # follow the server log from another terminal
```

`make dev` runs the same containers as `make up`, on the same engine, but the server runs from your source tree (`docker-compose.dev.yml`). Save a Go file and [air](https://github.com/air-verse/air) rebuilds and restarts the binary inside its container, in a few seconds. The restart interrupts the agent runs in progress; the server picks them up again when it starts. The container stays up, so the sandbox networks are left alone, and sandboxes reach the server the same way as in production. The first start compiles every dependency and takes a minute or two; later starts reuse the build cache.

The containers run with `RUN_ENV=DEV`:

- Open `http://localhost:3000`. No https URL or tunnel is needed, and `HOST` is set to that address (override it with `DEV_HOST`).
- Login codes are printed in the server log instead of emailed.
- Pug views are read from disk, and the CSS and the Vue app are rebuilt on each page load, so a front-end change needs only a browser reload.
- To create the first admin, set `BOOTSTRAP_*` in `.env` or run `docker compose exec server go run ./cmd/server admin bootstrap --email you@example.com --name "Your Name" --org-name "My Team"`.

Things to know:

- The source tree is mounted read-only and air polls it for changes, because file events do not cross from macOS into the Lima VM.
- Files in `pkg/static/files` are copied into the container before each Go build, so a new image or icon shows up after the next rebuild (`docker compose restart server` forces one).
- The container has its own Linux `node_modules`, built into the dev image. After changing `frontend/package-lock.json`, run `make dev` again to rebuild it.
- A change to `.env` or to `infra/dev/air-*.toml` needs `make dev` again or `docker compose restart server`.
- `make dev` and `make up` share containers and data. Running one replaces the other's server; `make down` stops either.

### The binaries on the host

Run the binaries on the host with live reload:

```bash
make run-web                      # server, via ./bin/air (runs the database migrations)
```

`make run-web` uses [air](https://github.com/air-verse/air) from `./bin/air`. Install it with `go install github.com/air-verse/air@latest`, then copy or link the binary to `bin/air`.

A server run on the host is not on the sandbox networks. With `SANDBOX_RUNTIME` set it still drives sandboxes, through a port published on the engine's loopback, but those sandboxes call back over `HOST` and `LLM_PROXY_PUBLIC_URL`, which must then be public URLs. Leave `SANDBOX_RUNTIME` empty to work on the app without sandboxes.

For host runs the database is `./data/tiga.db` (set `TIGA_DATA_DIR` to move it). Set `RUN_ENV=DEV` (with `PRODUCTION` the session cookie is `Secure`, so signing in over `http://localhost` fails). The server migrates the database when it starts, and with `BOOTSTRAP_*` set it then creates the first admin. With `RUN_ENV=DEV` the server rebuilds the CSS and the Vue app on request (needs `cd frontend && npm ci`), serves files from disk, and logs login codes instead of emailing them.

Tests:

```bash
make test                         # Go tests; each package uses its own temporary SQLite file
make test-js                      # front-end tests (vitest)
make test-sandbox-integration     # real sandboxes; needs `make sandbox-host` and the agent image
```

Repository layout: `cmd/` (server, and sandboxd, which is built into the agent image), `pkg/` (Go packages; `pkg/agentruntime` runs agents and their sandboxes, `pkg/sandboxd` is the daemon inside each sandbox), `frontend/agent` (the Vue app), `pkg/views` (Pug pages), `infra/` (the agent image and the gVisor installer).

### The iOS app

A native iPhone client (sign in, agent list, chat) lives in `ios/`. It talks to the same server and needs no server changes; see [ios/README.md](ios/README.md).

## License

tiga-bot is licensed under the [Apache License, Version 2.0](LICENSE).
