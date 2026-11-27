# tiga-bot

tiga-bot is a self-hosted harness for a team's custom agents. An admin sets up one instance, invites teammates, and everyone creates and runs agents from a web UI. Each agent is [opencode](https://opencode.ai) or [pi](https://pi.dev) running in its own sandbox: a container on your own Docker engine, isolated with [gVisor](https://gvisor.dev/). tiga-bot provides:

- agent sandbox lifecycle: provision, warm pool, run, stop, recover, opencode updates
- delegation between agents, working groups with a shared board, agent memory and contexts
- per-agent secrets, bring-your-own-key models, plugins (skill zip upload), scheduled tasks and a shell
- an LLM proxy that keeps provider keys out of the sandboxes and records credit use with per-model pricing
- per-user and per-agent credit limits and a team-wide credit budget
- a web search tool (`tiga_websearch`, ScrapingBee; optional)

This revision runs locally with Docker Compose and assumes AWS for email and file storage.

## Prerequisites

- **A machine for the stack and the sandboxes.** Everything runs on one Docker engine.
  - **Linux**: Docker Engine in its normal root mode (not rootless) with Compose v2. `make sandbox-host` installs gVisor into it.
  - **macOS**: [Lima](https://lima-vm.io/) (`brew install lima`) and the `docker` command-line client. gVisor needs Linux, so `make sandbox-host` creates a Lima VM with Docker and gVisor in it, and `make up` runs the stack there. The VM takes 4 CPUs, 12 GB of memory and up to 60 GB of disk by default (`LIMA_CPUS`, `LIMA_MEMORY_GB`, `LIMA_DISK_GB`).
  - Plan for up to 4 GB of memory per running agent.
- **LLM credentials**: an OpenAI API key for OpenAI models; Anthropic and xAI (Grok) models go through AWS Bedrock, so the AWS account below needs Bedrock model access for them.
- **AWS**, all in **us-east-1** (the region is fixed in this revision):
  - an **S3 bucket** for uploaded plugin zips (`S3_BUCKET`)
  - a **verified SES sender**: an address or domain verified in SES (`EMAIL_SENDER`). Login codes and invites are emailed from it. While your SES account is in the SES sandbox, every recipient must be verified too.
  - an access key whose IAM user may `s3:GetObject`/`s3:PutObject` on the bucket, `ses:SendEmail`, and `bedrock:InvokeModel`/`bedrock:InvokeModelWithResponseStream`
- **An https URL for the server** (`HOST`). People sign in through it: the stack runs in production mode, where the session cookie needs https. For a local install use a Cloudflare tunnel (below). Agent sandboxes do not use this URL; they call the server directly over a private network.
- **The agent image** (built once with `make build-agent-image`; no registry needed):
  - a checkout of the opencode fork ([anomalyco/opencode](https://github.com/anomalyco/opencode)) and [bun](https://bun.sh), to build the opencode binary the image ships. Building the image requires read access to that fork.
  - `make` and `python3`
- Optional: a [ScrapingBee](https://www.scrapingbee.com/) key for web search; Google or Microsoft OIDC clients for single sign-on.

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
make build-agent-image OPENCODE_FORK_DIR=/path/to/opencode-fork
```

This builds the opencode binary from the fork and builds `infra/agent-base.Dockerfile` straight into the sandbox engine, for that engine's architecture. The server creates every sandbox from `AGENT_IMAGE` and finds the image there. To share an image through a registry instead, `make push-agent-image` pushes it for that one architecture, and `make push-agent-image-multiarch TAG=<tag>` pushes it for both amd64 and arm64 (slow; half the build runs under emulation). An engine that lacks the image pulls it by name. An image built for another architecture than the engine's is refused when a sandbox is created.

### 5. Start the stack

```bash
make up
```

This starts Postgres, Redis, the background service (it runs the database migrations first) and the web server, on the sandbox engine. Postgres and Redis are not published on the host. The service refuses to start if the engine has no gVisor runtime, and logs a warning if `AGENT_IMAGE` is missing. `make down` stops the stack; agent sandboxes keep running.

On macOS these commands run against the Lima VM. To use `docker` yourself against it, set `DOCKER_HOST=unix://$HOME/.lima/tiga-bot/sock/docker.sock`.

### 6. Create the first admin

Either set `BOOTSTRAP_ADMIN_EMAIL` (and optionally `BOOTSTRAP_ADMIN_NAME`, `BOOTSTRAP_ORG_NAME`) in `.env` before starting — the server creates the team and its admin on first start — or run:

```bash
docker compose exec server admin bootstrap --email you@example.com --name "Your Name" --org-name "My Team"
```

Bootstrap runs once; it refuses when the instance already has a team.

### 7. Log in

Open `HOST` (the public https URL, not `http://localhost:3000`: the containers run with `RUN_ENV=PRODUCTION`, so session cookies are `Secure` and need https). Enter your email; tiga-bot emails a login code from `EMAIL_SENDER`. Enter the code.

### 8. Invite a teammate

As an admin, open **Users** and use **Invite a user**. The invitee gets an email and signs in with their address and an emailed login code.

### 9. Create an agent

Open **Agents** and click **New Agent**, pick a model, and send it a prompt. Creating the agent starts its sandbox from `AGENT_IMAGE`.

## Manual end-to-end checklist

There is no automated end-to-end test of a real install. After setting one up, check each of these by hand:

- [ ] **Create an agent**: New Agent → it appears in the list and its page opens.
- [ ] **Run a prompt**: send a prompt; the reply streams into the thread and the agent's Usage tab shows credits.
- [ ] **Delegate**: in **Working Groups**, create a group with a lead and a specialist (give the specialist a role). Ask the lead to hand a task to the specialist; the specialist gets a "Task from …" thread and the lead's thread receives the result.
- [ ] **Board post**: in the group's board, post an update by hand, and ask an agent in the group to post one; both show on the board.
- [ ] **Scheduled task, run now**: on an agent's **Scheduled Tasks** tab, create a task and click its **Run now** (play) button; a run starts and finishes in a new thread.
- [ ] **Shell**: on an agent's page, use **Run Command** and run `ls /home/workspace`; the output shows.

## How sandboxes are isolated

- Each sandbox is a container run by gVisor, which puts its own kernel between the agent's code and the host kernel.
- Each sandbox has its own network. The server and the service join every sandbox network; sandboxes cannot reach each other.
- A sandbox reaches the internet, the server's API and the LLM proxy. `sandboxd`, the daemon inside it that the server drives, has no password of its own, so that private network is what protects it.
- The server and the service hold the Docker socket, which is full control of the engine. Do not share the engine with unrelated workloads.
- When a sandbox hits its 4 GB memory limit, gVisor stops and restarts the whole sandbox. Its files are kept; a run in progress fails with a message saying so.
- `SANDBOX_RUNTIME=runc` in `.env` runs sandboxes as plain containers, without gVisor. That is a weaker boundary; use it only where gVisor cannot run.

## Configuration

`.env.example` lists every variable the code reads, grouped as required, optional, and development/test, with what each one does. Docker Compose sets `RUN_ENV`, `PG_CONN`, `REDIS`, `PORT` and `SERVICE_PORT` for the containers itself.

`docker compose --profile llmproxy up` also starts `cmd/llmproxy`, a standalone LLM proxy with a static bearer token (`LLM_PROXY_TOKEN`). Agents do not need it; the server's proxy at `$HOST/llm-proxy` is the one they use.

## The daemon inside a sandbox

Every sandbox runs `sandboxd` (`cmd/sandboxd`), which the server uses to run commands and to read and write files there. It is built from this repository into the agent image, and the image carries a `tiga.sandboxd.api` label that says which version of its API it speaks.

A sandbox keeps the image it was created from. After an update of tiga-bot that changes that API, rebuild the image with `make build-agent-image` before starting the stack. The server refuses to create a sandbox from an image without the right label. At start, the service replaces existing sandboxes whose image lacks it with new ones from the current image: **the files in a replaced sandbox are lost**. A sandbox whose own image is still the old one is left in place, and its runs fail with a message that names the image, until the image is rebuilt.

## Agent runners: opencode and pi

An agent runs on one of two agent programs, chosen under **Set Model > Agent harness**:

- **OpenCode** (the default) shows each reply when it is complete.
- **Pi** shows a reply while it is written and starts faster. The image installs a pinned version (`PI_VERSION` in `infra/agent-base.Dockerfile`, which must equal `PiVersion` in `pkg/agentruntime/pirun.go`).

Both use the same models, the LLM proxy, the same tools (memory, web search, board, delegation), skills and instructions, and an agent keeps its memory when it changes runner. A conversation stays on the runner it started with, because each runner keeps the conversation history in its own store; new conversations use the agent's current runner.

A sandbox created from an image without pi cannot run it: the run fails with a message that says so. As an admin, run **Update sandbox software** under **Settings** to install pi in existing sandboxes, or rebuild them from the current image.

The image also carries a headless Chromium and the Playwright CLI (`playwright-cli`), which both runners can use through the `playwright-cli` skill. Existing sandboxes get the browser only by being rebuilt.

## Updating opencode in existing sandboxes

A sandbox keeps the image it was created from. To roll a new opencode build into existing sandboxes, run `make push-opencode` (uploads the binary to `S3_BUCKET`), then, as an admin, run **Update opencode** under **Settings** (it calls `POST /api/admin/update-opencode`). Rebuild the image with `make build-agent-image` so new sandboxes get it too.

## Development

### The stack with live reload

```bash
make dev                          # the stack, with the server and service under air
make logs                         # follow the server and service logs from another terminal
```

`make dev` runs the same four containers as `make up`, on the same engine, but the server and the service run from your source tree (`docker-compose.dev.yml`). Save a Go file and [air](https://github.com/air-verse/air) rebuilds and restarts that binary inside its container, in a few seconds. The containers stay up, so Postgres, Redis and the sandbox networks are left alone, and sandboxes reach the server the same way as in production. The first start compiles every dependency and takes a minute or two; later starts reuse the build cache.

The containers run with `RUN_ENV=DEV`:

- Open `http://localhost:3000`. No https URL or tunnel is needed, and `HOST` is set to that address (override it with `DEV_HOST`).
- Login codes are printed in the server log instead of emailed.
- Pug views are read from disk, and the CSS and the Vue app are rebuilt on each page load, so a front-end change needs only a browser reload.
- To create the first admin, set `BOOTSTRAP_*` in `.env` or run `docker compose exec server go run ./cmd/admin bootstrap --email you@example.com --name "Your Name" --org-name "My Team"`.

Things to know:

- The source tree is mounted read-only and air polls it for changes, because file events do not cross from macOS into the Lima VM.
- Files in `pkg/static/files` are copied into the container before each Go build, so a new image or icon shows up after the next rebuild (`docker compose restart server` forces one).
- The container has its own Linux `node_modules`, built into the dev image. After changing `frontend/package-lock.json`, run `make dev` again to rebuild it.
- A change to `.env` or to `infra/dev/air-*.toml` needs `make dev` again or `docker compose restart server service`.
- `make dev` and `make up` share containers and data. Running one replaces the other's server and service; `make down` stops either.

### The binaries on the host

Run the binaries on the host with live reload:

```bash
make test-db                      # Postgres :5444 and Redis :63333 for tests
make run-service                  # background service (runs the database migrations)
make run-web                      # server, via ./bin/air
```

`make run-web` and `make run-service` use [air](https://github.com/air-verse/air) from `./bin/air`. Install it with `go install github.com/air-verse/air@latest`, then copy or link the binary to `bin/air`.

A server or service run on the host is not on the sandbox networks. With `SANDBOX_RUNTIME` set it still drives sandboxes, through a port published on the engine's loopback, but those sandboxes call back over `HOST` and `LLM_PROXY_PUBLIC_URL`, which must then be public URLs. Leave `SANDBOX_RUNTIME` empty to work on the app without sandboxes.

For host runs, point `PG_CONN` and `REDIS` in `.env` at your own Postgres and Redis, and set `RUN_ENV=DEV` (with `PRODUCTION` the session cookie is `Secure`, so signing in over `http://localhost` fails). On a fresh database start `make run-service` first and let it finish its migrations before `make run-web`: the server does not migrate, and with `BOOTSTRAP_*` set it creates the first admin at start, which needs the tables. With `RUN_ENV=DEV` the server rebuilds the CSS and the Vue app on request (needs `cd frontend && npm ci`), serves files from disk, and logs login codes instead of emailing them.

Tests:

```bash
make test                         # Go tests, sequential, against the test DB
make test-js                      # front-end tests (vitest)
make test-sandbox-integration     # real sandboxes; needs `make sandbox-host` and the agent image
```

Repository layout: `cmd/` (server, service, admin, llmproxy, and sandboxd, which is built into the agent image), `pkg/` (Go packages; `pkg/agentruntime` runs agents and their sandboxes, `pkg/sandboxd` is the daemon inside each sandbox), `frontend/agent` (the Vue app), `pkg/views` (Pug pages), `infra/` (the agent image and the gVisor installer).

## License

tiga-bot is licensed under the [Apache License, Version 2.0](LICENSE).
