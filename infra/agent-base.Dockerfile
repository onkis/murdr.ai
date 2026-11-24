# sandbox-api is the daemon the server talks to inside every sandbox: it serves
# /process and /filesystem on port 8080 (see infra/agent-base.entrypoint.sh). It is
# Blaxel's open-source (MIT) daemon and needs no Blaxel account. Built from source
# at a pinned commit because the published image is amd64-only, and sandboxes run
# on the engine's own architecture (arm64 in the Lima VM on Apple Silicon).
# Bump SANDBOX_API_COMMIT to update; re-run `make test-sandbox-integration` after.
#
# The stage runs on the build machine's own architecture and cross-compiles for
# the image's, so a multi-arch build does not compile Go under emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.4-bookworm AS sandbox-api
ARG SANDBOX_API_COMMIT=feb8541a51f71bd40a373b0374dd4ed811dbdf7d
ARG TARGETARCH
RUN git init -q /src && cd /src \
    && git remote add origin https://github.com/blaxel-ai/sandbox \
    && git fetch -q --depth 1 origin "$SANDBOX_API_COMMIT" \
    && git checkout -q FETCH_HEAD \
    && cd sandbox-api && CGO_ENABLED=0 GOARCH="$TARGETARCH" go build -o /sandbox-api .

# The opencode binary for the image's architecture. Docker calls the
# architectures amd64 and arm64; bun, which builds opencode, calls them x64 and
# arm64. Only the stage that matches the image being built runs, so a
# single-architecture build needs only its own binary in infra/dist/.
FROM scratch AS opencode-amd64
COPY infra/dist/opencode-linux-x64 /opencode
FROM scratch AS opencode-arm64
COPY infra/dist/opencode-linux-arm64 /opencode
FROM opencode-${TARGETARCH} AS opencode-bin

FROM ubuntu:26.04

ENV DEBIAN_FRONTEND=noninteractive \
    PATH=/root/.local/bin:/usr/local/bin:/usr/bin:/bin \
    OPENHANDS_SUPPRESS_BANNER=1 \
    TTY_INTERACTIVE=1 \
    TTY_COMPATIBLE=1 \
    PIP_BREAK_SYSTEM_PACKAGES=1 \
    PIP_DISABLE_PIP_VERSION_CHECK=1 \
    PIP_NO_CACHE_DIR=1

RUN apt-get update -qq \
    && apt-get upgrade -y -qq \
    && apt-get install -y -qq --no-install-recommends git curl ca-certificates netcat-openbsd \
    && rm -rf /var/lib/apt/lists/*

# Toolkit: document conversion, data wrangling, and a python runtime.
# Lets the agent read PDFs/Office docs and process CSV/JSON exports without
# improvising or installing tools mid-task. --no-install-recommends keeps it lean.
RUN apt-get update -qq \
    && apt-get install -y -qq --no-install-recommends \
    poppler-utils pandoc \
    jq ripgrep unzip zip miller \
    python3 python3-pip python3-venv \
    && rm -rf /var/lib/apt/lists/*

# Node.js LTS + npm for JS-based scraping/tooling and npx.
RUN curl -fsSL https://deb.nodesource.com/setup_lts.x | bash - \
    && apt-get install -y -qq --no-install-recommends nodejs \
    && npm cache clean --force \
    && rm -rf /var/lib/apt/lists/*

# Go toolchain (latest stable). Installed from the official tarball since
# Ubuntu's golang-go lags behind. Adds ~140MB; `go`/`gofmt` land on PATH, and
# /root/go/bin makes `go install`-ed tools reachable at runtime.
# Extracted with python tarfile, not tar: Ubuntu's patched tar
# (1.35+dfsg-4ubuntu0.2, pulled in by the apt-get upgrade above) extracts
# subdirectory entries via openat2(), which macOS Rosetta/qemu-user emulation
# doesn't implement — amd64 builds on Apple Silicon die with ENOSYS
# ("Cannot open: Function not implemented"). python3 is baked in the layer
# above and uses plain openat.
RUN ARCH=$(dpkg --print-architecture) \
    && curl -fsSL "https://go.dev/dl/go1.27.4.linux-${ARCH}.tar.gz" -o /tmp/go.tgz \
    && python3 -c "import tarfile; tarfile.open('/tmp/go.tgz').extractall('/usr/local', filter='fully_trusted')" \
    && rm /tmp/go.tgz
ENV PATH=/usr/local/go/bin:/root/go/bin:/root/.local/bin:/usr/local/bin:/usr/bin:/bin

# uv for fast installs; pre-bake common python libs. The PIP_* env vars
# above let `pip install` write system-wide (PEP 668) without a cache, so the
# agent's plain `pip install X` works at runtime too.
RUN curl -LsSf https://astral.sh/uv/install.sh | sh \
    && pip install \
    pandas openpyxl requests lxml beautifulsoup4 python-dateutil python-dotenv \
    phonenumbers email-validator tldextract dnspython \
    pypdf pdfplumber csvkit

RUN curl -fsSL https://claude.ai/install.sh | bash

# opencode: a fork (anomalyco/opencode), not the upstream installer at
# https://opencode.ai/install. The fork's `run --format json` follows the child
# sessions the `task` tool creates and tags each event with its own sessionID, so
# sub-agent work reaches the message feed instead of showing as dead air.
# pkg/blaxelagent/blaxelrun.go's classifySession relies on that tagging.
#
# opencode ships as one static bun binary, so a COPY is the whole install — no
# installer script, no network fetch, no version drift. The binary comes from
# `make build-opencode`, which push-agent-image depends on. `make
# push-opencode` sends the same bytes to S3, where the opencode-update job
# gets them and pushes them into the sandboxes that already exist. The build fails
# here if infra/dist/ is missing.
#
# The path must stay in sync with opencodeRunCmd in pkg/blaxelagent/blaxelrun.go.
# Nothing invokes opencode through PATH, so /root/.opencode/bin is deliberately
# not added to PATH — the absolute path is the only reference.
#
# The opencode-bin stage near the top of this file picks the binary that matches
# the image's architecture.
COPY --from=opencode-bin --chmod=755 /opencode /root/.opencode/bin/opencode

# OPENCODE_VERSION must match the version stamped into the binary above; the
# Makefile's build-agent-image passes the same value it built with. It pins the
# @opencode-ai/plugin baked in below.
ARG OPENCODE_VERSION

# Fail the build now, not at agent runtime, if the binary is the wrong
# architecture or was truncated in transit.
#
# Also reject a "0.0.0-*" dev stamp. Such a version is minted locally by the fork's
# build script and published nowhere, so opencode's first-run install of
# @opencode-ai/plugin (pinned to its own version) 404s, the global plugin below
# fails to load, and every run in a fresh sandbox dies with "Unexpected server
# error". Existing sandboxes hide the bug — their node_modules is already warm — so
# the failure only ever reaches brand-new sandboxes. Catch it here instead.
RUN set -e; \
    test -n "$OPENCODE_VERSION" || { echo "FATAL: build with 'make build-agent-image'; OPENCODE_VERSION build-arg is required"; exit 1; }; \
    v=$(/root/.opencode/bin/opencode --version); \
    echo "opencode --version: $v"; \
    case "$v" in \
    *0.0.0-*) echo "FATAL: dev version stamp ($v) resolves to no npm package"; exit 1;; \
    esac; \
    case "$v" in \
    *"$OPENCODE_VERSION"*) ;; \
    *) echo "FATAL: binary reports '$v' but OPENCODE_VERSION=$OPENCODE_VERSION"; exit 1;; \
    esac

# opencode-background-agents plugin: adds delegate / delegation_read /
# delegation_list tools for async background delegation, results persisted to
# ~/.local/share/opencode/delegations/. No npm package exists, so install
# manually from a pinned commit tarball: opencode auto-loads global plugins
# from ~/.config/opencode/plugin/*.ts (subdirs like kdco-primitives/ are
# plain relative-import targets, not plugins). Extracted with python tarfile
# for the same Rosetta/openat2 reason as the Go tarball above. The plugin's npm
# deps are pre-baked into the config dir's node_modules so opencode's bundled bun
# resolves them without a startup install. Bump OBA_COMMIT to update.
#
# @opencode-ai/plugin is baked at $OPENCODE_VERSION, not left to first-run install.
# opencode adds that dep to this package.json pinned to its own version and installs
# it on startup; baking the matching version means a fresh sandbox never has to reach
# npm, so a registry outage or a version that is not published cannot take the run
# down. This is the dependency whose absence broke every new sandbox on 2026-08-07.
ARG OBA_COMMIT=56e5a1f2d50245ca9b6ef7ffa901558a430e6f61
RUN curl -fsSL "https://github.com/kdcokenny/opencode-background-agents/archive/${OBA_COMMIT}.tar.gz" -o /tmp/oba.tgz \
    && python3 -c "import tarfile; tarfile.open('/tmp/oba.tgz').extractall('/tmp/oba', filter='fully_trusted')" \
    && mkdir -p /root/.config/opencode/plugin \
    && cp -a "/tmp/oba/opencode-background-agents-${OBA_COMMIT}/src/plugin/." /root/.config/opencode/plugin/ \
    && cd /root/.config/opencode \
    && npm install --no-audit --no-fund \
    unique-names-generator \
    "@opencode-ai/plugin@${OPENCODE_VERSION}" \
    && rm -rf /tmp/oba /tmp/oba.tgz

RUN curl -fsSL https://install.openhands.dev/install.sh | sh


# Workspace directory for runner processes. The sandboxWorkDir constant in
# pkg/blaxelagent must match this path.
RUN mkdir -p /home/workspace

# Tool manifest so runners reach for the baked tools instead of improvising.
# All three runners auto-discover an instruction file at their cwd
# (/home/workspace): Claude Code reads CLAUDE.md, OpenCode/OpenHands read
# AGENTS.md — so write the same content to both names.
COPY infra/agent-tools.md /home/workspace/AGENTS.md
COPY infra/agent-tools.md /home/workspace/CLAUDE.md

# Claude Code and OpenCode (>= v1.0.190) both discover personal skills under
# ~/.claude/skills. Plugins (pkg/blaxelagent installGenericPluginCmd) and
# AgentContext skills (writeAgentContextSkillToSandbox) are written there, so
# the directory exists from the start.
RUN mkdir -p /root/.claude/skills

# sandbox-api (built in the first stage) listens on :8080; the server reaches it
# at http://<sandbox name>:8080 over the sandbox's own network. It has no
# authentication, so that network is the only thing that may reach it.
COPY --from=sandbox-api --chmod=755 /sandbox-api /usr/local/bin/sandbox-api
COPY --chmod=755 infra/agent-base.entrypoint.sh /entrypoint.sh

ENTRYPOINT ["/entrypoint.sh"]
