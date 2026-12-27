# Node network tuning (`dark-net-tune`)

For foreign nodes and Iran relays. A boot-time service works out the network
settings from the server's **own cores and RAM**, so after an upgrade (more
cores or RAM) they grow by themselves — nothing to edit.

| What | Value | Why |
|---|---|---|
| RPS/RFS | every core | cloud NICs often have one queue, so one core did all packet work (softirq) while the other sat idle |
| `tcp_mem` | 25 / 35 / 50 % of RAM | busy 4 GB servers hit TCP memory pressure at 1 GB and pruned packets (retransmits, slowness) |
| orphans, SYN backlog, somaxconn | 262144 / 65536 / 65536 | thousands of short proxied connections at the evening peak |
| softirq budget | 600 packets, 8 ms | more packets per pass, fewer deferred ones |
| keepalive | 600 s | dead client connections are freed after ~12 min, not 2 h |
| BBR + fq | on | |

Install or update, and apply now:

```sh
curl -fsSL https://raw.githubusercontent.com/darktunnelmika/dark-xray-pro/release/v2/ops/node-tuning/install.sh | sudo bash
```

Overrides in `/etc/default/dark-net-tune`, e.g. `TCP_MEM_PCT="20 30 40"`.
Check: `journalctl -u dark-net-tune`, `nstat -az TcpExtTCPRcvPruned`.

**فارسی:** تنظیم شبکهٔ نودها و سرورهای ایران که هر بار روشن شدن سرور از روی تعداد هسته و رم خودش حساب می‌شود؛ با ارتقای سرور خودش بزرگ‌تر می‌شود. پردازش بسته‌ها را روی همهٔ هسته‌ها پخش می‌کند و حافظهٔ TCP را متناسب با رم بالا می‌برد تا بسته‌ها دور ریخته نشوند.
