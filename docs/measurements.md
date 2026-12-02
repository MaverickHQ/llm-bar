# Measurements on the board

The checks on the Waveshare ESP32-S3-Touch-LCD-3.49B, from phase 1 to 1.0.0 (seam S1-11). Each one is a Go test in `tools/measure/`, run with the board on USB:

```
LLMBAR_BOARD=1 go test -count=1 -timeout 60m ./tools/measure/...
```

The checks flash a **test build**: the release build plus `CONFIG_LLMBAR_TEST_HOOKS` (`tools/measure/sdkconfig.test`), which reports the release's version with `+test`, such as `1.0.0+test`. Its hooks (`device/main/testhooks/`) log the app core's events and actions on the serial console as `@L <ms> …`, with the time on the device's own clock. The checks pair the board with the fixed binary `$LLMBAR_SERVE_BIN` names (sha256 pinned in `tools/measure/serve_test.go`, D11). They serve it the shipped app from a temporary `HOME`, with fixturesrv on `127.0.0.1` and the fake LLM, so nothing goes to TfL or Anthropic except where a check says so. Logs go to the folder `$LLMBAR_MEASURE_OUT` names, with the Wi-Fi networks' names and passwords masked. Both variables must be set (phase 4's D72).

Each section gives its date and the firmware's version: 0.1.0 for phases 1 and 2, 0.3.0 for phase 3, and 1.0.0 for phase 4, the first public release. 1.0.0 comes first; the earlier versions follow, oldest first.

## 1.0.0 (phase 4, tasks 8.1 and 11.5)

On 2026-12-01, with the firmware and the host at 1.0.0, on ESP-IDF v5.5.6 and lcd349-kit v0.2.2. The test build reports `1.0.0+test`. The release build is make dist's archive, `llm-bar-1.0.0-darwin-arm64.tar.gz`.

On 2026-12-02 the checks ran again at 1.0.0, after the fixes of phase 4's code and security reviews (task 11.5). They changed the firmware twice: the time line now carries the zone's offset, which the bar's clocks add, and both codecs refuse a key given twice in another case. The host and the archive were built again from the fixed tree. Where a number changed, the sections below give 2026-12-02's beside 2026-12-01's.

Each budget, beside 1.0.0's measurements:

| What | Budget | 1.0.0, 2026-12-01 | 1.0.0 after the reviews' fixes, 2026-12-02 | Check |
|---|---|---|---|---|
| A tone, after the device receives its card (R9.5) | 500 ms | worst 26 ms of 20 (run 5); 40 ms (run 6) | worst 40 ms of 20 | `TestBoardToneWithin500ms` |
| Free internal heap, the link up for 10 min (N4) | 30,720 B | lowest 40,911 B | lowest 40,831 B | `TestBoardHeapAtLeast30KB` |
| The same, with sessions turned on and off and the canvas (N4, N8) | 30,720 B | lowest 38,843 B (run 5); 41,699 B (run 6) | lowest 38,799 B | `TestBoardHeapWithCanvas` |
| Offline rows, after serve stops (R9.6) | 120 s | 8 rows at 62.4 s | 8 rows at 72.2 s | `TestBoardOfflineFetchReal` |
| The lowest free internal heap since reset, after the offline fetch | 16,384 B | 34,544 B | 30,760 B | `TestBoardOfflineFetchReal` |
| The backlight dims, after a session ends (phase 2's R5.1, R6.6) | 59.75–61.5 s | 59.887 s (run 5); 59.913 s (run 6) | 59.917 s | `TestBoardDimsWhileOff` |
| A frame's time, p95, in each theme (N7) | 40 ms | 35.0–35.8 ms (run 5); 35.0–36.4 ms (run 6) | 30.4–35.4 ms | `TestBoardDrawTime` |
| The bar joins its Wi-Fi, from BOOT (N4) | 60 s | 7.9 s | 7.9 s | `TestBoardJoinWatch` |
| A wrong Wi-Fi password is refused, from BOOT (N4) | 90 s | 75.4 s | 75.5 s | `TestBoardJoinWatch` |
| Free in the app partition (N6) | 32 KB | 521,840 B | 522,400 B | the release build's size |
| Touch (phase 2's N5 and N11) | | not run at 1.0.0: it needs someone at the bar. 0.1.0's result stands (§Touch) | not run | `TestBoardTouchAccuracy` |

### The runs

On 2026-12-01, six runs between 00:20 and 04:48, with three fixes along the way (below). On the final tree every check passed: run 5 (03:07–03:51) passed all but `TestBoardReleaseBuild`, whose archive was older than fix 3. That check passed alone once the archive was made again, and again in run 6. The figures for 2026-12-01 are runs 5 and 6.

On 2026-12-02, after the reviews' fixes, **the whole suite passed in one run** (10:21–11:11), the first time at 1.0.0. The two tries before it stopped for causes on the Mac, not the bar: the first was stopped after five checks, all passed, by the time limit of the tool that ran it; the second lost its test build when the Mac couldn't resolve `github.com`, where the build fetches the kit. In the run that passed, the access point refused the bar's join once after a reset (`not connected (reason 1)`, in the pairing check), and the bar joined at the kit's next try a minute later.

**On 2026-12-01 the whole suite never passed in one run.** The Wi-Fi network the checks ran on has several access points on one channel, and the bar joins a different one from boot to boot. Four of the six runs lost checks to the network:
- **Mid-check drops:** three times, an access point dropped the bar with the link up, mid-check. It's the deauthentication §Heap met at 0.1.0, `wifi:state: run -> init (0x6c0)`.
- **Refused joins:** in four runs, it refused the bar's join after a reset, and the kit tries again only a minute later. In runs 1, 4 and 6 it was `not connected (reason 1)`, at the first step. In run 3 it let the bar join, then deauthenticated it 2 s later (`reason 3`). In runs 1 and 3 the check gave up before the kit's next try (fix 1, below); in runs 4 and 6 the next try was refused too.

Checks that wait past the kit's next try rode out other refusals: run 6's serial logs alone show three more, each followed by a join at the next try. The earlier runs' logs weren't kept. Every check the network failed passed in another run. The firmware's Wi-Fi is phase 3's: the kit's sources are the same, and the release firmware's code differs only in its version.

The three fixes, the first two in the test tools:
1. **The provisioning check** (`TestBoardProvisionTwoSteps`) waits for the kit's next try when the first ends `not connected`. Its 60 s was a timeout, not N4's bound, which `TestBoardJoinWatch` holds.
2. **The tone check's pairing.** It paired each tone with the last card the device received before it. At 1.0.0 a poll brings two or three cards about 10 ms apart, and a later card's log line can come before the tone's: one tone read −1 ms. The test build now logs which cards ask for a tone (`recv card <tone>`), and the check pairs each tone with the last of those. That tone was 11 ms.
3. **The archive.** The test hooks' header changed, which changes the release image's bytes too (its debug info, and so the ELF's sha256 it embeds). So make dist built the archive again.

### Tone latency (R9.5)

| Run | Cards with a tone | Latency, ms | Worst | Limit |
|---|---|---|---|---|
| 2026-12-01, alone, 02:56 | 20 | 25 10 10 13 11 11 48 12 12 12 46 12 47 12 48 11 46 13 13 12 | 48 | 500 |
| 2026-12-01, run 5 | 20 | 26 12 14 12 12 12 12 12 11 13 10 11 10 10 12 10 12 11 13 10 | 26 | 500 |
| 2026-12-01, run 6 | 20 | 40 12 14 13 12 13 15 12 15 13 12 12 13 12 15 13 12 12 13 12 | 40 | 500 |
| 2026-12-02, after the reviews' fixes | 20 | 40 16 16 16 15 14 16 15 14 14 17 16 15 14 18 15 16 14 17 14 | 40 | 500 |

Most tones took 10–15 ms on 2026-12-01 and 14–18 ms on 2026-12-02, against 2–5 ms at 0.1.0 (§Tone latency). Why it's longer isn't measured.

### Heap (N4, N8)

| Check, run | When | Internal free | Largest block | Lowest since reset | PSRAM free |
|---|---|---|---|---|---|
| 30 KB, run 5 | Unpaired, before Wi-Fi | 58,279 | 31,744 | 39,740 | 7,168,988 |
| 30 KB, run 5 | Link up | 40,911 | 29,696 | 31,336 | 7,160,620 |
| With the canvas, run 5 | Link up, touch on, before the sessions | 41,855 | 31,744 | 33,004 | 7,159,972 |
| With the canvas, run 5 | After 20 sessions turned on or off and 100 frames | 38,843 | 27,648 | **21,784** | 7,160,620 |
| With the canvas, run 6 | Link up, touch on, before the sessions | 41,435 | 31,744 | 34,224 | 7,159,972 |
| With the canvas, run 6 | After 20 sessions turned on or off and 104 frames | 41,463 | 31,744 | 31,776 | 7,160,620 |
| 30 KB, 2026-12-02 | Unpaired, before Wi-Fi | 58,279 | 31,744 | 39,740 | 7,168,956 |
| 30 KB, 2026-12-02 | Link up | 37,699 | 27,648 | 27,488 | 7,160,588 |
| With the canvas, 2026-12-02 | Link up, touch on, before the sessions | 40,799 | 29,696 | 34,416 | 7,159,940 |
| With the canvas, 2026-12-02 | After 20 sessions turned on or off and 107 frames | 38,799 | 27,648 | **25,248** | 7,160,588 |

Runs 5 and 6 are 2026-12-01's.

- **Status lines over the 10 minutes,** in bytes, against 30,720:
  - the 30 KB check, run 5: 40,927, then 40,911–40,947; lowest 40,911;
  - with the canvas, run 5: 40,899, 40,927, then 38,843–38,879; lowest 38,843;
  - with the canvas, run 6: 41,699–41,727; lowest 41,699;
  - the 30 KB check, 2026-12-02: 41,855–41,891, then 40,831–40,867; lowest 40,831;
  - with the canvas, 2026-12-02: 38,799–38,835; lowest 38,799.
- **A dip under 30 KiB between samples, as at 0.1.0** (§Heap with the canvas): in run 5 the lowest free since reset fell to 21,784 B while sessions were turned on and off. On 2026-12-02 it fell to 27,488 B as the link came up in the 30 KB check, and to 25,248 B while sessions were turned on and off. No status line caught either, and N4 is read by the status lines.
- **What takes it:** the same as 0.1.0's task 12.1 found. At the most, 266,523 B of internal RAM was held, against 252,127 B at the end: 14,396 B more. The Wi-Fi task went from 23,690 to 37,610 B (+13,920), and lwIP's `tiT` from 909 to 1,385 B (+476).
- **The canvas** is still in PSRAM: `s_px`, 220,160 bytes at `0x3c1fa55c`, in `.ext_ram.bss`.

### The offline fetch (R9.6)

| Run | Link up, before the fetch: free · largest · **lowest since reset** | After the fetch: free · largest · **lowest since reset** | Offline rows, s after serve stopped |
|---|---|---|---|
| 1 | 40,803 · 27,648 · **34,544** | 49,699 · 31,744 · **34,544** | 7, 62.7 s |
| 3 | 40,879 · 29,696 · **32,492** | 49,751 · 31,744 · **32,492** | 8, 62.6 s |
| 5 | 40,875 · 29,696 · **34,544** | 49,787 · 31,744 · **34,544** | 8, 62.4 s |
| 2026-12-02 | 38,927 · 27,648 · **30,760** | 54,295 · 31,744 · **30,760** | 8, 72.2 s |

Runs 1, 3 and 5 are 2026-12-01's. The link went down 0.1 s after serve stopped in each of them, and under 0.1 s on 2026-12-02. The fetch didn't move the lowest since reset. Its low, 32,492–34,544 B on 2026-12-01 and 30,760 B on 2026-12-02, is well over the 16 KiB floor. At 0.1.0 it was 15,956–23,004 B over five boots (§After a real offline fetch). Why it's higher isn't measured.

### Drawing time (N7)

| Run | Theme | Frames | Frame p50 | Frame p95 | Max | Drawing p95 | Refresh p95 | Of it flushing, p95 |
|---|---|---|---|---|---|---|---|---|
| 5 | platform | 51 | 29.4 ms | **35.0 ms** | 36.3 ms | 17.6 ms | 19.6 ms | 19.1 ms |
| 5 | tracker | 52 | 29.2 ms | **35.8 ms** | 48.1 ms | 19.0 ms | 18.7 ms | 18.1 ms |
| 5 | map | 52 | 33.4 ms | **35.7 ms** | 37.9 ms | 18.5 ms | 18.9 ms | 18.3 ms |
| 6 | platform | 52 | 29.1 ms | **35.0 ms** | 36.2 ms | 18.2 ms | 19.4 ms | 18.8 ms |
| 6 | tracker | 51 | 28.7 ms | **35.1 ms** | 35.8 ms | 18.0 ms | 18.5 ms | 18.0 ms |
| 6 | map | 55 | 32.5 ms | **36.4 ms** | 39.9 ms | 18.7 ms | 19.3 ms | 18.7 ms |
| 2026-12-02 | platform | 52 | 28.0 ms | **31.2 ms** | 32.1 ms | 13.8 ms | 19.1 ms | 18.3 ms |
| 2026-12-02 | tracker | 51 | 28.2 ms | **30.4 ms** | 31.1 ms | 12.9 ms | 18.8 ms | 18.3 ms |
| 2026-12-02 | map | 53 | 30.8 ms | **35.4 ms** | 36.9 ms | 18.0 ms | 18.4 ms | 17.8 ms |

Runs 5 and 6 are 2026-12-01's. N7 is met in every theme, with no stray refreshes. 0.1.0's task 12.1 brought it there (§Drawing time).

### Dimming (phase 2's R5.1, R6.6)

The backlight went from the profile's 60 to 13 **59.887 s** (run 5) and **59.913 s** (run 6) after the start screen's first frame on 2026-12-01, and **59.917 s** on 2026-12-02, against 59.75–61.5 s. The kit read back each level.

### Pairing and the join watch (R5.1–R5.3, N4)

Times are from BOOT (the test hooks' `@T press BOOT 1500`):

| What | Run 1 | Run 3 | Run 4 | Run 5 | Run 6 | 2026-12-02 | Limit |
|---|---|---|---|---|---|---|---|
| `provision --yes`: the kit's `connected` | lost to the network | lost to the network | 8.2 s | 8.0 s | 7.9 s | 8.0 s | |
| The page's join watch: joined | 7.9 s | 8.0 s | 7.9 s | 7.9 s | 7.9 s | 7.9 s | 60 s |
| The page's join watch: the password refused | 75.6 s | 75.6 s | 75.6 s | 75.6 s | 75.4 s | 75.5 s | 90 s |
| Joined again, across an RTS reset | 9.2 s | 9.5 s | 10.1 s | 10.8 s | 9.5 s | 9.6 s | |

Runs 1 to 6 are 2026-12-01's. The bar's port never went away, at pairing's restart (a CPU reset) or at an RTS chip reset, in any run. Since 0.3.0's review fixed the check's watch on the port (§Two-step pairing), "never went" is measured: it ran first on 2026-11-30, alone, with the same result. In run 2, which ran run 1's two lost checks again alone at 01:07, `provision` joined 8.1 s after BOOT.

### The release build's hello (R3.5, R13.4)

`TestBoardReleaseBuild`, on 2026-12-02, on the archive make dist built after the reviews' fixes (sha256 `72be0b47f688593bfc98ba7716a516c65f891b5aed7c40108ffcfee99587bc7c`). idf.py flashed make dist's own build directory without erasing, in 20 s, and its three images were the archive's, byte for byte:
- `bootloader.bin` at 0x0, `b72849ce…`;
- `partition-table.bin` at 0x8000, `520c18ca…`, unchanged since 0.3.0;
- `llm-bar.bin` at 0x10000, `d1c3c7b2…`.

The bar booted `llm-bar 1.0.0, lcd349_init: LCD349_OK, status 0x000, 0.12.2/mbedtls` and wrote `{"t":"prov_hello","fw":"1.0.0",…,"state":"waiting"}` on USB, with no test hook's line, as it did on 2026-12-01 from that day's archive (sha256 `0fd2aee68120556d82d645b343c9bb358bb1ac5fa5a92f64c09399a66b8051b7`; `bootloader.bin` `5ba81bfa…`, `llm-bar.bin` `c0afbd8b…`).

### doctor with the bar linked (R2)

`TestBoardDoctor`, in every run, 2026-12-02's included: the release build on the bar, paired, linked to the rig's serve, and `doctor --json --live` run by the fixed binary with the rig's HOME. The report is `ok: false` only for what a temporary HOME lacks: no TfL key and no launchd agent, as at 0.3.0 (§doctor with the bar linked). The report from run 6, one check per line, with its local paths written as `<HOME>` (the rig's temporary HOME) and `$LLMBAR_SERVE_BIN`:

```json
{
  "ok": false,
  "checks": [
    {"id": "folder", "name": "llm-bar's folder", "ok": true, "detail": "~/.config/llm-bar, mode 0700"},
    {"id": "host_key", "name": "The Mac's key", "ok": true, "detail": "SHA256:mtBging2KviX1TynOEoH00QPiUuLkyk9sl+GEaRfeQ8, ~/.config/llm-bar/host_ed25519"},
    {"id": "app", "name": "The app", "ok": true, "detail": "<HOME>/travel-bar.toml, from -c: it loads"},
    {"id": "profile", "name": "Your profile", "ok": true, "detail": "<HOME>/profile.toml: check passes"},
    {"id": "secrets_mode", "name": "The secrets file", "ok": true, "detail": "none yet at ~/.config/llm-bar/secrets.toml: setting a key makes it, mode 0600"},
    {"id": "key:tfl", "name": "The TfL key", "ok": false, "detail": "not set: no [tfl] app_key in ~/.config/llm-bar/secrets.toml", "fix": "Get a free key from TfL's API portal, api-portal.tfl.gov.uk, then set it on the setup page (llm-bar setup), or in Terminal: llm-bar key set -c <HOME>/travel-bar.toml tfl"},
    {"id": "key:claude", "name": "claude's key", "ok": true, "detail": "unused: no op calls claude"},
    {"id": "key:minimax", "name": "minimax's key", "ok": true, "detail": "unused: no op calls minimax"},
    {"id": "port", "name": "Port 2278", "ok": true, "detail": "held by llm-bar serve, which answers on its control socket"},
    {"id": "firewall", "name": "The firewall", "ok": true, "detail": "on, and not blocking llm-bar, $LLMBAR_SERVE_BIN. If macOS hasn't asked about this llm-bar yet, it asks the first time serve listens: choose Allow"},
    {"id": "login", "name": "Run at login", "ok": false, "detail": "off: no launchd agent at ~/Library/LaunchAgents/dev.llm-bar.serve.plist", "fix": "Turn on Run at login on the setup page (llm-bar setup): it writes the agent, and gives the one command that loads it."},
    {"id": "serve", "name": "llm-bar serve", "ok": true, "detail": "running: it answers on its control socket"},
    {"id": "bar:pager-01", "name": "pager-01", "ok": true, "detail": "linked to serve"},
    {"id": "firmware:pager-01", "name": "pager-01's firmware", "ok": true, "detail": "1.0.0, as this llm-bar ships"}
  ]
}
```

The firewall's check now says "not blocking" where 0.3.0's said "allowing". The firewall says "permitted" of any app it doesn't block, one it was never asked about included, so doctor can't say llm-bar is allowed.

### Flash (N6)

The release build's own size line, from make dist's build directory on 2026-12-02, after the reviews' fixes: `llm-bar.bin binary size 0x170760 bytes. Smallest app partition is 0x1f0000 bytes. 0x7f8a0 bytes (26%) free.` That's 1,509,216 B used and **522,400 B free**, against N6's 32 KB. On 2026-12-01 it was `0x170990` bytes, with 521,840 B free, 32 B less than 0.3.0's.

## Tone latency (R9.5, task 16.3), at 0.1.0

`TestBoardToneWithin500ms`. On 2026-11-08 the test build ran with serve at `--clock 2026-11-02T08:16:30Z`, a Monday in the commute window. fixturesrv answered each 30 s arrivals poll with one new 453 due in 5 min 30 s, so every poll gave a new leave-now card, an interrupt with tone `interrupt`. The rig's copy of the app raises the host's tone cap from 4 to 60 an hour; the cap is the host's (R4.4), and this check is the device's.

Latency is measured on the device's clock. It starts when the link's callback hands over the card line, which is the moment the device has received it, before it's queued for the core. It ends when `lcd349_tone_seq` returns. On the board that call only hands the tone to the kit's audio task (lcd349-kit `components/lcd349/src/hw/audio.c`), which then opens the codec, switches the amplifier on, and writes the first samples into the I2S channel's buffers (four of 10 ms) before the speaker sounds. That part isn't measured here.

| Run | Cards with a tone | Latency, ms | Worst | Limit |
|---|---|---|---|---|
| 2026-11-08, statics and mbedTLS in internal RAM | 20 | 3 3 4 3 2 3 3 4 2 3 3 3 2 3 3 3 3 3 3 3 | 4 | 500 |
| 2026-11-09 08:45, statics and mbedTLS in PSRAM (ADR 0016) | 20 | 3 3 3 3 3 2 3 3 3 5 3 3 3 3 4 3 3 3 3 3 | 5 | 500 |

Each time, every one of the 20 cards the board received gave one tone. The second run is task 16.4's re-run: PSRAM is slower than internal RAM, and the worst tone moved from 4 ms to 5 ms.

## Heap (N4, task 16.4), at 0.1.0

`TestBoardHeapAtLeast30KB`. The board is paired with the link up, and the fixed serve sends a new leave-now card every 30 s (16.3's rig) for 10 minutes. The check reads the `heap` field of every `status` line the device sends, which is `heap_caps_get_free_size(MALLOC_CAP_INTERNAL)` (task 15.5). It reads N4's 30 KB as 30 KiB, 30,720 bytes, and fails if the link goes down or there are fewer than 9 status lines. The test hook `@T heap` adds the largest free block, the lowest free since reset, and PSRAM free; the check samples it unpaired, before Wi-Fi, and again at the end.

**Met on 2026-11-09,** with ADR 0016's memory settings: the firmware's statics in PSRAM (`device/main/linker.lf`), mbedTLS's allocations in PSRAM (`CONFIG_MBEDTLS_EXTERNAL_MEM_ALLOC`), and travel-bar's own partition table. `--- PASS: TestBoardHeapAtLeast30KB (736.79s)`.

| Run | When | Internal free | Largest block | Lowest since reset | PSRAM free |
|---|---|---|---|---|---|
| 1 (2026-11-08) | Unpaired, before Wi-Fi | 45,039 | 23,552 | 32,280 | 8,095,964 |
| 1 | Link up, after 10 minutes | 20,919 | 11,264 | **2,936** | 8,095,828 |
| 2 (2026-11-08 23:03) | Unpaired, before Wi-Fi | 44,771 | 23,552 | 32,972 | 8,095,964 |
| 2 | Link up, after 10 minutes | 21,431 | 12,800 | 11,600 | 8,095,828 |
| **3 (2026-11-09 08:33)** | Unpaired, before Wi-Fi | 56,939 | 31,744 | 39,740 | 8,083,512 |
| **3** | Link up, after 10 minutes | **33,787** | 24,576 | **25,724** | 8,083,340 |

The status lines over the 10 minutes, in bytes, against the limit of 30,720:
- **Run 1, failed:** 21,395 · 21,423 · 20,899 · 20,919 · **14,679** · 20,919 · 20,919 · 20,919 · 20,919. The dip came while the link stalled: no line arrived for about 113 s, then three cards, their clears and two pongs came at once. The link never reported down.
- **Run 2, failed:** 21,439 · 21,431 · 21,431 · 21,431 · 21,467 · 21,467 · 21,431 · 21,467 · 21,431 · 21,467. The link stayed up throughout, with 19 cards and 19 tones.
- **Run 3, passed:** 33,803 · 33,787 · 33,783 · 33,783 · 33,823 · 33,823 · 33,823 · 33,823 · 33,823 · 33,823. The lowest is 33,783, 3,063 B over the limit. The link stayed up throughout, with 19 cards and 19 tones.

**The link's connect,** from `link connecting` to `link connected` on the device's clock: 1,040–2,757 ms in runs 1 and 2; **753 ms** in run 3 (5,456 → 6,209 ms after boot), and 792 ms in 16.4's re-run of the tone check.

- **Steady, not leaking:** once the link is up, the free heap holds within 40 B over the 10 minutes.
- **The lowest since reset** rose from 2,936 B (run 1) and 11,600 B (run 2) to 25,724 B. Before ADR 0016, run 1's stall and burst took the board within 3 KB of running out of internal RAM.
- **What moved:** 12 KB more is free before Wi-Fi (the statics), and 12 KB more with the link up (the statics and mbedTLS). PSRAM now holds about 12 KB of them: 8,083,512 B free unpaired against 8,095,964 B before.
- **Runs 1 and 2's PSRAM was almost unused:** 136 B went to PSRAM between the two samples of each. Nearly every allocation the link and Wi-Fi made was internal.
- **Wi-Fi and lwIP's buffers stay internal** (ADR 0016's decision 4), as do the task stacks (decision 5). Moving the buffers to PSRAM is the fallback if N4 is missed again.
- **A Wi-Fi drop isn't a heap failure:** an earlier attempt at run 2 stopped after 52 s. The access point deauthenticated the board 1.4 s after it joined (`wifi:state: run -> init (0x6c0)`, reason 6), and the serial log shows no failed allocation.
- **For comparison,** herdr-pager measured 63,679 B free at boot and 35,531 B after 10 minutes with its link up (ADR 0016). travel-bar also has the offline fetch and its TLS client.
- **These are the test build's figures.** The hooks allocate nothing; they log from the stack. So the release build's internal heap should be the same to within a few hundred bytes.

### After a real offline fetch (R9.6, task 16.5), at 0.1.0

`TestBoardOfflineFetchReal`. The board is paired and shows serve's board card; serve stops; the board fetches TfL's real Countdown feed over HTTPS itself (the shipped app's `[surface.offline]`, R13.1's one exception), and must show offline rows within 120 s. Then `@T heap` is read, and the check fails if the lowest free internal heap since reset is under 16 KiB (16,384 B). From the second run on, the check also samples the heap with the link up, just before serve stops, so the fetch's own effect shows.

Six boots on 2026-11-09, all of the same firmware (ADR 0016's settings). Runs 2 and 3 had a constant mutated to see the check fail. The board and its TLS client are the same in every run.

| Run | Link up, before the fetch: free · largest · **lowest since reset** | After the fetch: free · largest · **lowest since reset** | Offline rows, s after serve stopped | Result |
|---|---|---|---|---|
| 1 (08:59) | not sampled | 49,243 · 25,600 · **21,040** | 8, 62.6 s | pass |
| 2, window mutated to 45 s | 32,151 · 15,360 · **17,688** | not reached | none within 45 s | fail, as meant |
| 3, floor mutated to 64 KiB | 32,139 · 21,504 · **15,956** | 49,255 · 26,624 · **15,956** | 8, 62.3 s | fail, as meant; the real floor would have failed too |
| 4 | 32,207 · 22,528 · **23,004** | 49,303 · 25,600 · **23,004** | 8, 62.2 s | pass |
| 5 | 32,175 · 21,504 · **17,688** | 49,243 · 20,480 · **17,688** | 8, 63.1 s | pass |
| 6 | 32,219 · 12,288 · **21,204** | 49,283 · 27,648 · **21,204** | 8, 62.2 s | pass |

- **The TLS fetch no longer sets the low.** In every run sampled before it (3–6), the lowest since reset didn't move during the fetch. With mbedTLS in PSRAM, the handshake's memory comes from PSRAM, of which about 1.1 KB is still held after the fetch. About 49 KB of internal RAM is free after the fetch, with the link down.
- **The link's start sets the low,** somewhere between Wi-Fi joining and the board's first cards. That's the SSH handshake, then the burst of `setup`, the credits, `time` and seven cards. It varies from boot to boot: 15,956–23,004 B over five boots here, and 25,724 B in 16.4's run 3. Wi-Fi's receive buffers are internal (ADR 0016's decision 4), so a burst that lands at once may account for the spread. That's a guess, not measured.
- **One boot in five that reached the read was under the floor:** run 3 at 15,956 B, 428 B under 16,384 (44 B under 16,000). So the check passes most runs but can fail at the phase gate. The lever is ADR 0016's decision 4 fallback (Wi-Fi and lwIP in PSRAM first, or fewer receive buffers), in the device's build files. It's the owner's call.
- **The fetch itself:** the device logs `fetch: status=200` with a body of 486–653 bytes, and 8 rows. It ran 60 s after the link went down (R9.6). The link went down 0.1 s after serve stopped, and the rows showed 62–63 s after. The host's cards were already gone from the board (`screen board rows 0` before the fetch), so it showed the 8 offline rows alone.

## Touch (phase 2's N5 and N11, task 10.1), at 0.1.0

`TestBoardTouchAccuracy`. It runs only with `LLMBAR_TOUCH=1` as well as `LLMBAR_BOARD=1`, because the owner must be at the bar. The test build logs each frame's touch targets (`@L … drawn …`, then one `target` line each, the boxes `ui_hit` tests), each touch's first sample and lift with what's under it (`@L … touch down|up <x> <y> <hit>`), and each verb it sends. The owner taps what each line of `touch-prompts.txt`, in `$LLMBAR_MEASURE_OUT`, asks, which they watch with `tail -f` at the bar. That's 55 taps:
- the board's bus rows, each at its centre, 20 taps over its two rows (N11);
- the session strip's +15, MUTE and END, and the start screen's 30 min, 1 h, 90 min and 2 h, each at its centre and 10 px in from each edge, 35 taps (N5).

A button's tap is a hit when it began and lifted on that button and sent its act. A row's tap is a hit when it began and lifted on that row and selected it. The check counts every miss against the requirement and logs where each tap fell.

| Run | When | Buttons (N5) | Rows (N11) | Outcome |
|---|---|---|---|---|
| 1 | 2026-11-22 10:57 | 25 of 35 | 19 of 20 | the prompts' wording: "the session strip" was read as the ON UNTIL timeline |
| 2 | 2026-11-22 11:08 | stopped at 38 of 55 | 19 of 20 | a second touch on 30 min before its prompt; +15 and MUTE missed as in run 1 |
| 3 | 2026-11-22 12:40 | **33 of 35** | **19 of 20** | **accepted by the owner** as meeting N5 and N11 |

**Accepted on 2026-11-22.** The check itself reported `--- FAIL: TestBoardTouchAccuracy (481.95s)`, since it counts every miss. The owner, at the bar, said the three misses were their own aim: "i think we mark this round of testing complete, the errors were on my side, everything else worked." The conductor session relayed this. Run 3's misses:
- **Tap 15,** the top row's middle: read at (332, 47), 8 px below the top row, which spans y 0–39. The other nine top-row taps read y 0–28, and the second row's ten read y 56–69. So it was a single stray tap, not a steady offset.
- **Tap 21,** +15 at its centre: read at (309, 58), in the second bus row, about 100 px from +15 (368–455 × 116–171). The prompts had just switched from rows to buttons, and the owner tapped a row out of habit.
- **Tap 28,** MUTE 10 px in from its right edge: read at (550, 126), in the 4 px gap between MUTE (x 460–547) and END (from x 552). The aim was 12 px right of the spot asked for.

Every other tap hit. That includes taps 0–3 px from a button's edge, such as END at x 639 and 30 min at its top edge, y 116. By the owner's account the panel read where they tapped. The logged targets match the boxes drawn. Before run 3 the prompts were reworded to name each button by its label and place. A stray touch before a prompt now re-readies the screen instead of stopping the check.

## Dimming (phase 2's R5.1 and R6.6, task 10.2), at 0.1.0

`TestBoardDimsWhileOff`. The test build logs each backlight level the core sets, with the level the kit then reads back (`@L … backlight <asked> <level>`). The rig's profile sets `[display] bright = 60` and `dim = 13`, not travel-bar's 80 and 8, so a level can only have come from the profile. The check starts a session with `llm-bar on`, ends it with `llm-bar off`, and then nobody touches the bar. The backlight must drop to 13 between 59.75 s and 61.5 s after the start screen's first frame, on the device's clock, and the kit must read back the level it was given. The next frame must be drawn dimmed, and the link must stay up.

**Met on 2026-11-22 12:53,** `--- PASS: TestBoardDimsWhileOff (120.02s)`. The backlight was 80 at boot (the level used without a display), went to the profile's 60 when `setup` came, and went to 13 **59.902 s** after the start screen's first frame. The 60 s start as the core takes the line that ends the session, about 0.1 s before that frame is drawn. The kit read back each level it was given.

## Heap with the canvas (phase 2's N4 and N8, task 10.2), at 0.1.0

`TestBoardHeapWithCanvas`. It runs phase 1's heap check again with phase 2's firmware, and confirms two conditions first:
- **The canvas is in PSRAM:** in the test build's ELF, `ui.c`'s canvas pixels, `s_px`, 220,160 bytes, lie in external RAM.
- **Touch is on:** the kit reports no failed touch subsystem, from a new hook, `@T board`, which logs `lcd349_board_status()`.

Then, for 10 minutes, the check turns a session on and off every 30 s, so the board and the start screen take turns on the canvas. It reads the `heap` of every status line, which the device sends once a minute: each must be at least 30 KiB, there must be at least 9 of them, and the link must stay up.

**Met on 2026-11-22 13:05,** `--- PASS: TestBoardHeapWithCanvas (630.25s)`. `s_px` lies at `0x3c1f9d04`, in `.ext_ram.bss`. The check turned a session on or off 20 times, and the bar drew 105 frames.

| Sample | Internal free | Largest block | Lowest since reset | PSRAM free |
|---|---|---|---|---|
| Unpaired, before Wi-Fi | 61,019 | 31,744 | 40,796 | 7,220,812 |
| Link up, touch on, before the sessions | 43,519 | 31,744 | 36,148 | 7,211,796 |
| After the 10 minutes | 41,519 | 27,648 | **26,980** | 7,212,444 |

- **Status lines,** in bytes: 43,539, 41,519 (six times), 41,555, 41,519, 41,555. The lowest is 41,519, 10,799 B over the floor. That's 7,736 B more than phase 1's passing run 3 (33,783, §Heap), despite touch and the canvas.
- **A dip under 30 KiB between samples:** the lowest free since reset fell from 36,148 B to 26,980 B while the sessions were turned on and off, 3,740 B under 30,720. No status line caught it: each was at least 41.5 KB. Like phase 1's check, this one reads N4 by the status lines, so it passes. Something during a session's start or end, such as the burst of cards and the sends, briefly takes about 14 KB of internal RAM. That cause is a guess, not measured. Phase 1's passing run had a low of its own, 25,724 B (§Heap, run 3), and its offline fetch's runs went lower (§After a real offline fetch). The lever there, ADR 0016's decision 4 fallback, is the owner's call.
- **PSRAM is still almost untouched:** about 7.2 MB free, 8,368 B (about 8.4 KB) less than unpaired, before Wi-Fi.
- **Task 12.1 found what takes it: the Wi-Fi driver.**
  - **How it's counted.** The test build counts the internal RAM each task holds through ESP-IDF's heap hooks (`CONFIG_HEAP_USE_HOOKS` in `tools/measure/sdkconfig.test`; `@T heapreset`, `@T heaptasks`). The check logs each task's bytes at the end, and at the moment the most was held at once since the sessions began.
  - **The run:** 2026-11-24 at 12:58, `--- PASS: TestBoardHeapWithCanvas (665.94s)`. The tree had 12.1's fixes, the canvas as LVGL's frame among them.
    - Unpaired, before Wi-Fi: 60,007 free, lowest 40,396.
    - Link up, before the sessions: 42,951 free, lowest 38,008.
    - After 20 sessions turned on or off and 101 frames: 41,031 free, **lowest 25,248**.
    - The 10 status lines read 40,835–41,243 B, lowest 40,835, against 30,720.
  - **The peak.** At the most, 264,635 B of internal RAM was held, against 250,239 B at the end: **14,396 B more**. Two tasks account for all of it:
    - the Wi-Fi task, 23,658 → **37,578 B** (+13,920), its driver's buffers during a burst;
    - lwIP's `tiT`, 909 → 1,385 B (+476).

    The rest held the same: `main` 189,358 B, from the kit's start-up; the link 17,085; `ipc0` 9,952; the console 5,712.
  - **Not the cause:** the line copies the pump queues, which `lcd349_alloc`'s `LCD349_MEM_ANY` puts in PSRAM first.
  - **Nothing trimmed.**
    - CLAUDE.md keeps Wi-Fi and lwIP in internal RAM.
    - Fewer Wi-Fi buffers would trade throughput for RAM, and would need measuring on the board.
    - The lever with room is LVGL's 64 KB pool (`work_mem_int`), which a `linker.lf` entry could move to PSRAM. It changes ADR 0016's memory design, so it's the owner's (O-30).
  - **Before and after:** 10.2's run had a low of 26,980 B with status lines of at least 41,519 B. This run had a low of 25,248 B with status lines of at least 40,835 B. The low point moves from run to run with the Wi-Fi bursts.

## Drawing time (phase 2's N7, task 10.3), at 0.1.0

`TestBoardDrawTime`. The test build logs two kinds of line:
- **Drawing:** `@L <ms> draw <µs> <screen> <theme>`, `ui_render`'s own time to lay out and paint the canvas. The hook holds the UI lock across it, so no wait for LVGL is in it.
- **Refresh:** `@L <ms> refresh <µs> <flush µs>`, LVGL's refresh that follows, from `LV_EVENT_REFR_START` to `REFR_READY`. It renders the canvas into the kit's frame and flushes that to the panel, and the flushing alone is `FLUSH_START` to `FLUSH_FINISH`. The kit renders whole frames and flushes synchronously, so the refresh ends once the panel has the frame.

A frame's time is its drawing and the refresh after it, paired on the device's clock. In each theme, set in the profile and reloaded through the control socket as the setup page does, the check moves the bar between scenes until 50 frames are drawn: a session on, three PWR presses for the next screen, the session off, and the credits after each reload.

N7 asks for a p95 of at most 40 ms. **The owner accepted today's time on 2026-11-22** ("accept 90ms for now", given 10.3's first figures, which counted the refresh twice) and left N7's 40 ms to task 12.1. At 11.2's stop the owner set the check's bound from the accurate figures below: a p95 of at most **75 ms**, about a quarter above the slowest theme's. The check logs N7's figure too.

**Run on 2026-11-22 13:24,** `--- PASS: TestBoardDrawTime (321.16s)`; no refresh came without a drawing before it.

| Theme | Frames (screens) | Frame p50 | Frame p95 | Max | Drawing p95 | Refresh p95 | Of it flushing, p95 |
|---|---|---|---|---|---|---|---|
| platform | 53 (board 11, brief 10, credits 6, named 11, notice 15) | 57.4 ms | **60.3 ms** | 60.9 ms | 26.4 ms | 37.3 ms | 17.7 ms |
| tracker | 53 (board 22, brief 4, credits 2, named 16, notice 9) | 56.7 ms | **59.1 ms** | 60.3 ms | 24.8 ms | 36.3 ms | 17.6 ms |
| map | 52 (board 23, brief 4, credits 2, named 15, notice 8) | 50.1 ms | **53.7 ms** | 56.2 ms | 20.1 ms | 36.2 ms | 17.9 ms |

- **N7 isn't met:** each theme's p95 is 14–20 ms over 40 ms.
- **The refresh alone takes about 36–37 ms at p95,** about 19 ms to render the 640 × 172 canvas into the kit's frame and about 18 ms to flush it. The kit renders and flushes whole frames (`LV_DISPLAY_RENDER_MODE_FULL`), so drawing only what changed would shorten the drawing, 20–26 ms, but not the refresh. Reaching 40 ms would also need a shorter refresh: for example, drawing straight into the kit's frame rather than through an LVGL canvas, or partial flushes, which are the kit's (read-only here). That's for 12.1 and the owner.
- **The firmware is built with `-Os`** (`CONFIG_COMPILER_OPTIMIZATION_SIZE`) at 240 MHz, with octal PSRAM at 80 MHz. `-O2` is another lever, in the device's build files.
### Task 12.1: the canvas is the frame, and the dots two pixels a store, at 0.1.0

The test build now also logs each drawing's parts (`@L <ms> parts <layout µs> <paint µs> <put µs>`, `ui_parts`). On 2026-11-24, 10:55 (before) and 12:21 (after), both on the same tree: `HEAD` plus the firmware agent's work in progress then. Each run had 50 or more frames per theme, and no strays.

| Theme | Frame p95, before → after | p50 after | Drawing p95 | Of it, putting the dots | Refresh p95 | Of it, flushing |
|---|---|---|---|---|---|---|
| platform | 61.6 → **32.6 ms** | 28.6 ms | 26.0 → 14.5 ms | 21.5 → 9.4 ms | 37.9 → 19.2 ms | 17.9 → 18.6 ms |
| tracker | 61.5 → **30.4 ms** | 28.7 ms | 27.2 → 13.5 ms | 21.3 → 7.4 ms | 37.9 → 18.0 ms | 17.5 → 17.4 ms |
| map | 54.5 → **36.2 ms** (max 40.6) | 29.3 ms | 19.5 → 18.5 ms | 0 (LVGL paints 15.6 → 14.8 ms) | 37.7 → 18.8 ms | 17.3 → 18.0 ms |

**N7 is met:** every theme's p95 is under 40 ms. Two changes, both in `device/main/ui/ui.c`:
- **The canvas's pixels are the display's frame** (`make_screen`). The kit renders whole frames into a frame of its own, so every refresh blended the canvas's 220 KB into it, PSRAM to PSRAM: about 19 ms. Now `lv_display_set_buffers` makes `s_px` the frame (LVGL's API, on the kit's `lcd349_display()`; the kit's flush sends whatever frame LVGL hands it). The canvas is hidden, and the screen and LVGL's bottom layer are clear, so a refresh draws nothing and only flushes. The kit's own frame, 220,160 B of PSRAM, is left unused. Invalidating only what changed wouldn't help: in the kit's FULL mode, LVGL refreshes the whole screen for any change.
- **The dots are put two pixels a 32-bit store** (`blit_dots`), and each dot row's last two pixel rows are copied from its first two.
- **Not tried:** `-O2` for the painter, LVGL or the kit's flush (`device/CMakeLists.txt`, by `target_compile_options`). It's no longer needed for N7, and LVGL at `-O2` might warn where `-Werror=all` stops the build.

- **The first two runs overstated the time,** with p95s of 84–90 ms, then 100–115 ms. The hook timed `ui_render` from outside the lock. When `ui_render` let go of the lock, the kit's UI task sometimes took it at once and ran the 34 ms refresh before `ui_render`'s caller resumed, so that refresh was counted in the drawing too. The serial log shows it: `ui: frame` at about @L 17,025, the refresh from 17,025 to 17,059, and `ui_render` returning only at 17,058, logged as a 57 ms drawing. The hook now holds the lock (it's recursive) across `ui_render` and reads the clock before letting go. Only the test build has it.

## Phase 3: the release build, pairing and doctor (task group 9), at 0.3.0

On 2026-11-29, in lane `board`'s worktree, on ESP-IDF v5.5.6. The test build now reports `0.3.0+test`. The release build is make dist's, `0.3.0` (`dist/llm-bar-0.3.0-darwin-arm64.tar.gz`).

### The release build's hello (R3.5, R13.4, task 9.1)

`TestBoardReleaseBuild`. idf.py flashed make dist's own build directory (`build/dist-firmware`) without erasing. Its three images were the archive's, byte for byte:
- `bootloader.bin` at 0x0, `196301df…`;
- `partition-table.bin` at 0x8000, `520c18ca…`;
- `llm-bar.bin` at 0x10000, `2bf4a304…`.

The bar booted `llm-bar 0.3.0` and wrote `{"t":"prov_hello","fw":"0.3.0",…,"state":"waiting"}` on USB: its `fw` is the archive's version. `--- PASS: TestBoardReleaseBuild (86.20s)`.

### Two-step pairing and the join watch (R5.1–R5.3, N4, task 9.2)

`TestBoardProvisionTwoSteps` and `TestBoardJoinWatch`. Both pair with the test hooks' BOOT (`@T press BOOT 1500`). The page's pairings run on the bar's real port, with the hold written through a second, write-only descriptor. Times are from BOOT, over three runs:

| What | Run A | Run B | Run D | Limit |
|---|---|---|---|---|
| `provision --yes`: the kit's `connected` | 9.3 s | 7.9 s | 8.0 s | |
| The page's join watch: joined | 8.1 s | 10.7 s | 7.9 s | 60 s (N4) |
| The page's join watch: the password refused | 75.5 s | 75.6 s | 75.4 s | 90 s (N4, open decision 25) |

- **The order, with `provision`:** the offer, the confirm screen 4 ms later, BOOT, the confirmed hello 1 s later, then the `prov_set` with the passwords, then the bar's ok. The page's live output log also shows the confirm screen before BOOT, though no check asserts it.
- **Refused:** the network refused the wrong password at the bar's first try, about 4 s after it began joining, and again at its next scan, 66 s later. The watch answers at the second refusal.
- **The port never went away.** Neither pairing's restart (a CPU reset, `rst:0xc`, 250 ms after the ok) nor an RTS chip reset (`rst:0x15`) made it go. In each, the bootloader's lines followed the `rst:` line within 25 ms on the watch's descriptor. A port that had gone would have cost the watch at least its 500 ms wait before reopening, and the lines in between.
  - The check's own 10 ms poll of the port's path recorded nothing in these runs, because of a bug: its result was dropped (the review, task 9.4). It's fixed. It hadn't run on the board by 0.3.0; at 1.0.0 it has (§Pairing and the join watch, under 1.0.0).
  - No line was lost between the confirm and the join: the ROM's banner came 240 ms after the watch began.
- **A deep sleep (a test hook, since taken out):**
  - once, the port stayed through a 2 s sleep, and the boot's first bytes were lost;
  - once, the bar didn't come back, and its port was gone until someone replugged it.

### doctor with the bar linked (R2, task 9.3)

`TestBoardDoctor`:
- The bar was paired with the test build, then the release build went on over it, without erasing, so NVS kept the pairing.
- It linked to the rig's serve, the fixed binary `$LLMBAR_SERVE_BIN` names (sha256 `4a59c218…`, phase 3's 9.0).
- That same binary then ran `doctor --json --live -c <the rig's app> --profile <the rig's profile>`, with the rig's HOME, against the Mac's real firewall.
- `--- PASS: TestBoardDoctor (86.16s)` (run D, 06:06).

The checks the task names all pass:
- the firewall: on, and allowing this binary;
- the bar: `pager-01` linked to serve;
- its firmware: `0.3.0, as this llm-bar ships`.

The report is `ok: false` only for what a temporary HOME lacks:
- **No TfL key is set.** So `--live` tested no key and made no call. Claude's and MiniMax's keys are unused there.
- **No launchd agent.**
- **No `firmware` check.** It's left out because the fixed binary has no share folder beside it, so the bar's firmware is compared with this binary's own version.

The report (`doctor.json` in `$LLMBAR_MEASURE_OUT`), verbatim but with one check per line, and with its local paths written as `<HOME>`, the rig's temporary HOME, and `$LLMBAR_SERVE_BIN`:

```json
{
  "ok": false,
  "checks": [
    {"id": "folder", "name": "llm-bar's folder", "ok": true, "detail": "~/.config/llm-bar, mode 0700"},
    {"id": "host_key", "name": "The Mac's key", "ok": true, "detail": "SHA256:zrIFoErpE59jd4/sE3+ucfeiYS2wEx6zBJmGAou5mho, ~/.config/llm-bar/host_ed25519"},
    {"id": "app", "name": "The app", "ok": true, "detail": "<HOME>/travel-bar.toml, from -c: it loads"},
    {"id": "profile", "name": "Your profile", "ok": true, "detail": "<HOME>/profile.toml: check passes"},
    {"id": "secrets_mode", "name": "The secrets file", "ok": true, "detail": "none yet at ~/.config/llm-bar/secrets.toml: setting a key makes it, mode 0600"},
    {"id": "key:tfl", "name": "The TfL key", "ok": false, "detail": "not set: no [tfl] app_key in ~/.config/llm-bar/secrets.toml", "fix": "Get a free key from TfL's API portal, api-portal.tfl.gov.uk, then set it on the setup page (llm-bar setup), or in Terminal: llm-bar key set -c <HOME>/travel-bar.toml tfl"},
    {"id": "key:claude", "name": "claude's key", "ok": true, "detail": "unused: no op calls claude"},
    {"id": "key:minimax", "name": "minimax's key", "ok": true, "detail": "unused: no op calls minimax"},
    {"id": "port", "name": "Port 2278", "ok": true, "detail": "held by llm-bar serve, which answers on its control socket"},
    {"id": "firewall", "name": "The firewall", "ok": true, "detail": "on, and allowing llm-bar, $LLMBAR_SERVE_BIN"},
    {"id": "login", "name": "Run at login", "ok": false, "detail": "off: no launchd agent at ~/Library/LaunchAgents/dev.llm-bar.serve.plist", "fix": "Turn on Run at login on the setup page (llm-bar setup): it writes the agent, and gives the one command that loads it."},
    {"id": "serve", "name": "llm-bar serve", "ok": true, "detail": "running: it answers on its control socket"},
    {"id": "bar:pager-01", "name": "pager-01", "ok": true, "detail": "linked to serve"},
    {"id": "firmware:pager-01", "name": "pager-01's firmware", "ok": true, "detail": "0.3.0, as this llm-bar ships"}
  ]
}
```

### Flash (N6, task 9.3)

`make board-size`, 2026-11-29: `llm-bar.bin binary size 0x170970 bytes. Smallest app partition is 0x1f0000 bytes. 0x7f690 bytes (26%) free.`
- That's 1,509,744 B used and **521,872 B free**, against N6's 32 KB.
- Flash code is 933,048 B and flash data 1,340,176 B.
- DIRAM: 196,851 B used (57.6%), 144,909 B left. IRAM: 16,384 B, full, as before.
- That's 848 B less free than task 0.2's 522,720 B.
