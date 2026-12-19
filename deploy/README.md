# Deploying murdr.ai to agent-dev (Forgejo Releases + systemd)

`murdr-server` is built and tested by Forgejo Actions (`.forgejo/workflows/release.yml`), published as a self-contained Linux `amd64` release tarball with `SHA256SUMS`, and installed/upgraded on `agent-dev` with `deploy/install.sh` (installed to `/usr/local/bin/murdr-update`).

Traffic flows through the existing `cloudflared` container on `app-server`:

```
Browser / Sandboxes → https://murdr.<domain> (Cloudflare)
                   → app-server cloudflared
                   → http://<AGENT_DEV_IP>:3000 (murdr.service)
```

Because `murdr-server` runs as a host binary (outside Docker Compose), sandboxes reach it via `HOST` and `LLM_PROXY_PUBLIC_URL`. Do **not** put Cloudflare Access in front of the hostname (or bypass `/api/v1/*` and `/llm-proxy/*`), otherwise sandboxes cannot call back to the API or LLM proxy.

---

## One-time setup

### 1. Configure Forgejo Actions secrets (optional)

In Forgejo (`murdr.ai` repo) → **Settings → Actions → Secrets**:

- `RELEASE_TOKEN` *(optional)*: access token with `repository:write`, only needed if Forgejo's built-in `GITHUB_TOKEN` cannot publish releases.

### 2. Publish a release (and ensure the agent image is on Docker Hub)

Push a release tag to Forgejo:

```bash
git tag v0.1.0
git push forge v0.1.0
```

`.forgejo/workflows/release.yml` runs `make test` + `make test-js`, builds `murdr-server` (`linux/amd64`), and publishes `murdr_v0.1.0_linux_amd64.tar.gz` + `SHA256SUMS` to Forgejo Releases.

The agent sandbox image is pulled from Docker Hub (`docker.io/onkisdocker/open-agent-base:<tag>`, published via `make push-agent-image-multiarch TAG=<tag>`). Note: after upgrading from `tiga-bot`, rebuild and push a new agent image tag so it carries the `murdr.sandboxd.api="1"` label.

### 3. Add the Cloudflare Tunnel public hostname

In Cloudflare Zero Trust → **Networks → Tunnels → `homelab` → Public Hostname → Add**:

- **Hostname**: `murdr.<PUBLIC_DOMAIN>`
- **Service**: `HTTP` → `<AGENT_DEV_IP>:3000` (e.g. `192.168.1.23:3000`)
- **Cloudflare Access**: none (`murdr.ai` enforces its own login + per-agent API keys / JWTs)

`agent-dev`'s Proxmox firewall (`proxmox/firewall/103.fw.tmpl`) already allows TCP `1024-65535` from the LAN, so `cloudflared` on `app-server` can reach port `3000` with no firewall changes.

### 4. Install on `agent-dev`

On `agent-dev` (with Docker already installed per `homelab/agent-dev/README.md`), run the one-liner:

```bash
# Latest release:
curl -fsSL http://forgejo.home.arpa:3000/mike/murdr.ai/raw/branch/master/deploy/install.sh | sudo sh

# Or pin a specific release:
curl -fsSL http://forgejo.home.arpa:3000/mike/murdr.ai/raw/branch/master/deploy/install.sh | sudo sh -s -- v0.1.0
```

*(Requires the `murdr.ai` repo to be public and `FORGEJO__service__REQUIRE_SIGNIN_VIEW: "false"` in `homelab/stacks/forgejo/compose.yaml`. For a private repo, create `/etc/murdr/forgejo.env` mode `0600` with `FORGEJO_TOKEN=...` first.)*

Create `/etc/murdr/env` from `/etc/murdr/env.example` and fill in `HOST`, `LLM_PROXY_PUBLIC_URL`, `AGENT_IMAGE`, and the three generated secrets (never rotate `AES_SECRET` after storing provider/agent keys):

```bash
sudo cp /etc/murdr/env.example /etc/murdr/env
sudo chown root:murdr /etc/murdr/env
sudo chmod 0640 /etc/murdr/env
openssl rand -base64 32   # COOKIE_SECRET
openssl rand -hex 16      # AES_SECRET (32 chars)
openssl rand -hex 32      # LLM_PROXY_TOKEN_SECRET
sudo nano /etc/murdr/env
```

Re-run to pull `AGENT_IMAGE`, enable and start `murdr.service` + `murdr-backup.timer`, and verify `/healthcheck`:

```bash
sudo murdr-update v0.1.0
```

### 5. Create the first admin

If you did not set `BOOTSTRAP_ADMIN_EMAIL` in `/etc/murdr/env`:

```bash
sudo murdr-admin bootstrap --email you@example.com --name "Your Name" --org-name "My Team"
```

---

## Upgrades, rollbacks & operations

Upgrade to a specific release (or `latest`):

```bash
ssh mike@dev.home.arpa 'sudo murdr-update v0.2.0'
ssh mike@dev.home.arpa 'sudo murdr-update latest'
```

Roll back to a prior release:

```bash
ssh mike@dev.home.arpa 'sudo murdr-update v0.1.0'
```

Common commands on `agent-dev`:

```bash
murdr-server version
systemctl status murdr
journalctl -u murdr -f

# Manual consistent SQLite backup (nightly timer writes to /var/backups/murdr/)
sudo murdr-admin backup /var/backups/murdr/manual-$(date +%F).db
systemctl list-timers murdr-backup.timer
```

### Restoring a backup

```bash
sudo systemctl stop murdr
sudo cp /var/backups/murdr/murdr-YYYY-MM-DD-HHMMSS.db /var/lib/murdr/murdr.db
sudo rm -f /var/lib/murdr/murdr.db-wal /var/lib/murdr/murdr.db-shm
sudo chown murdr:murdr /var/lib/murdr/murdr.db
sudo systemctl start murdr
```
