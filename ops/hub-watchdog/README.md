# Hub watchdog

`dark-hub2` is restarted by systemd when it crashes, but not when it is alive
and answers nothing. This watchdog asks the hub once a minute
(`/app/healthz`: a database read and a write within three seconds; on an
older hub, the Mini App page). After three failed checks in a row it keeps a
goroutine dump in `/root/hub-hang-*-goroutines.txt` (the newest five),
restarts the hub and tells the bot's owners in Telegram. It does not restart
again within ten minutes, and leaves alone a hub that is stopped or has just
started (an install, a restore).

Install on the hub's server, as root:

    install -m 0755 dark-hub-watchdog /usr/local/sbin/dark-hub-watchdog
    install -m 0644 dark-hub-watchdog.service dark-hub-watchdog.timer /etc/systemd/system/
    systemctl daemon-reload
    systemctl enable --now dark-hub-watchdog.timer

Try it without restarting anything (three failed checks against a closed
port, then a test message to the owners):

    for i in 1 2 3; do WATCHDOG_DRY=1 WATCHDOG_URL=http://127.0.0.1:9 WATCHDOG_STATE=/run/dark-hub-watchdog-test dark-hub-watchdog; done

What it did: `journalctl -u dark-hub-watchdog`. Turn it off:
`systemctl disable --now dark-hub-watchdog.timer`.
