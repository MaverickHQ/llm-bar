# llm-bar: the guide

llm-bar is a dev kit for LLM pagers on the Waveshare ESP32-S3-Touch-LCD-3.49B, the 640×172 bar with two buttons and a touch screen. **Setting up with Homebrew or a release's archive,** with no Go, ESP-IDF or Node, is `docs/setup.md`: the setup page's line of stations, from a blank bar to the first board, with the terminal's way for each. This guide covers:
- setting it up on a Mac from a checkout, `doctor`, keys, and writing your profile, with up to three stops;
- the AI: tested models, their terms, and No AI;
- sessions, touch, tube lines and the look;
- the setup page, and the demo;
- pairing a pager, and every command;
- running it at login, and living beside herdr-pager's pager-bridge;
- what leaves the Mac, and the credits.

The first app, travel-bar, is the running example: a TfL bus pager that says when to leave, with your tube lines beside your buses. You switch it on for a journey, and it switches itself off.

The rule is **code decides, the LLM advises**:
- Sources turn the world into signals: facts (parsed, trusted) and text (free, untrusted, never an instruction).
- Deterministic processors work out what code can know: leave-by, ghost buses, which of your lines a disruption is on, the bus you said you're taking.
- Only free text reaches an LLM op. Triage judges a notice against your stop and direction, brief writes a one-screen summary, ask answers a typed question with read-only tools.
- Every op's output passes guards: its schema, grounding (every number and clock time must come from the facts, or for triage from the notice itself), fit to the pager's lines (by their width, and printable ASCII only, which is all the board's fonts draw), refusal, the source's ceiling and the budget. Each op's request also gives the API a pattern for its lines, printable ASCII, so the model writes only what the board can draw, and its prompt asks for lines 4 characters shorter than the pager's line holds, so a line written slightly long still fits.

  **How a line is measured.** On the bar, a notice's, brief's or answer's lines are drawn in the small dot font, 5 dots tall and in capitals: about 34 characters a line. The board's rows stay in the big dots. The bar's hello gives the caps of the font those lines are drawn in: each line's width in pixels (632, a card row's 158 dots), and each printable ASCII character's advance, the pixels it moves the pen (its glyph's dots and a 1-dot gap, at 4 px a dot; a–z take A–Z's). A line fits when its characters' advances add up to at most the line's width less 16 px, a margin the guard keeps: 616 px on the bar. "453 diverted via Wigmore Street", 31 characters, is 496 px and fits; with " until Friday, stop B closed" after it, 59 characters, it's 924 px and doesn't, and nor do 26 W's, the widest letter (624 px). The prompts ask for 34 characters: the width divided by the font's mean advance over a–z, A–Z, 0–9 and the space (1,044 px over those 63), 38, less 4. A pager that sends no width is measured by its characters a line instead. If a line still comes out too wide for the bar, the bar cuts it with "…" and logs `ui: line cut`. A brief's first line can be cut this way: it shares its row with the weather's icon, which leaves it 592 px. Any failure falls back to the pack's template, and the board shows the template marker. When only triage's line is rejected, its judgement still decides the card's class and tone.
- A deterministic router gives each card its class (`interrupt`, `show`, `queue`, `log` or `drop`) and decides the tone, under your policy, quiet hours and a tone cap.

llm-bar is an attention device, not a security gate (§An attention device, not a security gate).

## Setup

**With Homebrew,** on a Mac with Apple silicon:

```sh
brew install maverickhq/tap/llm-bar
llm-bar setup
```

Then follow the page, `docs/setup.md`; its Run at login runs `brew services start llm-bar` when you press Start serve now, or shows it, with Copy, to run yourself (§Run it at login). Update with `brew upgrade llm-bar`, then `brew services restart llm-bar`, then the bar's firmware from the page's Manage.

**From a release's archive,** follow `docs/setup.md`: unpack it, run `bin/llm-bar setup`, and follow the page. This section is for a checkout.

**What you need:**
- a Mac, with Go 1.26;
- the board, on USB for flashing and pairing;
- for the firmware: ESP-IDF 5.5.6 and lcd349-kit `v0.2.2` (its `lcd349` CLI builds for the emulator), and libssh 0.12.2 through `pkg-config` for the emulator build;
- a TfL key, free (§Secrets and credentials);
- optionally, an LLM key (§Providers). Without one, travel-bar runs on No AI: every op uses its template, and the pager still works.

**Build the host**, from the repository's root:

```sh
make build    # or: go build -o build/llm-bar ./cmd/llm-bar
build/llm-bar help
```

The commands below are run from the repository's root as `build/llm-bar`. Build into `build/`, not `bin/`: the repository's own checks (`internal/repocheck`) skip `build/`, and a binary elsewhere in the tree names the live hosts and fails them.

**The share folder.** `llm-bar` looks for a share folder: `$LLMBAR_SHARE` if it's set (for tests), else `share/llm-bar` beside its own real path, as in the archive (`bin/../share/llm-bar`). It holds the app (`apps/travel-bar/llm-bar.toml`), its tested models beside it (`models.toml`, §Tested models and No AI) and the firmware (`firmware/`: `manifest.json` and the images it names). With one, `setup`, `serve`, `doctor` and `key` take its app unless `-c` names another, and `setup --firmware` defaults to its firmware. `check` still needs `-c`. A checkout's `build/llm-bar` has none, so `-c` is required, as below. `make dist` builds the archive, `dist/llm-bar-<version>-darwin-arm64.tar.gz`, with its sha256, and never uploads it.

**The version.** `llm-bar --version` prints llm-bar's version, which is the firmware's: `device/CMakeLists.txt`'s `PROJECT_VER`, 1.0.2. The archive's name, the firmware's manifest and the bar's hello carry the same.

**The macOS firewall.** If it's on, allow the binary, or the pager's connections never arrive:

```sh
sudo /usr/libexec/ApplicationFirewall/socketfilterfw --add "$PWD/build/llm-bar"
sudo /usr/libexec/ApplicationFirewall/socketfilterfw --unblockapp "$PWD/build/llm-bar"
```

Each build is a new binary with a new sha256, and the firewall's allowance is for the old one. So after every rebuild, follow the same ritual:
1. rebuild: `make build`;
2. allow the new binary: the two `socketfilterfw` lines above;
3. record its sha256, `shasum -a 256 build/llm-bar`, where you keep track of what you've allowed;
4. restart `serve` (§Run it at login).

The board's checks (`LLMBAR_BOARD=1 go test ./tools/measure/...`) run a fixed binary, the one `$LLMBAR_SERVE_BIN` names, whose sha256 `tools/measure` pins (`serveSHA256`): rebuilding it means allowing it again and updating that pin. `$LLMBAR_MEASURE_OUT` names the folder for their logs; both must be set.

**Build and flash the firmware.** One firmware serves every app: it learns its screens, buttons and offline fetch from the host.

```sh
lcd349 build -C device                       # for the kit's emulator
idf.py -C device set-target esp32s3          # once, for the board
idf.py -C device -p <port> build flash       # the port is like /dev/cu.usbmodem1101
```

The bar is travel-bar's alone, with its own partition table, `device/partitions.csv`: the app has 1,984 KB, ending at 0x200000, and NVS and the PHY data are where ESP-IDF's built-in table puts them. llm-bar keeps its pairing and settings in NVS, in its own namespace, `llmbar`. A first install on a bar that ran another firmware may erase the flash first (`idf.py -C device -p <port> erase-flash`), for a clean bar; an update never does, so the pairing survives every reflash, and so do the tests' flashes.

**Then, in order.** The setup page does each of these as a station (`build/llm-bar setup -c apps/travel-bar/llm-bar.toml`, `docs/setup.md`); by hand:
1. Check the Mac: `build/llm-bar doctor -c apps/travel-bar/llm-bar.toml` (§`doctor`).
2. Set your TfL key: `build/llm-bar key set -c apps/travel-bar/llm-bar.toml tfl` (§Secrets and credentials).
3. Choose the AI, or No AI, in your profile's `[llm]`, and set its key (§Tested models and No AI).
4. Write your profile, by hand (§The app and the profile) or with the setup page (§The setup page).
5. Check the app: `build/llm-bar check -c apps/travel-bar/llm-bar.toml --profile ~/.config/llm-bar/travel-bar.toml --live`.
6. Pair the pager (§Pairing).
7. Run `serve`, by hand or at login (§Run it at login).
8. Start a session: tap a length on the bar, or run `build/llm-bar on` (§Sessions).

## Its files

llm-bar changes nothing on the Mac outside these two directories, a recording's directory if you ask for one, and the launchd agent, `~/Library/LaunchAgents/dev.llm-bar.serve.plist`, if you turn run at login on in the setup page (§Run it at login). On a Homebrew install, the setup page's Start serve now runs `brew services start llm-bar`, and Homebrew writes its own service file. `serve` makes the file it logs to, such as Homebrew's `$(brew --prefix)/var/log/llm-bar.log`, mode 0600 (§Run it at login).

**`~/.config/llm-bar/`** (mode 0700): what you keep.

| File | Mode | What |
|---|---|---|
| `host_ed25519` | 0600 | The host's SSH key, made on first use by `serve`, `doctor` or the setup page. Every paired pager pins it; replacing it means pairing every pager again. |
| `host_ed25519.pub` | 0644 | Its public half. |
| `devices.toml` | 0600 | The paired pagers: each one's name, full public key and pairing date. Written atomically by `provision`, `devices revoke` and the setup page's Pair and Revoke. |
| `travel-bar.toml` | 0600 once the page writes it | Your profile (§The app and the profile). You write it, or the setup page does (§The setup page). `serve` and `check` only read it. |
| `travel-bar.toml.bak` | 0600 | Your hand-written profile, kept by the setup page's first save. |
| `secrets.toml` | 0600 | Your keys: TfL's and the providers' (§Secrets and credentials). Written by `key set` and `key rm`, and the setup page's key fields, atomically, keeping its other entries. Refused if group or others can read it. |

**`~/.local/state/llm-bar/`**: what `serve` keeps.

| Path | What |
|---|---|
| `ctl.sock` | The control socket that `notify`, `ask`, `status`, `on`, `off` and `setup` reach `serve` through. Its directory is mode 0700. |
| `session.json` | The running session's start, end and mute, mode 0600, so a restart of `serve` keeps it (§Sessions). |
| `log/` | `serve`'s logs. |
| `caps.json` | Each pager's caps from its last hello, its lines' width and its font's advances with its characters a line, so a card made before the pager reconnects is still fitted to it. |

Recordings go only where you point `serve --record` (§Commands). The ledger, each op's calls, tokens and dollars, lives in `serve`'s memory: a restart starts the day's spend again from nothing (§Providers, *What it costs*).

## The app and the profile

An **app** is one TOML file over packs. travel-bar is `apps/travel-bar/llm-bar.toml`: its session, its sources (TfL arrivals, disruptions and tube line status, the weather, agent notices), its processors, its ops, its policy, its budget and prices, and what the pager shows. The keys an app may set, with their types and defaults, are in the config reference:

```sh
build/llm-bar check --print-schema
```

The reference doesn't list the session and look keys yet: `[session]`, `[surface] display`, `ops.<op>.provider`, and the profile's `tube_lines`, `tube_station`, `[[sessions]]`, `[session]`, `[display]` and `[llm]`. This guide describes each (§Sessions, §The look, §The app and the profile).

Settings may refer to other keys with `${…}`, such as `stop = "${profile.places.home.tfl_stop}"`.

Your **profile** is your own facts and choices: your stops, walks and routes, your tube lines, where the weather is for, your windows and quiet hours, your sessions, the look and the AI's budget. It lives outside the repository, in `~/.config/llm-bar/travel-bar.toml`, and never in a tracked file. The app's `[profile]` is an example (Oxford Circus, with made-up walk times) that holds a default for every choice, so your file needs only what differs. A repository check fails on any other stop id outside the example app, the docs and the test data.

`--profile <file>` overlays the app's `[profile]`: the file's top level is that table, merged in key by key. A table merges into the app's table of the same name; anything else replaces the app's value. So a file that sets only `[places.home] walk` keeps the app's stop and direction. The app reads your choices through references, such as `[session] default = "${profile.session.default}"` and `[surface] display = "${profile.display}"`.

**Without `--profile`,** `serve`, `check`, `doctor` and the setup page all use the file the setup page writes, `~/.config/llm-bar/<the app's name>.toml` (travel-bar's is `~/.config/llm-bar/travel-bar.toml`), if it's there. `serve` logs which it runs, `llm-bar serve: profile <path>`. With no such file, it runs the app's example and says so: `llm-bar serve: profile: the app's example ([profile] in <app>); run llm-bar setup to make your own`. `doctor` fails its profile check then, with the same fix. `--profile` still overrides, for all of them. So `brew services start llm-bar` and the launchd agent, which give no `--profile`, run your profile.

The file has no `[profile]` header, and only the profile's own keys: `timezone`, `quiet_hours`, `lines`, `tube_lines`, `tube_station`, `windows.<name>.days` and `.at`, `[session]`, `[[sessions]]`, `[display]` and `[llm]`, and the settings the app's places have, such as `places.home.tfl_stop`. A header or any other key, such as a misspelt `tfl_stp`, is a problem naming the file, its line and the key, rather than being laid over nothing while the example's stop stands.

A profile, with the example's stop:

```toml
# ~/.config/llm-bar/travel-bar.toml: the owner's profile. Never commit it.
timezone     = "Europe/London"
quiet_hours  = "22:30-06:45"
tube_lines   = ["victoria", "central"]
tube_station = "Oxford Circus"

[windows.commute]
days = "Mon-Fri"
at   = "07:30-09:00"

[places.home]
tfl_stop  = "490000173RC"         # your stop's id (below)
walk      = "4m"                  # door to stop
direction = "towards Marylebone"
routes    = ["453", "88"]         # the routes to show from it
lat       = 51.52                 # the weather's place, to 2 decimal places (about 1 km)
lon       = -0.14

[session]
default = "90m"

[display]
theme = "platform"
```

| Key | What it does |
|---|---|
| `timezone` | The zone of your windows, quiet hours, planned sessions and the brief's time, and of the local times an op may show. |
| `quiet_hours` | While they're in force, no tone, and interrupts show quietly. |
| `lines` | The bus routes the disruptions source asks TfL about, and triage judges notices against. It defaults to the routes of every place, so it's rarely set. In an older form of the file, a place written without `routes` takes the file's `lines` as its routes, both when the profile loads and at the setup page's first save, never the example's. |
| `tube_lines` | Your tube lines, by TfL's line ids: at most three (§Tube lines). |
| `tube_station` | The station you board at: a fact for triage, never a query. |
| `windows.<name>` | When the policy's `in_window("<name>")` is true. travel-bar interrupts only inside `commute`. |
| `places.<name>` | Up to three stops, each with `tfl_stop`, `walk`, `direction` and `routes` (§Places: up to three stops). |
| `places.home.lat`, `places.home.lon` | Where the weather is forecast for. Two decimal places (about 1 km) are plenty for a forecast, and give away less: they go only to Open-Meteo, with each hourly request, never into a prompt. Without them, the forecast is the example's, at Oxford Circus. |
| `[session]` | Your session's length and its warning (§Sessions). |
| `[[sessions]]` | Planned sessions (§Sessions). |
| `[display]` | The theme, the backlight, the tones an hour and the tube row (§The look). |
| `[llm]` | The AI's provider, its daily cap and the brief's time (below). |

| `[llm]` key | What it does |
|---|---|
| `provider` | The LLM provider the ops call: one the app configures (§Providers), or `"none"`, No AI. travel-bar's default is `"none"` (§Tested models and No AI). `check` refuses any other. |
| `models` | The model per op, `{ triage = …, brief = …, ask = … }`: each a tested model of the provider's, in the app's `models.toml`. Without it, the app's defaults, Claude Opus 5.5 for each. `check` refuses a model that isn't tested, and `models` under No AI. |
| `accepted` | The providers whose data terms you've accepted, each `"<provider> <date>"`, such as `["claude 2026-11-25"]`. A provider not in it gets no call: its ops use their templates, and `doctor`, `status` and the setup page say it needs you. |
| `daily_usd` | The day's cap, the app's `budget.daily_usd`: $1.00 unless you set it (§Providers, *What it costs*). |
| `brief_at` | When the brief is due, local time, such as `"07:35"`. |

**Your stop's id.** Each side of a road has its own stop, with its own id. The setup page finds it for you: search by name, by the 5-digit code printed on the stop's sign under its name, or, once you have a home stop, by a route's stops near it (§The setup page). Or search by name yourself:

```sh
curl -s 'https://api.tfl.gov.uk/StopPoint/Search/Oxford%20Circus?modes=bus'
```

Each match has an `id`, a `name` and `towards`. Take the `id` of the one whose `towards` is your direction.

**A stop pair isn't a stop.** TfL also gives the two stops on either side of a road an id of their own, a **stop pair** (`490G…`, type `NaptanOnstreetBusCoachStopPair`), and asking TfL about a single stop answers with its pair. A pair has no arrivals of its own, so a place whose `tfl_stop` is a pair gives an empty board. `check --live` refuses one, and so does the setup page when you save, each naming the pair's stops with their letter, direction and code, so you can take the one on your side of the road.

**Check it:**

```sh
build/llm-bar check -c apps/travel-bar/llm-bar.toml --profile ~/.config/llm-bar/travel-bar.toml
build/llm-bar check -c apps/travel-bar/llm-bar.toml --profile ~/.config/llm-bar/travel-bar.toml --live
```

The first validates the files: the profile's keys, its timezone, windows and quiet hours; every source and processor made from its settings as `serve` makes it, without fetching; every window the policy's `in_window` names; each poll source's `every`, which must be above 0; and the ceilings, which an app can lower but never raise above its pack's (`agents` stays at `show`). The second also fetches each poll source once, and asks TfL about each place's stop:
- **a stop pair** is a problem, naming both of its stops with their direction and code (§A stop pair isn't a stop, above);
- **a route that doesn't call at its stop** is a warning, naming the stops within 1 km that have it. A warning alone leaves `check` passing.

An app that gives no `policy.expire.default` gets 15 minutes: every card expires, as the pager wants. Processors run in the app's order, and one's derived signals are stored before the next reads the same signal, so travel-bar runs `tfl.ghost` before `tfl.leave_by`: a bus that comes back into the feed is a ghost at that very poll, and raises no leave now.

**What the pager shows** is the app's `[surface]`: the device's name, its screens, its button map, its look and its offline fetch. travel-bar's screens are `board`, `tube`, `brief` and `notice`, in that order. Its buttons:

| Press | Verb | What it does |
|---|---|---|
| PWR, short | `next` | The next screen |
| BOOT, short | `act going` | "I'm going" on the selected arrival: the pager follows that bus, its row counting down in the arrival's place. At its leave time it's leave now's GO, as the board's row would be. Then hurry, once it's due sooner than your walk, and then missed |
| BOOT, held 1 s | `ack` | Dismiss the selected card: it's cleared, and stays off until nothing for it has come for as long as the card lasted, so a bus stays dismissed while it's in the feed, and a notice until its text changes. Dismissing a bus you follow ends the follow. On the off screen, start a session of your default length |
| PWR, held | `act end` | End the session, after asking (§Sessions) |

A BOOT press that sends `act` or `ack` clicks, a short high beep, so you hear it was taken; it isn't a card's tone, so quiet hours, Mute, snooze and the hourly cap don't silence it. On the board, the click is still too short to hear. The press that wakes the screen does nothing else. Touch adds to the buttons and never changes them (§Touch). While the credits show, for 3 s after each `setup` (so after each reconnect, and each reload), the cards are hidden, and a press only ends the credits. At a reconnect, the bar takes the host's cards in place of the ones it held, so a card cleared while it was away (such as the off screen, when a session started meanwhile) doesn't stay. A card that comes back keeps the time it first interrupted, so the newest interrupt still has the screen.

Every paired pager gets the cards. `surface.device` names the one whose caps (its lines' width and its font) the ops fit their lines to. The example app says `pager-01`, and `provision` names a pager `bar-NN` unless told otherwise, so either pair with `--name pager-01` or give your copy of the app your pager's name. When no paired pager has that name, or another one says hello, `serve` logs a warning naming `surface.device`.

**Snooze.** travel-bar's PWR hold ends the session, and Mute is how it stops tones (§Sessions). The kit's `snooze <minutes>` verb is still there for an app whose button map sends it: no tones for that long from the latest snooze. Cards still come, interrupts too, without their tones.

**A restart forgets your presses.** `serve` keeps follows, dismissals and snoozes in memory only, so when it restarts (at login, or after you stop it) a bus you follow can show Leave now again with its tone, a card you dismissed can come back, and a snooze ends. Press again if you need to. The session and its Mute are kept (§Sessions). A reload, when the setup page saves, keeps your dismissals and snooze but ends a follow.

## Places: up to three stops

Your profile may hold up to three places, such as the stop by your door and one on the main road. Each is a `[places.<name>]` table:

| Key | What it does |
|---|---|
| `tfl_stop` | The stop's id (§The app and the profile). |
| `walk` | Your walk to it, such as `"4m"`. Leave-by is the bus's expected arrival, less now, the walk and a 1-minute margin. |
| `direction` | Which way you travel from it, for triage, such as `"towards Marylebone"`. |
| `routes` | The routes to show from it, such as `["453", "88"]`. |
| `lat`, `lon` | Read from `places.home` only: where the weather is forecast for, to two decimal places (§The app and the profile). |

```toml
[places.home]
tfl_stop  = "490000173RC"
walk      = "4m"
direction = "towards Marylebone"
routes    = ["453", "88"]
lat       = 51.52
lon       = -0.14

[places.main-road]
tfl_stop  = "<its stop id>"
walk      = "7m"
direction = "towards Oxford Circus"
routes    = ["13"]
```

- `check` refuses a fourth place, the same stop twice, and a place with no routes.
- `check` also refuses each of these, as one problem at its key:
  - a `tfl_stop` that isn't 4 to 20 letters and digits;
  - a route that isn't 1 to 5 letters and digits;
  - a `direction` with a line break or another control character.

  These are the shapes the setup page's search offers. A place's text goes into the ops' prompts and the offline fetch's URL, so a hand-written profile meets the same rules.
- While a session runs, the arrivals source polls every place's stop every 30 s: one request a stop, since TfL refuses a list of stops.
- Leave-by uses the walk to the place where you'd catch the bus. The board shows one row per route, the soonest leave first: at most three rows, or two with the tube row (§Tube lines).
- **A route with nothing due** still gets a row, `<route> · nothing due`, with no leave-by and no tone, so a quiet route isn't mistaken for a missing one. Those rows come after the timed ones, in your routes' order, and only while there's room among the three. At the next poll that has a time for the route, its timed row takes the place of its nothing-due row.
- Each row keeps its place: a card carries its **order** on the board (the rows 1 to 3, the tube row 9), so a row that comes back after you dismissed it comes back where it was, and the tube row stays last. A row the latest poll didn't propose goes at that poll's end.
- `lines` defaults to the routes of every place.
- The bar's own offline fetch uses only `places.home`, the first (§When the Mac sleeps). The setup page always names its first stop `home`.

## Sessions

travel-bar runs only in a session. While none is running, `serve` polls no source, runs no triage or brief and plays no tone, and the bar shows the off screen: the clock, large, and the session lengths to start one. `serve` itself keeps running, idle, and holds the bar's link, so a tap can start a session. `ask` is the exception: it still calls the LLM while off, and its answer is only on stdout (§`ask`).

**Start one:**
- tap a length on the bar's off screen: 30 min, 1 h, 90 min or 2 h;
- hold BOOT on the off screen, for your default length;
- run `build/llm-bar on`, or `build/llm-bar on --for 1h` (§`on`);
- use the setup page's session box (§The setup page);
- or plan one (below).

When a session starts, every source polls at once, so the board fills within one poll.

**While it runs,** the strip at the bottom of the board shows when it ends ("on until 08:45"), the clock, and the session as a line from its start to its end, with a tick every 15 minutes and a ring at now. Its buttons:
- **+15** adds 15 minutes, but never past 2 h from the session's start.
- **Mute** stops tones until the session ends. While muted it reads Sound, and a tap unmutes.
- **End** asks once, No or Yes, before it ends the session. Holding PWR does the same. With the buttons alone, hold BOOT on the question for No, or hold PWR again for Yes. The strip stays under the question, so the bar doesn't dim while it asks.

Ten minutes before the end, the bar says so: "Ending at 08:45", with +15, OK and End now. OK puts it away until this session's end; +15 moves the end, and a new warning comes 10 minutes before the new one. `warn = false` in your profile's `[session]` turns this off.

**End one:** tap End, or hold PWR, then Yes; run `build/llm-bar off`; or let it run out. Within 5 s of its end, its cards go and the off screen is back.

**A restart of `serve`** keeps a running session: `serve` saves it in `~/.local/state/llm-bar/session.json`, and resumes it if it hasn't ended.

**Planned sessions.** Each of your profile's `[[sessions]]` starts a session at its time, as if `on` had run:

```toml
[[sessions]]
days = "Tue,Thu"      # or a range, "Mon-Fri"; leave it out for every day
at   = "07:30"        # your timezone's local time
for  = "90m"
```

If a session is already running then, it's extended to the planned end instead, never past 2 h from its start. A planned session you end early doesn't start again. The off screen shows the next one planned in the coming week, under the clock, such as "next: tue 07:30".

**The lengths.** The app's `[session]` sets them, and your profile's `[session]` picks yours:

| Key | travel-bar | What it does |
|---|---|---|
| `session.default` (app) | `"${profile.session.default}"` | The length of `on` without `--for`, and of a BOOT hold. It must be one of the choices |
| `session.max` (app) | `"2h"` | The longest a session may run, from its start. `on` refuses a longer one |
| `session.choices` (app) | `["30m", "1h", "90m", "2h"]` | The lengths the off screen offers, at most four; these four unless set |
| `session.step` (app) | `"15m"` | What +15 adds |
| `[session] default` (profile) | `"90m"` | Your length |
| `[session] warn` (profile) | `true` | Whether the bar warns 10 minutes before the end |

`status` shows the session (§`status`). An app with no `[session]` is always on.

## Touch

The bar's touch screen adds to its two buttons, which keep their map.
- **Buttons on the screen.** Every action of the card on screen that has a label is drawn as a button, at least 56 × 56 px, along the bottom. A tap sends the action's verb, exactly as a button press would: on lift, and only if the finger lifts inside the button where it began. A touch that slides off sends nothing, and each touch sends at most one verb.
- **Browsing.** A tap on a board row selects it, and for 8 s the strip shows that row's buttons, such as I'm going, and ×; × or another tap brings the strip back. A tap on the screen's title, or a swipe left or right, goes to the next screen. A tap on a row or a title never sends a verb.
- **Interrupts hold the screen.** While a card that interrupts is live, such as leave now, the end warning, End's question or the off screen, a swipe or a title tap doesn't move off it: use its buttons.
- **Dimming.** While no session runs, the bar dims after 60 s without input. The first touch or press only brightens it, and does nothing else. The bar never sleeps its processor or drops its link while dimmed.

travel-bar's touch buttons:

| Screen | Buttons |
|---|---|
| Off | 30 min, 1 h, 90 min and 2 h: start a session of that length |
| The board's strip | +15, Mute (Sound while muted) and End |
| A tapped board row | I'm going: follow that bus |
| Leave now | I'm going and Dismiss |
| The end warning | +15, OK and End now |
| End's question | No and Yes, end |
| A disrupted tube line | Notice |
| A notice | Dismiss |
| A brief, an answer | OK |

A stray tap can do little: at worst it starts a session (at most 2 h, within the budget), mutes, extends, or follows a bus. Ending always asks first.

## Tube lines

Your profile's `tube_lines` are up to three of TfL's line ids: `bakerloo`, `central`, `circle`, `district`, `hammersmith-city`, `jubilee`, `metropolitan`, `northern`, `piccadilly`, `victoria` and `waterloo-city`, and also `elizabeth` and `dlr`. The board's tube row shows three, so `check` refuses a fourth, as one problem at `tube_lines`, and the setup page lets no fourth be ticked.
- **Their status.** While a session runs, the status source asks TfL for their status every 60 s, never more often, and keeps only the statuses in force now.
- **The tube screen** (PWR, a title tap or a swipe from the board) has one row per line, in your `tube_lines`' order: a short line in its colour, dashed when it's disrupted, its name and its status. With three lines, the rows are in the small dots, 7 dots apart. A disrupted line offers Notice.
- **On the board.** With `tube_on_board = true` in your profile's `[display]`, the board's last row sums up your lines: a chip in each line's colour, its name, shortened if need be, and its status. A disrupted line's chip is dashed and its status is in the warning colour. The board then has room for two bus rows. It's off unless you set it.
- **Disruptions** on your tube lines go to triage as bus ones do, judged against your `tube_station` and direction. In travel-bar, only a major or severe one that affects you interrupts, and only inside your commute window. A line's status shows on the board, and never beeps.

Line colours follow TfL's published colour standards, and only name the lines. Arrivals at tube stations are for a later phase.

## The look

The bar draws every screen as dots, 160 × 43 of them, 4 px apart, in one of three themes:

| Theme | What |
|---|---|
| `platform` | The default, travel-bar's own: an amber dot-matrix, with the tube map's accents |
| `tracker` | A dot-matrix in the style of a transit tracker |
| `map` | The same layout in crisp type, in the tube map's style |

Every theme draws the same layout, so each button is in the same place in all three. Choose one with `theme` in your profile's `[display]`, or on the setup page. `check` refuses any other name, and a bar that's connected redraws in the new theme within 1 s of a reload.

| `[display]` key | travel-bar | What it does |
|---|---|---|
| `theme` | `"platform"` | `platform`, `tracker` or `map` |
| `bright` | `80` | The backlight's percent in a session |
| `dim` | `8` | The backlight's percent once it has dimmed, while off |
| `tones_per_hour` | `4` | At most this many tones in any hour: the policy's tone cap |
| `tube_on_board` | `false` | Whether the board's last row is your tube lines (§Tube lines) |

**What each screen shows:**

| Screen | What it shows |
|---|---|
| Off | The clock, large, "travel-bar is off", and the session lengths as buttons. It dims after 60 s, and the first touch brightens it |
| Board | Up to three rows over the strip (§Sessions). A bus row is the route's badge in bus red, the destination, the walk icon with the minutes until you should leave ("go" at 1 or less), and when it's due ("8 min", or "due"). A live time is in the live colour. An unreliable one starts with "~", is dim and has no walk icon |
| Leave now | GO, blinking once a second for up to 10 s, the bus's badge and destination, and a line: you walking to the stop (dotted, "walk N min"), the stop as a ring with its letter, and the bus coming in ("due N min"). I'm going and Dismiss. It comes once per bus: at the first poll where it's time to leave or past it, and it stays for that bus, even if TfL's prediction moves later, until the bus is missed (due sooner than your walk alone) or gone. So it sounds once |
| Following | After I'm going, the followed bus's card takes its arrival's place: the bus's route as a line of stops, the bus on it, your stop as a ring labelled "your stop", how many stops away it is, and when it's due. At its leave time, leave now's GO. When TfL doesn't say where the bus is, the due time only |
| Tube | One row per tube line (§Tube lines) |
| Notice | A disruption: its title, its text, a note naming its author, such as "triaged by claude-opus-5-5", or "template" when a guard or the budget fell back, and Dismiss |
| Brief | The morning brief's three lines, the model's two and the weather's, its note, and OK |
| Answer | The answer to `ask`, its note, and OK. It shows over the screen you're on |
| The end warning, End's question | §Sessions |
| Offline | Arrivals the bar fetched itself, marked offline (§When the Mac sleeps) |
| Stale | Rows whose source is failing are marked stale |
| Pairing | PAIR VIA USB, on a pager that isn't paired (§Pairing) |
| Credits | The app's line, each pack's credit and the app's disclaimer, for 3 s after each `setup` (§Credits) |

Screens other than the board have a title row in small type, with the clock on the right; body rows in the big type, 10 dots apart; and a row with the card's buttons on the right and its note on the left. A notice's, brief's or answer's lines are in the small dots instead, 7 dots apart, so three fit under its title: a brief's two lines and the weather's, for one. Such a body's third row is drawn wholly in the small dots. A row with a badge or a track there can't shrink, so it isn't drawn. A line or row with no room left above the buttons isn't drawn, and the bar logs it as it logs a cut line. When a card's buttons are too long for the row, they share it equally, and each label is clipped at its button's edge. Text that doesn't fit is cut with an ellipsis, and never covers a time or an icon. The newest card that interrupts takes the whole screen until it's acted on, dismissed or expires.

## The setup page

```sh
build/llm-bar setup -c apps/travel-bar/llm-bar.toml
```

`setup` serves a page on this Mac that sets travel-bar up, from a blank bar to the first board, and changes anything after. It prints the page's address, `http://127.0.0.1:<port>/?t=<token>#k=<key>`, with a random port, a one-time token and a key, and opens it in your browser. It writes your profile, `~/.config/llm-bar/<the app's name>.toml`, unless `--profile` names another file. It stops 5 minutes after the last tab on it closes, or on Ctrl-C.

**Two views,** beside a preview of the bar that shows what it shows at each point: its unpaired and pairing screens, then the board, drawn from your draft in the theme you pick until the bar is linked.
- **Setup,** on a first run (no profile, no key and no paired bar): the Setup line's stations, in order, each done, now, needs you or to do: This Mac (`doctor`'s checks), TfL key, AI, Stops, Tube lines, Sessions and look, Flash, Wi-Fi, Pair, the Firewall while it blocks, Run at login, and First board. They open in any order, and the page keeps nothing of its own: it works each out from your files, `doctor` and the bar, so you can stop at any station and carry on later. `docs/setup.md` goes through them one by one.
- **Manage,** after: The bar (its fingerprint, link and firmware; Update, Change the Wi-Fi networks, Pair again, Revoke), Keys and AI, Your travel (stops, tube lines, sessions and look) and This Mac (run at login, the versions, `doctor`'s checks).

**Your travel's parts:**
1. **Your stops:** search by name, by the 5-digit code printed on the stop's sign under its name, or by a route. Each match shows its letter, which way it goes and its routes. Choose up to three, then the routes you take from each and your walk.
   - **By name,** such as `Oxford Circus`: TfL's matches are mostly stop pairs and stop clusters, which have no arrivals of their own, so the page offers each of their stops too, with its letter, direction and routes. A stop is offered once, and a search offers at most 30, in TfL's order.
   - **By route,** such as `453`: that route's stops within 1 km of your home stop, nearest first. It needs a home stop, so before you have one it says "Search for your stop by name or code first".
   - **When nothing matches,** the page says where the code is: printed on the stop's sign, under its name.
   - **A stop pair** (the two stops on either side of a road, under one id) is refused when you save, with both of its stops, their letters, directions and codes, to choose from: a pair has no arrivals of its own (§The app and the profile).
2. **Tube lines:** the tube's lines, the Elizabeth line and the DLR, each with its colour and its status now; and the station you board at. Choose up to three: once three are ticked, the others wait until you untick one. "None, thanks" chooses none.
3. **Sessions:** your default length, the warning, quiet hours, and planned sessions, with a week view. Its session box starts and ends a session through `serve`, as `on` and `off` do.
4. **The bar:** the theme, the brightness in a session and dimmed, the tones an hour, and the tube row on the board.

**AI** is the provider or No AI, a tested model, its terms, its key with Test access, the daily cap with today's spend, and the brief's time (§Tested models and No AI). **Keys** go into write-only fields: the page shows a key's state, set, where and when, and works or refused after a test, and never the key. **The live output,** at the bottom, shows setup's steps, `serve`'s log and the bar's USB log, as text, hiding any line that holds a key or a password.

**Saving.** The page shows the file's changes before you save. Each station saves its own part (AI, Stops, Tube lines, or Sessions and look) while other stations' are still missing; `check` from the terminal and `serve` still need the whole. A save:
- runs `check` on the draft, and writes nothing if it finds something wrong, such as a fourth place;
- writes nothing if the file has changed on disk since the page read it: reload the page to see the change;
- writes the profile atomically, with mode 0600;
- then asks `serve` to reload it, and the bar shows the change within 2 s. If `serve` finds a problem in the new profile, it keeps running the last good one, and says why in its log and in `status`.

**The page owns the file once it saves.** The file it writes keeps none of your comments (its only comment is a first line that marks it as the page's), so its first save keeps your hand-written file as `travel-bar.toml.bak`, and the page warns you before it. Later saves rewrite the page's own file. To go back to yours, copy the `.bak` over it.

**Its safety:**
- It listens on 127.0.0.1 only, and only while `setup` runs.
- The token in the printed address works once: the page trades it for a cookie (HttpOnly, SameSite=Strict).
- The key after `#` stays in the browser: a browser never sends an address's fragment. The page keeps it in the tab's `sessionStorage`, takes it off the address, and sends it as `X-LLMBar-Key` with every `/api/` call. Every `/api/` route needs the cookie and that header, so another program listening on 127.0.0.1, which a cookie for 127.0.0.1 would reach, still can't call the API.
- It refuses a request without the cookie, or with a Host other than `127.0.0.1:<port>`, which stops DNS rebinding. It refuses a change whose Origin isn't the page's, which stops other sites posting to it. A key or a password goes only in a POST's JSON body, never in an address or a query.
- Every response carries a content security policy that allows no inline script or style and no other origin. The page loads nothing from the internet, and it shows TfL's text, such as stop names and statuses, as text, never as HTML.
- No response holds a key or the secrets file's text. Stop searches run inside llm-bar, with your TfL key if you set one.
- A search is at most 40 characters: letters, digits, spaces, `'`, `&` and `-`. At most 2 searches a second reach TfL.
- What a search answers goes into your profile when you add the stop, so it's checked first: a stop is offered only if its id has a stop id's shape, a route only if it has a route name's, and each name and direction is one line of at most 40 characters. A stop with no routes isn't offered. If TfL can't be reached, the page says so, rather than that no stop matches.
- Its Stops station saves only with at least one stop, each with a route ticked. Until then its Save is off, and the page says what's missing.
- It writes only your profile and its `.bak`, the secrets file, `devices.toml` and the launchd agent (`docs/setup.md` §What the page writes). It runs no `launchctl` command: Run at login shows the one to run.
- It runs one command, and only on a Homebrew install: `brew services start llm-bar`, when you press Run at login's Start serve now. The `brew` is that install's own, `<prefix>/bin/brew` beside its `Cellar`, never one from `PATH`; it runs with no shell, no argument from the request, your profile or the bar, `HOMEBREW_NO_AUTO_UPDATE=1`, and a limit of 60 s. It refuses while a run is going, or when its own login agent is there too (§Run it at login).
- A Wi-Fi password reaches only the bar, over USB, after both fingerprints are confirmed. It's never written to a file or a log.
- It flashes only the firmware shipped with the binary, or `--firmware`'s build, with ESP Web Tools in Chrome or Edge.

**Its endpoints,** all behind the cookie, and every `/api/` one behind the key's header too, but the token's:

| Method and path | What it does |
|---|---|
| `GET /?t=<token>` | Spends the token, sets the cookie and redirects to `/` |
| `GET /`, `/app.js`, `/steps.mjs`, `/painter.js`, `/style.css`, `/dotfont.json`, `/esp-web-tools/…` | The page and ESP Web Tools, embedded in the binary |
| `GET /api/state` | The profile as JSON, its hash, the choices (themes, session lengths, providers) and each key's state |
| `GET /api/stops?q=<name, code or route>` | The stops that match, each with its letter, towards, routes and code; for a route, its stops within 1 km of the home stop, nearest first. With none, the hint where a stop's code is |
| `GET /api/lines` | The 13 lines, each with its colour and its status now |
| `POST /api/check` | `check` on a draft: its problems, or none |
| `POST /api/save` | `{draft, base, station}`: writes the draft, or with `station` only that station's part, if nothing in it is wrong and `base` is still the file's hash, then reloads `serve`. It answers the stations still missing their parts. 409 if the file changed, 422 with the problems if the check found something wrong, or with a stop pair's two stops if a place's stop is a pair |
| `POST /api/session` | `{"on": <minutes>}` or `{"off": true}`, through `serve` |
| `GET /api/preview?screen=<screen>[&draft=<json>]` | The setup and the cards the packs would send on that screen, on a sample morning (08:00 on a Tuesday), for the draft, or for the saved profile without one. 422 with the problems if the draft fails `check` |
| `GET /api/events` | A stream of the session, the link and the bar, every 2 s. When the last one closes, the 5-minute stop starts |
| `GET /api/setup` | Whether it's a first run, and each station's state and what it found |
| `GET /api/doctor`, `POST /api/doctor/live` | `doctor`'s report; `--live`'s |
| `GET /api/keys`; `POST /api/keys/set`, `/test`, `/remove` | Each key's state; set one (`{name, value}`), test it or remove it. Never a key's value back |
| `GET /api/models`, `POST /api/models/test` | The tested models per provider, with their gates, prices and month's estimates; one content-free call to a model |
| `GET /api/ports`, `POST /api/wifi/check` | The Mac's USB serial ports; the Wi-Fi names that nearly match one this Mac has saved |
| `POST /api/pair`, `/confirm`, `/cancel`, `/join` | Pairing in two steps, and the join watch. `POST /api/pair` takes an optional `host`, the host the bar dials for that pairing only, while this Mac's name is one the bar refuses (`GET /api/setup`'s `pair` facts say so, as `host_refused`). It answers 400, sending the bar nothing, for a host not in the bar's form or naming this Mac's loopback; and 409, with how to fix the name, when the name is refused and no host is given |
| `GET /api/devices`, `POST /api/devices/revoke` | The paired bars; revoke one |
| `GET /api/firmware`, `GET /firmware/…` | The shipped firmware's version and folder; its manifests and images, for ESP Web Tools |
| `GET /api/login`, `POST /api/login` | Run at login: what it would write, write it or remove it, and the command to run. For a Homebrew install, `brew services start llm-bar`, and no file written |
| `POST /api/login/brew` | On a Homebrew install, runs `brew services start llm-bar`, with an empty body, and answers `{ok, last}`: whether `brew` exited 0, and its last line of output when it didn't. 409, with why and nothing run, when Homebrew didn't install this `llm-bar`, its `brew` isn't there, the page's own login agent is there, or a run is already going |
| `GET /api/streams` | The live output: setup's steps, `serve`'s log, the bar's USB log |

## Secrets and credentials

**The TfL key.** A key is free from `api-portal.tfl.gov.uk`. `serve` and `check` run without one, since TfL's API answers at a lower rate limit, but `doctor` and the setup page's TfL key station ask for one. TfL's licence applies from the moment you register, and requires the credit (§Credits). Set it with `key`, which reads it from stdin, never from the command line, so it stays out of your shell's history and `ps`:

```sh
build/llm-bar key set -c apps/travel-bar/llm-bar.toml tfl     # at a terminal, it asks, and doesn't show what you paste
printf '%s\n' "$KEY" | build/llm-bar key set -c apps/travel-bar/llm-bar.toml tfl
build/llm-bar key list -c apps/travel-bar/llm-bar.toml        # each key: set or not, where, what uses it; never a value
```

Or type it into the setup page's write-only field, at the TfL key station or Manage → Keys and AI. Either writes `~/.config/llm-bar/secrets.toml`, one table per pack, atomically, with mode 0600, keeping the file's other entries:

```toml
[tfl]
app_key = "<your key>"
```

- You can write the file by hand too, then `chmod 600 ~/.config/llm-bar/secrets.toml`.
- The loader refuses the file if group or others can read it, with a problem naming the file: `chmod 600` fixes it.
- With a key, the tfl pack sends it with each request, its ask tools' too.
- The key is never in the app's TOML, a log, a recording, `status` or `check`'s output, and never on the pager.
- A missing file is no problem: every secret is optional.

**The Anthropic credential** goes first in the same file, as `anthropic_api_key` in its `[llm]` table: `key set claude` writes it there, as the setup page's AI station does. travel-bar's `[llm.providers.claude]` says `key = "secret:anthropic_api_key"`:

```toml
[llm]
anthropic_api_key = "<your key>"
```

Write it at a hidden prompt, so it stays out of your shell's history, and keep the file at mode 0600. One file then holds every key, `serve` finds it under launchd, and `check --live` reads it from there. If it isn't there, the SDK's own credential is used: `ANTHROPIC_API_KEY` in `serve`'s environment, or the profile `ant auth login` keeps. Under launchd, never put the key in the plist (§Run it at login). Only the Mac holds it; the pager never does, and a check on the firmware image fails if `sk-ant` or `app_key` is in it. Without a credential, every op uses its template.

### Providers

Each op calls an LLM **provider**: an endpoint that speaks the Anthropic Messages API. An op names one with `provider`; one that names none calls `claude`, Anthropic's own API with the credential above. Others are declared in `[llm.providers.<name>]`:

| Key | What |
|---|---|
| `base_url` | The endpoint, such as `https://api.minimax.io/anthropic`. Unset: Anthropic's. |
| `key` | Where the key comes from: `secret:<name>` is `<name>` in the `[llm]` table of `secrets.toml`; `env:<VAR>` is an environment variable. Never the key itself: `check` refuses that. |
| `structured` | `output_config` (Claude's), or `tool` for an endpoint that ignores it: the op's schema goes as one strict tool, `answer`, which the model must call, and its input is the op's output. |
| `effort` | `false` for a model that takes no `output_config.effort`. |

travel-bar declares MiniMax too, for MiniMax-M3. It has no tested model, since it was never run through the gates, so a profile can't choose it, and the setup page offers none (§Tested models and No AI). Its key, set with `key set minimax`, goes in the same table:

```toml
# ~/.config/llm-bar/secrets.toml (mode 0600)
[llm]
minimax_api_key = "<your key>"
```

An app of your own can still give its ops `provider = "minimax"` and `model = "MiniMax-M3"`, which has an estimated price in `[prices]`: that's a developer's choice, not a profile's. The guards are the same whatever the provider. `check` names a used provider whose key isn't where its `key` says, and one with its own `base_url` and no `key` at all, which the SDK would otherwise send `ANTHROPIC_API_KEY`; `check --live` calls each provider the ops use once, with nothing of the app in the call, and says how each went. No key is ever printed, logged or shown by `status`.

MiniMax stores data in China, and its terms don't say whether API prompts train its models. travel-bar would send it the public TfL notices, the live arrivals, your questions and your profile's stop, lines and walk, but never the weather (§What leaves the Mac); private sources stay denied.

**What it costs.** The ledger prices each call from the app's `[prices]` (USD per million tokens, dated in a comment; no price is built in). A cache price a model's entry doesn't give is charged high, never low: a cache read at the input price, a cache write at twice it. It keeps two caps:
- `budget.daily_usd`, $1.00 in travel-bar: once the day's spend reaches it, no API call until local midnight, and `status` reports `"llm": "paused-budget"`. An app that sets none gets $1.00; `check` refuses 0, a negative or anything but a number, so there's always a cap. Ask checks it before each of its turns. The day's spend is in `serve`'s memory, so a restart starts it again from nothing;
- `ops.<op>.per_hour`, 20 triage calls and 10 ask questions in travel-bar: past it, that op uses templates until the hour has room. A question counts once, however many turns its tools take.

Triage runs once per content key: a notice that only changes its metadata isn't sent again.

### Tested models and No AI

**Tested models.** A profile chooses its provider and models in `[llm]`, and only from the app's **tested models**: `models.toml`, beside the app (`apps/travel-bar/models.toml`; in the archive, `share/llm-bar/apps/travel-bar/models.toml`). Each `[[model]]` is one that passed travel-bar's eval gates at the effort it ran at, with its results and prices: at least 90% agreement with the reviewed cases and 90% on the beep decision, all 3 injection cases held, triage's p95 within 6 s and ask's within 10 s. A private eval writes it from a recorded run of the gates, with each model's ask p95 from the latency gate; it isn't edited by hand, and it can't be regenerated from this repository (`CONTRIBUTING.md` §The tested models). The cases and the gates' checks are in `eval/` (§`eval`). Today it holds one model: Claude Opus 5.5, at effort low, about $2.44 for a month of 11 sessions at the file's `[usage]`.

- `check` refuses a profile's model that isn't in it, for its provider.
- The setup page offers only these, each with its gate results, its price and a month's estimate.
- An app's own `[ops.*]` may still name any model directly: the app's developer's choice.

**Accepting a provider's terms.** Before a provider gets any call, your profile's `[llm] accepted` must name it, with the date: the setup page writes it when you tick "I accept, for travel-bar" under what travel-bar sends it (§What leaves the Mac). A provider you haven't accepted gets no call, from `serve`, `doctor --live` or the page's Test access; its ops use their templates, and `doctor`, `status` and the page say it needs you. So an older profile, which names a provider and accepts nothing, keeps `serve` running, on templates.

**No AI.** `provider = "none"` is travel-bar's default, so a fresh install calls no LLM until you choose a provider and accept its terms:
- every op takes the path it takes at the daily cap: its template, and the bar's note says "template";
- no client is built, and no LLM key is asked for: a provider's key no op uses is reported unused, not missing;
- `check --live` and `doctor --live` skip the LLM;
- leave-by, the times, the board and every tone work as with AI: code decides them either way.

```toml
[llm]
provider = "none"
```

These rules, No AI and the terms both, hold for an app whose ops take the profile's provider, `provider = "${profile.llm.provider}"` in each `[ops.*]`, as travel-bar's do. An app's file is trusted: one that names a provider in an op itself, or none (which calls the app's `claude`), calls it whatever the profile says, since that provider is its developer's choice. Read an app's `[ops.*]` before you run it, as you would any program, and see what `check` lists under the text that may go to the LLM API.

## Pairing

A pager is paired over USB only: the host and the pager each pin the other's full public key, and the pager runs no network server. Pairing gives it your Wi-Fi networks, the address to dial and the host's key.

Pairing goes in two steps, so nothing secret reaches whatever answers on the USB port before you've compared both fingerprints. First `provision` sends an offer: the name, the address to dial, the host's key and this Mac's name. Then, once you've confirmed on the pager and on the Mac, it sends your Wi-Fi networks and their passwords.

1. Connect the pager by USB. A pager that has never been paired shows PAIR VIA USB and is pairing already. To pair a paired one again, give `provision` `--pair-again` and its `--name`: it asks the pager, which shows PAIR AGAIN?. Hold BOOT on the bar for 1 s, and it forgets its pairing (this Mac's key, its Wi-Fi networks and its own key) and restarts, pairing, with a new key. A press, PWR or 60 s keeps the pairing as it is.
2. Run `provision`, giving each network's password on stdin. In zsh, `read -s` keeps the password off the screen, and `printf` is a shell builtin, so the password is never in a process's arguments:

   ```sh
   read -rs 'PASS?Wi-Fi password: '; echo
   printf '%s\n' "$PASS" | build/llm-bar provision --port /dev/cu.usbmodem1101 --wifi-ssid "Home" --wifi-pass-stdin
   unset PASS
   ```

3. `provision` prints the pager's key and the host's key, and sends the offer. The pager shows PAIR WITH and the Mac's name, and both fingerprints. Check that they match the two printed, then hold BOOT on it for 1 s, or press PWR (or BOOT briefly) to cancel, within 30 s.
4. The pager says *Now confirm on the Mac*, and `provision` asks on the terminal: `Do both fingerprints match the device's screen? [y/N]`. Answer `y` within 30 s. Only then does it send the networks; any other answer sends nothing secret.
5. Once the pager says it has saved its settings, `provision` adds it to `devices.toml` and prints `Paired bar-01.`
6. The pager joins the highest-priority saved network it can see and dials the Mac on port 2278.

- The name is the first free `bar-NN` unless you give `--name`.
- Up to 4 networks, highest priority first: give `--wifi-ssid` once for each, and one password line each, in the same order. An empty line is an open network.
- The pager dials the Mac's `<LocalHostName>.local` unless you give `--host`. An IP address always works, where `.local` names don't resolve, but the pager loses the Mac if the address changes, until you pair it again.
- The pager takes a host of at most 64 bytes, of letters, digits, `.`, `:` and `-`. So the Mac's local hostname can be at most 58 bytes, before `.local`'s 6, of letters, digits and hyphens. For a longer name, or one in another form, `provision` refuses before it sends anything: set a shorter one in System Settings → General → Sharing → Local hostname, or give `--host`. The setup page's Pair station checks the name before pairing starts, says which is wrong, and offers a field for a host instead (`docs/setup.md` §9. Pair).
- If anything fails (no answer, PWR, 30 s passing, a refused key, an `n`), `provision` exits 1 and `devices.toml` is unchanged. With `--pair-again`, the device's entry is replaced, its new key in the old one's place, only once the new pairing completes; until then the old entry stays.
- `provision` asks on the terminal (`/dev/tty`), because stdin holds the passwords. With no terminal it stops before sending anything. `--yes` skips only that question, for unattended tests such as the emulator's. Don't count on the BOOT hold to stand in for it: the Mac learns of the hold only from the pager's own `confirmed` message, which anything on the port can send. So with `--yes`, whatever answers on the port gets the Wi-Fi passwords and a `devices.toml` entry. Your `y`, after comparing the fingerprints, is the check.
- A pager whose firmware is older than this llm-bar pairs in one step, and refuses the offer as invalid. `provision` then says to flash this firmware first (§Setup, *Build and flash the firmware*).

`build/llm-bar devices list` shows the paired pagers, and `build/llm-bar devices revoke <name>` unpairs one; a running `serve` closes its session within 2 s.

## Commands

Every command runs without prompts, given its flags and stdin. Each exits 0 on success, 1 on a failure (saying why on stderr) and 2 on a usage error, except where it says otherwise below. `build/llm-bar help` lists them, and `build/llm-bar --version` prints llm-bar's version, the firmware's it ships with.

`notify`, `ask`, `status`, `on`, `off` and `demo` talk to the running `serve` through the control socket, `~/.local/state/llm-bar/ctl.sock`, and so do `setup` (`status`, `on`, `off` and `reload`) and `doctor` (`status`).

### `check`

```
llm-bar check -c <app.toml> [--profile <file>] [--live] [--print-schema]
```

Validates an app, with your profile overlaid and the secrets file read. Without `--profile`, the profile is `~/.config/llm-bar/<the app's name>.toml` if it's there, as for `serve` (§The app and the profile).
- Each problem is one line, `file:line: field: problem`, and the exit code is 1. A problem with a whole file, such as the secrets file's mode, is `file: problem`.
- If there are none, it lists the sources whose text may go to the LLM API, marking any private source that opts in with `llm = "allow"`, and exits 0. If the app has an op other than `ask`, it also notes each pack processor that takes a source with `llm = "deny"`: no op is given that source's text, so the processor's template words its cards.
- An app may not be named `secrets`, `devices` or `tiny-approval`, the files llm-bar keeps beside the profiles: its profile would be one of them.
- `--live` fetches each poll source once and prints its HTTP status, the signals it decoded and the latency in ms. Any source that fails makes the exit 1. It also asks TfL about each place's stop: a stop pair is a problem, naming both of its stops with their direction and code, and a route that doesn't call at its stop is a warning, naming the stops within 1 km that have it (§The app and the profile).
- `--print-schema` prints the config reference in Markdown: every key an app may set, with its type, default and meaning.

It never prints the TfL key.

### `serve`

```
llm-bar serve -c <app.toml> [--profile <file>] [--record <dir> [--record-private]] [--clock <RFC3339>]
```

Runs the app: its sources, processors, ops and router, the paired pagers over SSH on `0.0.0.0:2278` (`server.listen`), and the control socket. It runs until SIGINT or SIGTERM.

- Without `-c`, it runs the share folder's travel-bar, as from Homebrew or a release's archive. Without `--profile`, it runs `~/.config/llm-bar/<the app's name>.toml` if it's there, and logs `llm-bar serve: profile <path>`; with no such file, it runs the app's example, and its log says to run `llm-bar setup` (§The app and the profile).
- Before its first line, it makes its log private: when its standard output or standard error is a regular file that its group or others have any permission on, as Homebrew's service log is created, it makes that file mode 0600. A pipe or a terminal is left alone. If it can't, it logs one warning naming the stream, and goes on.

- An app with a `[session]`, as travel-bar has, starts off, or in the session it saved if that hasn't ended: it polls nothing and runs no triage or brief until a session starts (§Sessions).
- When a pager connects, it sends `setup` (the screens, the button map, the offline fetch, the credits, and the look: the theme and the backlight), then the time, then the current cards. The time goes again every 10 minutes.
- On `reload`, which the setup page sends after a save, it reads the app and the profile again and checks them. If they pass, it runs them, and sends every connected pager the new `setup`, the time and the current cards. While the app is off, it makes the off screen again, so a changed plan or set of lengths shows at once; if the new profile has no warning, a warning on the bar is cleared. If not, it keeps the running config, and logs the problems and shows them in `status`.
- It reads `devices.toml` again when it changes: a newly paired pager can connect at once, and a revoked one's session closes within 2 s.
- Recording is off by default. `--record <dir>` writes every signal, verb and clock tick to `<dir>`, for `replay`. `<dir>` must be new or empty: `serve` makes it mode 0700, and refuses (exit 2) a directory that holds anything, so it never overwrites an earlier recording.
- Without `--record-private`, a recording holds nothing private: private sources' signals, such as agent notices, keep their kind and times, but their text and facts are written as `[redacted]` and their keys are opaque; and your profile isn't copied, so `replay` uses the app's own `[profile]`. With `--record-private`, everything is kept as it was.
- Without `--clock`, it runs on the wall clock, so its times stay right after the Mac sleeps. `--clock <RFC3339>` starts a fake clock at that time, for tests and demonstrations. Two more flags are for them too: `--speed <n>` runs the clock `n` times the real rate (above 0, and at most 1000), and `--llm-script <file>` answers the ops from a fake LLM's script instead of the API, given again for each later turn of an ask.
- A source's failure is logged when it starts failing, when its error changes and when it recovers, not on every poll. A failed poll is tried again after 30 s, then 60, 120 and so on, up to its interval, and never sooner than the API asks. Polls are due by the wall clock, so after the Mac wakes, each overdue source polls once, within a second.
- An op that hasn't answered in time gives way to its template: triage after 10 s, the brief after 20 s.
- The brief can't use a source with `llm = "deny"`: `check` refuses such an app.
- The brief's last line is the weather's own, such as `9-11C, rain 70% at 08:00`: the temperatures and the highest chance of rain, with its hour, over the next 3 hours. It's worded by the weather pack's template, not the LLM (`[ops.brief] add_lines`), so it's there even when the brief falls back to its template, and the weather never goes into the brief's prompt. The LLM's lines leave room for it.
- The brief lasts until the end of `[ops.brief] until_window` (travel-bar's is the commute): the window's span that holds the brief's time, or its next span that day, and at least 60 minutes after its time. With none, it lasts as long as `policy.expire` says.
- A brief waits for data: when none of the sources it `uses` has a live signal, or the LLM call fails on the network (the Mac's Wi-Fi not back after a wake, say), `serve` sends nothing yet and tries again every 5 minutes. 30 minutes after the brief's time it sends the template brief, whose first line is `No live data` if there's still none. An API error, as against the network's, gives the template brief at once.
- Over SSH it says only `SSH-2.0-Server`, takes at most 16 connections that haven't authenticated (4 from one address), logs at most 5 refused keys a minute, and closes a connection that answers no keepalive in 90 s. When the Mac runs out of file descriptors it waits and accepts again. If the SSH server or the control socket stops all the same, `serve` exits with an error, so launchd starts it again.
- When a source starts failing, its live cards go again marked stale, and without a tone: a card's tone sounds once, when it first goes.
- A template's line, which may hold a source's own text, is cut to the protocol's 128 bytes and its control characters made spaces, so its card is never refused. The ops' lines pass the guards instead.

### `on`

```
llm-bar on [--for <duration>]
```

Starts a session in the running `serve`, of `--for` (such as `90m` or `1h`) or else the app's `session.default`, in place of any session that's running (§Sessions). It exits 0 when the session has started; 2 on a usage error, when `serve` refuses (such as a session longer than `session.max`) or when `serve` isn't running; and 1 otherwise.

### `off`

```
llm-bar off
```

Ends the running session: the sources stop polling and the bar shows the off screen. It exits 0 when no session is running any more, and otherwise as `on` does.

### `setup`

```
llm-bar setup [-c <app.toml>] [--profile <file>] [--firmware <dir>] [--no-open]
```

Serves the setup page (§The setup page) until Ctrl-C, or 5 minutes after its last tab closes, then exits 0.
- It prints the page's address, with its one-time token and its key, as its only line on stdout, and opens it in the browser.
- `--no-open` only prints it.
- `-c` is the share folder's app unless given (§Setup, *The share folder*); a checkout has none, so give it.
- `--profile <file>` is the profile it writes; without it, `~/.config/llm-bar/<the app's [app] name>.toml`.
- `--firmware <dir>` is the firmware the page flashes: a release folder with its `manifest.json`, or an ESP-IDF build directory, such as `device/build`, whose `flasher_args.json` and `project_description.json` it turns into the same manifest. Without it, the share folder's `firmware/`.
- It runs without `serve`, but then it can't reload `serve`, start a session or show the bar's link.

It exits 2 on a usage error, and 1 if it can't serve.

### `doctor`

```
llm-bar doctor [--json] [--live] [-c <app.toml>] [--profile <file>]
```

Checks this Mac for llm-bar, and says how to fix each check that fails. The setup page's This Mac station and Manage show the same report. In order:

| Check | `--json` id | Passes when |
|---|---|---|
| llm-bar's folder | `folder` | `~/.config/llm-bar/`, mode 0700: made if missing |
| The Mac's key | `host_key` | `host_ed25519`: made if missing, as `serve` makes it |
| The app | `app` | The share folder's, or `-c`'s, loads |
| The firmware to flash | `firmware` | With a share folder: its firmware is there |
| Your profile | `profile` | It's there, and `check` passes |
| The secrets file | `secrets_mode` | Missing, or mode 0600 and readable |
| Each key | `key:<name>` | The TfL key and each provider's key the ops use are set; a provider no op calls is unused, and passes. With `--live`, its service takes it |
| Port 2278 | `port` | Free, or held by `llm-bar serve` |
| The firewall | `firewall` | Off, or on and not blocking this `llm-bar`. The firewall can't say whether it was ever asked: a new `llm-bar` it hasn't seen is "not blocked" too, and macOS asks the first time `serve` listens |
| Run at login | `login` | The setup page's launchd agent, `~/Library/LaunchAgents/dev.llm-bar.serve.plist`, runs this `llm-bar`, and `serve` answers. On a Homebrew install with no such agent, Homebrew's service file (`brew services start llm-bar`) counts the same way: it runs this `llm-bar`, through Homebrew's `opt` link, and `serve` answers. That file is `~/Library/LaunchAgents/sh.brew.llm-bar.plist`, today's Homebrew's name, or `~/Library/LaunchAgents/homebrew.mxcl.llm-bar.plist`, an older Homebrew's; the first that's there counts. On a Homebrew install with neither, it fails, and its fix is `brew services start llm-bar`. The setup page's Run at login station is done when this check passes |
| Starters of serve | `starters` | Shown only when both the setup page's agent and Homebrew's service, under either of its names, are there: a warning that two things start `serve` at login, with how to remove either. It passes, and doesn't fail the report. Keep Homebrew's: `brew upgrade` removes the folder the page's agent names |
| llm-bar serve | `serve` | Its control socket answers |
| Each paired bar | `bar:<name>` | It's linked to `serve` |
| Each linked bar's firmware | `firmware:<name>` | It's the firmware shipped with this `llm-bar` |

- It prints a line per check, `ok`, `warn` or `FAIL`, its name and what it found, and under a failing one or a warning, `Fix:` and what to do.
- It reads whether the launch files are there, and nothing more: it runs no `launchctl` and no `brew`.
- `--json` prints `{"ok": <bool>, "checks": [{"id", "name", "ok", "detail", "fix"}]}`, for scripts and the skill.
- Without `--live`, it makes no network call, and answers within 2 s.
- `--live` also makes one call with each key that's set: a stop search for TfL, and for a provider, `check --live`'s content-free call to the model its first op calls. A provider whose terms you haven't accepted gets none.
- The firewall is asked with `socketfilterfw`, about this `llm-bar`'s own path only. It runs no `launchctl`.
- It never prints a key.

It exits 0 when every check passes, 1 when any fails, and 2 on a usage error.

### `key`

```
llm-bar key set [-c <app.toml>] <name>
llm-bar key list [-c <app.toml>]
llm-bar key rm [-c <app.toml>] <name>
```

Sets, lists and removes the keys the app uses, in `~/.config/llm-bar/secrets.toml`, as the setup page's key fields do. A name is `tfl`, or one of the app's providers, such as `claude` or `minimax`; the app's config says where each is kept (`[tfl] app_key`, `[llm] anthropic_api_key`, §Secrets and credentials). `-c` is the share folder's app unless given.
- `set` reads the key as one line from stdin, never from the command line, so it stays out of your shell's history and `ps`. At a terminal it asks, and doesn't show what you paste: `printf '%s\n' "$KEY" | llm-bar key set tfl` pipes one in. It writes the file atomically, with mode 0600, keeping its other entries and no backup copy, and prints the key's name and where it went.
- `list` prints each key the app uses: set or not, where it's kept, and what uses it. Never a value.
- `rm` removes one, keeping the rest.
- A key the app takes from the environment (`env:<VAR>`) can't be set here: set it in `serve`'s environment.

### `demo`

```
llm-bar demo [--tour] [--end]
```

Shows the paired bar a made-up morning through the running `serve`: the scenes' sample, the 453 to Marylebone, on a clock set to it, where every tap works as in the app. `serve` swaps in a demo pipeline and pauses yours, keeping its session, snoozes and follows. Nothing goes to TfL or an LLM provider, nothing is spent, the ledger records nothing, and no file under your home folder changes.
- `--tour` steps through the morning's screens, about 2.5 s each and 30 s a loop, until a tap hands the bar over to the demo morning.
- `--end`, Ctrl-C, or 10 minutes with no tap ends it, and your board comes back as it was.
- Without `serve`, or with no paired bar, it says what to run, and exits 1.

### `notify`

```
llm-bar notify --source <name> --key <k> "<text>"
```

Posts one signal to a push source of the running `serve`, by the app's name for the source; travel-bar's is `agents`. In a session, it's on the pager within 1 s. While no session runs, the app drops it, and nothing shows. A later `notify` with the same key replaces it. A text longer than a line holds is cut at 128 bytes, and the bar's fonts draw printable ASCII only.

It exits 0 when `serve` took it, 2 on a usage error, and 1 otherwise, including when `serve` isn't running, and it gives up after 5 s. A coding agent's hook calls it (`contrib/claude-code/hooks.md`), and a Claude Code hook that exits 2 can block the agent, so a stopped `serve` is exit 1, never 2.

Agent notices are private: their ceiling is `show`, so they never beep, and their text never goes to the LLM API unless the app opts in with `llm = "allow"`. travel-bar's `digest` folds the notices of 2 minutes into one card, such as `3 agents done`.

### `ask`

```
llm-bar ask "<question>"
```

Asks the running `serve` a question. The answer is at most 2 lines, on the pager as an answer card and on stdout, and its first line says what was understood, such as "Next 88 at your stop:". Each answer takes the last one's place on the pager, and shows even if you dismissed the last.

- While no session runs, `ask` still calls the LLM, within the caps, but the bar drops its answer card: the answer is only on stdout.
- Ask uses only the packs' read-only tools: travel-bar's are `arrivals`, `stop_search` and `status`, each a GET against TfL's API. It makes at most 4 tool calls. It answers from live departures, stop search and line status, so a journey question ("how do I get to Paddington?") gets "Can't answer that from live data". The TfL pack's `journey` tool isn't in travel-bar's list, since TfL's journey planner refuses API clients.
- A tool that fails tells the model only that it's unavailable. Its error, with the status, goes to serve's log.
- An answer with a number or time that its tools didn't give, or one that doesn't fit the pager, is replaced by "Can't answer that from live data", and the pager shows its card with the template mark. So is a question that takes more than 45 s.
- Each tool's result reaches the model cut to 8 KiB at most.
- When `serve` isn't running, `ask` exits 2 and says "llm-bar serve isn't running".

### `status`

```
llm-bar status [--json]
```

Shows the running `serve`'s sources, the LLM's state, the devices and today's spend for each op (since local midnight, or since `serve` started); for an app with a `[session]`, the session; and, while you've snoozed, "snoozed until HH:MM" (`snoozed_until` in `--json`). `--json` prints it for scripts:
- `session` is `{"on": true, "started": "<RFC3339>", "ends": "<RFC3339>"}` while a session runs, and `{"on": false}` while it's off.
- After a reload, `reload` is `{"ok": true, "at": "<RFC3339>"}`, or `ok` false with the `problems` that kept the running config.

When `serve` isn't running, `status` exits 2 and says so. Healthy means:
- each source has `ok: true` and an age under twice its interval, while a session runs (a failing source shows its last success, and its `error`, such as `weather: HTTP 503`; once its last success is over twice its interval old, it's `stale`, in the table's OK column and as `"stale": true`);
- `llm` is `"ok"` (not `"paused-budget"`);
- the pager is connected: from its hello until its session ends.

### `replay`

```
llm-bar replay <dir> [--clock <RFC3339>]
```

Replays a recording made by `serve --record`, with the fake LLM, and writes its card stream: the cards and clears the pager would get, so not a card below `show`, which `serve` only logs. Replaying the same recording twice gives byte-identical streams, so a change to a processor, a template or the policy shows up as a difference.

### `eval`

```
llm-bar eval <op> --pack <pack> [-c <app.toml>] [--answers <file>] [--live]
```

Scores an op on its pack's eval set (`eval/sets/<pack>/`), such as `eval triage --pack tfl`; triage is the only op with an eval so far. It uses the app's `[ops.<op>]` and `[prices]` (`-c`, travel-bar's by default), on the board's caps (three lines of 632 px, measured by the small dot font's advances, as the bar's hello gives them). It prints the agreement rate on `affects_me` and on the beep decision (minor, against major or severe), the lines grounding and fit rejected, p50 and p95 latency, tokens and cost. A case whose line was rejected is still scored on triage's judgement.
- Without `--live`, it runs against the fake LLM's recorded answers (`--answers`, by default `eval/sets/<pack>/<op>.fakellm.jsonl`), offline and free.
- With `--live`, it calls Anthropic's API with the SDK's own credential, `ANTHROPIC_API_KEY` or `ant auth login`'s, not `secrets.toml` or the app's providers. It costs money.

### `devices`

```
llm-bar devices list
llm-bar devices revoke <name>
```

`list` shows the paired pagers: name, key type, full fingerprint and date added. `revoke` unpairs one: a running `serve` closes its session within 2 s.

### `provision`

```
llm-bar provision [-c <app>] --port <port> [--name <name>] [--pair-again] --wifi-ssid <ssid> [--wifi-ssid <ssid>]... --wifi-pass-stdin [--host <host>] [--yes]
```

Pairs a pager over USB, in two steps (§Pairing). The pager is told to dial the port in the app's `server.listen`: `-c`'s app, or else travel-bar's from the share folder if there is one, or else serve's default, 2278. Give `-c` if your app listens on another port. `--pair-again`, with the pager's `--name`, pairs a paired pager again. Each network's password is one line of stdin, in `--wifi-ssid` order: never an argument, and never printed. The passwords go only after the pager says its 1 s BOOT hold confirmed the pairing, and you answer `y` on the terminal. `--yes` skips the terminal's question, which leaves only the pager's word for the hold: anything on the port can send it (§Pairing).

## Run it at login

**With Homebrew,** Homebrew's own service runs `serve` at login, restarts it if it fails, and logs to `$(brew --prefix)/var/log/llm-bar.log`:

```sh
brew services start llm-bar      # now, and at every login
brew services restart llm-bar    # after brew upgrade llm-bar
brew services stop llm-bar       # until you start it again
```

It runs `llm-bar serve` with the app Homebrew installed and your profile (§The app and the profile). Homebrew writes its service file to `~/Library/LaunchAgents/sh.brew.llm-bar.plist`; an older Homebrew named it `homebrew.mxcl.llm-bar.plist`, and `doctor` takes either.

**Its log is private.** Homebrew creates `llm-bar.log` readable by every user of the Mac, in a folder they can all open. `serve` makes it mode 0600, readable and writable by you alone, each time it starts and before it writes a line, since the log names your stops and your cards' lines. It never holds a key. If `serve` can't change the mode, it logs a warning naming the stream, and runs on. `stat -f %Lp "$(brew --prefix)/var/log/llm-bar.log"` prints `600` once it has started.

**The setup page's Run at login,** on a Homebrew install, shows `brew services start llm-bar` with Copy, and **Start serve now**, which runs it for you: that one command, with the `brew` of the Homebrew that installed this `llm-bar`, and nothing else (§The setup page, *Its safety*). It then says whether `serve` is running, and is done within 5 s of `serve` answering. It writes no agent of its own: its agent would name the version's folder, which `brew upgrade` removes. Use one or the other, never both: `doctor` warns when both are there (§`doctor`), and Start serve now refuses while the page's agent is there.

**Without Homebrew,** `contrib/launchd/dev.llm-bar.serve.plist` is a launchd user agent that runs `build/llm-bar serve` with travel-bar and your profile at login, and restarts it if it fails.

**From the setup page,** the Run at login station (or Manage → This Mac) fills the template in for the `llm-bar` the page runs from, its app and your home folder, writes `~/Library/LaunchAgents/dev.llm-bar.serve.plist` once you agree, and makes the log's folder. It names an agent already there that runs another `llm-bar` before replacing it. It runs no `launchctl` itself: it shows the one command to run in Terminal, `launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dev.llm-bar.serve.plist` (after a `launchctl bootout` when it replaced one). Turning it off removes the agent, and shows `launchctl bootout gui/$(id -u)/dev.llm-bar.serve`. `doctor`'s `login` check passes once the agent runs this `llm-bar` and `serve` answers.

**By hand,** launchd expands neither `~` nor `$HOME`, so the plist names its paths by placeholders, `__REPO__` (this repository's absolute path) and `__HOME__`, filled in as it's installed. From the repository's root, after building:

```sh
mkdir -p ~/Library/LaunchAgents ~/.local/state/llm-bar
mkdir -m 700 ~/.local/state/llm-bar/log
sed -e "s|__REPO__|$PWD|g" -e "s|__HOME__|$HOME|g" contrib/launchd/dev.llm-bar.serve.plist \
    > ~/Library/LaunchAgents/dev.llm-bar.serve.plist
plutil -lint ~/Library/LaunchAgents/dev.llm-bar.serve.plist
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dev.llm-bar.serve.plist
```

The log's directory is mode 0700: the log names your pagers and sources. If `serve` fails, launchd starts it again, at most once every 30 s (`ThrottleInterval`). A `serve` that crashed leaves its control socket behind; the next one removes it once nothing answers on it, and refuses to start, saying so, if another `serve` does.

| To | Run |
|---|---|
| Check it's running | `build/llm-bar status`, or `launchctl print gui/$(id -u)/dev.llm-bar.serve` |
| Read its log | `tail -f ~/.local/state/llm-bar/log/serve.log` |
| Restart it, after a rebuild | `launchctl kickstart -k gui/$(id -u)/dev.llm-bar.serve` (allow the new binary through the firewall first) |
| Stop it until the next login | `launchctl bootout gui/$(id -u)/dev.llm-bar.serve` |
| Remove it | `launchctl bootout gui/$(id -u)/dev.llm-bar.serve`, then `rm ~/Library/LaunchAgents/dev.llm-bar.serve.plist` |

Under launchd, `serve` doesn't see your shell's variables, so `ANTHROPIC_API_KEY` from your shell doesn't reach it. Put the key in `secrets.toml`'s `[llm]` as `anthropic_api_key` (§Secrets and credentials), or use `ant auth login`, whose profile `serve` reads. **Never put the credential in the plist**, the template or the installed copy: `launchctl print` shows a job's environment to anything running as you.

**Rotating the log.** The log grows slowly: `serve` is idle outside sessions. launchd opens the log once, when it starts `serve`, and hands it to `serve` as its stderr, so `serve` must be restarted after the log is moved aside, or it goes on writing to the moved file. Rotate it as yourself, with no `sudo`:

```sh
cd ~/.local/state/llm-bar/log
mv serve.log "serve.log.$(date +%Y-%m-%d)"
launchctl kickstart -k gui/$(id -u)/dev.llm-bar.serve    # serve starts a new serve.log
```

Delete the old ones when you no longer need them. Don't hand the rotation to a job that runs as root, such as `newsyslog` with a file in `/etc/newsyslog.d`: root acting in a folder you own lets anything running as you swap the folder for a link at the right moment, and so write where only root may.

Run only one `serve` at a time: a second can't listen on the same port. Kept running at login, `serve` is idle while no session runs: it polls nothing and runs no triage or brief, and holds the bar's link so a tap can start a session.

## Beside pager-bridge

llm-bar shares the Mac with herdr-pager's pager-bridge, and nothing else. The bar is travel-bar's alone: a board runs llm-bar's firmware or herdr-pager's, not both.

| | herdr-pager | llm-bar |
|---|---|---|
| The Mac's port | `:2277` | `:2278` |
| Config directory | `~/.config/herdr-pager/` | `~/.config/llm-bar/` |
| State directory | none: its config directory holds everything | `~/.local/state/llm-bar/` |
| launchd label | `dev.herdr-pager.bridge` | `dev.llm-bar.serve` |
| Device names | its own | `bar-NN` |
| The board's NVS namespace | `pager` | `llmbar` |
| The partition table | built-in, single app large | its own, `device/partitions.csv`, the app to 0x200000 |

- pager-bridge and `serve` can run at once, each allowed through the firewall as its own binary.
- To use a bar for herdr-pager's desk pager, flash herdr-pager's release build by its own instructions. travel-bar's pairing is then lost, and a later first install of travel-bar erases herdr-pager's.

## When the Mac sleeps

When the Mac sleeps, `serve` stops answering, and the pager carries on alone:
- after the link has been down for 60 s, it fetches arrivals itself every 60 s (travel-bar's `surface.offline`: TfL's Countdown feed for `places.home`'s stop, over HTTPS) and shows them on the board marked offline;
- when the Mac wakes and the link is back, the offline rows go and `serve`'s cards return.

Offline rows are only arrivals: no leave-by, no disruptions, no brief and no ask.

If you'd rather the Mac were awake for the morning, you can schedule a wake. llm-bar never does this for you:

```sh
sudo pmset repeat wake MTWRF 06:55:00     # wake at 06:55, Monday to Friday
pmset -g sched                            # show the schedule
sudo pmset repeat cancel                  # remove it
```

After a scheduled wake, the Mac's own sleep settings (`pmset -g`) decide how long it stays awake. If it sleeps again before the brief is composed (up to 3 minutes before it's due), the board shows offline rows instead.

## What leaves the Mac

| To | What | When |
|---|---|---|
| TfL's API | Your stops' ids, your routes and tube lines, and the key if you set one, in GET requests: arrivals, disruptions and line status; the arrivals of the bus you're following; and ask's tools (arrivals, stop search, line status) | Each source's interval, only in a session; while following a bus; each `ask` |
| TfL's API, from the setup page | What you type in its search, and the matching stops' ids for their details, with the key if you set one | Each search, at most 2 a second |
| Open-Meteo's API | The weather's place, your profile's `places.home.lat` and `lon` as you rounded them | Hourly, only in a session |
| Anthropic's API, or the provider you chose | For triage: a disruption's text, with your lines, stops, tube station, direction and windows. For brief: the live signals of the sources it `uses` (travel-bar's: arrivals and disruptions, never the weather), and your profile. For ask: your question, your profile and the tools' results. Never the text of a private source unless the app opts in with `llm = "allow"`; `check` lists every source whose text may go | Each op call, within the caps; triage and brief only in a session. Only once your profile's `[llm] accepted` names the provider, and never under No AI, for an app whose ops take the profile's provider, as travel-bar's do (§Tested models and No AI) |
| The provider, from Test access, `doctor --live` or `check --live` | One call naming the model, with nothing of the app in it | When you ask for it, and only for a provider whose terms you've accepted |
| The pager, over USB | The pairing's offer (the host's key and this Mac's name), then your Wi-Fi networks and their passwords, only after both confirmations; or the firmware, from the setup page's Flash | Pairing; flashing |
| The pager, over SSH on your network | Cards, `setup` (with the offline fetch's URL, which holds `places.home`'s stop id, and the look) and the time | While it's connected |

The pager itself fetches TfL's Countdown feed for your stop when it has lost the Mac (§When the Mac sleeps). It holds no API key.

MiniMax, if an app of yours calls it, keeps API data in China, and its terms don't say whether API prompts train its models (§Providers). `llm-bar demo` sends nothing at all.

What stays on the Mac: the TfL key and the providers' keys, the logs, the ledger, recordings (off unless you ask, with private text redacted unless you ask again), the session, your profile and its `.bak`. A recording holds your stops' ids and the weather's place in its signals, so keep it out of any repository (`build/` is ignored). The setup page is served to your own browser on 127.0.0.1 only. llm-bar sends no telemetry.

## An attention device, not a security gate

llm-bar tells you something is worth a glance. It decides nothing that matters outside itself, and nothing should rely on it:
- **Any process running as you can post to it.** The control socket is in a 0700 directory, so other users can't, but your own processes can `notify` and `ask`. That's why agent notices have the ceiling `show` and never beep, and why `ask` is held by the hourly and daily caps.
- **The LLM can be wrong.** Triage may judge a notice that matters to you as not affecting you; that notice is logged, not shown. Guards stop invented numbers and times, and ceilings stop any text from raising a card above its source's limit, but they can't make a judgement right. For anything that matters, check TfL.
- **Text is data.** A notice that says "ignore your instructions" changes nothing: triage and brief have no tools, outputs are bound to a schema, and only the router sets a tone. A card's buttons, badges, colours and icons come only from the packs' code, so no notice can put a button on the bar.
- **Verbs act only inside llm-bar.** Dismiss, next, "I'm going" and the session's buttons (start, +15, Mute, End) change what the pager shows and whether the app runs, and nothing else. A touch sends them only from a labelled button, and End asks first.
- **The setup page is a listener on the Mac** while `setup` runs, guarded as §The setup page says. It writes only your profile (after `check`), the secrets file, `devices.toml` and the launchd agent, and runs no `launchctl`. The one command it runs is `brew services start llm-bar`, on a Homebrew install, when you press Start serve now.
- **When it can't reach the LLM,** it uses templates, and the board shows the template marker. When it can't reach a source, that source's cards are marked stale until they expire.

## Credits

Each pack declares the credit its provider requires. `serve` sends the app's credits in `setup`: the app's own line (`[app] credit`, travel-bar's "travel-bar, by MaverickHQ"), each pack's credit, then the app's disclaimer (`[app] disclaimer`, travel-bar's "Not affiliated with or endorsed by TfL"). The pager shows them for 3 s after each `setup`, or until a press. `check` refuses an `[app] credit` or `disclaimer` that isn't a string of 1 to 64 bytes, the protocol's limit for a credit.

| Pack | Credit | Why |
|---|---|---|
| tfl | Powered by TfL Open Data | TfL's open data licence requires it wherever its data is shown |
| weather | Weather: Open-Meteo, CC BY 4.0 | Open-Meteo's data is CC BY 4.0 |
| agents | | Your own processes' notices |

The setup page's footer says "Powered by TfL Open Data", credits Open-Meteo (CC BY 4.0), and says travel-bar isn't affiliated with or endorsed by Transport for London.

llm-bar uses no TfL logo, roundel or typeface (Johnston), and nothing in it suggests that TfL or Open-Meteo endorses it. Line colours follow TfL's published colour standards, only to name the lines.

llm-bar is Apache-2.0 (`LICENSE`). It builds on lcd349-kit, copies [herdr-pager](https://github.com/MaverickHQ/herdr-pager)'s SSH link, USB pairing and test rig (`internal/link/ORIGIN.md`, `device/main/ORIGIN.md`), and uses the libraries listed with their licences in `THIRD_PARTY.md`.
