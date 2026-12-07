# Droxy Agent

A secure Docker management agent. It exposes an authenticated, TLS-only HTTP API
for managing containers, images, networks and volumes on the host it runs on.
The companion desktop UI lives in `~/RND/droxy-desktop`.

> **Docker socket access is root-equivalent on the host.** The controls below
> reduce the attack surface, but treat the access token like a root password.

## Run

```bash
docker compose up -d --build
docker logs droxy-agent        # shows the access token (once) and cert fingerprint
```
or `go run .` (data in `~/.droxy`). On first start the agent prints:
- the **access token** (only its SHA-256 is stored; rotate with `DROXY_ROTATE_TOKEN=true`)
- the **certificate fingerprint** – verify it in the desktop UI when adding the agent. Re-read it any time over SSH: `docker exec droxy-agent /droxy fingerprint` (or `./droxy fingerprint`).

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

## API (`/api/v1`, `Authorization: Bearer <token>`)
| | |
|---|---|
| `GET /health`, `GET /info` | status, host summary |
| `GET/POST /containers` | list (`?all=false`), create (pulls image if missing) |
| `GET/PATCH/DELETE /containers/:id` | inspect, update restart/memory/cpus, remove (`?force=&volumes=`) |
| `POST /containers/:id/{start,stop,restart,pause,unpause,kill,rename}` | lifecycle |
| `GET /containers/:id/logs?tail=&follow=`, `GET /containers/:id/stats` | logs, stats |
| `GET /images`, `POST /images/pull`, `DELETE /images/:id` | images |
| `GET /networks`, `GET /volumes` | read-only listings |

## Env
`DROXY_LISTEN` (:8443), `DROXY_DATA_DIR`, `DROXY_TLS_SANS`, `DROXY_READ_ONLY`,
`DROXY_ALLOW_BINDS`, `DROXY_ROTATE_TOKEN`, `DROXY_PROXY_ADDR` (optional legacy
subdomain reverse proxy, off by default).
