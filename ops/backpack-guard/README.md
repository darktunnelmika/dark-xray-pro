# BackPack tunnel guard (`dark-bp-guard`)

Runs on every server with BackPack tunnels (`backpack-server-*.service`),
foreign nodes and Iran relays alike. It needs nothing from the HUB or from
anyone watching: two systemd timers do the work.

| Timer | When | What |
|---|---|---|
| `dark-bp-guard.timer` | every 5 min | restarts a tunnel using more than `LIMIT_MB`, or the biggest one when available RAM is under `MIN_FREE_PCT` |
| `dark-bp-daily.timer` | 05:10 Tehran (01:40 UTC) | restarts every tunnel, one at a time, at the quietest hour |

A tunnel is never restarted twice within `COOLDOWN` seconds. Each restart
drops that tunnel's users for a few seconds, so the limit is generous:
**20% of the server's RAM, at least 1000 MB** (a busy tunnel normally uses
300–800 MB). The older `claude-bp-guard` used a fixed 493 MB and restarted
busy tunnels every 30 minutes; `install.sh` replaces it.

## Install or update

Foreign nodes need nothing: **dark-node v2.17.0+ carries this guard and
installs or updates it on start** (`internal/v2/nodeagent/bpguard/` is a copy
of this folder, checked by a test; turn it off with `DXP_BPGUARD=off` in the
node's environment). Servers without dark-node, such as the Iran relays:

```sh
curl -fsSL https://raw.githubusercontent.com/darktunnelmika/dark-xray-pro/release/v2/ops/backpack-guard/install.sh | sudo bash
```

## Settings (optional)

`/etc/default/dark-bp-guard`, for example:

```sh
LIMIT_MB=1500      # default: 20% of RAM, at least 1000
MIN_FREE_PCT=8     # restart the biggest tunnel under this much available RAM
COOLDOWN=1800      # seconds between two restarts of one tunnel
```

## Check

```sh
dark-bp-guard status             # memory per tunnel and the limits in use
journalctl -t dark-bp-guard      # every restart and its reason
systemctl list-timers 'dark-bp-*'
```

---

**فارسی:** این نگهبان روی هر سروری که تونل بک‌پک دارد نصب می‌شود و بدون نیاز به هاب یا کسی کار می‌کند. هر ۵ دقیقه اگر رم یک تونل از ۲۰٪ رم سرور (حداقل ۱۰۰۰ مگ) بیشتر شود یا رم آزاد سرور زیر ۸٪ برود، آن تونل را ری‌استارت می‌کند؛ هر روز ساعت ۵:۱۰ صبح هم همه‌ی تونل‌ها یکی‌یکی ری‌استارت می‌شوند. روی نودهای خارج، ایجنت dark-node از نسخه‌ی v2.17.0 خودش نگهبان را نصب و به‌روز می‌کند؛ روی سرورهای ایران (بدون ایجنت) نصب یا آپدیت با همان دستور بالا. وضعیت: `dark-bp-guard status`.
