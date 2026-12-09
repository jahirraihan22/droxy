#!/usr/bin/env bash
set -euo pipefail
# Uninstall droxy-agent service/binary. Keeps /etc/droxy and /var/lib/droxy by default.
# Pass --purge to remove config+data too.

PURGE=false
[[ "${1:-}" == "--purge" ]] && PURGE=true

if [[ ${EUID:-$(id -u)} -ne 0 ]]; then echo "run as root" >&2; exit 1; fi

systemctl disable --now droxy-agent 2>/dev/null || true
rm -f /etc/systemd/system/droxy-agent.service
systemctl daemon-reload
rm -f /usr/local/bin/droxy /usr/local/bin/droxyctl

if $PURGE; then
  rm -rf /etc/droxy /var/lib/droxy
  echo "removed service, binary, config and data"
else
  echo "removed service and binary (kept /etc/droxy and /var/lib/droxy; use --purge to delete)"
fi
