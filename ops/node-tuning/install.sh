#!/bin/bash
# Installs (or updates) dark-net-tune and applies it now.
#   bash install.sh   (from a checkout of this folder)
#   curl -fsSL https://raw.githubusercontent.com/darktunnelmika/dark-xray-pro/release/v2/ops/node-tuning/install.sh | sudo bash
set -euo pipefail
[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 1; }
src=$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd || true)
base=https://raw.githubusercontent.com/darktunnelmika/dark-xray-pro/release/v2/ops/node-tuning
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
for f in dark-net-tune dark-net-tune.service; do
  if [ -n "$src" ] && [ -f "$src/$f" ]; then cp "$src/$f" "$tmp/$f"; else curl -fsSL "$base/$f" -o "$tmp/$f"; fi
done
bash -n "$tmp/dark-net-tune"
install -m 0755 "$tmp/dark-net-tune" /usr/local/sbin/dark-net-tune
install -m 0644 "$tmp/dark-net-tune.service" /etc/systemd/system/dark-net-tune.service
systemctl daemon-reload
systemctl enable dark-net-tune.service >/dev/null
systemctl restart dark-net-tune.service
journalctl -u dark-net-tune -n 5 --no-pager -o cat
