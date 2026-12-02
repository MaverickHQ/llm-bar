# Protocol fixtures

The device protocol between `llm-bar serve` and the pager (design §Protocol, R9.1, R9.2): a valid and an invalid example of every message in both directions, plus a 4,097-byte line each way. They were written by hand on 2026-10-31 (task 1.4). Phase 2 added by hand on 2026-11-01 labelled actions (its task 1.1), and cells, tracks, titles, notes, screens, slots, `caps.cells`, `caps.themes` and `setup.display` (its task 1.4, phase 2's design §Cells and tracks and R8). Two readers check them:

- `TestProtocolFixturesRoundTrip` (`kit/protocol`): every valid line decodes and encodes back to the same bytes, and every invalid line is rejected. It also checks that every message has a valid and an invalid example, and that this README lists every file.
- The firmware's codec (task 2.9, `test_app_codec_reads_fixtures`, named `test_app_protocol_fixtures` until phase 2, and `test_app_oversize_line_dropped`) reads the same files in `to-device/`.

If the two sides disagree about a line, change the fixture and this README first, then both readers.

## Format

- `to-device/` holds lines the host sends; `to-host/` lines the device sends. Each has `valid/` and `invalid/`.
- Each `.ndjson` file is exactly one line ending in `\n`, with no other newline.
- A file's name starts with its message type (`setup-…`, `card-…`), except the framing examples (`malformed`, `trailing-data`, `unknown-type`, `not-an-object`, `no-type`).
- The values are made up, apart from the example stop, Oxford Circus (`490000173RC`).

## What a reader checks

### Framing

1. **A line is at most 4,096 bytes**, not counting its `\n`. A reader drops a longer line whole, before it parses it, and keeps the link (R9.1).
2. A line is **one JSON object** and nothing after it. Its `t`, a string, names its type; an unknown `t`, or none, is rejected.
3. **No value is `null`,** anywhere in the line: an optional field is left out instead.
4. **Fields a reader doesn't know are ignored.** Every field listed below is required unless it says optional: present, and of the JSON type given. An integer has no fraction or exponent. An optional string left empty (`""`) is the same as one left out, but for an action's `label`, which is never empty.
5. **A fraction** (a segment's `to`, a mark's `at`) is a JSON number from 0 to 1, such as `0`, `0.3` or `1`, with no exponent. These two are the only fields whose number may have a fraction.
6. **Characters** are Unicode code points, not bytes: a limit in characters counts `·` as one.
7. **Writers** write compact JSON: `t` first, then the fields in the order listed, with `<`, `>` and `&` not escaped, an optional field left out when it's empty, false or zero, and a fraction in its shortest form with no exponent. The valid examples are in that form, so the host's `Encode` gives back their exact bytes.

### Host to device

| Type | Fields |
|---|---|
| `setup` | `screens`: 1–4 distinct names, each 1–12 of `a`–`z` (phase 2: an app names its screens, such as `tube`; a card shows on its `screen`, or else on the screen named as its type). `buttons`: an object whose keys are each `BOOT.short`, `BOOT.hold`, `PWR.short` or `PWR.hold`, and whose values are each `next`, `ack`, `act:<action>` (the action 1–32 bytes) or `snooze:<minutes>` (an integer 1–1440, no sign or leading zero). `offline` (optional): an object with `url` (`https://`, or `http://` only to `127.0.0.1`, `localhost` or `[::1]`; at most 512 bytes), `format` (1–32 bytes) and `every_s` (an integer, at least 1). `credits`: 0–8 strings of 1–64 bytes. `display` (optional, phase 2): an object with `theme` (1–12 of `a`–`z`; the device draws a name it doesn't know as `platform`), `bright` and `dim` (integers 0–100, the backlight's percent while on and while dimmed) |
| `time` | `unix`: an integer above 0, the host's Unix time in seconds. `utc_offset_s` (optional, phase 4): an integer from −50,400 to 50,400 (−14 h to +14 h), whole minutes (a multiple of 60), the app's timezone's offset from UTC at `unix`, so a clock reads `unix` + `utc_offset_s`; left out when 0, which a reader takes it as. Each time line sets it: one without it is UTC (the code review's C2) |
| `card` | `card`, an object: `id` (1–64 bytes); `type` (`board`, `brief`, `notice` or `answer`); `class` (`show` or `interrupt`: queue, log and drop never leave the host); `lines` (1–3 strings of at most 128 bytes); `tone` (`""`, or 1–16 bytes of `a`–`z`, `0`–`9` and `_`); `stale` and `template` (booleans); `expires` (an integer above 0, Unix seconds, host time); `actions` (0–4 objects, each `id` of 1–32 bytes and `verb` `act` or `ack`, then optionally `label`: 1–12 characters). Then, all optional (phase 2): `title` and `note` (each at most 40 characters); `screen` (1–12 of `a`–`z`); `slot` (`strip`); `order` (an integer 1–99: the device keeps the board's rows sorted by it, a card without one after those with one, and ties in arrival order; ADR 0021's decision 3); `rows` (below) |
| `clear` | `id`: 1–64 bytes |
| `pong` | `id`: an integer 0–4,294,967,295, the `id` of the `ping` it answers |

**A card's `rows`** (phase 2's R8; no app word in them):

| Object | Fields |
|---|---|
| `rows` | At most 3 rows. A row is an object with `cells`: 1–6 cells, of which at most one carries a `track` (a track draws across its row: R7.1, R8.2) |
| cell | `style`: `text`, `badge`, `icon`, `time`, `chip`, `track` or `clock`. All optional: `text` (at most 40 characters); `icon` (1–12 of `a`–`z`; the device draws a name it doesn't know as nothing); `tone` (`fg`, `dim`, `hi`, `accent`, `warn`, `live` or `bad`); `size` (`small`, `big` or `huge`); `color` (`#` and 6 hex digits, either case); `dash` and `blink` (booleans); `track` (below) |
| `track` | All optional: `segs` (at most 12 segments) and `marks` (at most 12 marks) |
| segment | `to`: a fraction; it runs from the previous segment's `to`, or 0. All optional: `kind` (`solid`, the default, `dash` or `dots`); `w` (an integer 0–3, dots; 0 is the default, 2); `tone`; `color`; `label` (at most 40 characters, drawn under its middle) |
| mark | `at`: a fraction. `kind`: `tick`, `end`, `ring` or `icon`. Optional: `icon`; `label` (at most 40 characters, drawn over it) |

`lines` is always sent: the card's text for a device without `caps.cells`, and for logs. The host sends such a device each row flattened into a text line instead of its rows (R8.4, `protocol.ForCaps`).

**The device ignores `pong`,** valid or not, as herdr-pager's does: its bytes, like any others, only keep the SSH link's 150 s silence check from firing (`device/main/net/ssh_link.c`). The firmware's codec test checks that a valid `pong` changes nothing.

### Device to host

| Type | Fields |
|---|---|
| `hello` | `fw`: 1–32 bytes. `caps`, an object: `lines` (an integer 1–3); `chars` (exactly `lines` integers, each 1–255); `width_px` (optional: exactly `lines` integers, each 1–1000, each line's width in pixels); `advances` (optional: exactly 95 integers, each 1–255, the body font's whole-pixel advance of each of 0x20 to 0x7E in turn, without kerning); `buttons` (1–4 distinct strings of 1–16 bytes); `audio` (`tone` or `none`); `mic` (a boolean). `width_px` and `advances` come together or not at all: a host measures a line by their sum when they come, and by `chars` when they don't (ADR 0020). Then, optional (phase 2): `cells` (a boolean: the device draws rows); `themes` (distinct names, each 1–12 of `a`–`z`) |
| `verb` | `verb`: `act`, `ack`, `next` or `snooze`. `act` has `card` (1–64 bytes) and `action` (1–32 bytes); `ack` has `card` only; `next` has neither; `snooze` has `mins` (an integer 1–1440) only. A field that doesn't belong to the verb is rejected |
| `status` | `heap`: an integer, at least 0. `rssi`: an integer from −127 to 0. `offline`: a boolean |
| `ping` | `id`: an integer 0–4,294,967,295. The SSH link sends it every 60 s, not the core, counting up from 2,147,483,648 so it never meets the core's ids. The host answers each with a `pong` (task 15.12) |

## The files

### `to-device/valid/`

| File | What |
|---|---|
| `setup.ndjson` | The example app's setup (design §Protocol): three screens, all four buttons, the Countdown offline fetch, both credits. The button keys are in sorted order, as a writer gives them |
| `setup-no-offline.ndjson` | No offline fetch (it's optional), two buttons, no credits |
| `time.ndjson` | The design's example time |
| `time-utc-offset.ndjson` | 07:45 in London on 2027-07-01, in British Summer Time: `unix` 1814424300 (06:45 UTC) with `utc_offset_s` 3600, so a clock reads 07:45 (the code review's C2) |
| `card-board.ndjson` | The design's example: a board row, `interrupt` with tone `interrupt`, one `act going` action |
| `card-brief-template.ndjson` | A three-line brief, `show`, made by a template (`template: true`), no tone or actions |
| `card-notice-stale.ndjson` | A notice whose source is failing (`stale: true`) |
| `card-answer.ndjson` | An answer, its first line what was understood (R7.2), with an `ack` action |
| `card-off-labelled.ndjson` | Phase 2's off card (phase 2 design §Protocol (the controls)): four labelled `act` actions, the session lengths. Four is the most a card carries |
| `card-strip-labelled.ndjson` | Phase 2's session strip, as that section gives it: `+15`, `Mute` and `End` |
| `card-board-labelled.ndjson` | A board row with a labelled `act going` (`I'm going`) beside an unlabelled `ack`: a label is optional on each action, and an unlabelled one stays on the button map only (phase 2's R2.1) |
| `card-label-12-chars.ndjson` | An answer whose `act` action's label, `Tell me more`, is 12 characters, the most |
| `setup-display.ndjson` | travel-bar's phase 2 setup: four screens with `tube`, PWR's hold `act:end`, and `display` with theme `tracker`, `bright` 80 and `dim` 8 (phase 2's design §Cells and tracks) |
| `card-board-cells.ndjson` | Phase 2's bus row (its design §Cells and tracks): a `badge` with a colour, a `text`, the `walk` `icon` with its minutes, tone `hi`, and a `time`, tone `live`. Its `lines` is the row flattened, as R8.4 sends it to a device without `caps.cells` |
| `card-board-tube-cells.ndjson` | The board's tube row (phase 2's R9.2): six cells, the most a row holds; a dashed `chip` and a plain one, each with its line's colour, and `small` texts, tones `warn` and `fg` |
| `card-strip-cells.ndjson` | The session strip (phase 2's design §Cells and tracks), `slot: strip`: a `small` text and a `clock`, tone `dim`; then a `track` with two segments (tones `dim`, `accent`), `end`s at 0 and 1, `tick`s every 15 minutes and a `ring` at now |
| `card-leave-cells.ndjson` | The leave-now interrupt, tone `leave`: `GO`, `huge`, `warn` and blinking; the badge and destination; a track with a `dots` segment labelled `walk 4 min`, a coloured one labelled `due 6 min`, `icon` marks `walk` and `bus`, and a `ring` labelled `stop rc`; a `note`; `I'm going` and `Dismiss`. The design gives Dismiss as verb `dismiss`, which isn't an action's verb, so here it's `ack`, as phase 1 dismisses a card |
| `card-tube-screen-cells.ndjson` | A tube line's card on `screen: tube`, with a `title`: a short `dash` track 3 dots wide (`w`) in the Central's colour beside two texts, one `big`; it offers the notice |
| `card-order.ndjson` | `card-board-cells.ndjson` as the board's second row, `tfl:row:2`, with `order` 2: its place's number (ADR 0021's decision 3) |
| `card-notice-cells.ndjson` | A notice with a `title` and a `note`: a text of 40 characters, the most, tone `bad`; a track with a `solid` segment 1 dot wide, tone `fg`, a `dash` one labelled, and a labelled `tick` |
| `clear.ndjson` | Clears the example board row |
| `pong.ndjson` | The answer to `to-host/valid/ping.ndjson`, with its `id` |

### `to-device/invalid/`

| File | Why it's rejected |
|---|---|
| `setup-unknown-button.ndjson` | `FN.short` isn't a button |
| `setup-unknown-verb.ndjson` | `launch` isn't a verb |
| `setup-screen-name.ndjson` | `tube-lines` isn't a screen's name: names are 1–12 of `a`–`z`. (Phase 1's `setup-unknown-screen.ndjson`, `radar`, went: phase 2 lets an app name its screens) |
| `setup-display-bright-101.ndjson` | `display.bright` is 101; at most 100 |
| `setup-offline-every-zero.ndjson` | `every_s` is 0 |
| `setup-offline-http-remote.ndjson` | The offline `url` is plain `http://` to a host that isn't the device's own (F23, task 17.0d) |
| `setup-offline-http-userinfo.ndjson` | The offline `url` is plain `http://` whose host is another's, behind userinfo that looks like the device's own: `127.0.0.1:1@` (task 18.1's review, D3) |
| `setup-offline-http-userinfo-v6.ndjson` | The same, behind `[::1]@` (task 18.1's review, D3) |
| `time-no-unix.ndjson` | No `unix` |
| `time-fraction.ndjson` | `unix` has a fraction |
| `time-4097-bytes.ndjson` | **4,097 bytes:** a valid `time` padded with spaces before its `}`, so only the length rejects it |
| `time-utc-offset-15h.ndjson` | `time-utc-offset.ndjson` with `utc_offset_s` 54000, 15 h; at most 50,400 (14 h) either way |
| `time-utc-offset-seconds.ndjson` | `time-utc-offset.ndjson` with `utc_offset_s` 3630, 1 h and 30 s: an offset is whole minutes, as every timezone's is today, so the minutes turn when UTC's do |
| `card-unknown-class.ndjson` | `urgent` isn't a class |
| `card-log-class.ndjson` | `log` is a class, but it never leaves the host |
| `card-no-id.ndjson` | The card has no `id` |
| `card-four-lines.ndjson` | Four lines; at most three |
| `card-stale-null.ndjson` | `stale` is `null` |
| `card-label-empty.ndjson` | An action's `label` is empty: a label, when present, is 1–12 characters |
| `card-label-13-chars.ndjson` | `card-label-12-chars.ndjson` with one more character in the label, `Tell me more?`: 13 |
| `card-label-invalid-utf8.ndjson` | `card-label-12-chars.ndjson` with its label 48 bytes of `0x80`, invalid UTF-8. Each byte that doesn't continue a valid sequence counts as one character, as Go counts runes: 48, over 12 (ADR 0021's decision 16, the security review's S4) |
| `card-five-actions.ndjson` | The off card with a fifth action; at most four |
| `card-four-rows.ndjson` | Four rows; at most three (R8.6) |
| `card-seven-cells.ndjson` | A row of seven cells; at most six (R8.6) |
| `card-text-41-chars.ndjson` | `card-notice-cells.ndjson` with one more character in its 40-character text: 41 (R8.6) |
| `card-unknown-style.ndjson` | `sparkline` isn't a style (R8.6) |
| `card-unknown-tone.ndjson` | `pink` isn't a tone (R8.6) |
| `card-icon-name.ndjson` | `Walk` isn't 1–12 of `a`–`z` (R8.6) |
| `card-colour-not-hex.ndjson` | `#DC241` has five hex digits; a colour has six (R8.6) |
| `card-thirteen-segs.ndjson` | A track of 13 segments; at most 12 (R8.6) |
| `card-thirteen-marks.ndjson` | A track of 13 marks; at most 12 (R8.6) |
| `card-fraction-over-one.ndjson` | A mark at 1.2; a fraction is 0–1 (R8.6) |
| `card-two-tracks.ndjson` | Two tracks in one row; a track draws across its row, so a row has at most one |
| `card-fraction-exponent.ndjson` | A mark at `4e-1`: a fraction has no exponent |
| `card-order-0.ndjson` | `card-order.ndjson` with `order` 0; an order is 1–99 |
| `card-order-100.ndjson` | `card-order.ndjson` with `order` 100; an order is 1–99 |
| `card-order-twice.ndjson` | `card-order.ndjson` with `order` given twice (2, then 3): no key is given twice in an object (Go keeps the last of two, cJSON the first, so a reader refuses it; 12.1's P5) |
| `card-order-leading-zero.ndjson` | `card-order.ndjson` with `order` 02: a number has no leading zero (JSON's own rule, which cJSON lets through; 12.1's P5) |
| `card-order-key-case.ndjson` | `card-order.ndjson` with the key `ORDER` and 100: a key is read whatever its case (Go's decoder does), so its range is checked too; an order is 1–99 (12.1's P5) |
| `card-order-case-twice.ndjson` | `card-order.ndjson` with `order` 2, then `Order` 3: Go's decoder reads a key whatever its case, so two keys that differ only in case are a key given twice (Go's decoder keeps the last, the bar's read of `order`, blind to ASCII case, the first; the code review's C9) |
| `card-stale-long-s-twice.ndjson` | `card-order.ndjson` with `stale` false, then `ſtale` (a long s, U+017F) true: Go's decoder folds a key's case as `strings.EqualFold` does, so `ſtale` is `stale` to it, and it would keep true, where the bar reads `stale` exactly, false. A key given twice (the code review's C36) |
| `card-blink-kelvin-twice.ndjson` | `card-order.ndjson` with its time cell's `blink` false, then `blinK` (escaped: the Kelvin sign, U+212A, which an editor may turn into `K`) true: the Kelvin sign is `k` to Go's decoder, as the long s is `s`, the only two runes beyond ASCII that fold to an ASCII letter (`TestOnlyLongSAndKelvinFoldToASCII`). A key given twice (C36) |
| `clear-no-id.ndjson` | `id` is empty |
| `pong-no-id.ndjson` | No `id` |
| `malformed.ndjson` | Not JSON: the object isn't closed |
| `trailing-data.ndjson` | A second object after the first |
| `unknown-type.ndjson` | `reboot` isn't a type |
| `not-an-object.ndjson` | A JSON array, not an object |

### `to-host/valid/`

| File | What |
|---|---|
| `hello.ndjson` | Phase 1's firmware on the board (design §Protocol, ADR 0020): three lines of 26 characters, each 616 px wide; Montserrat 20's 95 advances, worked by hand from `lv_font_montserrat_20.c`'s `adv_w` in sixteenths of a pixel, rounded as LVGL does; both buttons, tones, no microphone. It has no `cells`, so for phase 2 it's a device that draws only lines |
| `hello-board.ndjson` | The merged firmware on the board (the move, phase 2's `MOVE.md`): `hello.ndjson`'s caps, then `cells: true` in the three themes. The host's end-to-end rig says it, and the firmware's own hello is checked against it |
| `hello-cells.ndjson` | Phase 2's hello (its design D30): a device that draws rows, `cells: true`, in the three themes, `platform`, `tracker` and `map`; three lines of 38 characters with no `width_px` or `advances`, both buttons, tones, no microphone |
| `verb-act.ndjson` | `act going` on the example board row |
| `verb-ack.ndjson` | `ack` on it |
| `verb-next.ndjson` | `next` |
| `verb-snooze.ndjson` | `snooze` for 30 minutes |
| `status.ndjson` | The design's example status |
| `ping.ndjson` | The link's first keepalive, as `ssh_link.c` writes it: `{"t":"ping","id":%u}` with its first id, 0x80000000 |

### `to-host/invalid/`

| File | Why it's rejected |
|---|---|
| `hello-no-fw.ndjson` | No `fw` |
| `hello-chars-mismatch.ndjson` | Three lines, but two `chars` |
| `hello-chars-zero.ndjson` | A line of 0 characters |
| `hello-advances-94.ndjson` | 94 `advances`; there must be 95, one for each of 0x20 to 0x7E |
| `hello-width-without-advances.ndjson` | `width_px` without `advances`: they come together |
| `hello-width-count-mismatch.ndjson` | Three lines, but two `width_px` |
| `hello-advance-zero.ndjson` | An advance of 0, the space's |
| `hello-theme-name.ndjson` | `Tracker` isn't a theme's name: names are 1–12 of `a`–`z` |
| `verb-unknown.ndjson` | `dismiss` isn't a verb |
| `verb-act-no-action.ndjson` | `act` without its `action` |
| `verb-snooze-no-mins.ndjson` | `snooze` without its `mins` |
| `status-heap-string.ndjson` | `heap` is a string |
| `status-4097-bytes.ndjson` | **4,097 bytes:** a valid `status` padded with spaces before its `}`, so only the length rejects it |
| `no-type.ndjson` | No `t` |
| `ping-id-string.ndjson` | `id` is a string, not an integer |
