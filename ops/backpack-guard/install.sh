#!/bin/bash
# Installs (or updates) dark-bp-guard on a server that runs BackPack tunnels.
#   bash install.sh            from a checkout of this folder
#   curl -fsSL https://raw.githubusercontent.com/darktunnelmika/dark-xray-pro/release/v2/ops/backpack-guard/install.sh | bash
# It replaces the older claude-bp-guard units if present; a custom
# /etc/default/claude-bp-guard is NOT carried over (its fixed limit was the
# cause of needless restarts): put overrides in /etc/default/dark-bp-guard.
set -euo pipefail
[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 1; }
src=$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd || true)
base=https://raw.githubusercontent.com/darktunnelmika/dark-xray-pro/release/v2/ops/backpack-guard
files="dark-bp-guard dark-bp-guard.service dark-bp-guard.timer dark-bp-daily.service dark-bp-daily.timer"
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
for f in $files; do
  if [ -n "$src" ] && [ -f "$src/$f" ]; then cp "$src/$f" "$tmp/$f"; else curl -fsSL "$base/$f" -o "$tmp/$f"; fi
done
bash -n "$tmp/dark-bp-guard"
for u in claude-bp-guard.timer claude-bp-daily.timer claude-bp-guard.service claude-bp-daily.service; do
  if [ -f "/etc/systemd/system/$u" ]; then systemctl disable --now "$u" >/dev/null 2>&1 || true; rm -f "/etc/systemd/system/$u"; fi
done
rm -f /usr/local/sbin/claude-bp-guard
[ -f /etc/default/claude-bp-guard ] && mv /etc/default/claude-bp-guard /etc/default/claude-bp-guard.old
install -m 0755 "$tmp/dark-bp-guard" /usr/local/sbin/dark-bp-guard
for f in dark-bp-guard.service dark-bp-guard.timer dark-bp-daily.service dark-bp-daily.timer; do
  install -m 0644 "$tmp/$f" "/etc/systemd/system/$f"
done
systemctl daemon-reload
systemctl enable --now dark-bp-guard.timer dark-bp-daily.timer >/dev/null
/usr/local/sbin/dark-bp-guard status
