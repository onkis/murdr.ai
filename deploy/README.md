# Deploying tiga-bot to agent-dev (Forgejo Releases + systemd)

`tiga-bot-server` is built and tested by Forgejo Actions (`.forgejo/workflows/release.yml`), published as a self-contained Linux `amd64` release tarball with `SHA256SUMS`, and installed/upgraded on `agent-dev` with `deploy/install.sh` (installed to `/usr/local/bin/tiga-bot-update`).

Traffic flows through the existing `cloudflared` container on `app-server`:

```
Browser / Sandboxes → https://bot.<domain> (Cloudflare)
                   → app-server cloudflared
                   → http://<AGENT_DEV_IP>:3000 (tiga-bot.service)
```

Because `tiga-bot-server` runs as a host binary (outside Docker Compose), sandboxes reach it via `HOST` and `LLM_PROXY_PUBLIC_URL`. Do **not** put Cloudflare Access in front of the hostname (or bypass `/api/v1/*` and `/llm-proxy/*`), otherwise sandboxes cannot call back to the API or LLM proxy.

---

## One-time setup

### 1. Configure Forgejo Actions secrets

In Forgejo (`tiga-bot` repo) → **Settings → Actions → Secrets**:

- `REGISTRY_TOKEN`: access token with `package:write` (used by `.forgejo/workflows/agent-image.yml` to push `forgejo.home.arpa:3000/<owner>/tiga-bot-agent`)
- `RELEASE_TOKEN` *(optional)*: access token with `repository:write` if your Forgejo `GITHUB_TOKEN` cannot publish releases

### 2. Publish the first release & agent image

Push a release tag to Forgejo:

```bash
git tag v0.1.0
git push forgejo v0.1.0
```

Both workflows run on `v*` tags:
- **Release** runs `make test` + `make test-js`, builds `tiga-bot-server` (`linux/amd64`), and publishes `tiga-bot_v0.1.0_linux_amd64.tar.gz` + `SHA256SUMS` to Forgejo Releases.
- **Agent Image** builds `infra/agent-base.Dockerfile` and pushes `forgejo.home.arpa:3000/<owner>/tiga-bot-agent:v0.1.0` (and `:latest`).

### 3. Add the Cloudflare Tunnel public hostname

In Cloudflare Zero Trust → **Networks → Tunnels → `homelab` → Public Hostname → Add**:

- **Hostname**: `bot.<PUBLIC_DOMAIN>` (e.g. `bot.villageparkrecords.com`)
- **Service**: `HTTP` → `<AGENT_DEV_IP>:3000` (e.g. `192.168.1.23:3000`)
- **Cloudflare Access**: none (`tiga-bot` enforces its own login + per-agent API keys / JWTs)

`agent-dev`'s Proxmox firewall (`proxmox/firewall/103.fw.tmpl`) already allows TCP `1024-65535` from the LAN, so `cloudflared` on `app-server` can reach port `3000` with no firewall changes.

### 4. Bootstrap `agent-dev`

Create a read-only Forgejo access token (`repository:read`, `package:read`) for `agent-dev` — separate from `tiga-bot`'s own runtime config so `tiga-bot` and its sandboxes cannot read it.

From your laptop, copy `deploy/install.sh` once:

```bash
scp deploy/install.sh mike@dev.home.arpa:
ssh mike@dev.home.arpa
```

On `agent-dev`:

```bash
sudo install -d -m 0750 /etc/tiga-bot
sudo tee /etc/tiga-bot/forgejo.env >/dev/null <<'EOF'
FORGEJO_URL="http://forgejo.home.arpa:3000"
FORGEJO_REPO="mike/tiga-bot"
FORGEJO_TOKEN="<read-only-forgejo-token>"
EOF
sudo chmod 0600 /etc/tiga-bot/forgejo.env

# Downloads & verifies release, installs gVisor (runsc), creates tiga-bot user,
# installs binary, systemd units, and /usr/local/bin/tiga-bot-update:
sudo ./install.sh v0.1.0
rm -f ~/install.sh
```

Create `/etc/tiga-bot/env` from `/etc/tiga-bot/env.example` and fill in `HOST`, `LLM_PROXY_PUBLIC_URL`, `AGENT_IMAGE`, and the three generated secrets (never rotate `AES_SECRET` after storing provider/agent keys):

```bash
sudo cp /etc/tiga-bot/env.example /etc/tiga-bot/env
sudo chown root:tiga-bot /etc/tiga-bot/env
sudo chmod 0640 /etc/tiga-bot/env
openssl rand -base64 32   # COOKIE_SECRET
openssl rand -hex 16      # AES_SECRET (32 chars)
openssl rand -hex 32      # LLM_PROXY_TOKEN_SECRET
sudo nano /etc/tiga-bot/env
```

Re-run to pull `AGENT_IMAGE`, enable and start `tiga-bot.service` + `tiga-bot-backup.timer`, and verify `/healthcheck`:

```bash
sudo tiga-bot-update v0.1.0
```

### 5. Create the first admin

If you did not set `BOOTSTRAP_ADMIN_EMAIL` in `/etc/tiga-bot/env`:

```bash
sudo tiga-bot-admin bootstrap --email you@example.com --name "Your Name" --org-name "My Team"
```

---

## Upgrades, rollbacks & operations

Upgrade to a specific release (or `latest`):

```bash
ssh mike@dev.home.arpa 'sudo tiga-bot-update v0.2.0'
ssh mike@dev.home.arpa 'sudo tiga-bot-update latest'
```

Roll back to a prior release:

```bash
ssh mike@dev.home.arpa 'sudo tiga-bot-update v0.1.0'
```

Common commands on `agent-dev`:

```bash
tiga-bot-server version
systemctl status tiga-bot
journalctl -u tiga-bot -f

# Manual consistent SQLite backup (nightly timer writes to /var/backups/tiga-bot/)
sudo tiga-bot-admin backup /var/backups/tiga-bot/manual-$(date +%F).db
systemctl list-timers tiga-bot-backup.timer
```

### Restoring a backup

```bash
sudo systemctl stop tiga-bot
sudo cp /var/backups/tiga-bot/tiga-YYYY-MM-DD-HHMMSS.db /var/lib/tiga-bot/tiga.db
sudo rm -f /var/lib/tiga-bot/tiga.db-wal /var/lib/tiga-bot/tiga.db-shm
sudo chown tiga-bot:tiga-bot /var/lib/tiga-bot/tiga.db
sudo systemctl start tiga-bot
```
