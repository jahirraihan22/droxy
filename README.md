# Droxy Agent

A secure Docker management agent. It exposes an authenticated, TLS-only HTTP API
for managing containers, images, networks and volumes on the host it runs on.
The companion desktop UI lives in `~/RND/droxy-desktop`.

> **Docker socket access is root-equivalent on the host.** The controls below
> reduce the attack surface, but treat the access token like a root password.

**Full install + manual:** see [`INSTALL.md`](./INSTALL.md).

### Quick install (Linux + systemd)

```bash
curl -fsSL https://raw.githubusercontent.com/jahirraihan22/droxy/agent/scripts/install.sh | sudo sh
```

## Run

### Option A: Docker Compose (recommended when using Docker)
Configure with a `.env` file: `make env` copies `.env.example` (all options are documented there), then `make up`.

```bash
docker compose up -d --build
docker logs droxy-agent        # shows the access token (once) and cert fingerprint
```

### Option B: Native systemd service (no Docker required)
This installs the agent as a host daemon (`systemd`) and manages Docker via the local Docker socket when Docker is installed.

**One-line install (from GitHub release):**
```bash
curl -fsSL https://raw.githubusercontent.com/jahirraihan22/droxy/agent/scripts/install.sh | sudo sh
```
Pin a version: `curl -fsSL .../scripts/install.sh | sudo DROXY_VERSION=v0.1.0 sh`

> **Important (systemd + CLI):** the service reads `/etc/droxy/droxy.env`, but `droxy` CLI commands do not. When using the native service, run CLI commands with the same data dir:
> Use `sudo droxyctl fingerprint` / `sudo droxyctl issue-client laptop 365 > laptop.pem` (wrapper uses service data dir).
> Manual equivalent: `sudo DROXY_DATA_DIR=/var/lib/droxy /usr/local/bin/droxy ...`. See `INSTALL.md`.

**Or from a local checkout:**
```bash
make build
sudo ./deploy/install.sh
```

What it does (idempotent): installs binary to `/usr/local/bin/droxy`, installs `droxyctl` wrapper (uses service data dir), creates config `/etc/droxy/droxy.env` (kept on re-run), stores data in `/var/lib/droxy` (token/certs/CA), installs and starts `droxy-agent.service`.

Useful commands:
```bash
sudo systemctl status droxy-agent
sudo journalctl -u droxy-agent -f
sudoedit /etc/droxy/droxy.env && sudo systemctl restart droxy-agent
sudo droxyctl fingerprint
sudo droxyctl issue-client laptop 365 > laptop.pem
sudo ./deploy/uninstall.sh           # keeps config+data
# sudo ./deploy/uninstall.sh --purge # removes config+data
```

On first start the agent prints:
- the **access token** (only its SHA-256 is stored; rotate with `DROXY_ROTATE_TOKEN=true`)
- the **certificate fingerprint** – verify it in the desktop UI when adding the agent. Re-read it any time over SSH: `sudo droxyctl fingerprint` (native) or `docker exec droxy-agent /droxy fingerprint` (compose).

## Security model
- TLS 1.3 only, auto-generated ECDSA cert; clients pin the certificate (no CA trust).
- Bearer token, constant-time compare, per-IP lockout after 5 failures (5 min ban).
- No CORS, no unauthenticated endpoints, security headers, request size limits, timeouts.
- Audit log of every mutating request.
- Created containers: `no-new-privileges`, no privileged mode / extra capabilities /
  host network can be requested; ports bind to `127.0.0.1` by default; host-path
  binds are off unless `DROXY_ALLOW_BINDS=true`; the docker socket can't be mounted.
- No exec/shell endpoint. `DROXY_READ_ONLY=true` makes the agent view-only.
- Expose it only on trusted networks / behind a VPN or firewall allow-list.

## Mutual TLS (recommended for anything beyond localhost / a VPN)
With `DROXY_MTLS=true` the agent runs its own CA and **rejects any client that has no
certificate issued by you, before the token is even checked**; a leaked token alone is useless.
```bash
make up MTLS=true                       # (re)start with client certs required
make issue-client NAME=laptop           # writes laptop.pem (cert + key) - shown once
make list-clients
make revoke-client NAME=laptop          # effective immediately, no restart
```
In the desktop app: Add agent -> *Client certificate bundle* -> choose `laptop.pem`.
Keep `ca.key` (in the data dir) secret: whoever holds it can issue client certificates.
The agent logs a warning if it listens on a non-loopback address without mutual TLS.

## API (`/api/v1`, `Authorization: Bearer <token>`)
| | |
|---|---|
| `GET /health`, `GET /info` | status, host summary |
| `GET /stats` | like `docker stats --no-stream` (per-container CPU %, memory usage / limit / %) plus host memory, CPU, load and container totals; takes ~1-2s because it samples twice |
| `GET/POST /containers` | list (`?all=false`), create (pulls image if missing) |
| `GET/PATCH/DELETE /containers/:id` | inspect, update restart/memory/cpus, remove (`?force=&volumes=`) |
| `POST /containers/:id/{start,stop,restart,pause,unpause,kill,rename}` | lifecycle |
| `GET /containers/:id/logs?tail=&follow=`, `GET /containers/:id/stats` | logs, stats |
| `GET /images`, `POST /images/pull`, `DELETE /images/:id` | images |
| `GET /networks`, `GET /volumes` | read-only listings |

## Env

All environment variables (also documented in `.env.example`, `deploy/droxy.env.example`, and `droxy.env.example`):

| Variable | Default | Optional | Description |
|---|---:|:---:|---|
| `DROXY_LISTEN` | `:8443` | no | HTTPS listen address for the agent API. |
| `DROXY_DATA_DIR` | `~/.droxy` (local run); `/data` in Docker; `/var/lib/droxy` in systemd example | no | Data directory for token hash, TLS cert/key, and mTLS CA/registry. |
| `DROXY_MTLS` | app default when unset: `false` (examples/installers set `true`) | yes | Require a client certificate issued by this agent (recommended). |
| `DROXY_TLS_SANS` | empty | yes | Extra TLS certificate SANs (comma-separated DNS names/IPs). Applied when cert is generated. |
| `DROXY_READ_ONLY` | `false` | yes | Refuse mutating API requests (view-only mode). |
| `DROXY_ALLOW_EXEC` | `false` | yes | Enable interactive container exec WebSocket (`/containers/:id/exec`). |
| `DROXY_ALLOW_BINDS` | `false` | yes | Allow host-path bind mounts on container create (docker socket mount always refused). |
| `DROXY_ROTATE_TOKEN` | `false` | yes | Rotate access token once on next start (new token printed in logs), then set back to `false`. |
| `DROXY_PROXY_ADDR` | empty (disabled) | yes | Optional legacy subdomain reverse-proxy listen address. |

Docker Compose-only variables (from `.env` / `docker-compose.yaml`):

| Variable | Default | Optional | Description |
|---|---:|:---:|---|
| `DROXY_BIND` | `127.0.0.1` | yes | Host interface to publish the agent port on. Use a trusted/private IP; avoid public exposure. |
| `DROXY_PORT` | `8443` | yes | Host port published to container `8443`. |
