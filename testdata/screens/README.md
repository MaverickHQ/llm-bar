# Scenes

One scene per screen of phase 2 (its R7.8), written by hand on 2026-11-01 (phase 2's task 1.5) from the approved mockup's storyboard (`.kiro/specs/phase-2-controls/mockup/assets/story.js`) and its sample morning (`bar.js`'s `sample()`), with their made-up data. They're the shared input of two painters:

- **The firmware on the host** (seam S2-1, lane paint): `device/test_host/test_ui_scenes.c` plays a scene through the codec, the app core, the layout and the dot painter, and prints the screen as dot text and touch targets, against the goldens in `device/test_host/goldens/<theme>/<scene>.txt`.
- **The setup page's painter** (seam S2-3, lane setup): `internal/setup/web/parity.mjs` prints the same scene under Node, and must give the same.

`TestScenesAreValidProtocol` (`kit/protocol/scenes_test.go`) checks that there's one scene for each screen, that this README names each, that each begins with a setup naming a theme, and that every line is a line to the device that the Go codec decodes, or one of the scene events below.

## Format

A scene is NDJSON, one object a line, played in order from the top:

1. **The start:** the harness boots the core paired, with nothing stored and the link up.
2. **The first line is a `setup`,** travel-bar's (four screens, `board`, `tube`, `brief` and `notice`; its button map; its offline fetch; its credits), with `display` naming the theme: `platform` in every scene, the default. The harness draws each scene in each theme, whatever it names.
3. **A protocol line** (`setup`, `time`, `card`, `clear`) goes to the core as a line from the host. Its rules are `testdata/protocol/README.md`'s.
4. **A scene event** has `"t":"scene"`. No host sends one; the harness turns it into the core's input:

| Event | Fields | What the harness does |
|---|---|---|
| `wait` | `ms`: 1–600,000 | Moves the core's clock on `ms` milliseconds, running every deadline due on the way |
| `tap` | `x`: 0–159, `y`: 0–42 | A press, then a lift 100 ms later, on dot (`x`, `y`), with whatever the layout has under it |
| `press` | `button`: `BOOT` or `PWR` | A short press of the button, 100 ms down |
| `link` | `state`: `down` | The link to the host drops |
| `fetch` | `rows`: 1–8 strings of 1–128 bytes | The offline fetch the core asked for comes back, its rows as the board reads them (`453 Marylebone  due 8`), each one string. The device's Countdown parser gives a row's time apart, a cell the board keeps whole while the rest is cut (ADR 0021's decision 19); a row that fits is drawn the same either way |
| `unpaired` | none | The device restarts with no host stored, keeping the setup it stored: pairing mode |

A scene's dot text is the screen after its last line.

## The morning

Monday 2 November 2026, 07:42 GMT (`time` 1793605320), in a session from 07:15 to 08:45; the warn scene is at 08:35 (`time` 1793608500). The credits show for 3 s after each setup (phase 1's R9.10), so every scene but `credits.ndjson` and `pairing.ndjson` waits 3 s after its time. Cards expire at 08:45 (1793609100), and the off card at midnight (1793664000).

- **The session strip** (`session:strip`, `slot: strip`): "on until 08:45" and a small clock; the session's track, 07:15–08:45, with a tick each quarter-hour and a ring at now, 27⁄90 = 0.3; `+15`, `Mute` and `End`.
- **The board's rows:** the 453 to Marylebone (leave in 3, due 8 min, live) and the 88 to Camden Town (leave in 9, due 14 min, live), each a `badge` in bus red, a `text`, the `walk` `icon` with the minutes to leave and a `time`; then the tube row, the mockup's shortest form that fits: Vic good, Cen delays, with a dashed chip for the Central's minor delays (the example's lines since phase 4's decision 40). The C2, a ghost in the sample, would be a third bus row, so the board shows two with the tube row.

## The scenes

| Scene | Mockup sheet (`mockup/shots/`) | What it holds |
|---|---|---|
| `off.ndjson` | `<theme>-off-dim.png` | The off card, then 60 s with no input, so the bar dims (R5.1). The off card (`session:off`, an `interrupt`, so it takes the screen) has a huge `clock` and "travel-bar is off", "next: tue 07:30" and "tap to start"; its title and note are the start screen's; and the four session lengths as labelled actions |
| `start.ndjson` | `<theme>-start.png` | The same off card, bright: the screen the first touch brightens to, with the four lengths as buttons |
| `board.ndjson` | `<theme>-board.png` | The strip, the 453 and 88 rows, and the tube row |
| `board-selected.ndjson` | `<theme>-board-selected.png` | The board, then a tap on the 453's row (dot 80, 4): the strip shows its `I'm going` and ×, and its note, "453 · leave in 3 min" |
| `leave.ndjson` | `<theme>-leave.png` | Leave now, an `interrupt` with tone `leave`: GO, huge and blinking; the 453's badge and Marylebone; the track for walk 4 and due 6 (design §Cells and tracks), with the ring at 4⁄10 = 0.4 labelled "stop rc", as task 3.4 checks; `I'm going` and `Dismiss`, and the note "tone 1 of 4". The mockup's sheet has due 8 and "stop k" |
| `follow.ndjson` | `<theme>-follow.png` | After `I'm going`: the 453, "2 stops away", "due 8 min"; the route as a track of six stops (ticks at sixths), the bus at 1 − 1.5⁄6 = 0.75, as the mockup places it, and your stop's ring at the end, with "following" under the dim segment and "your stop" over the ring, as tfl.follow labels them (F4, the owner's checkpoint: the red segment has no label) |
| `tube.ndjson` | `<theme>-tube.png` | The board, two tube cards on `screen: tube` (each a short track in the line's colour with two stations, its name and its status; the Central's dashed, with the `warn` icon and `Notice`), then PWR: the next screen, tube |
| `notice.ndjson` | `<theme>-notice.png` | A triaged notice, "Central · minor delays", its two lines, the note "triaged by minimax m3" and `Dismiss`; then PWR three times, to the notice screen |
| `brief.ndjson` | `<theme>-brief.png` | The brief, "morning brief · 07:35", its two lines with the `rain` icon, the note "brief by minimax m3" and `OK`; then PWR twice, to the brief screen |
| `answer.ndjson` | `<theme>-answer.png` | An answer, "you asked: quickest to king's cross?", its two lines, the note "answer by minimax m3" and `OK`; an answer shows over the screen |
| `warn.ndjson` | `<theme>-warn.png` | At 08:35, an `interrupt`: "Ending at 08:45" and "10 min left"; the session's track with its ring at 80⁄90 = 0.8889 and the mockup's hint, "+15 adds 15 min, up to 2 h in all", under the part gone; `+15`, `OK` and `End now` |
| `confirm.ndjson` | `<theme>-confirm.png` | End, asked once: an `interrupt`, "End travel-bar now?", and the session's track with "63 min left · it would end at 08:45" under the part to come; `No` and `Yes, end` (`cancel` and `confirm:end`) |
| `offline.ndjson` | `<theme>-offline.png` | The link drops; 60 s later the core asks for the offline fetch, and its rows come back: the 453 and the 88 from TfL's own countdown |
| `credits.ndjson` | `<theme>-credits.png` | The setup alone: its credits show for 3 s (R14.2: TfL Open Data, Open-Meteo's CC BY 4.0, not affiliated with or endorsed by TfL) |
| `pairing.ndjson` | none: phase 1's pairing screen (its R9.7), redrawn | The setup is stored, then the device restarts unpaired |
| `stale.ndjson` | none: phase 1's stale style (its R2.6), redrawn | The board, with the 453 and 88 rows `stale`: their source is failing |

## More scenes, for the fix group (ADR 0021)

Each shows a screen above with the lines the fix group is about. Reference renders: the owner's approved option 4 (ADR 0021's decision 1). The renders were made in phase 2's worktree, and are kept outside the repository.

| Scene | What it holds |
|---|---|
| `answer-long.ndjson` | An answer, "you asked: next 453 to marylebone?", whose two lines are longer than the big dots fit: "To Marylebone: 453 due in 8 min" and, dim, "Then the 88 at 07:58 if you miss it." (31 and 36 characters); the note "answer by claude-opus-5-5" and `OK` (task 9b.1: both lines whole, in the small dots) |
| `notice-long.ndjson` | A notice, "central · minor delays", whose first line is 40 characters, the most a cell holds: "Signal fault at Marble Arch, 10 min gaps" and, dim, "Your 453 isn't affected this morning."; the note "triaged by claude-opus-5-5" and `Dismiss` (task 9b.2: both lines whole, in the small dots) |
| `notice-caps.ndjson` | A notice, "victoria · severe delays", its first line in capitals: "VICTORIA LINE: SEVERE DELAYS, USE A BUS" and, dim, "Whole line, until further notice."; `Dismiss` (task 9b.2: both lines whole) |
| `brief-long.ndjson` | A brief, "morning brief · 07:35", whose first line is 40 characters with the `rain` icon beside it: "Leave by 07:52 for the 453 to Marylebone" and, dim, "Rain from 17:00, 9-10C: take a coat."; `OK` (task 9b.2: line 1 would fit the row whole, but beside the icon it's cut with "…"; line 2 whole) |
| `board-follow.ndjson` | The board with the 88 followed on row 2: the 453's bus row, the 88's follow card with stops away ("3 stops away", "due 14 min", and its track, the bus halfway), then the tube row (task 9b.4, ADR 0021's decision 5: three rows, each in one slot; the follow card's first row of cells in its slot, and no room for its track) |
| `follow-near.ndjson` | The follow card as tfl.follow makes it at 2 stops away, for F2 and F4 (the owner's checkpoint, 11.2's C8): the 453, "2 stops away", "due 3 min"; the track with the two stops between as ticks at 1⁄3 and 2⁄3, the bus half a stop before the first, at 1⁄6, the dim segment to it labelled "following", the bus-red segment from it unlabelled, and your stop's ring at 1, labelled "your stop". Both labels are near the screen's edges: each is moved in to be whole in the row's room (dots 2 to 159), "following" from dot 2 and "your stop" ending at dot 159, over the ring |
| `tube-three.ndjson` | The tube scene with three tube lines, the most the setup page lets you pick (the owner's P2 choice, 9f.3), for F10 (the owner's checkpoint, 11.2's C15): the board, its tube row in its three-line form (a chip and a short name each), then the three lines' cards on `screen: tube`, each with its `order`, its place in the profile's `tube_lines` (Victoria 1, Central 2, Bakerloo 3), sent in another order (Bakerloo's first, then Central's, then Victoria's); Victoria good, Central's minor delays and Bakerloo's severe delays dashed, with the `warn` icon and `Notice`. Then PWR, to the tube screen, and a tap on row 3 (dot 80, 26). The bar keeps the cards by their order, so the rows are Victoria, Central and Bakerloo; three rows, in the small dots, 7 dots apart, their caps at y = 10, 17 and 24, as a brief's three lines are, so the third ends above the strip; Bakerloo's `Notice` is the action bar |
| `brief-weather.ndjson` | A brief, "morning brief · 07:35", as serve sends it with `ops.brief.add_lines` (ADR 0019): the model's two lines, "Leave by 07:52 for the 453." and, dim, "Then the 88 at 07:58 if you miss it.", then the weather's, dim, in `weather.brief`'s form, "9-10C, rain 80% at 17:00"; the note "brief by minimax m3" and `OK`; then PWR twice, to the brief screen (tasks 9f.1 and 9f.2, the owner's choice for the pre-board review's B1: under a title, a brief's lines are 7 dots apart, their caps at y = 10, 17 and 24, so all three show above the strip) |
| `action-bar-long.ndjson` | A notice with four actions whose labels are 12 characters each ("Wwwwwwwwwwww"), the note "four long labels"; then PWR three times, to the notice screen (12.1's B3: they fit neither the big dots nor the small, so the four share the 158 dots, each at least 14 wide, as the session strip's buttons do) |
| `body-third-row.ndjson` | A brief whose third row is text, the `walk` icon and a time, "Next 88", 3 and "9 min", the note "third row with a time" and `OK`; then PWR twice, to the brief screen (12.1's preboard (a): under a title, that row's cap is at y = 24, where the big dots would end at 30, in the strip, so all of it is drawn in the small dots, as F10's three tube rows are, the time ending at dot 159) |
| `cards-many.ndjson` | Twenty board cards, `board:r01` to `board:r20`, each text "Row 01" to "Row 20" with `order` 1 to 20, sent in that order: more than the 16 the page's painter once held, fewer than the firmware's 28 (`APP_CARDS_MAX`), so the board shows the first of them, rows 1 and 2 and the tube room's third (12.1's preboard (b)) |

## Where the protocol can't say what the mockup draws

These go to the lanes' reviews, beside D27's dot and D28's fonts:
- **A title is text only,** so the notice's title has no line block or `warn` icon, and the brief's `rain` icon is at the end of its first row, not in its title row.
- **Colour is for badges, chips and segments only,** so Tracker's line names aren't in their lines' colours.
- **Labels sit under a segment's middle or over a mark,** so the follow and confirm scenes' small texts aren't left- or right-aligned as the mockup's are. A label that would run off the screen is moved in until it's whole in the row's room, dots 2 to 159 (F2 and F4).
- **The board's tube row has six cells,** the most a row holds, so it has no `warn` icon; the dashed chip says the Central is disrupted (R9.2).
