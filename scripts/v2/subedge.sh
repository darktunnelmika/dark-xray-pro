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

MYIP=$(cat "$STATE/ip" 2>/dev/null)
if [ -z "$MYIP" ] || [ $(( $(date +%s) - $(stat -c %Y "$STATE/ip" 2>/dev/null || echo 0) )) -gt 3600 ]; then
  ip=$(curl -s -4 --max-time 8 https://api.ipify.org || curl -s -4 --max-time 8 https://ifconfig.me)
  [[ "$ip" =~ ^[0-9]+(\.[0-9]+){3}$ ]] && { MYIP=$ip; echo "$ip" > "$STATE/ip"; }
fi

# dns_ok domain: empty when the domain points here, else why not
dns_err() {
  local a aaaa
  a=$(dig +short +time=4 +tries=2 A "$1" | grep -E '^[0-9.]+$' | sort -u)
  [ -z "$a" ] && a=$(dig +short +time=4 +tries=2 A "$1" @8.8.8.8 | grep -E '^[0-9.]+$' | sort -u)
  aaaa=$(dig +short +time=4 +tries=2 AAAA "$1" | grep ':' | head -1)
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
  e=$(dns_err "$d"); [ -n "$e" ] && { report "$d" false "$e"; log "$d: $e"; return; }
  if [ ! -f "/etc/letsencrypt/live/$d/fullchain.pem" ]; then
    if ! out=$(certbot certonly --standalone --non-interactive --agree-tos --register-unsafely-without-email --preferred-challenges http \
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
  e=$(dns_err "$d"); [ -z "$e" ] && e=$(site_err "$d")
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
  certbot delete --non-interactive --cert-name "$d" >/dev/null 2>&1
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
