# Origin: herdr-pager's firmware link, provisioning and test rig, copied

Parts of `device/` are copies of herdr-pager's firmware (R1.2, design D4). herdr-pager is the owner's own project, published at [github.com/MaverickHQ/herdr-pager](https://github.com/MaverickHQ/herdr-pager) from its `v1.0.0` tag, and licensed Apache-2.0 like llm-bar; its files carry no per-file notices, so there are none to keep (decision 16).

The copies were made from herdr-pager's private repository, before its public `v1.0.0`. Its public history starts at that release, so the commits named here (`988a8e9`, `199a40f`, `104c456`) aren't in it. `<herdr-pager>` in the commands below is a checkout of that private repository.

- **Commit:** `988a8e95d826799fea8da55a72007407cdbb4385` (`988a8e9`), read-only: nothing in herdr-pager was edited (R13.5).
- **Date:** 2026-10-31, phase 1 task 1.8.
- **How:** `git archive`, never a working-tree copy:
  ```
  git -C <herdr-pager> archive 988a8e9 firmware/main/net firmware/main/prov | tar -x -C device --strip-components=1
  git -C <herdr-pager> archive 988a8e9 firmware/test_host/CMakeLists.txt firmware/test_host/run.sh firmware/test_host/sdkconfig.defaults firmware/test_host/main firmware/test_host/test_rig.c firmware/test_host/test_rig.h | tar -x -C device --strip-components=1
  ```

## `main/net/` and `main/prov/`: copied, comments corrected

`net/ssh_link.{c,h}`, `ssh_link_addr.{c,h}`, `ssh_link_lines.{c,h}`, `prov/prov.{c,h}` and `prov/emu_restart.{c,h}`. `ssh_link.c` is still the only file that includes the SSH library's headers (R1.3).

**The code is unchanged.** Every change is a comment that would otherwise mislead:
- `net/ssh_link.h`, line 1: "The SSH link to pager-bridge" is now "The SSH link to the host: llm-bar serve, which herdr-pager calls pager-bridge".
- `net/ssh_link.h` (twice) and `prov/prov.h`: "namespace "pager"" is now "namespace APP_NVS_NS, "llmbar"". The code always used `APP_NVS_NS`, and here `app/app.h` defines it as `CONFIG_LLMBAR_NVS_NS`, `"llmbar"` (R9.9). So the copies read and write the device key, host, port and host key in `llmbar`, and herdr-pager's pairing in `pager` is never touched.

**Left as herdr-pager wrote them:**
- the SSH user and exec request, both `pager`, which the copied host side (`internal/link/devsim`, `sshserver`) speaks too;
- the task name `pager_link`;
- the log texts that say "the bridge".

## `main/app/app.h`: a seed, not a copy

The copies include `app.h`, herdr-pager's app core header, for a few names. llm-bar's app core is lane fw's to write test-first (design D7), so `app/app.h` starts with only those names:
- `APP_LINK_DOWN` … `APP_LINK_HOST_KEY_CHANGED` (`app_link_t`), `app_ms_t`, `APP_HOST_NAME_MAX` (64), `APP_KEY_MAX` (95), and the keys `APP_KEY_HOST`, `APP_KEY_PORT` and `APP_KEY_HOST_KEY`: names and values as herdr-pager's `app.h`.
- `APP_LINE_MAX` is **4096**, llm-bar's line limit (design §Protocol), where herdr-pager's is 8192. `ssh_link_lines` delivers a longer line cut to 4,097 bytes, so the core sees it's too long (R9.1).
- `APP_NVS_NS` is **`CONFIG_LLMBAR_NVS_NS`** (`main/Kconfig.projbuild`, default `llmbar`), where herdr-pager's is `"pager"`.

## `test_host/`: the rig, adapted

| File | Change |
|---|---|
| `CMakeLists.txt` | The project is `llmbar_host_test` |
| `run.sh` | Paths say `device`, and it runs `llmbar_host_test.elf` |
| `sdkconfig.defaults` | Unchanged: the `linux` target, no IDF test runner, 1 kHz ticks |
| `main/test_main.c` | Unchanged: the Unity runner over the registered areas |
| `main/test_registry.h` | One comment: fixtures are under `LLMBAR_TESTDATA` (testdata/), not `PAGER_TESTDATA` |
| `main/CMakeLists.txt` | Takes `device/main/app/*.c` and `device/main/fetch/*.c` when they exist (lanes fw and ui), and `test_*.c`; `LLMBAR_TESTDATA` is the repository's `testdata/` |
| `main/Kconfig.projbuild` | New: `rsource`s `device/main/Kconfig.projbuild`, so code under test sees `CONFIG_LLMBAR_NVS_NS` |
| `test_rig.h`, `test_rig.c` | **Trimmed to the fixture reader.** herdr-pager's rig also drives herdr-pager's app core on a fake clock (`rig_boot`, `rig_line`, `rig_press` and the rest, over its `app_state_t`), which can't compile against an app core that lane fw hasn't written. `rig_read_fixture(rel, &len)` is kept, reading any file under `testdata/` (the protocol lines, the Countdown feed) |

## `main/platform/`, `main/app/` and `main/ui/`: the glue and pairing, adapted (ADR 0004)

R1.2 as amended: herdr-pager's platform glue and the device's side of pairing are **adapted, not copied**, because llm-bar's app core is its own. Lane goldens wrote them test-first in group 15 (S1-10 in the emulator, S1-9 for the core). herdr-pager at `988a8e9` was only read, with `git -C <herdr-pager> show 988a8e9:<path>`.

| llm-bar | Adapted from (herdr-pager at `988a8e9`) | What changed |
|---|---|---|
| `platform/main.c` | `firmware/main/platform/main.c` | The kit, then the default event loop (for the fetcher's `esp_http_client`), then the pump. No band or theme set-up: llm-bar's UI draws whole screens |
| `platform/settings.c` | `firmware/main/platform/settings.c` | Boot reads the stored setup line, whether `host` and `host_key` are both stored (else unpaired), the device key (`prov_identity`), the RTC, `LLMBAR_FW_VERSION` and `ui_measure`. The stored Wi-Fi networks (`wifi_n`, `wifiN_ssid`, `wifiN_pass`) go to the kit as herdr-pager's do, wiped after. No name, volume, brightness, colour or boot reason |
| `platform/exec.c` | `firmware/main/platform/executor.c` | The same shape: render, send, store (as a string), tone, RTC, serial (one `fwrite` with its `\n`), restart (the console drained first). New: fetch, handed to the pump's fetch task. Tones are by the card's name: `interrupt`, or a plain one |
| `platform/pump.c` | `firmware/main/platform/pump.c` | The same tasks and queue: button edges with the kit's time placed on the core's clock, link states and lines, the console's `@P ` lines, one app task calling `app_handle`. **Changed:** every queued button edge is handed over before any other queued event or the deadline (lane fw's review, item 2), where herdr-pager takes them in arrival order. The pump dials the link itself, on joining a network and then with a 2–30 s backoff, because llm-bar's core has no link actions. Fetches run on their own task (lane ui's note). Not copied: touch (no row hit-testing in the UI yet), power events, the Wi-Fi retry policy (`wifi_retry.c`), `evq.c`'s admission policy and the test hooks |
| `app/app.c`, `app/app.h`: pairing mode | `firmware/main/app/pairing.c` | Pairing mode is a flag in `app_state_t`, set by an unpaired boot (`app_boot_t.unpaired`), where herdr-pager keeps a static beside the state. The render model gains `APP_SCREEN_PAIR` |
| `app/pairing.c` | `firmware/main/app/pairing.c` | The @P exchange against the same fixtures: `prov_hello` on entry and every 2 s, a `prov_set` shown for 30 s, `prov_result` (`ok` three times, `cancelled`, `timeout`, `invalid`, `busy`). **Changed:** only a 1 s BOOT hold accepts; a short BOOT press, like PWR, cancels. Accepting stores `host`, `port`, `wifi_n`, `wifiN_ssid`/`wifiN_pass` and `host_key` (last) in `llmbar` only; no name, host name or erases. No NO DEVICE KEY screen, factory-reset chord or Pair again, which llm-bar's spec doesn't have. Its state is in `app_state_t.pair` |
| `app/pairing.c`'s `fingerprint` | `firmware/main/app/keys.c` (`app_fingerprint`) | The same: mbedtls's SHA-256 and base64 |
| `app/codec.c`'s `codec_prov_set`, `codec_prov_hello` | `pairing.c`'s `read_prov_set`, `ed25519_public`, `valid_pass` | Read with cJSON and the protocol codec's own checks (`raw_ok`, one object), where herdr-pager has its own JSON reader (`app_json.c`) |
| `ui/ui.c`: the pairing screen | `pairing.c`'s `render`, "PAIR VIA USB" | Drawn in llm-bar's band-and-body layout: "PAIRING" in the band, "PAIR VIA USB" and "Run llm-bar provision on the Mac" centred in the body. The confirm screen centres "PAIR WITH <name>?", both fingerprints and "Hold BOOT 1 s to pair; a press cancels" |
| `test_host/test_app_pairing.c` | `firmware/main/app/pairing_test.c` (herdr-pager's `firmware/test_host/test_pairing.c` is an empty area; its pairing tests sit beside the code) | Drives llm-bar's `app_handle` directly; herdr-pager's rig calls (`rig_boot` and the rest) aren't copied |

## Two-step pairing, adapted again (task 17.0g)

Phase 1 task 17.0g (ADR 0014's decision 10) brought the device's side of pairing to herdr-pager's two steps (its ADR 0011, its phase 5 task 7.0e), against the fixtures copied again at `199a40f` (`internal/link/ORIGIN.md`). herdr-pager's `firmware/main/app/pairing.c` at `199a40f` was only read, with `git -C <herdr-pager> show 199a40f:<path>`; llm-bar's own was changed, not replaced.

| llm-bar | Adapted from (herdr-pager at `199a40f`) | What changed |
|---|---|---|
| `app/pairing.c` | `firmware/main/app/pairing.c`'s states (`WAITING`, `CONFIRMING`, `CONFIRMED`), `on_line`, `pairing_press` and `discard` | Three states, as the fixtures README's §The device's states: a `prov_offer` is shown (nothing stored); a **1 s BOOT hold** confirms it, where herdr-pager's press does, and a `prov_hello` says `confirmed` at once; then a `prov_set` with the offer's host key exactly, within 30 s, is stored with the offer's host and port and answered `ok`. A short BOOT press while the offer is shown cancels; PWR cancels in either state; once confirmed, BOOT does nothing. **One difference from herdr-pager's code:** confirmed, an *invalid* `prov_offer` ends the offer (`invalid`), as the README's table says, where herdr-pager's code answers any offer `busy`. Still no name, host name, erases, NO DEVICE KEY screen or factory-reset chord |
| `app/codec.c`'s `codec_prov_kind`, `codec_prov_offer`, `codec_prov_set` | `pairing.c`'s `parse_line`, `read_offer` and `read_set` | One parse (`parse_prov`: 512 bytes, one object, no key twice, nothing after it), then the line's kind by its `t` alone, and each message read on its own, with cJSON as before |
| `app/app.h` | — | `app_prov_offer_t` beside a `app_prov_set_t` that now holds only the host key and the networks; `app_pair_state_t`; `app_state_t.pair` holds both, and the render model's `pair.confirmed` |
| `ui/ui.c`: the confirm screen | `pairing.c`'s `render`, "NOW CONFIRM ON …" | Confirmed, the same screen stays, with its last line "Now confirm on the Mac; PWR cancels" in place of "Hold BOOT 1 s to pair; a press cancels" |
| `test_host/test_app_pairing.c` | — | Two new tests, `test_pairing_offer_then_boot` and `test_pairing_set_needs_the_offer`, and the older ones moved to the two messages |

## Build files, adapted from herdr-pager's

- `device/CMakeLists.txt`: the project is `llm-bar`, version `0.1.0` (hello's `fw`); one dependency lock per target.
- `main/CMakeLists.txt`: sources by directory, as herdr-pager's, over `app platform ui fetch net prov testhooks`. A directory that doesn't exist yet is skipped, and a directory's own `requires.cmake` can add ESP-IDF components, so lanes needn't edit this shared file. `libssh` comes through pkg-config on `linux` (herdr-pager's lines 45–49). The version macro is `LLMBAR_FW_VERSION`, `+test` with `CONFIG_LLMBAR_TEST_HOOKS`. herdr-pager's `linker.lf` (main's static data in PSRAM) isn't copied: the skeleton doesn't need it.
- `main/idf_component.yml`: as herdr-pager's. lcd349 is `git+file` at `v0.1.0`, with no `override_path` (re-pinned to `v0.2.2` before phase 3, its decision 13). Since phase 4 (D59) it's taken from the kit's public repository, `https://github.com/MaverickHQ/lcd349-kit.git`, at `v0.2.2` (commit `cdc1d89`, exported from the same tree as the local tag), so a clone builds the same kit. `david-cermak/libssh` `==0.12.2` is for `esp32s3` only.
- `sdkconfig.defaults`: herdr-pager's ticks, colour depth and four Montserrat fonts, and `CONFIG_PARTITION_TABLE_SINGLE_APP_LARGE=y` (here rather than in the board's file, as task 1.8 says; on `linux` it's an unknown symbol and ESP-IDF warns and ignores it). Task 15.10 adds herdr-pager's list of LVGL widgets switched off, and its examples and demos off, from its `firmware/sdkconfig.defaults` at `988a8e9`, read with `git show`. Button and image stay on here because the kit's emulator names `lv_button_class`. llm-bar's own size options follow: the software renderer's colour formats cut to RGB565, A8 and ARGB8888, flex and grid off, and the complex draw engine off.
- `sdkconfig.defaults.esp32s3`: herdr-pager's board settings: PSRAM, flash, CPU, the USB console, `-Os`, station only, mDNS queries, and mbedTLS pthread threading for libssh. Task 15.10 adds llm-bar's own board-only size options: button and image off, mbedTLS as a TLS client only, and no DHCP server. ADR 0016 (2026-11-09) adds travel-bar's own partition table (`CONFIG_PARTITION_TABLE_CUSTOM`, `partitions.csv`, in place of `sdkconfig.defaults`' single-app table), mbedTLS's allocations in PSRAM (`CONFIG_MBEDTLS_EXTERNAL_MEM_ALLOC`), and, by its decision 11, allocations of 4 KB and up in PSRAM first (`CONFIG_SPIRAM_MALLOC_ALWAYSINTERNAL=4096`).
- `main/Kconfig.projbuild`: llm-bar's own: `LLMBAR_NVS_NS`, `LLMBAR_TEST_HOOKS` and `LLMBAR_UI_DEMO`.
- `.gitignore`: the kit's template list, plus the per-target lock files and `test_host/build/`.

## `main/platform/evq.{c,h}`: herdr-pager's queue policy, adapted (task 17.0d, F22)

- **From:** herdr-pager's `firmware/main/platform/evq.{c,h}` at `988a8e9`, read in its working tree at that commit's content (nothing in herdr-pager was edited). It's 26 lines; the button slots were retyped, not archived.
- **Kept:** `evq_admit` and its eight button slots, word for word in behaviour.
- **Left out:** `evq_touch_news`: llm-bar's pump posts no touch samples.
- **Added:** the latched link state (`evq_latch_t`, `evq_link_route`, `evq_latch_take`), llm-bar's own.
- **Built in the host suite:** `test_host/main/CMakeLists.txt` adds `platform/evq.c`, of platform/ only; `test_host/test_evq.c` tests it.

## `main/linker.lf`: borrowed from herdr-pager at `104c456` (ADR 0016)

herdr-pager's `firmware/main/linker.lf` maps every `.bss` of `libmain.a` to PSRAM, on the board only (`CMakeLists.txt` adds it unless the target is `linux`). Phase 1's copy at `988a8e9` predates it, so travel-bar kept 10,288 B of its statics in internal RAM, and missed N4 at task 16.4. Copied on 2026-11-09 by reading `git -C <herdr-pager> show 104c456:firmware/main/linker.lf`; the mapping's name is `llmbar_extram_bss` and its comment is travel-bar's. Nothing in herdr-pager was edited (R13.5).
