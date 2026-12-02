# The join watch's logs: the bar's USB log after pairing

Phase 3's task 1.4, for lane pair's join watch (4.7, `POST /api/pair/join`, R5.3) and seam S3-3. Each file is what the bar prints on its USB console from pairing's `ok` to how its first join went: the provisioning result, the restart, the ROM's boot after a software reset, the bootloader, llm-bar's boot, paired with one saved network, then the Wi-Fi.

**Adapted, not recorded** (2026-11-24). No session can reach the board before lane board, so these are made from:
- herdr-pager's recorded log lines (`bridge/internal/setup/join_test.go` at `199a40f`: the ROM's first line, and the kit's `connecting to saved network 1`, `not connected (reason 1)`, `connected, RSSI -48 dBm`, with their timestamps' shape);
- the lines the bar prints, from its code: the kit's Wi-Fi (`lcd349-kit` `v0.2.2`, `components/lcd349/src/hw/wifi.c`) and llm-bar's own (`device/main/platform/main.c`, `pump.c`, `settings.c`, `exec.c`, `device/main/net/ssh_link.c`), with `PROJECT_VER` 0.3.0;
- the board build's log settings (`device/sdkconfig`): INFO, no colours, timestamps in ms since boot (`CONFIG_LOG_TIMESTAMP_SOURCE_RTOS`), the bootloader at INFO.

The ROM's lines after `rst:` and the bootloader's are an ESP32-S3's usual ones, shortened to its first and last line; their addresses are made up. Lane board's 9.2 reads the real log and says where it differs.

**Line ends:** the files end each line in `\n`. The bar sends `\r\n` (`CONFIG_LIBC_STDOUT_LINE_ENDING_CRLF`), so a test that plays a log to devsim sends `\r\n`, and the watch must read both.

**What isn't here:** the Wi-Fi driver's own `wifi:` lines at INFO, some of which name the network (such as `wifi:connected with <ssid>, aid = …`): the watch must ignore every line but the ones below. No log holds a `prov_set` or a password: pairing's passwords went before `ok`, and the bar never prints them.

| File | What happened | The lines that say so |
|---|---|---|
| `joined.log` | The bar joined its network at once, and dialled `serve` | `lcd349_wifi: connecting to saved network 1`, then `lcd349_wifi: connected, RSSI -48 dBm`, then `ssh_link: dialling the bridge` |
| `refused.log` | The network refused the password, three times | `connecting to saved network 1`, then `W (…) lcd349_wifi: not connected (reason 1)`, three times. Reason 1 is the kit's `LCD349_WIFI_REASON_AUTH` (`lcd349_wifi.h`), which it gives for the driver's `AUTH_FAIL`, `AUTH_EXPIRE`, `4WAY_HANDSHAKE_TIMEOUT`, `HANDSHAKE_TIMEOUT`, `MIC_FAILURE` and `802_1X_AUTH_FAILED`. An attempt that times out after 20 s (`CONNECT_TIMEOUT_MS`) is reason 3, `LOST`, instead |
| `not-seen.log` | None of its saved networks was in view: 5 GHz only, out of range, or named differently | Nothing after `settings: wifi: 1 networks, LCD349_OK`: when no saved network is in a scan, the kit sets `NOT_FOUND` and logs nothing at INFO, so the watch tells it by no `connecting to saved network` line within its wait |

**The kit's timing** (`wifi.c`): it scans at once when started, then, while not connected, every 60 s (`LCD349_WIFI_SCAN_INTERVAL_S`), and tries the first saved network it sees. So `refused.log`'s three refusals are 60 s apart, and an answer after the firmware's retries takes about a minute for each retry waited for; lane pair chooses how many (R5.3), against N4's 60 s for a join. llm-bar's `pump.c` logs no join reason of its own (herdr-pager's does: `wifi: join refused (reason N)`).
