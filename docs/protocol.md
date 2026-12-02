# The bar's protocol

How `llm-bar serve` and the bar talk: one line of JSON at a time, over SSH. The codec is [`kit/protocol`](../kit/protocol/) on the Mac and the firmware's app core on the bar, and both read the same fixtures, a valid and an invalid example of every message, in [`testdata/protocol/`](../testdata/protocol/), whose README lists each file and why it's valid or not.

## The link

- **The bar dials the Mac,** on port 2278, at the address it was given at pairing. It runs no server of its own.
- **SSH, with full public keys both ways.** `serve` accepts only the keys of the bars in `~/.config/llm-bar/devices.toml`, with no password or keyboard-interactive login, at most three tries, and 15 s from accept to a session. The bar accepts only the host key it was given at pairing. A second session for a bar's key replaces the first.
- **One session channel,** on which the bar asks to run `pager`. Lines go both ways on it, each ending in `\n`.
- **Keepalive.** The bar sends a `ping` every 60 s, and `serve` answers with a `pong`. If the bar hears nothing for 150 s, it drops the link and dials again. If the link has been down a minute, the bar fetches its offline rows itself.

**A session's order.** The bar says `hello`, with what it can draw. `serve` answers with the app's `setup`, the `time` and the current cards, then sends each `card` and `clear` as it comes. The bar sends `verb`s as you press and tap, a `status` from time to time, and its `ping`s. A reload of the app sends a connected bar the new `setup`, the time and the cards again.

## Framing

1. **A line is at most 4,096 bytes,** not counting its `\n`. A reader drops a longer line whole, before parsing it, and keeps the link.
2. A line is **one JSON object** and nothing after it. Its `t`, a string, names its type; an unknown `t`, or none, is rejected.
3. **No value is `null`,** anywhere: an optional field is left out instead.
4. **A reader ignores fields it doesn't know.** Every field below is required unless it says optional: present, and of the JSON type given. An integer has no fraction or exponent. An optional string left empty is the same as one left out, but for an action's `label`, which is never empty.
5. **A fraction** (a segment's `to`, a mark's `at`) is a number from 0 to 1, such as `0.3`, with no exponent. These are the only numbers with a fraction.
6. **Characters** are Unicode code points, not bytes: a limit in characters counts `·` as one.
7. **No key appears twice** in an object, in any case, as Go's decoder folds it, `strings.EqualFold` (`order` and `Order` are one key twice, and so are `stale` and `ſtale`, with a long s), and **a number has no leading zero.**
8. **A writer** writes compact JSON: `t` first, then the fields in the order below, with `<`, `>` and `&` not escaped, and an optional field left out when it's empty, false or zero.

## From the Mac to the bar

| Type | Fields |
|---|---|
| `setup` | `screens`: 1–4 distinct names, each 1–12 of `a`–`z`; a card shows on its `screen`, or else on the screen named as its type. `buttons`: an object whose keys are `BOOT.short`, `BOOT.hold`, `PWR.short` or `PWR.hold`, and whose values are `next`, `ack`, `act:<action>` (1–32 bytes) or `snooze:<minutes>` (1–1440). `offline` (optional): `url` (`https://`, or `http://` only to `127.0.0.1`, `localhost` or `[::1]`; at most 512 bytes), `format` (1–32 bytes) and `every_s` (at least 1). `credits`: 0–8 strings of 1–64 bytes. `display` (optional): `theme` (1–12 of `a`–`z`; a name the bar doesn't know is drawn as `platform`), and `bright` and `dim` (0–100, the backlight's percent while on and while dimmed) |
| `time` | `unix`: the Mac's Unix time in seconds, above 0. `utc_offset_s` (optional): the app's timezone's offset from UTC at that time, in seconds, whole minutes from −50,400 to 50,400; left out when 0, which the bar takes it as. The bar's clocks read `unix` + `utc_offset_s`. `serve` sends the time after `hello`, every 10 minutes, and as the clocks change (the end of British Summer Time, say). The bar keeps the offset until the next time line; after a restart, its clocks read UTC until the first one |
| `card` | `card`, an object: `id` (1–64 bytes); `type` (`board`, `brief`, `notice` or `answer`); `class` (`show` or `interrupt`: queue, log and drop never leave the Mac); `lines` (1–3 strings of at most 128 bytes); `tone` (empty, or 1–16 of `a`–`z`, `0`–`9` and `_`); `stale` and `template` (booleans); `expires` (Unix seconds, above 0); `actions` (0–4, each an `id` of 1–32 bytes and a `verb`, `act` or `ack`, and optionally a `label` of 1–12 characters, which makes it a touch button). Then, all optional: `title` and `note` (at most 40 characters each); `screen` (1–12 of `a`–`z`); `slot` (`strip`, the session's strip); `order` (1–99: the bar keeps the board's rows sorted by it, a card without one after those with one); `rows` (below) |
| `clear` | `id`: the card to take off, 1–64 bytes |
| `pong` | `id`: the `ping`'s, 0–4,294,967,295. The bar ignores it: its bytes only keep the link's silence check from firing |

**A card's rows,** for a bar that says it draws them. `lines` is always sent too: it's the card's text for a bar that doesn't, and for logs.

| Object | Fields |
|---|---|
| row | `cells`: 1–6 cells, at most one of them a `track`. A card has at most 3 rows |
| cell | `style`: `text`, `badge`, `icon`, `time`, `chip`, `track` or `clock`. All optional: `text` (at most 40 characters); `icon` (1–12 of `a`–`z`; one the bar doesn't know is drawn as nothing); `tone` (`fg`, `dim`, `hi`, `accent`, `warn`, `live` or `bad`); `size` (`small`, `big` or `huge`); `color` (`#` and 6 hex digits); `dash` and `blink` (booleans); `track` |
| track | Drawn across its row. All optional: `segs` (at most 12) and `marks` (at most 12) |
| segment | `to`: a fraction; it runs from the previous segment's `to`, or 0. All optional: `kind` (`solid`, the default, `dash` or `dots`); `w` (0–3 dots wide; 0 is the default, 2); `tone`; `color`; `label` (at most 40 characters, drawn under it) |
| mark | `at`: a fraction. `kind`: `tick`, `end`, `ring` or `icon`. Optional: `icon`; `label` (at most 40 characters, drawn over it) |

## From the bar to the Mac

| Type | Fields |
|---|---|
| `hello` | `fw`: the firmware's version, 1–32 bytes. `caps`: `lines` (1–3); `chars` (one count a line, each 1–255); `width_px` and `advances` (optional, together or not at all: each line's width in pixels, 1–1000, and the body font's advance of each printable ASCII character, 95 counts of 1–255, by which the Mac measures a line); `buttons` (1–4 names); `audio` (`tone` or `none`); `mic` (a boolean). Optional: `cells` (a boolean: the bar draws rows); `themes` (the themes it draws) |
| `verb` | `verb`: `act` (with `card` and `action`), `ack` (with `card`), `next` (with neither) or `snooze` (with `mins`, 1–1440). A field that doesn't belong to the verb is rejected |
| `status` | `heap` (free internal heap, in bytes), `rssi` (−127 to 0) and `offline` (a boolean) |
| `ping` | `id`, 0–4,294,967,295, counting up from 2,147,483,648 |

The bar sends only these. It never sends text: an action is named by the card's own `id` and the action's, which came from the Mac.

## Examples

A card for a board row, as `serve` sends it (one line on the wire, wrapped here):

```json
{"t":"card","card":{"id":"board:453","type":"board","class":"show","lines":["453 Marylebone 3 8 min"],
 "tone":"","stale":false,"template":false,"expires":1793609100,
 "actions":[{"id":"going","verb":"act","label":"I'm going"}],"note":"453 · leave in 3 min",
 "rows":[{"cells":[{"style":"badge","text":"453","color":"#DC241F"},{"style":"text","text":"Marylebone"},
 {"style":"icon","text":"3","icon":"walk","tone":"hi"},{"style":"time","text":"8 min","tone":"live"}]}]}}
```

Pressing **I'm going** on it, from the bar:

```json
{"t":"verb","verb":"act","card":"board:453","action":"going"}
```
