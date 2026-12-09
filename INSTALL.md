# Droxy Agent — Install Guide

Droxy Agent is a secure, TLS-only Docker management API for a host machine.  
This guide covers installation and a quick manual/operations summary.

> Security note: Docker socket access is root-equivalent. Treat the Droxy access token like a root password.

---

## Quick install (recommended, native Linux + systemd)

Install the latest release with one command:

```bash
curl -fsSL https://raw.githubusercontent.com/jahirraihan22/droxy/agent/scripts/install.sh | sudo sh
```

Install a specific version:

```bash
curl -fsSL https://raw.githubusercontent.com/jahirraihan22/droxy/agent/scripts/install.sh | sudo DROXY_VERSION=v0.1.0 sh
```

Optional installer env vars:

| Variable | Default | Description |
|---|---|---|
| `DROXY_VERSION` | `latest` | Release tag to install (e.g. `v0.1.0`) |
| `DROXY_LISTEN` | `:8443` | Listen address/port |
| `DROXY_MTLS` | `true` | Require client certificates (recommended) |
| `DROXY_REPO` | `jahirraihan22/droxy` | GitHub repo to download from |

### What the installer does
- Detects Linux architecture (`amd64` / `arm64`)
- Downloads the release binary + verifies `checksums.sha256` (when available)
- Installs binary to `/usr/local/bin/droxy`
- Creates config at `/etc/droxy/droxy.env` (kept on reinstall)
- Creates data dir at `/var/lib/droxy` (kept on reinstall; stores token hash/certs/CA)
- Installs and starts `droxy-agent.service` (systemd)

---

## Manual install (from release binary)

1. Download the release asset for your platform from GitHub Releases:
   - `droxy-agent_linux_amd64.tar.gz`
   - `droxy-agent_linux_arm64.tar.gz`
   - `checksums.sha256`

2. Verify and extract:

```bash
sha256sum -c checksums.sha256 --ignore-missing
tar -xzf droxy-agent_linux_amd64.tar.gz
sudo install -m 0755 droxy-agent /usr/local/bin/droxy
```

3. Install as a service (from repo checkout) or run manually:

```bash
sudo ./deploy/install.sh --bin /usr/local/bin/droxy
```

---

## Install from source (local checkout)

Requirements: Go (see `go.mod`), Linux with systemd for daemon install.

```bash
git clone https://github.com/jahirraihan22/droxy.git
cd droxy
make build
sudo ./deploy/install.sh
```

Local run (no systemd, data in `~/.droxy` by default):

```bash
make run
# or
go run .
```

---

## Docker Compose install

```bash
make env      # creates .env from .env.example if missing
make up       # build + start
docker logs droxy-agent
```

Important: Docker-published ports can bypass firewall rules. Set `DROXY_BIND` to a trusted interface (default is localhost).

---

## Post-install setup

### 1. Get the access token (shown once)
Native service:
```bash
sudo journalctl -u droxy-agent -n 200 --no-pager | grep "ACCESS TOKEN"
```
Docker:
```bash
docker logs droxy-agent
```

The token is shown only once; only its SHA-256 hash is stored.

### 2. Get the certificate fingerprint
Native:
```bash
sudo droxyctl fingerprint
```
Docker:
```bash
docker exec droxy-agent /droxy fingerprint
```

In Droxy Desktop, add the agent (host + port + token), then **Fetch fingerprint** and confirm it matches.

### 3. (Recommended) Issue a client certificate when mTLS is enabled
mTLS is enabled by default (`DROXY_MTLS=true`). A client cert is required.

Native (installer provides `droxyctl`, which uses the service data dir):
```bash
sudo droxyctl issue-client laptop 365 > laptop.pem
chmod 600 laptop.pem
# manual equivalent:
# sudo DROXY_DATA_DIR=/var/lib/droxy /usr/local/bin/droxy issue-client laptop 365 > laptop.pem
```

Docker:
```bash
make issue-client NAME=laptop
```

Import `laptop.pem` in Droxy Desktop under **Client certificate bundle**.  
Keep the CA key (`ca.key` in the data dir) secret.

---

## Configuration

### Native (systemd)
Config file: `/etc/droxy/droxy.env` (loaded by systemd)

```bash
sudoedit /etc/droxy/droxy.env
sudo systemctl restart droxy-agent
```

### Docker
Config file: `.env` (see `.env.example`).

### Common environment variables

| Variable | Default | Optional | Meaning |
|---|---|:---:|---|
| `DROXY_LISTEN` | `:8443` | no | HTTPS listen address for the agent API. |
| `DROXY_DATA_DIR` | `~/.droxy` (local run), `/data` (Docker), `/var/lib/droxy` (systemd example) | no | Data dir for token hash, TLS cert/key, mTLS CA/registry. |
| `DROXY_MTLS` | app default when unset: `false`; examples/installers set `true` | yes | Require client cert signed by agent CA (recommended). |
| `DROXY_TLS_SANS` | empty | yes | Extra TLS SANs (comma-separated DNS names/IPs). Applied when cert is generated. |
| `DROXY_READ_ONLY` | `false` | yes | Block mutating API requests (view-only mode). |
| `DROXY_ALLOW_EXEC` | `false` | yes | Allow interactive container exec shell endpoint. |
| `DROXY_ALLOW_BINDS` | `false` | yes | Allow host-path bind mounts on create (docker socket always refused). |
| `DROXY_ROTATE_TOKEN` | `false` | yes | Rotate token once on next start, then set back to `false`. |
| `DROXY_PROXY_ADDR` | empty (disabled) | yes | Optional legacy subdomain reverse proxy listen address. |
| `DROXY_BIND` | `127.0.0.1` | yes | Host interface to publish the agent port on. |
| `DROXY_PORT` | `8443` | yes | Host port mapped to container `8443`. |

---

## Service management (systemd)

```bash
sudo systemctl status droxy-agent
sudo systemctl restart droxy-agent
sudo systemctl stop droxy-agent
sudo journalctl -u droxy-agent -f
```

Uninstall (keeps config + data):
```bash
sudo ./deploy/uninstall.sh
```

Uninstall and purge config + data:
```bash
sudo ./deploy/uninstall.sh --purge
```

---

## Manual / command summary

### Agent CLI
```bash
droxy fingerprint
droxy issue-client <name> [days]
droxy list-clients
droxy revoke-client <name>
```

Native service uses the same binary (prefer `droxyctl`, which targets the service data dir):
```bash
sudo droxyctl fingerprint
sudo droxyctl list-clients
```

#### Use one data dir for systemd + CLI (important)
The systemd service reads `/etc/droxy/droxy.env`, but the `droxy` CLI does **not** read that file automatically — it only reads environment variables. If you run `sudo droxy ...` without `DROXY_DATA_DIR`, it uses the default `~/.droxy` for the current user (with sudo that is usually `/root/.droxy`), which is a **different CA/cert/token store** than the service.

The native installers (`deploy/install.sh` and `scripts/install.sh`) install `droxyctl` for this. Use it for service CLI operations:

```bash
sudo droxyctl fingerprint
sudo droxyctl issue-client laptop 365 > laptop.pem
sudo droxyctl list-clients
sudo droxyctl revoke-client laptop
```

Manual equivalent (if you don't have the wrapper):

```bash
sudo DROXY_DATA_DIR=/var/lib/droxy /usr/local/bin/droxy fingerprint
sudo DROXY_DATA_DIR=/var/lib/droxy /usr/local/bin/droxy issue-client laptop 365 > laptop.pem
```

Wrapper form (installed automatically by the installer):

```bash
sudo tee /usr/local/bin/droxyctl >/dev/null <<'SH'
#!/usr/bin/env sh
export DROXY_DATA_DIR="${DROXY_DATA_DIR:-/var/lib/droxy}"
exec /usr/local/bin/droxy "$@"
SH
sudo chmod +x /usr/local/bin/droxyctl
```

If you accidentally created `/root/.droxy`, remove it to avoid confusion:

```bash
sudo rm -rf /root/.droxy
```

### Make targets (from repo)
```bash
make help
make build
make install-daemon
make uninstall-daemon
make up / make down / make logs / make restart   # docker compose
make issue-client NAME=laptop
make list-clients
make revoke-client NAME=laptop
```

### API (summary)
Base: `https://<host>:8443/api/v1` with `Authorization: Bearer <token>` (and client cert when mTLS is enabled).

- `GET /health`, `GET /info`
- `GET/POST /containers`, `GET/PATCH/DELETE /containers/:id`
- `POST /containers/:id/{start,stop,restart,pause,unpause,kill,rename}`
- `GET /containers/:id/logs?tail=&follow=`, `GET /containers/:id/stats`
- `GET /containers/:id/exec` (WebSocket, requires `DROXY_ALLOW_EXEC=true`)
- `GET /images`, `POST /images/pull`, `DELETE /images/:id`
- `GET /networks`, `GET /volumes`

---

## Troubleshooting

- **`TLSV1_ALERT_UNKNOWN_CA` / alert 48**: agent requires mTLS but client cert is missing/wrong CA. Issue a cert from the same agent and select it in the desktop app.
- **Fingerprint mismatch / “two fingerprints”**: you likely used different data dirs (e.g. `/root/.droxy` vs `/var/lib/droxy`). The systemd service uses `/var/lib/droxy` (from `/etc/droxy/droxy.env`), but the CLI does not read that file; run CLI with `sudo DROXY_DATA_DIR=/var/lib/droxy /usr/local/bin/droxy ...` (or use a `droxyctl` wrapper). Use the fingerprint and client cert from that same service data dir.
- **Docker endpoints return 503**: Docker is not installed/running or socket is unavailable. Agent still runs; start Docker and retry.
- **Token lost**: rotate it (`DROXY_ROTATE_TOKEN=true`, restart, then set back to `false`) and update the desktop connection.
- **Remote access**: prefer VPN/private interface + mTLS. Do not expose publicly without strong controls.
