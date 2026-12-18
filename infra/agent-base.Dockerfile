# sandboxd is the daemon the server talks to inside every sandbox: it runs
# commands and reads and writes files, on port 8080 (see
# infra/agent-base.entrypoint.sh). It is built from this repository
# (cmd/sandboxd, pkg/sandboxd) and uses only the Go standard library, so the
# build downloads nothing. Re-run `make test-sandbox-integration` after changing it.
#
# The stage runs on the build machine's own architecture and cross-compiles for
# the image's, so a multi-arch build does not compile Go under emulation.
FROM --platform=$BUILDPLATFORM golang:1.27.4-bookworm AS sandboxd
ARG TARGETARCH
ARG SANDBOXD_VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
COPY cmd/sandboxd ./cmd/sandboxd
COPY pkg/sandboxd ./pkg/sandboxd
RUN CGO_ENABLED=0 GOARCH="$TARGETARCH" go build -ldflags "-X main.version=$SANDBOXD_VERSION" -o /sandboxd ./cmd/sandboxd

FROM ubuntu:26.04

ENV DEBIAN_FRONTEND=noninteractive \
    PATH=/root/.local/bin:/usr/local/bin:/usr/bin:/bin \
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

# pi (https://pi.dev, MIT) is the agent program: every run is one
# `pi --mode json` process (pkg/agentruntime/pirun.go), which streams the answer
# as it is written. It is a plain npm package, so nothing is built here. --ignore-scripts: the package needs no install script, and none
# should run as root in the image.
#
# PI_VERSION must equal PiVersion in pkg/agentruntime/pirun.go; a Go test
# compares the two. A sandbox that has no pi installs the same version on its
# first run, and so does the software-update job.
#
# The server writes models.json, AGENTS.md and the tool extensions under
# /root/.pi/agent before each run; the directories exist from the start so a
# write never depends on the daemon creating parents. The memory tool keeps its
# files under /root/.config/opencode/memory: the name is historical (MemoryRoot
# in pkg/agentruntime/memory.go), kept so that existing sandboxes keep their memory.
ARG PI_VERSION=1.6.1
RUN npm install -g --ignore-scripts --no-audit --no-fund "@earendil-works/pi-coding-agent@${PI_VERSION}" \
    && npm cache clean --force \
    && mkdir -p /root/.pi/agent/extensions /root/.config/opencode/memory \
    && v=$(pi --version) \
    && echo "pi --version: $v" \
    && case "$v" in *"$PI_VERSION"*) ;; *) echo "FATAL: pi reports '$v' but PI_VERSION=$PI_VERSION"; exit 1;; esac

# Browser: headless Chromium driven by the Playwright CLI (`playwright-cli open
# <url>`, `snapshot`, `click`, `screenshot` ...). The agent learns the commands
# from the skill the package ships, which is copied to the directory pi loads
# skills from. The Chromium build and its system libraries come
# from the playwright version inside the CLI package, so the two always match.
# --no-shell leaves out the separate headless-shell build (about 280 MB): with
# the "chromium" channel in the config, headless mode runs in the full browser.
# This adds about 800 MB.
#
# The config makes the CLI use that Chromium (its default is the "chrome"
# channel, which is not installed) and turns off Chromium's own sandbox, which
# cannot start inside gVisor; gVisor is the sandbox here. ~/.playwright is the
# CLI's global config location, so it applies in every working directory.
ARG PLAYWRIGHT_CLI_VERSION=0.1.25
RUN npm install -g --no-audit --no-fund "@playwright/cli@${PLAYWRIGHT_CLI_VERSION}" \
    && PW="$(npm root -g)/@playwright/cli" \
    && apt-get update -qq \
    && node "$PW/node_modules/playwright/cli.js" install --with-deps --no-shell chromium \
    && rm -rf /var/lib/apt/lists/* \
    && npm cache clean --force \
    && mkdir -p /root/.claude/skills \
    && cp -a "$PW/skills/playwright-cli" /root/.claude/skills/playwright-cli
COPY infra/playwright-cli.config.json /root/.playwright/cli.config.json


# Workspace directory for runner processes. The sandboxWorkDir constant in
# pkg/agentruntime must match this path.
RUN mkdir -p /home/workspace

# Tool manifest so the agent reaches for the baked tools instead of improvising.
# pi reads AGENTS.md in its working directory (/home/workspace) on every run.
COPY infra/agent-tools.md /home/workspace/AGENTS.md

# Skills live under ~/.claude/skills, which the pi command names with --skill
# (the path is the one existing sandboxes already use). Skills of the Contexts
# library are written there (pkg/agentruntime ReconcileAgentSkills), so the
# directory exists from the start. A skill this image puts there must also be
# in imageSkillNames (pkg/agentruntime/skills.go).
RUN mkdir -p /root/.claude/skills

# sandboxd (built in the first stage) listens on :8080; the server reaches it
# at http://<sandbox name>:8080 over the sandbox's own network. It has no
# authentication, so that network is the only thing that may reach it.
# The label tells the server which API the image's daemon speaks
# (pkg/sandboxd/api ImageLabel); the server refuses an image without it.
COPY --from=sandboxd --chmod=755 /sandboxd /usr/local/bin/sandboxd
LABEL murdr.sandboxd.api="1"
COPY --chmod=755 infra/agent-base.entrypoint.sh /entrypoint.sh

ENTRYPOINT ["/entrypoint.sh"]
