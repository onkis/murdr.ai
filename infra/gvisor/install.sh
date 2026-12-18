#!/bin/bash
# Installs gVisor and registers it with Docker as the "runsc" runtime, which
# murdr.ai runs agent sandboxes under (SANDBOX_RUNTIME=runsc).
#
# Run as root on the Linux machine that runs Docker. `make sandbox-host` does
# that for you: directly on Linux, inside the Lima VM on macOS.
#
# Safe to run again. It restarts Docker only when it changed something, and a
# Docker restart stops running containers unless live-restore is on.
set -euo pipefail

# Pinned so every install runs the release the sandbox tests ran against
# (docs/research/2026-11-23-sandbox-runtime-test-results.md). Bump on purpose.
GVISOR_RELEASE="${GVISOR_RELEASE:-20261116}"
BIN_DIR=/usr/local/bin
DAEMON_JSON=/etc/docker/daemon.json

[ "$(id -u)" = 0 ] || { echo "run as root (sudo)"; exit 1; }
[ "$(uname -s)" = Linux ] || { echo "gVisor runs on Linux only; on macOS use 'make sandbox-host', which runs this inside a Lima VM"; exit 1; }
command -v docker >/dev/null || { echo "docker is not installed"; exit 1; }
command -v python3 >/dev/null || { echo "python3 is required"; exit 1; }
if docker info --format '{{.SecurityOptions}}' 2>/dev/null | grep -q rootless; then
    echo "Docker is running rootless. gVisor needs a root-mode Docker engine."; exit 1
fi

case "$(uname -m)" in
    x86_64) ARCH=x86_64 ;;
    aarch64 | arm64) ARCH=aarch64 ;;
    *) echo "unsupported architecture $(uname -m)"; exit 1 ;;
esac

changed=0
want="release-${GVISOR_RELEASE}"
if "$BIN_DIR/runsc" --version 2>/dev/null | grep -q "$want" && [ -x "$BIN_DIR/gvisor-bin/gvisor_sentry" ]; then
    echo "gVisor $want is already installed"
else
    url="https://storage.googleapis.com/gvisor/releases/release/${GVISOR_RELEASE}/${ARCH}/gvisor.tar.bz2"
    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    echo "downloading $url"
    curl -fsSL --retry 3 -o "$tmp/gvisor.tar.bz2" "$url"
    curl -fsSL --retry 3 -o "$tmp/gvisor.tar.bz2.sha512" "$url.sha512"
    (cd "$tmp" && sha512sum -c gvisor.tar.bz2.sha512)
    # python tarfile, so the host needs no bzip2.
    python3 -c "import sys,tarfile; tarfile.open(sys.argv[1]).extractall(sys.argv[2])" "$tmp/gvisor.tar.bz2" "$tmp/x"
    install -m 755 "$tmp/x/runsc" "$BIN_DIR/runsc"
    install -m 755 "$tmp/x/containerd-shim-runsc-v1" "$BIN_DIR/containerd-shim-runsc-v1"
    # runsc looks for its helper binaries in gvisor-bin/ beside itself and will
    # not start a sandbox without them.
    rm -rf "$BIN_DIR/gvisor-bin"
    cp -r "$tmp/x/gvisor-bin" "$BIN_DIR/gvisor-bin"
    chmod -R a+rX "$BIN_DIR/gvisor-bin"
    changed=1
fi

# Register the runtime, keeping whatever else daemon.json holds.
# --overlay2=none makes a sandbox's own file changes land on the host's disk
# layer. Without it gVisor keeps them in a private layer that is thrown away
# when the sandbox stops, and an agent would lose its files on every restart.
mkdir -p "$(dirname "$DAEMON_JSON")"
rc=0
python3 - "$DAEMON_JSON" "$BIN_DIR/runsc" <<'PY' || rc=$?
import json, os, sys
path, runsc = sys.argv[1], sys.argv[2]
cfg = {}
if os.path.exists(path) and os.path.getsize(path) > 0:
    with open(path) as f:
        cfg = json.load(f)
want = {"path": runsc, "runtimeArgs": ["--overlay2=none"]}
runtimes = cfg.setdefault("runtimes", {})
if runtimes.get("runsc") == want:
    sys.exit(3)  # nothing to change
runtimes["runsc"] = want
with open(path + ".tmp", "w") as f:
    json.dump(cfg, f, indent=2)
    f.write("\n")
os.replace(path + ".tmp", path)
PY
case "$rc" in
    0) echo "registered the runsc runtime in $DAEMON_JSON"; changed=1 ;;
    3) ;;
    *) echo "could not update $DAEMON_JSON; fix it by hand (is it valid JSON?)"; exit 1 ;;
esac

if [ "$changed" = 1 ]; then
    echo "restarting docker"
    systemctl restart docker
fi

echo "checking a container starts under gVisor"
selinux=""
if command -v getenforce >/dev/null && [ "$(getenforce)" = Enforcing ]; then
    selinux="--security-opt label=disable"
fi
# shellcheck disable=SC2086
kernel=$(docker run --rm --runtime runsc $selinux busybox uname -r)
case "$kernel" in
    *gvisor*) echo "ok: gVisor is installed and Docker can use it (sandbox kernel $kernel)" ;;
    *) echo "a container ran, but not under gVisor (kernel $kernel)"; exit 1 ;;
esac
if [ -n "$selinux" ]; then
    echo "note: SELinux is enforcing on this host. Set SANDBOX_SELINUX_DISABLE=true in .env."
fi
