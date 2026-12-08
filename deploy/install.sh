#!/usr/bin/env bash
set -euo pipefail

# Droxy agent installer (no Docker required).
# Usage:
#   sudo ./deploy/install.sh [--bin ./dist/droxy-agent] [--listen :8443] [--data-dir /var/lib/droxy]
# Re-runs are safe (idempotent): preserves /etc/droxy/droxy.env and data (token/certs/CA).

BIN_SRC=""
LISTEN=":8443"
DATA_DIR="/var/lib/droxy"
CONFIG_DIR="/etc/droxy"
ENV_FILE="$CONFIG_DIR/droxy.env"
SERVICE_NAME="droxy-agent"
SERVICE_FILE="/etc/systemd/system/${SERVICE_NAME}.service"
INSTALL_BIN="/usr/local/bin/droxy"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --bin) BIN_SRC="$2"; shift 2;;
    --listen) LISTEN="$2"; shift 2;;
    --data-dir) DATA_DIR="$2"; shift 2;;
    -h|--help) sed -n '1,20p' "$0"; exit 0;;
    *) echo "unknown arg: $1" >&2; exit 2;;
  esac
done

if [[ ${EUID:-$(id -u)} -ne 0 ]]; then
  echo "error: run as root (sudo $0 ...)" >&2
  exit 1
fi
if ! command -v systemctl >/dev/null 2>&1; then
  echo "error: systemd (systemctl) is required for this installer" >&2
  exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
REPO_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

if [[ -z "$BIN_SRC" ]]; then
  if [[ -x "$REPO_DIR/dist/droxy-agent" ]]; then
    BIN_SRC="$REPO_DIR/dist/droxy-agent"
  else
    echo "error: no --bin given and $REPO_DIR/dist/droxy-agent not found. Build first: make build" >&2
    exit 1
  fi
fi
if [[ ! -f "$BIN_SRC" ]]; then
  echo "error: binary not found: $BIN_SRC" >&2
  exit 1
fi

echo "[droxy] installing binary -> $INSTALL_BIN"
install -o root -g root -m 0755 "$BIN_SRC" "$INSTALL_BIN"

echo "[droxy] creating directories"
install -d -o root -g root -m 0755 "$CONFIG_DIR"
install -d -o root -g root -m 0700 "$DATA_DIR"

if [[ ! -f "$ENV_FILE" ]]; then
  echo "[droxy] creating config -> $ENV_FILE"
  cat > "$ENV_FILE" <<EOF
# Droxy agent configuration (systemd EnvironmentFile)
DROXY_LISTEN=$LISTEN
DROXY_DATA_DIR=$DATA_DIR

# Security defaults (recommended)
DROXY_MTLS=true
DROXY_READ_ONLY=false
DROXY_ALLOW_EXEC=false
DROXY_ALLOW_BINDS=false

# Comma-separated extra TLS SANs (hostnames/IPs) if clients connect by name/IP.
#DROXY_TLS_SANS=10.0.0.5,myhost.example.com

# Optional legacy subdomain reverse proxy (disabled when empty)
#DROXY_PROXY_ADDR=:8080

# Set to true only once to rotate token on next restart, then set back to false.
DROXY_ROTATE_TOKEN=false
EOF
  chmod 0600 "$ENV_FILE"
else
  echo "[droxy] keeping existing config: $ENV_FILE"
fi

# Install/refresh systemd unit (safe to overwrite; config/data are separate)
echo "[droxy] installing systemd unit -> $SERVICE_FILE"
install -o root -g root -m 0644 "$SCRIPT_DIR/droxy-agent.service" "$SERVICE_FILE"

systemctl daemon-reload
systemctl enable --now "$SERVICE_NAME"

# Show status/fingerprint/token hint
echo
echo "[droxy] status:"
systemctl --no-pager --full status "$SERVICE_NAME" | sed -n '1,12p' || true
echo
echo "[droxy] certificate fingerprint:"
"$INSTALL_BIN" fingerprint || true
echo
echo "Next steps:"
echo "  - Token (shown once on first start): sudo journalctl -u $SERVICE_NAME -n 200 --no-pager | grep 'ACCESS TOKEN'"
echo "  - Edit config: sudoedit $ENV_FILE  && sudo systemctl restart $SERVICE_NAME"
echo "  - Issue client cert (if mTLS enabled): sudo $INSTALL_BIN issue-client <name> 365 > <name>.pem"
echo "  - Logs: sudo journalctl -u $SERVICE_NAME -f"
