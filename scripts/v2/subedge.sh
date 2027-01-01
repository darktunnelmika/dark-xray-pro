#!/bin/bash
# dark-subedge: resellers' own subscription domains on the subscription server
# (an nginx box that passes subscriptions on to the HUB; see repdomain.go).
#
# Every run (a systemd timer, every 2 minutes) it asks the HUB which domains
# it has work on and:
#   pending  -> checks the DNS points here, gets a Let's Encrypt certificate,
#               adds the nginx site, tests it, reports working or why not
#   active   -> checks it still works (DNS, certificate, the site), reports
#               a change at once and otherwise every 6 hours
#   removing -> takes the site and certificate away, reports it gone
#
# Settings in /etc/dark-subedge.env:
#   HUB=https://127.0.0.1:12087   the HUB as this box reaches it
#   HUB_HOST=steven.darkvpn.info  the HUB's own name
#   TOKEN=...                     from the panel: GET /api/v2/admin/subedge/token
#   TEMPLATE=sub-darkvpn          the nginx site to copy (its domain is replaced)
#   PORT=2087
#   EDGE_IP=213.176.127.129       this server's public address, where resellers point
#                                 their A record (its own way out may show another)
#   ACME_PROXY=http://10.77.64.2:3128  optional: an HTTP proxy for Let's Encrypt only,
#                                 when this box's own way out cuts TLS (the filter in
#                                 Iran lets the challenge in but drops the certificate
#                                 download): a proxy on the HUB reached through the
#                                 tunnel. Used for new certificates and, through a
#                                 certbot.service drop-in this script keeps, renewals.
set -u
exec 9>/run/dark-subedge.lock
flock -n 9 || exit 0
. /etc/dark-subedge.env
PORT=${PORT:-2087}
STATE=/var/lib/dark-subedge
mkdir -p "$STATE"
log() { echo "$(date -u +%FT%TZ) $*"; }

hub() { # method path [json]
  curl -sk --max-time 20 -X "$1" -H "Authorization: Bearer $TOKEN" -H "Host: $HUB_HOST:$PORT" -H "Content-Type: application/json" \
    ${3:+--data "$3"} "$HUB$2"
}
report() { # domain ok error cert_until removed
  hub POST /api/v2/edge/report "$(jq -cn --arg d "$1" --argjson ok "$2" --arg e "$3" --argjson c "${4:-0}" --argjson r "${5:-false}" \
    '{domain:$d, ok:$ok, error:$e, cert_until:$c, removed:$r}')" >/dev/null
  echo "$2|$3" > "$STATE/$1.last"; date +%s > "$STATE/$1.sent"
}

# acme: certbot through ACME_PROXY when set (and nothing else: the HUB and
# the DNS lookups go their own way)
acme() {
  if [ -n "${ACME_PROXY:-}" ]; then HTTPS_PROXY="$ACME_PROXY" https_proxy="$ACME_PROXY" certbot "$@"; else certbot "$@"; fi
}
# renewals run from certbot.timer, not from here: keep its drop-in in step
# with ACME_PROXY
renew_proxy() {
  local f=/etc/systemd/system/certbot.service.d/dark-acme-proxy.conf want=""
  [ -n "${ACME_PROXY:-}" ] && want=$(printf '[Service]\nEnvironment=HTTPS_PROXY=%s\nEnvironment=https_proxy=%s\n' "$ACME_PROXY" "$ACME_PROXY")
  [ "$(cat "$f" 2>/dev/null)" = "$want" ] && return
  if [ -n "$want" ]; then mkdir -p "${f%/*}"; printf '%s\n' "$want" > "$f"; else rm -f "$f"; fi
  systemctl daemon-reload 2>/dev/null
}
renew_proxy

MYIP=${EDGE_IP:-}
[[ "$MYIP" =~ ^[0-9]+(\.[0-9]+){3}$ ]] || { log "EDGE_IP is not set in /etc/dark-subedge.env"; exit 1; }

# doh name type: the answers the world sees (DNS over HTTPS: resolvers in
# Iran answer filtered names with internal addresses)
doh() {
  local t=$([ "$2" = AAAA ] && echo 28 || echo 1) out
  for u in "https://cloudflare-dns.com/dns-query?name=$1&type=$2" "https://dns.google/resolve?name=$1&type=$2"; do
    out=$(curl -s --max-time 8 -H 'accept: application/dns-json' "$u") || continue
    echo "$out" | jq -e '.Status' >/dev/null 2>&1 || continue
    echo "$out" | jq -r --argjson t "$t" '.Answer[]? | select(.type==$t) | .data' | sort -u
    return 0
  done
  return 1
}

# dns_err domain: empty when the domain points here, else why not
dns_err() {
  local a aaaa
  a=$(doh "$1" A) || { echo "DNS: could not look $1 up just now (will try again)"; return; }
  aaaa=$(doh "$1" AAAA | head -1)
  if [ -z "$a" ]; then echo "DNS: $1 has no A record yet (it must point to $MYIP)"; return; fi
  if [ "$a" != "$MYIP" ]; then echo "DNS: $1 points to $(echo $a | tr '\n' ' ')- it must point only to $MYIP (on Cloudflare: proxy off, DNS only)"; return; fi
  if [ -n "$aaaa" ]; then echo "DNS: remove the AAAA (IPv6) record of $1"; return; fi
}
cert_until() { date -d "$(openssl x509 -enddate -noout -in "/etc/letsencrypt/live/$1/fullchain.pem" 2>/dev/null | cut -d= -f2)" +%s 2>/dev/null || echo 0; }
site_err() { # the site answers with a valid certificate
  local code
  code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 10 --resolve "$1:$PORT:127.0.0.1" "https://$1:$PORT/" 2>/dev/null)
  case "$code" in 2??|3??|4??) ;; *) echo "the site does not answer on $1:$PORT (HTTP ${code:-none})";; esac
}

setup() {
  local d=$1 e site=/etc/nginx/sites-available/rd-$1
  e=$(dns_err "$d")
  case "$e" in "DNS: could not look"*) log "$d: $e"; return;; esac # stays pending, next run tries again
  [ -n "$e" ] && { report "$d" false "$e"; log "$d: $e"; return; }
  # a new domain, or one coming back after a while whose certificate is
  # (nearly) out of date: get one
  if [ ! -f "/etc/letsencrypt/live/$d/fullchain.pem" ] || ! openssl x509 -checkend 604800 -noout -in "/etc/letsencrypt/live/$d/fullchain.pem" >/dev/null 2>&1; then
    if ! out=$(acme certonly --standalone --non-interactive --agree-tos --register-unsafely-without-email --preferred-challenges http \
        --cert-name "$d" -d "$d" 2>&1); then
      e=$(echo "$out" | grep -iE "detail|error|too many|unauthorized|timeout" | head -2 | tr '\n' ' ' | cut -c1-250)
      report "$d" false "certificate: ${e:-the certificate authority refused}"; log "$d: certbot failed: $e"; return
    fi
  fi
  if grep -rlq --exclude="rd-$d" -E "server_name[^;]*[[:space:]]$d[;[:space:]]" /etc/nginx/sites-enabled/ 2>/dev/null; then
    report "$d" false "this domain is already used by another site on the server"; return
  fi
  { echo "# $d: a reseller's own subscription domain (dark-subedge)"
    grep -v '^#' "/etc/nginx/sites-available/$TEMPLATE" | sed -e "s#^\(\s*server_name\s\).*;#\1$d;#" -e "s#/etc/letsencrypt/live/[^/]*/#/etc/letsencrypt/live/$d/#g"
  } > "$site"
  ln -sf "$site" "/etc/nginx/sites-enabled/rd-$d"
  if ! nginx -t >/dev/null 2>&1; then
    rm -f "/etc/nginx/sites-enabled/rd-$d" "$site"
    report "$d" false "nginx refused the site"; log "$d: nginx -t failed"; return
  fi
  systemctl reload nginx; sleep 1
  e=$(site_err "$d"); [ -n "$e" ] && { report "$d" false "$e"; log "$d: $e"; return; }
  report "$d" true "" "$(cert_until "$d")"; log "$d: active"
}

check() {
  local d=$1 e
  [ -f "/etc/nginx/sites-enabled/rd-$d" ] || { setup "$d"; return; }
  e=$(dns_err "$d")
  case "$e" in "DNS: could not look"*) return;; esac # a lookup that failed is not the domain's fault
  [ -z "$e" ] && e=$(site_err "$d")
  local now="true|" ; [ -n "$e" ] && now="false|$e"
  local last sent; last=$(cat "$STATE/$d.last" 2>/dev/null); sent=$(cat "$STATE/$d.sent" 2>/dev/null || echo 0)
  if [ "$now" != "$last" ] || [ $(( $(date +%s) - sent )) -gt 21600 ]; then
    if [ -n "$e" ]; then report "$d" false "$e"; log "$d: $e"; else report "$d" true "" "$(cert_until "$d")"; fi
  fi
}

teardown() {
  local d=$1
  rm -f "/etc/nginx/sites-enabled/rd-$d" "/etc/nginx/sites-available/rd-$d"
  nginx -t >/dev/null 2>&1 && systemctl reload nginx
  acme delete --non-interactive --cert-name "$d" >/dev/null 2>&1
  rm -f "$STATE/$d.last" "$STATE/$d.sent"
  report "$d" true "" 0 true; log "$d: removed"
}

list=$(hub GET "/api/v2/edge/domains?ip=$MYIP") || exit 0
echo "$list" | jq -e 'type=="array"' >/dev/null 2>&1 || { log "the HUB answered: $(echo "$list" | head -c 200)"; exit 0; }
echo "$list" | jq -r '.[] | "\(.state) \(.domain)"' | while read -r st d; do
  [[ "$d" =~ ^[a-z0-9.-]+$ ]] || continue
  case "$st" in
    pending) setup "$d" ;;
    active) check "$d" ;;
    removing) teardown "$d" ;;
  esac
done
