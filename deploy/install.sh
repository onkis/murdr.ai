#!/bin/sh
# Installs or upgrades murdr.ai on Linux amd64 from a Forgejo Release tarball.
#
# One-liner install (latest release):
#   curl -fsSL http://forgejo.home.arpa:3000/mike/murdr.ai/raw/branch/master/deploy/install.sh | sudo sh
# Pin a version:
#   curl -fsSL http://forgejo.home.arpa:3000/mike/murdr.ai/raw/branch/master/deploy/install.sh | sudo sh -s -- v0.1.0
#
# Also installed to /usr/local/bin/murdr-update so future upgrades/rollbacks are:
#   sudo murdr-update
#   sudo murdr-update v0.2.0
#
# Optional overrides (env vars or /etc/murdr/forgejo.env):
#   FORGEJO_URL   (default: http://forgejo.home.arpa:3000)
#   FORGEJO_REPO  (default: mike/murdr.ai)
#   FORGEJO_TOKEN (optional; only needed for private repos or REQUIRE_SIGNIN_VIEW=true)
#   FORGEJO_USER  (optional; defaults to repo owner for Forgejo registry login)
#   SKIP_GVISOR=1      skip running infra/gvisor/install.sh
#   SKIP_IMAGE_PULL=1  skip pulling AGENT_IMAGE from /etc/murdr/env
set -eu

EXPECTED_SANDBOXD_API=1
FORGEJO_ENV_FILE=/etc/murdr/forgejo.env
APP_ENV_FILE=/etc/murdr/env

[ "$(id -u)" = 0 ] || { echo "run as root (sudo)" >&2; exit 1; }
[ "$(uname -s)" = Linux ] || { echo "Linux only" >&2; exit 1; }
[ "$(uname -m)" = x86_64 ] || { echo "expected x86_64 (amd64), got $(uname -m)" >&2; exit 1; }

for cmd in curl tar sha256sum python3 docker systemctl; do
    command -v "$cmd" >/dev/null 2>&1 || { echo "missing required command: $cmd" >&2; exit 1; }
done

# Preserve caller-provided overrides over /etc/murdr/forgejo.env.
_url_override="${FORGEJO_URL:-}"
_repo_override="${FORGEJO_REPO:-}"
_token_override="${FORGEJO_TOKEN:-}"
_user_override="${FORGEJO_USER:-}"
if [ -f "$FORGEJO_ENV_FILE" ]; then
    # shellcheck source=/dev/null
    . "$FORGEJO_ENV_FILE"
fi
FORGEJO_URL="${_url_override:-${FORGEJO_URL:-http://forgejo.home.arpa:3000}}"
FORGEJO_REPO="${_repo_override:-${FORGEJO_REPO:-mike/murdr.ai}}"
FORGEJO_TOKEN="${_token_override:-${FORGEJO_TOKEN:-}}"
FORGEJO_USER="${_user_override:-${FORGEJO_USER:-${FORGEJO_REPO%%/*}}}"

VERSION="${1:-latest}"
FORGEJO_URL="${FORGEJO_URL%/}"
API="${FORGEJO_URL}/api/v1/repos/${FORGEJO_REPO}"

fetch() {
    if [ -n "$FORGEJO_TOKEN" ]; then
        curl -fsSL -H "Authorization: token ${FORGEJO_TOKEN}" "$@"
    else
        curl -fsSL "$@"
    fi
}

tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT

# 1. Resolve release metadata and download tarball + SHA256SUMS.
if [ "$VERSION" = "latest" ]; then
    release_url="${API}/releases/latest"
else
    release_url="${API}/releases/tags/${VERSION}"
fi
echo "fetching release metadata from ${release_url}"
fetch -o "$tmp/release.json" "$release_url"

python3 - "$tmp/release.json" > "$tmp/release.meta" <<'PY'
import json, sys

with open(sys.argv[1]) as f:
    rel = json.load(f)

tag = rel["tag_name"]
want_tar = f"murdr_{tag}_linux_amd64.tar.gz"
assets = {a["name"]: a["browser_download_url"] for a in rel.get("assets") or []}

missing = [n for n in (want_tar, "SHA256SUMS") if n not in assets]
if missing:
    sys.stderr.write(f"release {tag} is missing asset(s): {', '.join(missing)}\n")
    sys.exit(1)

print(tag, want_tar, assets[want_tar], assets["SHA256SUMS"])
PY
read -r TAG TARBALL_NAME TARBALL_URL SUMS_URL < "$tmp/release.meta"

echo "downloading ${TARBALL_NAME} (${TAG})"
fetch -o "$tmp/${TARBALL_NAME}" "$TARBALL_URL"
fetch -o "$tmp/SHA256SUMS" "$SUMS_URL"

(cd "$tmp" && grep -E "[[:space:]]+${TARBALL_NAME}\$" SHA256SUMS | sha256sum -c -)

mkdir -p "$tmp/pkg"
tar -xzf "$tmp/${TARBALL_NAME}" -C "$tmp/pkg"

# 2. Ensure Docker is running in root mode and gVisor (runsc) is registered.
systemctl enable --now docker
if docker info --format '{{.SecurityOptions}}' 2>/dev/null | grep -q rootless; then
    echo "Docker is running rootless; gVisor requires root-mode Docker." >&2
    exit 1
fi
if [ "${SKIP_GVISOR:-0}" != 1 ]; then
    bash "$tmp/pkg/infra/gvisor/install.sh"
fi

# 3. Ensure system user, group, and directories exist.
getent group murdr >/dev/null || groupadd --system murdr
if ! id -u murdr >/dev/null 2>&1; then
    useradd --system --gid murdr --groups docker --shell /usr/sbin/nologin --home-dir /var/lib/murdr --no-create-home murdr
else
    usermod -aG docker murdr
fi

install -d -o root -g murdr -m 0750 /etc/murdr
install -d -o murdr -g murdr -m 0700 /var/lib/murdr /var/backups/murdr
install -d -o root -g root -m 0755 /usr/local/lib/murdr

# 4. Install binary, helper scripts, and systemd units atomically.
install -m 0755 -o root -g root "$tmp/pkg/murdr-server" /usr/local/bin/murdr-server
install -m 0755 -o root -g root "$tmp/pkg/deploy/murdr-admin" /usr/local/bin/murdr-admin
install -m 0755 -o root -g root "$tmp/pkg/deploy/install.sh" /usr/local/bin/murdr-update
install -m 0755 -o root -g root "$tmp/pkg/deploy/murdr-backup.sh" /usr/local/lib/murdr/backup.sh
install -m 0755 -o root -g root "$tmp/pkg/infra/gvisor/install.sh" /usr/local/lib/murdr/install-gvisor.sh
install -m 0644 -o root -g root \
    "$tmp/pkg/deploy/murdr.service" \
    "$tmp/pkg/deploy/murdr-backup.service" \
    "$tmp/pkg/deploy/murdr-backup.timer" \
    /etc/systemd/system/
install -m 0640 -o root -g murdr "$tmp/pkg/deploy/env.example" /etc/murdr/env.example

systemctl daemon-reload

if [ ! -f "$APP_ENV_FILE" ]; then
    echo
    echo "Installed murdr-server $(/usr/local/bin/murdr-server version)."
    echo "First-time setup remaining:"
    echo "  1. sudo cp /etc/murdr/env.example $APP_ENV_FILE && sudo chown root:murdr $APP_ENV_FILE && sudo chmod 0640 $APP_ENV_FILE"
    echo "  2. Edit $APP_ENV_FILE (HOST, LLM_PROXY_PUBLIC_URL, AGENT_IMAGE, COOKIE_SECRET, AES_SECRET, LLM_PROXY_TOKEN_SECRET)"
    echo "  3. Re-run: sudo murdr-update ${TAG}"
    exit 0
fi

# 5. Pull and verify AGENT_IMAGE before restarting the service.
python3 - "$APP_ENV_FILE" > "$tmp/env.meta" <<'PY'
import re, sys

vals = {}
with open(sys.argv[1]) as f:
    for line in f:
        line = line.strip()
        if not line or line.startswith("#") or "=" not in line:
            continue
        k, v = line.split("=", 1)
        k, v = k.strip(), v.strip()
        if len(v) >= 2 and v[0] == v[-1] and v[0] in ("'", '"'):
            v = v[1:-1]
        vals[k] = v

port_raw = vals.get("PORT", ":3000")
m = re.search(r"(\d+)$", port_raw)
port = m.group(1) if m else "3000"
print(vals.get("AGENT_IMAGE", "-"), port)
PY
read -r AGENT_IMAGE LISTEN_PORT < "$tmp/env.meta"

if [ "${SKIP_IMAGE_PULL:-0}" != 1 ] && [ -n "$AGENT_IMAGE" ] && [ "$AGENT_IMAGE" != "-" ]; then
    forgejo_host="${FORGEJO_URL#http://}"
    forgejo_host="${forgejo_host#https://}"
    case "$AGENT_IMAGE" in
        "${forgejo_host}/"*)
            if [ -n "$FORGEJO_TOKEN" ] && [ -n "$FORGEJO_USER" ]; then
                printf '%s' "$FORGEJO_TOKEN" | docker login "$forgejo_host" --username "$FORGEJO_USER" --password-stdin >/dev/null
            fi
            ;;
    esac
    echo "pulling agent image ${AGENT_IMAGE}"
    docker pull "$AGENT_IMAGE"
    docker image inspect --format '{{.Architecture}} {{index .Config.Labels "murdr.sandboxd.api"}}' "$AGENT_IMAGE" > "$tmp/img.meta"
    read -r img_arch img_api < "$tmp/img.meta"
    if [ "$img_arch" != "amd64" ] || [ "$img_api" != "$EXPECTED_SANDBOXD_API" ]; then
        echo "agent image ${AGENT_IMAGE} inspected as '${img_arch} ${img_api}'; expected 'amd64 ${EXPECTED_SANDBOXD_API}'" >&2
        exit 1
    fi
fi

# 6. Enable, restart, and verify healthcheck.
systemctl enable murdr.service murdr-backup.timer
systemctl restart murdr.service
systemctl start murdr-backup.timer

echo "waiting for http://127.0.0.1:${LISTEN_PORT}/healthcheck"
i=0
while [ "$i" -lt 15 ]; do
    if curl -fsS "http://127.0.0.1:${LISTEN_PORT}/healthcheck" >/dev/null 2>&1; then
        echo "ok: murdr-server $(/usr/local/bin/murdr-server version) is healthy"
        exit 0
    fi
    i=$((i + 1))
    sleep 2
done

echo "murdr failed healthcheck; recent logs:" >&2
journalctl -u murdr -n 30 --no-pager >&2 || true
exit 1
