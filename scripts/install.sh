#!/usr/bin/env sh
set -eu

# Droxy agent installer (Linux, systemd).
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/jahirraihan22/droxy/agent/scripts/install.sh | sudo sh
# Options (env vars):
#   DROXY_VERSION=v0.1.0   (default: latest)
#   DROXY_LISTEN=:8443
#   DROXY_MTLS=true

REPO="${DROXY_REPO:-jahirraihan22/droxy}"
VERSION="${DROXY_VERSION:-latest}"
LISTEN="${DROXY_LISTEN:-:8443}"
MTLS="${DROXY_MTLS:-true}"
INSTALL_BIN="/usr/local/bin/droxy"
CTL_BIN="/usr/local/bin/droxyctl"
DATA_DIR="/var/lib/droxy"
CONFIG_DIR="/etc/droxy"
ENV_FILE="$CONFIG_DIR/droxy.env"
SERVICE_NAME="droxy-agent"
SERVICE_FILE="/etc/systemd/system/${SERVICE_NAME}.service"

need() { command -v "$1" >/dev/null 2>&1 || { echo "error: missing required command: $1" >&2; exit 1; }; }

if [ "$(id -u)" -ne 0 ]; then
  echo "error: run as root (use: curl ... | sudo sh)" >&2
  exit 1
fi

OS="$(uname -s | tr '[:upper:]' '[:lower:]')"
ARCH="$(uname -m)"
case "$OS" in
  linux) ;;
  *) echo "error: unsupported OS: $OS (this installer supports Linux + systemd)" >&2; exit 1;;
esac
case "$ARCH" in
  x86_64|amd64) ARCH="amd64" ;;
  aarch64|arm64) ARCH="arm64" ;;
  *) echo "error: unsupported architecture: $ARCH" >&2; exit 1;;
esac

need curl
need tar
need systemctl
need install

TMP="$(mktemp -d)"
cleanup() { rm -rf "$TMP"; }
trap cleanup EXIT INT TERM

if [ "$VERSION" = "latest" ]; then
  BASE_URL="https://github.com/${REPO}/releases/latest/download"
else
  BASE_URL="https://github.com/${REPO}/releases/download/${VERSION}"
fi
ASSET="droxy-agent_linux_${ARCH}.tar.gz"
URL="${BASE_URL}/${ASSET}"
SUMS_URL="${BASE_URL}/checksums.sha256"

echo "[droxy] installing droxy-agent (${VERSION}, linux/${ARCH})"
echo "[droxy] downloading ${URL}"
curl -fL --retry 3 --proto '=https' --tlsv1.2 -o "$TMP/$ASSET" "$URL"

if curl -fsSL --retry 3 --proto '=https' --tlsv1.2 -o "$TMP/checksums.sha256" "$SUMS_URL"; then
  echo "[droxy] verifying checksum"
  (cd "$TMP" && grep "  ${ASSET}\$" checksums.sha256 | sha256sum -c -)
else
  echo "[droxy] warning: checksums.sha256 not found, skipping checksum verification"
fi

tar -xzf "$TMP/$ASSET" -C "$TMP"
BIN_SRC=""
for c in "$TMP/droxy-agent" "$TMP/droxy" "$TMP"/droxy-agent_*; do
  if [ -f "$c" ]; then BIN_SRC="$c"; break; fi
done
[ -n "$BIN_SRC" ] || { echo "error: droxy-agent binary not found in archive" >&2; exit 1; }

echo "[droxy] installing binary -> $INSTALL_BIN"
install -o root -g root -m 0755 "$BIN_SRC" "$INSTALL_BIN"

echo "[droxy] installing CLI wrapper -> $CTL_BIN"
cat > "$CTL_BIN" <<WRAP
#!/usr/bin/env sh
set -eu
# Convenience wrapper: uses the systemd service data dir by default so CLI
# commands (fingerprint/issue-client/list-clients/revoke-client) operate on the
# same cert/CA/token store as droxy-agent.service.
export DROXY_DATA_DIR="\${DROXY_DATA_DIR:-$DATA_DIR}"
exec /usr/local/bin/droxy "\$@"
WRAP
chmod 0755 "$CTL_BIN"

echo "[droxy] creating directories"
install -d -o root -g root -m 0755 "$CONFIG_DIR"
install -d -o root -g root -m 0700 "$DATA_DIR"

if [ ! -f "$ENV_FILE" ]; then
  echo "[droxy] creating config -> $ENV_FILE"
  cat > "$ENV_FILE" <<EOF
# Droxy agent configuration (systemd EnvironmentFile)
DROXY_LISTEN=${LISTEN}
DROXY_DATA_DIR=${DATA_DIR}

# Security defaults (recommended)
DROXY_MTLS=${MTLS}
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

echo "[droxy] installing systemd unit -> $SERVICE_FILE"
cat > "$SERVICE_FILE" <<'UNIT'
[Unit]
Description=Droxy Docker Management Agent
Documentation=https://github.com/jahirraihan22/droxy
Wants=network-online.target
After=network-online.target docker.service

[Service]
Type=simple
ExecStart=/usr/local/bin/droxy
EnvironmentFile=-/etc/droxy/droxy.env
WorkingDirectory=/var/lib/droxy
Restart=on-failure
RestartSec=3
StartLimitBurst=10
StartLimitIntervalSec=60
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=strict
ProtectHome=true
ReadWritePaths=/var/lib/droxy
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectControlGroups=true
RestrictSUIDSGID=true
LockPersonality=true
RestrictRealtime=true
AmbientCapabilities=CAP_NET_BIND_SERVICE
CapabilityBoundingSet=CAP_NET_BIND_SERVICE
TimeoutStopSec=15
KillMode=mixed

[Install]
WantedBy=multi-user.target
UNIT
chmod 0644 "$SERVICE_FILE"

systemctl daemon-reload
systemctl enable --now "$SERVICE_NAME"

echo
echo "[droxy] installed and started."
systemctl --no-pager --full status "$SERVICE_NAME" 2>/dev/null | sed -n '1,10p' || true
echo
echo "[droxy] certificate fingerprint (service data dir: $DATA_DIR):"
DROXY_DATA_DIR="$DATA_DIR" "$INSTALL_BIN" fingerprint || true
echo
echo "Next steps:"
echo "  - Token (shown once on first start): sudo journalctl -u ${SERVICE_NAME} -n 200 --no-pager | grep 'ACCESS TOKEN'"
echo "  - Edit config: sudoedit ${ENV_FILE} && sudo systemctl restart ${SERVICE_NAME}"
echo "  - CLI wrapper (uses service data dir by default): sudo droxyctl fingerprint"
echo "  - Issue client cert (if mTLS enabled): sudo droxyctl issue-client <name> 365 > <name>.pem"
echo "  - List/revoke client certs: sudo droxyctl list-clients | sudo droxyctl revoke-client <name>"
echo "  - Logs: sudo journalctl -u ${SERVICE_NAME} -f"
echo "  - Uninstall: sudo systemctl disable --now ${SERVICE_NAME} && sudo rm -f ${INSTALL_BIN} ${CTL_BIN} ${SERVICE_FILE}"
