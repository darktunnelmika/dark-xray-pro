# Relay kernel tuning

Kernel settings for the Iran relay servers (the BackPack tunnel servers that
users connect to). One file, `/etc/sysctl.d/zz-dark-relay.conf`:

| Setting | Value | Why |
|---|---|---|
| `net.ipv4.tcp_max_orphans` | 262144 | at the evening peak the old 32768–65536 was passed and the kernel reset connections (`TCP: too many orphaned sockets`) |

Install or update (also replaces the older `zz-claude-orphans.conf`):

```sh
curl -fsSL https://raw.githubusercontent.com/darktunnelmika/dark-xray-pro/release/v2/ops/relay-tuning/install.sh | sudo bash
```

Iran servers often cannot reach GitHub: copy this folder there and run
`bash install.sh` from it. Check with `journalctl -k | grep orphan`.

**فارسی:** تنظیم کرنل سرورهای ایران. سقف اتصال‌های رهاشده (orphan) از ۳۲ تا ۶۵ هزار به ۲۶۲ هزار رسید؛ در اوج شب سقف قبلی پر می‌شد و کرنل اتصال کاربرها را قطع می‌کرد.
