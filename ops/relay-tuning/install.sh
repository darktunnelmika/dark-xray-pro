#!/bin/bash
# Installs the Dark relay kernel tuning on an Iran relay (or any tunnel server).
#   bash install.sh   (from a checkout of this folder)
#   curl -fsSL https://raw.githubusercontent.com/darktunnelmika/dark-xray-pro/release/v2/ops/relay-tuning/install.sh | sudo bash
set -euo pipefail
[ "$(id -u)" = 0 ] || { echo "run as root" >&2; exit 1; }
src=$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" 2>/dev/null && pwd || true)
f=zz-dark-relay.conf
tmp=$(mktemp); trap 'rm -f "$tmp"' EXIT
if [ -n "$src" ] && [ -f "$src/$f" ]; then cp "$src/$f" "$tmp"; else curl -fsSL "https://raw.githubusercontent.com/darktunnelmika/dark-xray-pro/release/v2/ops/relay-tuning/$f" -o "$tmp"; fi
# An older hand-made file set the same key lower.
rm -f /etc/sysctl.d/zz-claude-orphans.conf
install -m 0644 "$tmp" /etc/sysctl.d/$f
sysctl -q -p /etc/sysctl.d/$f
for key in $(grep -oE '^[a-z0-9_.]+' /etc/sysctl.d/$f); do
  other=$(grep -lE "^\s*$key\s*=" /etc/sysctl.conf /etc/sysctl.d/*.conf 2>/dev/null | grep -v "/$f$" || true)
  [ -n "$other" ] && echo "warning: $key is also set in: $other"
  echo "$key = $(sysctl -n "$key")"
done
