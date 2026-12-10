<div align="center">

<img src="docs/images/social-preview.gif" width="100%" alt="travel-bar on its 640×172 bar: the bus board, a followed bus, a disruption triaged by an LLM, the morning brief, an answer, stale and offline rows, the template marker, pairing and the credits">

**Leave in 3. Due 8.**

**travel-bar** is a little bar by your door that knows when your bus is coming and when to leave to catch it, reads the disruption notices on your lines, writes you a brief and answers a quick question. An LLM does the reading and the phrasing, and plain code does every sum, every alarm and every decision.

[![CI](https://github.com/MaverickHQ/llm-bar/actions/workflows/ci.yml/badge.svg)](https://github.com/MaverickHQ/llm-bar/actions/workflows/ci.yml)
[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)
[![Latest version](https://img.shields.io/github/v/release/MaverickHQ/llm-bar?label=version&sort=semver)](https://github.com/MaverickHQ/llm-bar/releases/latest)

[Why](#why-a-bar) · [What it does](#what-it-does) · [How it works](#how-it-works) · [Safety](#safety) · [Hardware](#the-hardware) · [Install](#install) · [Limitations](#limitations) · [The buttons](#the-buttons-and-the-screen) · [Roadmap](#roadmap)

</div>

## Status

**v1.0.1 is the current version; v1.0.0 was the first published.** **llm-bar** is a kit for small LLM pagers on one board, the Waveshare ESP32-S3-Touch-LCD-3.49B: a 640×172 bar with two buttons and a touch screen. Its first app, **travel-bar**, is a London bus pager that says when to leave. It runs on a Mac with Apple silicon, which does the work, and the bar on your Wi-Fi, which shows it. Each version is built by CI from its tag, never on anyone's Mac: its release holds the host and the bar's firmware in one archive, with `SHA256SUMS`, a build attestation, the licences and libssh's source.

llm-bar is a personal tool first, published so that others can use it too. It isn't affiliated with or endorsed by Transport for London, Anthropic, Espressif or Waveshare: it says what it works with, not who made it.

## Why a bar

Bus apps tell you when the bus is due. What you actually want to know is **when to leave**, and whether that bus is real. Some buses slide later by exactly as much as time passes, and some vanish and reappear. You also want to know whether the long notice about roadworks on your line affects your stop, in your direction, this morning.

Most of that is arithmetic: the arrival, less now, less your walk, less a margin. One part isn't. A paragraph of free text about a diversion needs reading. So llm-bar splits the work:
- **code decides:** leave-by, ghost buses, which cards interrupt you, quiet hours, the budget;
- **the LLM advises:** it triages notices into one line, phrases a brief, and answers a question.

Anything the LLM writes must use only numbers and times that are in the data it was given, or the bar shows code's own wording instead.

It's also a **kit**. travel-bar is one TOML file over two packs, TfL and the weather. The same firmware and host run any app built from packs, and the Claude Code plugin's pack skill shows how to write one.

## What it does

- **Tells you when to leave** for each of your routes: the expected arrival, less now, your walk and a margin. At zero it says "leave now", with a tone, inside your commute window only.
- **Says when a route has nothing due,** on a row of its own after the timed ones, so a quiet route isn't mistaken for a missing one. A time takes its place at the next poll.
- **Filters ghost buses:** a prediction that slides later as fast as time passes, or a bus that drops out of the feed and comes back, never triggers "leave now".
- **Follows the bus you're taking.** Press BOOT on "I'm going", and it counts down to "leave now" at its leave time, then hurry and missed.
- **Reads the disruptions on your lines.** An LLM triages each new notice for whether it affects you and how badly, in one line. It reads each notice once, and it's never told to follow a notice's text.
- **Writes a morning brief** at the time you set: buses and weather, one screen.
- **Answers a typed question** (`llm-bar ask "is the 88 running?"`), using read-only tools over live data. The answer shows on the bar.
- **Keeps working without the Mac.** If the Mac goes quiet for a minute, the bar fetches TfL's Countdown feed itself and shows those rows, marked offline.
- **Shows its sources.** Stale rows say "stale". A TEMPLATE mark shows when code's own wording stands in for the LLM's. The credits TfL and Open-Meteo require show on every connect.
- **Runs only when you're travelling.** Tap 30 min, 1 h, 90 min or 2 h on the off screen, or plan sessions by the week. While it's off, nothing polls, nothing calls the LLM, no tone plays, and the screen dims. A session ends by itself.
- **Shows your tube lines** beside your buses, from up to three stops, in one of three themes: Platform (its own amber dots), Tracker or Map.
- **Takes notices from your coding agents** through a Claude Code hook (`llm-bar notify`). They're private by default and never sent to the LLM.
- **Works without an LLM.** On **No AI**, every card is worded by code, and leave-by, the times and the tones work as they do with one.

<table>
  <tr>
    <td><img src="docs/images/screen-board.png" width="400" alt="The board: the 453 to Marylebone, leave in 3, due in 8 min; the 88, nothing due; the session, on until 00:14, with +15, Mute and End"></td>
    <td><img src="docs/images/screen-notice.png" width="400" alt="A disruption notice, triaged by claude-opus-5-5: diverted from your stop"></td>
  </tr>
  <tr>
    <td align="center"><sub>The board: each route's leave-in and due, and the session's strip.</sub></td>
    <td align="center"><sub>A disruption, triaged into one line: does it affect your trip?</sub></td>
  </tr>
  <tr>
    <td><img src="docs/images/screen-brief.png" width="400" alt="The morning brief, by claude-opus-5-5: buses running, dry morning; 9-10C, dry"></td>
    <td><img src="docs/images/screen-answer.png" width="400" alt="An answer on the bar: Marylebone: 453 in 8 min"></td>
  </tr>
  <tr>
    <td align="center"><sub>The morning brief, for the minutes before you leave.</sub></td>
    <td align="center"><sub>A question asked on the Mac, answered from live data on the bar.</sub></td>
  </tr>
</table>

<sub>Every screen in this README is the bar's real firmware, running in the lcd349-kit emulator against a real `llm-bar serve` with recorded TfL data at the docs' example stop: the same images the end-to-end tests check each screen against.</sub>

## How it works

<img src="docs/images/how-it-works.png" width="100%" alt="Sources (TfL, Open-Meteo, your agents, a schedule) feed llm-bar serve on the Mac. There, packs and processors make candidates, ops ask the LLM only when needed, guards check every output, templates stand in when a guard says no, and the router decides each card's class. Cards go to the bar over SSH; verbs come back. When the Mac is away, the bar fetches TfL's Countdown feed itself.">

Three pieces, one job each.

**`llm-bar serve`** (Go, one binary on your Mac) runs the app. Sources produce **signals**: facts it can trust, plus text it can't. Each pack's **processors** turn signals into candidates: leave-by, ghost buses, the bus you follow. Where a candidate needs words that only reading can give, an **op** asks the LLM. Every op's output must pass the **guards**:
- a schema;
- **grounding:** every number and clock time must be in the facts;
- fit to the screen, refusal and the budget.

Otherwise it's replaced by its **template**, and the bar shows the TEMPLATE mark. The **router** then gives each card its class (interrupt, show, queue, log or drop), using CEL policy from the app's TOML, per-source ceilings, quiet hours, a tone cap and expiry.

**The bar** (C on ESP-IDF, through [lcd349-kit](#built-with)) is one firmware for every app. It dials `serve` over SSH on port 2278 and checks the Mac's full key. At connect it's told its screens, its button map and its offline fetch, so it holds no app-specific code. It sends back **verbs** (next, acknowledge, act, snooze), never text.

**The LLM** is called only for triage, briefs and ask, within a daily budget ($1 by default). Your profile picks one of travel-bar's tested models, the ones that passed its eval's gates: today, Claude Opus 5.5. The kit can also call MiniMax, through its Anthropic-compatible API, for an app of your own. Without a model, every op uses its template, and the bar still works.

## Safety

Read this part before you rely on it.

**The bar is an attention device, not a security gate.** Nothing it does approves or runs anything on your Mac. Its buttons change only what the bar shows and whether the app runs. The worst a wrong card can do is make you leave a bit early, or late: for anything that matters, check TfL.

| Risk | What stops it |
|---|---|
| **The LLM invents a time** | Grounding: every number and clock time in an op's output must appear in its facts, or code's template is shown instead. The LLM never works out leave-by |
| **A notice tries to instruct the LLM** | Source text is fenced, typed as untrusted, and never an instruction. Triage and brief have no tools, and ask's are read-only. Each source has a ceiling, so a notice can't make itself an interrupt, and only the router sets a tone |
| **Spending runs away** | A daily and hourly budget. Past it, ops pause and templates take over (`llm-bar status` says `paused-budget`) |
| **Private text leaks** | Sources can be marked private: your agents' notices never go to the LLM unless you allow it. Recordings redact private text |
| **Anyone else on the network** | SSH with full public keys both ways. Pairing is over USB only, in two steps: nothing secret goes until both fingerprints are confirmed, with a 1 s BOOT hold on the bar and a confirmation on the Mac. The bar runs no network server |
| **A web page driving the setup page** | The page listens on 127.0.0.1 only, behind a one-time token and a key that stays in your browser, and only while `llm-bar setup` runs. Keys are write-only: it never shows one back |
| **A credential on the bar** | None is there. Every release's firmware image is scanned for one |

**What leaves the Mac:** your stops, routes and tube lines go to TfL's API, and the weather's place, rounded, to Open-Meteo's. For triage, brief and ask, a notice's text, your question, the live data and your profile go to the LLM provider you chose, only once you've accepted its terms, and never under No AI. Your keys, logs, ledger and profile stay on the Mac, and llm-bar sends no telemetry. [`docs/llm-bar.md`](docs/llm-bar.md#what-leaves-the-mac) has every request.

**The threat model, in brief** ([`docs/threat-model.md`](docs/threat-model.md) has every threat). Your own files in `~/.config/llm-bar/` are trusted. A paired bar is authenticated but not trusted: it can send only verbs. Source text and the LLM's output are never trusted: they're data, never an instruction or a program's argument. The risks it accepts, and leaves to you: any process running as you can post to it; the bar's storage isn't encrypted; triage is a judgement; and llm-bar isn't signed with an Apple Developer ID, so its checksums and build attestations are what vouch for it.

**Lost your bar?** Run `llm-bar devices revoke <name>`, and a running `serve` closes its link within 2 s. Then change the passwords of the Wi-Fi networks it knew: its storage isn't encrypted, so whoever holds it could read them, and its key.

Report a vulnerability privately: [`SECURITY.md`](SECURITY.md).

## The hardware

One board, no soldering: Waveshare's [ESP32-S3-Touch-LCD-3.49B](https://www.waveshare.com/esp32-s3-touch-lcd-3.49.htm):
- a 3.49" 640×172 IPS bar with a touch panel;
- an ESP32-S3 with 8 MB of PSRAM and 16 MB of flash;
- two buttons, BOOT and PWR, on the top edge;
- a small speaker for tones;
- 2.4 GHz Wi-Fi.

It needs the Mac's USB only to be flashed, updated and paired; by your door, any USB-C power will do. travel-bar has the bar to itself: its own partition table, and its settings in its own namespace. On the Mac, `serve` listens on port 2278, so it can sit beside [herdr-pager](https://github.com/MaverickHQ/herdr-pager)'s bridge on 2277. [`docs/hardware.md`](docs/hardware.md) has the rest: the board's parts, power, Wi-Fi, the flash and USB.

## Install

You need:
- **a Mac with Apple silicon**, with [Homebrew](https://brew.sh);
- **the bar**, and a USB-C cable that carries data, not only power;
- **Chrome or Edge**, for the setup page: it flashes the bar over WebSerial, which Safari and Firefox don't have;
- **a 2.4 GHz Wi-Fi network** that the Mac is on too ([Limitations](#limitations));
- **a TfL key**, free from TfL's API portal;
- **an LLM key, or none:** without one, travel-bar runs on No AI.

```sh
brew install maverickhq/tap/llm-bar
llm-bar setup
```

`setup` opens the setup page in your browser, on your Mac only, and prints its address in case the browser doesn't open. It takes you along the **Setup line**, from a blank bar to your first board, one station at a time:
1. **This Mac:** llm-bar's folder, the Mac's key for the bar's link, and port 2278.
2. **TfL key:** pasted once, tested, and never shown again.
3. **AI:** one of travel-bar's tested models (today, Claude Opus 5.5), once you've read and accepted its provider's terms, or No AI.
4. **Stops:** search by name, by the 5-digit code on the stop's sign, or, once you have a home stop, by a route's stops near it. A name search offers each stop in the stop pairs and clusters TfL matches, with its letter and which way it goes, so you pick the one on your side of the road. A stop pair itself is refused, with both of its stops to choose from, since only a single stop has arrivals.
5. **Tube lines**, up to three.
6. **Sessions and look:** a session's length, the theme and the brightness.
7. **Flash** the bar over USB with the firmware that came with llm-bar. A first install erases the bar.
8. **Wi-Fi:** the networks the bar may join. A password goes over USB to the bar, and nowhere else.
9. **Pair:** the page and the bar show the same two fingerprints. Check them, hold BOOT on the bar for 1 s, then confirm on the page. The bar dials your Mac by its local hostname, which can be at most 58 bytes: for a longer one, the page says how to set a shorter one, or takes a host for the bar, such as your Mac's IP address.
10. **Run at login:** for a Homebrew install, **Start serve now** runs `brew services start llm-bar` for you, or run it yourself in Terminal; the page says when `serve` is running. Its log is `$(brew --prefix)/var/log/llm-bar.log`, which `serve` makes readable by you alone.
11. **First board:** once the bar links, tap its screen to start a session, and your first board follows, with your routes on it.

The page shows a preview of the bar at each station, and what it's doing as it does it. Each station also says how to do it in a terminal: [`docs/setup.md`](docs/setup.md) goes station by station. **Afterwards,** `llm-bar setup` opens on **Manage**: update the bar's firmware (an update keeps its pairing), change its Wi-Fi networks, your stops, lines and look, or revoke it. `llm-bar doctor` runs the same checks in a terminal, and says how to fix each one that fails.

`serve` reads the profile the page writes, `~/.config/llm-bar/travel-bar.toml`, and says so in its log. Without one, it runs the app's example and says to run `llm-bar setup`.

### Update

```sh
brew upgrade llm-bar
brew services restart llm-bar
llm-bar setup            # then Manage → The bar → Update, to match the bar's firmware
```

Update the bar and the Mac together: `llm-bar doctor` says when a linked bar's firmware isn't the one this llm-bar ships.

### Without Homebrew

Each [release](https://github.com/MaverickHQ/llm-bar/releases) holds the archive `llm-bar-<version>-darwin-arm64.tar.gz`, with `SHA256SUMS`, `THIRD_PARTY.md` and libssh's source. To check one and run it from its folder:

```sh
V=1.0.1; F=llm-bar-$V-darwin-arm64.tar.gz
curl -fLO https://github.com/MaverickHQ/llm-bar/releases/download/v$V/$F
curl -fLO https://github.com/MaverickHQ/llm-bar/releases/download/v$V/SHA256SUMS
shasum -a 256 -c --ignore-missing SHA256SUMS
gh attestation verify $F --repo MaverickHQ/llm-bar    # optional: built by this repository's CI
tar -xzf $F && llm-bar-$V-darwin-arm64/bin/llm-bar setup
```

`llm-bar` finds the app and the firmware beside it, in `share/llm-bar/`, so keep the folder together, and where it is: run at login runs this `llm-bar` by its path, through a launchd agent in `~/Library/LaunchAgents`. It isn't signed with an Apple Developer ID: neither curl nor Homebrew marks what it downloads as quarantined, so macOS runs it, but a copy downloaded with a browser is quarantined and macOS refuses to open it. The checksums and the attestation are what vouch for it.

### With Claude Code

```
/plugin marketplace add MaverickHQ/llm-bar
/plugin install llm-bar@llm-bar
```

Then ask Claude Code to set up or check your bar. The plugin's `llm-bar-setup` skill walks through the install, `llm-bar setup` and `llm-bar doctor`, the firewall, and what to do when the board is blank. Its `llm-bar` skill writes packs and apps. It's skills only: no hooks and no MCP server, so installing it runs nothing.

## Build from source

You need what [Install](#install) lists, without Homebrew, and:
- **Go 1.26**: `go.mod` pins the toolchain, and Go fetches it;
- **ESP-IDF 5.5.6**, for the firmware. `device/main/idf_component.yml` takes [lcd349-kit](https://github.com/MaverickHQ/lcd349-kit) from its public repository at `v0.2.2`, and `device/dependencies.lock.esp32s3` pins it and every other component; the first build fetches them.

```sh
make build                                     # build/llm-bar
make check                                     # go vet, the Go tests, the firmware's host tests
idf.py -C device set-target esp32s3            # once
idf.py -C device -p /dev/cu.usbmodemXXXX build flash
```

`ls /dev/cu.usbmodem*` finds the bar's port. A build of your own has no share folder beside it, so name the app with `-c`, and the firmware with `--firmware` to flash from the page:

```sh
build/llm-bar setup -c apps/travel-bar/llm-bar.toml --firmware device/build
build/llm-bar serve -c apps/travel-bar/llm-bar.toml
```

**The macOS firewall.** If it's on, allow the binary, or the bar's connections never arrive. A rebuild makes a new binary, so allow it again after each one:

```sh
sudo /usr/libexec/ApplicationFirewall/socketfilterfw --add "$PWD/build/llm-bar"
sudo /usr/libexec/ApplicationFirewall/socketfilterfw --unblockapp "$PWD/build/llm-bar"
```

**By hand, without the page:** `build/llm-bar key set -c apps/travel-bar/llm-bar.toml tfl` reads the key from stdin, `build/llm-bar check -c apps/travel-bar/llm-bar.toml --live` checks your profile against TfL, and `build/llm-bar provision --port <port> --wifi-ssid <ssid> --wifi-pass-stdin` pairs the bar over USB, with the password on stdin, never as an argument. [`docs/llm-bar.md`](docs/llm-bar.md) has every command, the profile's keys, and the launchd agent for run at login. `make dist` builds the archive a release holds, `dist/llm-bar-<version>-darwin-arm64.tar.gz`.

## Limitations

- **macOS on Apple silicon only.** The archive and the Homebrew formula are for arm64, and the setup page's serial port, firewall and login-item code are macOS's.
- **London only.** travel-bar's buses, tube lines and offline fetch are TfL's. Another city needs a pack of its own.
- **2.4 GHz Wi-Fi only.** The ESP32-S3 can't join 5 GHz. A dual-band network with one name works while its 2.4 GHz band is on.
- **The bar must share a network with the Mac.** It dials `serve` directly, on port 2278: no relay and no cloud. A network that keeps its devices apart, as many guest networks do, won't work. Away from the Mac, the bar shows TfL's Countdown rows only.
- **Three of each.** Up to three stops, three bus rows on the board, and three tube lines.
- **Firmware updates go over USB,** from the setup page. There are no updates over the air.
- **Flashing from the page needs Chrome or Edge** (WebSerial).
- **The bar's storage isn't encrypted** ([Safety](#safety)).
- **Not signed with an Apple Developer ID** ([Without Homebrew](#without-homebrew)).
- **One tested model.** travel-bar's profile can choose only a model that passed its eval's gates, and today that's Claude Opus 5.5. Otherwise, it runs on No AI.

## The buttons and the screen

travel-bar's map, from its app TOML. Another app can map them differently.

| Press | Does |
|---|---|
| Either button, screen off | Wakes the screen, and nothing else |
| Either button, credits showing | Ends the credits, and nothing else |
| PWR | Next screen |
| BOOT | "I'm going": follow the selected bus |
| Hold BOOT 1 s | Acknowledge: dismiss the card. On the off screen, start a session of your default length; on the End question, No |
| Hold PWR | End the session, after asking; on the End question, Yes |

Touch adds to the buttons and never changes them: the off screen's lengths, the session strip's +15, Mute and End, a tapped row's I'm going and Dismiss, and each card's OK, as large buttons on the screen. A tap on a row selects it, and a tap on the title or a swipe goes to the next screen. The press or tap that wakes the screen does nothing else, and End asks first.

## By the numbers

Measured on the board, not guessed: on 2 December 2026, with the firmware and the host at 1.0.0, on the maintainer's bar and Wi-Fi. [`docs/measurements.md`](docs/measurements.md) has how, every run and every sample.

| | Budget | Measured |
|---|---|---|
| A card's tone, after the bar receives it (worst of 20) | ≤ 500 ms | **40 ms** |
| Free internal heap, the link up for 10 minutes | ≥ 30 KB | **40,831 bytes** at the lowest |
| The same, while sessions start and stop and the screen redraws | ≥ 30 KB | **38,799 bytes** at the lowest |
| A frame's time, p95, in each of the three themes | ≤ 40 ms | **30.4–35.4 ms** |
| Offline rows on the bar, after the Mac stops answering | ≤ 120 s | **72.2 s** |
| The bar joins its Wi-Fi, from BOOT | ≤ 60 s | **7.9 s** |
| A wrong Wi-Fi password refused, from BOOT | ≤ 90 s | **75.5 s** |
| Free in the bar's app partition | ≥ 32 KB | **522,400 bytes**, 26% free |
| A card made → on the bar, an interrupt (p95) | ≤ 2 s | Not measured yet: the end-to-end suite fails above it (`e2e/host_latency_test.go`) |
| `serve`'s memory after an hour of traffic | ≤ 150 MB | Not measured yet: the end-to-end suite fails above it |
| A newcomer, from `brew install` to the first board | ≤ 15 minutes | Not measured yet |
| LLM spend | ≤ $1 a day, by default | Your own: `llm-bar status` shows the ledger |

At 1.0.0 the whole board suite passed in one run. On a Wi-Fi network with several access points on one channel, an access point sometimes drops the bar, or refuses it after a reset, and the bar joins again at its next try ([`docs/hardware.md`](docs/hardware.md)).

## Roadmap

| Version | What | Where it stands |
|---|---|---|
| **v1.0** | **travel-bar**: when to leave, ghost buses, following a bus, triaged disruptions, the brief, ask, the offline fetch, sessions, touch, tube lines and three themes; the setup page, `llm-bar doctor`, Homebrew and the Claude Code plugin | This version |
| A later version | **A tiny model on the bar:** a model of a few million parameters, trained for travel-bar's triage, brief and answer, run on the bar itself when the Mac is off | An experiment, planned |
| A later version | Planned works in the evening brief, rain at leave-by, and voice | Ideas |
| A later version | Firmware updates over Wi-Fi, and a host signed with an Apple Developer ID | Not started |

[`CHANGELOG.md`](CHANGELOG.md) lists what each version changed.

## Develop

| What | Command |
|---|---|
| Every target | `make help` |
| The host's suite (a temp HOME, a fake LLM and a fixture server; never the network) | `make test` |
| The firmware's app core on the host (Unity, a fake clock) | `make host-test` |
| The firmware in the kit's emulator, every screen against its golden | `make e2e` |
| The board image and its size; no credential in it | `make board-build board-size image-check` |
| All of the above but the board's size, in one | `make gate` |
| Lints, vulnerabilities and a security scan | `make lint security` |
| The archive a release holds | `make dist` |
| This README's images, from the goldens: its four screens, `how-it-works.png`, and the social preview, `social-preview.gif` and the `.png` for GitHub's settings (Pillow, macOS's fonts) | `make media` |
| The board checks and measurements (flashes test builds; [`docs/measurements.md`](docs/measurements.md) says what they need) | `LLMBAR_BOARD=1 go test -count=1 -timeout 60m ./tools/measure/...` |

CI runs the host's suite, the linters and govulncheck on macOS, and the firmware's host tests and board build in the pinned ESP-IDF container, on every push and pull request (`.github/workflows/ci.yml`). The emulator's job runs every night, on each tag and by hand. A tag runs `.github/workflows/release.yml`, which builds the published version.

```
cmd/llm-bar/       the one binary: setup, doctor, serve, check, ask, notify, status, provision, …
kit/               the contract every pack and surface builds on: kit/llm, kit/protocol (the NDJSON codec)
core/              the deterministic runtime: signals, the router (CEL policy), cards, the pipeline, config
llm/               the LLM client, the ops (triage, brief, ask), the guards, the ledger and the budget
packs/             tfl, weather and agents: sources, processors, templates, ask's tools, credits
source/            polls, pushes (notify) and schedules
internal/          the SSH link and pairing, the setup page, doctor, the control socket, the fakes, the repository's rules
apps/travel-bar/   travel-bar, in TOML, and its tested models
device/            the bar's firmware (C, ESP-IDF, lcd349-kit)
  main/app/        the app core, host-tested
  main/ui/         the screens and the dot canvas
  main/fetch/      the offline fetch
  main/net/        the SSH link
e2e/               the host end to end, and the firmware in the emulator against its goldens
eval/              the triage eval and its gates
plugin/            the Claude Code plugin: the setup skill and the pack skill (.claude-plugin/ is its marketplace)
contrib/           the Homebrew formula's template, the launchd agent, a Claude Code hook
tools/             the release's packer, checker and formula; the board checks; the README's images
testdata/          recorded TfL and Open-Meteo answers at the example stop, and the screens' scenes
docs/              the guides and the measurements
```

Issues are welcome; pull requests aren't taken yet. This repository is published from a private working copy, one commit per version, so a pull request here can't be merged: [`CONTRIBUTING.md`](CONTRIBUTING.md) says what to send instead.

## Documentation

- [`docs/README.md`](docs/README.md): the docs' index, a line on each.
- [`docs/setup.md`](docs/setup.md): setting up with Homebrew or from a release, station by station along the Setup line, with the terminal's way for each.
- [`docs/llm-bar.md`](docs/llm-bar.md): the guide, with every command, the profile and its places, sessions, the look, secrets and providers, pairing, run at login and what leaves the Mac.
- [`docs/hardware.md`](docs/hardware.md): the board, its power, Wi-Fi, flash and USB.
- [`docs/architecture.md`](docs/architecture.md): the three pieces, how a fact becomes a card, and where the code lives.
- [`docs/protocol.md`](docs/protocol.md): the lines of JSON between the Mac and the bar.
- [`docs/threat-model.md`](docs/threat-model.md): what it defends against, how, and the risks it accepts.
- [`docs/measurements.md`](docs/measurements.md): the board's checks and every measurement.
- [`docs/packs.md`](docs/packs.md), with the plugin's [`llm-bar`](plugin/skills/llm-bar/SKILL.md) skill: writing a pack and an app. The plugin's [`llm-bar-setup`](plugin/skills/llm-bar-setup/SKILL.md) skill sets up the bar.
- [`GLOSSARY.md`](GLOSSARY.md): the terms.
- [`CHANGELOG.md`](CHANGELOG.md): what changed in each version.
- [`CONTRIBUTING.md`](CONTRIBUTING.md): issues, why pull requests aren't taken yet, how to build and test, and what the IDs in comments mean.
- [`CODE_OF_CONDUCT.md`](CODE_OF_CONDUCT.md): the Contributor Covenant.
- [`SECURITY.md`](SECURITY.md): how to report a security problem privately.
- [`THIRD_PARTY.md`](THIRD_PARTY.md): the third-party software and its licences.

## Built with

- [lcd349-kit](https://github.com/MaverickHQ/lcd349-kit), a companion SDK, emulator and test harness for the Waveshare 3.49" board. Everything the firmware does with the hardware goes through it.
- [herdr-pager](https://github.com/MaverickHQ/herdr-pager)'s SSH link, USB pairing and device registry, copied from it.
- [ESP-IDF](https://github.com/espressif/esp-idf) 5.5 and [LVGL](https://lvgl.io) 9.
- [libssh](https://www.libssh.org) 0.12.2 on the bar ([`david-cermak/libssh`](https://components.espressif.com/components/david-cermak/libssh), LGPL-2.1, linked as a separate library), and Go's [`x/crypto/ssh`](https://pkg.go.dev/golang.org/x/crypto/ssh) on the Mac.
- Go, with the [Anthropic Go SDK](https://github.com/anthropics/anthropic-sdk-go), [cel-go](https://github.com/google/cel-go) and [go-toml](https://github.com/pelletier/go-toml); [ESP Web Tools](https://esphome.github.io/esp-web-tools/) for the setup page's flashing.
- [Claude](https://www.anthropic.com/claude) for triage, briefs and answers; the kit can call [MiniMax](https://www.minimax.io/) too.

## Licence

Apache-2.0: see [`LICENSE`](LICENSE). The third-party software it uses, and their licences, are in [`THIRD_PARTY.md`](THIRD_PARTY.md), and every release's archive holds their texts. On the bar, libssh is LGPL-2.1, linked as a separate library: each release carries libssh's source, and if you hand someone a firmware image, hand them this source with it.

Powered by TfL Open Data. Weather data by [Open-Meteo.com](https://open-meteo.com/) (CC BY 4.0). llm-bar isn't affiliated with or endorsed by Transport for London, Open-Meteo, Anthropic, MiniMax, Espressif or Waveshare, and uses no TfL logo or roundel.

Found a security hole? [`SECURITY.md`](SECURITY.md) says how to report it privately.
