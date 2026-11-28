##############
# Docker Commands
##############

# Agent sandboxes are containers run under gVisor on the same Docker engine as
# the stack. gVisor needs Linux, so on macOS that engine lives in a Lima VM
# ($(LIMA_VM)) and the targets below that touch it set DOCKER_HOST to the VM's
# socket. On Linux they use your normal Docker. Set SANDBOX_DOCKER_HOST yourself
# to point them at another engine.
LIMA_VM        ?= tiga-bot
LIMA_CPUS      ?= 4
LIMA_MEMORY_GB ?= 12
LIMA_DISK_GB   ?= 60
UNAME_S := $(shell uname -s)
ifeq ($(UNAME_S),Darwin)
SANDBOX_DOCKER_HOST ?= unix://$(HOME)/.lima/$(LIMA_VM)/sock/docker.sock
endif
# Prefix for a docker command that must run on the sandbox engine.
ENGINE = $(if $(SANDBOX_DOCKER_HOST),DOCKER_HOST=$(SANDBOX_DOCKER_HOST) ,)

# One-time setup of the engine that runs sandboxes: installs gVisor and registers
# it with Docker (infra/gvisor/install.sh). On macOS it first creates the Lima VM
# with root-mode Docker. Safe to run again, for example after bumping gVisor.
.PHONY: sandbox-host
sandbox-host:
ifeq ($(UNAME_S),Darwin)
	@command -v limactl >/dev/null || { echo "limactl not found; install Lima first: brew install lima"; exit 1; }
	@if limactl list -q | grep -qx "$(LIMA_VM)"; then \
		limactl list --format '{{.Status}}' "$(LIMA_VM)" | grep -qx Running || limactl start "$(LIMA_VM)"; \
	else \
		limactl start --name "$(LIMA_VM)" --cpus $(LIMA_CPUS) --memory $(LIMA_MEMORY_GB) --disk $(LIMA_DISK_GB) --tty=false template://docker-rootful; \
	fi
	limactl shell "$(LIMA_VM)" sudo bash -s < infra/gvisor/install.sh
else
	sudo bash infra/gvisor/install.sh
endif

# Starts the Lima VM if it is stopped (macOS only; nothing to do on Linux).
.PHONY: sandbox-host-up
sandbox-host-up:
ifeq ($(UNAME_S),Darwin)
	@limactl list -q 2>/dev/null | grep -qx "$(LIMA_VM)" || { echo "No Lima VM named $(LIMA_VM). Run 'make sandbox-host' first."; exit 1; }
	@limactl list --format '{{.Status}}' "$(LIMA_VM)" | grep -qx Running || limactl start "$(LIMA_VM)"
endif

# Runs the whole stack (postgres, redis, server, service) from docker-compose.yml
# on the sandbox engine. On macOS, Lima forwards the server's port to this Mac.
.PHONY: up
up: sandbox-host-up
	$(ENGINE)docker compose up --build

# Stops the stack. Sandboxes keep running; they belong to agents, not to compose.
.PHONY: down
down:
	$(ENGINE)docker compose down

# Development stack: the same four containers, but the server and the service
# run from the mounted source tree under air (docker-compose.dev.yml). Saving a
# Go file rebuilds and restarts that binary inside its container in a few
# seconds; Postgres, Redis and the sandboxes are left alone. RUN_ENV is DEV, so
# sign in at http://localhost:3000 and read the login code from the server log.
# frontend/node_modules must exist as a mount point; a volume covers it.
DEV_COMPOSE = $(ENGINE)docker compose -f docker-compose.yml -f docker-compose.dev.yml

.PHONY: dev
dev: sandbox-host-up
	@mkdir -p frontend/node_modules
	$(DEV_COMPOSE) up --build

# Follows the server and service logs of a running stack (either mode).
.PHONY: logs
logs:
	$(ENGINE)docker compose logs -f --tail 100 server service

# Test database and Redis for `make test` (Postgres on :5444, Redis on :63333).
.PHONY: test-db
test-db:
	docker compose -f docker-compose-unit-test.yml up -d

##############
# Utility Commands
##############
.PHONY: clean
clean:
	rm -rf pkg/static/files/dist/
	rm -rf build/*

# Partial-clean exists to be used by the run commands.
.PHONY: partial-clean
partial-clean:
	rm -rf pkg/static/files/dist/

# A named Cloudflare tunnel that serves HOST for local development; see readme.md.
CLOUDFLARED_CONFIG ?= $(HOME)/.cloudflared/tiga-bot.yml
CLOUDFLARED_TUNNEL ?= tiga-bot

.PHONY: tunnel
tunnel:
	cloudflared tunnel --config $(CLOUDFLARED_CONFIG) run $(CLOUDFLARED_TUNNEL)

##############
# Go Commands
##############
.PHONY: run-web
run-web: partial-clean
	./bin/air -c .air.toml

.PHONY: run-service
run-service: partial-clean
	./bin/air -c .air-service.toml

.PHONY: test
test:
	go test -p 1 -cover ./pkg/ai ./pkg/util ./pkg/model ./pkg/handlers ./pkg/queue ./pkg/llmproxy/... ./cmd/llmproxy ./pkg/agentruntime ./pkg/sandboxd ./pkg/oidcauth ./pkg/setup ./pkg/middleware ./pkg/router ./pkg/agentscheduler ./pkg/creditusage ./pkg/cronjobs ./cmd/service

# Runs the whole pkg/agentruntime suite with the integration tag: real sandboxes
# on the sandbox engine plus the package's unit tests. Needs `make sandbox-host`
# and `make build-agent-image` first, and AGENT_IMAGE in .env. The tests run on
# this machine and reach each sandbox through a port published on the engine's
# loopback. SANDBOX_RUNTIME picks the runtime (default runsc; runc to compare).
# LOG_LEVEL=info (default) prints progress lines and a summary table; log.Printf
# output goes to tmp/sandbox-integration/<run>/run.log. LOG_LEVEL=debug also
# prints it on screen.
LOG_LEVEL ?= info
SANDBOX_RUNTIME ?= runsc
.PHONY: test-sandbox-integration
test-sandbox-integration: sandbox-host-up
	$(ENGINE)SANDBOX_RUNTIME=$(SANDBOX_RUNTIME) SANDBOX_INTEGRATION_LOG_LEVEL=$(LOG_LEVEL) go test -tags=sandbox_integration ./pkg/agentruntime -count=1 -v -timeout=15m

.PHONY: update-go
update-go:
	go get -u ./...
	go mod tidy

GIT_SHA := $(shell git rev-parse --short=7 HEAD)

# Docker images for the server, the background service and the standalone LLM
# proxy. The server image builds the front-end assets itself, so a stale local
# pkg/static/files/dist can never be embedded (.dockerignore keeps it out too).
.PHONY: build
build:
	docker build -f Dockerfile.server -t tiga-bot-server:$(GIT_SHA) .
	docker build -f Dockerfile.service -t tiga-bot-service:$(GIT_SHA) .
	docker build -f Dockerfile.llmproxy -t tiga-bot-llmproxy:$(GIT_SHA) .

.PHONY: build-llmproxy
build-llmproxy:
	go build -o bin/llmproxy ./cmd/llmproxy

##############
# Front End Commands
##############

# Rebuilds every front-end asset from scratch; partial-clean first, so nothing
# stale is left in pkg/static/files/dist for go:embed to pick up.
.PHONY: build-assets
build-assets: partial-clean build-css build-js

.PHONY: build-css
build-css:
	node ./frontend/node_modules/.bin/tailwindcss -c ./frontend/tailwind/tailwind.config.js -i ./frontend/tailwind/core.css -o ./pkg/static/files/dist/app.css

.PHONY: build-js
build-js: lint
	node frontend/agent/esbuild.js
	uuidgen | tr -d '\n' > ./pkg/static/files/dist/agent/build_id

.PHONY: lint
lint:
	cd frontend && ./node_modules/.bin/eslint .

.PHONY: test-js
test-js:
	cd frontend/agent && ../node_modules/.bin/vitest run --config vitest.config.js

##############
# Agent image
##############

# Reads KEY from the environment, else from .env (KEY=value or KEY="value").
dotenv = $(or $($(1)),$(shell sed -n 's/^$(1)=//p' .env 2>/dev/null | tail -n 1 | tr -d '"'"'"' '))

# The agent sandbox image. AGENT_IMAGE (environment or .env) names it, e.g.
# tiga-bot-agent:v1; the server creates every sandbox from that same name, so
# set it once in .env.
#
# build-agent-image builds the image straight into the sandbox engine, for that
# engine's architecture. The server finds it there, so no registry is involved.
# After a rebuild, new sandboxes use the new image; the hourly pool sync replaces
# warm sandboxes made from the old one. Existing agents keep their sandbox.
#
# push-agent-image is only for sharing the image through a registry:
#   make push-agent-image TAG=v2
# pushes $(AGENT_IMAGE_REPO):v2. An engine that lacks an image pulls it by name.
# It pushes one architecture, the sandbox engine's. push-agent-image-multiarch
# pushes the same name for both amd64 and arm64, so x86 Linux hosts and Apple
# Silicon Macs can share one AGENT_IMAGE.
#
# The build needs only Docker: the agent program (pi) and the browser are
# installed from npm at pinned versions inside infra/agent-base.Dockerfile.
AGENT_IMAGE_REPO ?= docker.io/onkisdocker/open-agent-base
TAG ?=
PUSH_AGENT_IMAGE = $(if $(TAG),$(AGENT_IMAGE_REPO):$(TAG),$(call dotenv,AGENT_IMAGE))

.PHONY: require-agent-image
require-agent-image:
	@test -n "$(PUSH_AGENT_IMAGE)" || { echo "No image name. Pass TAG=<tag> to push $(AGENT_IMAGE_REPO):<tag>, or set AGENT_IMAGE in .env or the environment, e.g. AGENT_IMAGE=tiga-bot-agent:v1"; exit 1; }

# Builds the agent image into the sandbox engine under $(AGENT_IMAGE).
.PHONY: build-agent-image
build-agent-image: require-agent-image sandbox-host-up
	$(ENGINE)docker build \
		-f infra/agent-base.Dockerfile \
		--build-arg SANDBOXD_VERSION=$(GIT_SHA) \
		-t $(PUSH_AGENT_IMAGE) \
		.

# Builds and pushes the agent image to $(AGENT_IMAGE). Run `docker login` first.
.PHONY: push-agent-image
push-agent-image: build-agent-image
	$(ENGINE)docker push $(PUSH_AGENT_IMAGE)
	@current="$(call dotenv,AGENT_IMAGE)"; \
	if [ "$$current" != "$(PUSH_AGENT_IMAGE)" ]; then \
		echo ""; \
		echo "Pushed $(PUSH_AGENT_IMAGE). New sandboxes still use AGENT_IMAGE=$${current:-<unset>}."; \
		echo "Set AGENT_IMAGE=\"$(PUSH_AGENT_IMAGE)\" in .env (and restart) to use it."; \
	fi

# Builds the agent image for amd64 and arm64 and pushes both under one name.
# Run `docker login` first.
#   make push-agent-image-multiarch TAG=v2
#
# It does not use the sandbox engine. It runs on your default Docker, which must
# be able to emulate the other architecture (Docker Desktop can; on Linux run
# `docker run --privileged --rm tonistiigi/binfmt --install all` once). The
# emulated half is slow: expect the build to take several times longer than
# build-agent-image. It creates a buildx builder named $(MULTIARCH_BUILDER) on
# first use, because the default builder cannot produce a multi-arch image.
#
# MULTIARCH_OUTPUT=--push sends the image to the registry. Set it empty to only
# build (the result stays in the builder's cache), e.g. to check a Dockerfile change.
MULTIARCH_BUILDER   ?= tiga-multiarch
MULTIARCH_PLATFORMS ?= linux/amd64,linux/arm64
MULTIARCH_OUTPUT    ?= --push

.PHONY: push-agent-image-multiarch
push-agent-image-multiarch: require-agent-image
	@docker buildx inspect $(MULTIARCH_BUILDER) >/dev/null 2>&1 || docker buildx create --name $(MULTIARCH_BUILDER) --driver docker-container
	docker buildx build \
		--builder $(MULTIARCH_BUILDER) \
		--platform $(MULTIARCH_PLATFORMS) \
		-f infra/agent-base.Dockerfile \
		--build-arg SANDBOXD_VERSION=$(GIT_SHA) \
		-t $(PUSH_AGENT_IMAGE) \
		$(MULTIARCH_OUTPUT) \
		.
