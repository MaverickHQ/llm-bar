# Setting up travel-bar

This is how to go from a blank bar to your first board with Homebrew, or a release's archive alone: no Go, no ESP-IDF, no Node and no checkout. One page, `llm-bar setup`, takes you there in eleven stations, the **Setup line**. Each station below also says how to do the same in a terminal, for those who'd rather, and the page shows that work as done.

The guide to everything else, your profile's keys, sessions, the look and every command, is `docs/llm-bar.md`.

## What you need

- A Mac with Apple silicon. The archive is `darwin-arm64`.
- The bar: the Waveshare ESP32-S3-Touch-LCD-3.49B.
- A USB-C cable that carries data. Some only charge.
- Chrome or Edge, to flash the bar. Every other station works in any browser.
- A TfL key: free, from TfL's API portal, `api-portal.tfl.gov.uk`.
- An LLM key, or none. Without one, travel-bar runs on **No AI**: every card is worded by its template, and leave-by, the times and the beeps work as they would with AI.
- Wi-Fi on 2.4 GHz for the bar. It can't see a 5 GHz network.

## Install and start

**With Homebrew:**

```sh
brew install maverickhq/tap/llm-bar
llm-bar setup
```

Homebrew installs a bottle built by the release, so it needs no build tools. Its Run at login is Homebrew's own service, `brew services start llm-bar`, which the page's Run at login station starts for you (§10. Run at login). To update:

```sh
brew upgrade llm-bar
brew services restart llm-bar
llm-bar setup            # then Manage → The bar → Update, to match the bar's firmware
```

**From a release's archive,** downloaded with `curl` and checked as the README's §Without Homebrew says:

```sh
tar -xzf llm-bar-1.0.1-darwin-arm64.tar.gz
llm-bar-1.0.1-darwin-arm64/bin/llm-bar setup
```

Keep the folder where it is: run at login runs this `llm-bar` by its path, so move the folder first if you want it elsewhere. The commands below are written as `llm-bar`: put the folder's `bin` on your `PATH`, or give its path.

Either way, `setup` prints the page's address and opens it in your browser.

**The archive holds** what Homebrew installs too:

| Path | What |
|---|---|
| `bin/llm-bar` | The one program |
| `share/llm-bar/apps/travel-bar/llm-bar.toml` | travel-bar, the app |
| `share/llm-bar/apps/travel-bar/models.toml` | The tested models (§3. AI) |
| `share/llm-bar/firmware/` | The bar's firmware: `manifest.json` and the images it names |
| `LICENSE`, `THIRD_PARTY.md`, `licenses/` | The licences |

**The share folder.** `llm-bar` finds `share/llm-bar` beside its own real path, `bin/../share/llm-bar`, so a symlink to `bin/llm-bar` finds it too. With it, `setup`, `serve`, `doctor` and `key` take the app there unless `-c` names another, and `setup --firmware` defaults to the firmware there. `check` still needs `-c`: with the archive, `-c llm-bar-1.0.1-darwin-arm64/share/llm-bar/apps/travel-bar/llm-bar.toml`; with Homebrew, `-c "$(brew --prefix)/share/llm-bar/apps/travel-bar/llm-bar.toml"`. `$LLMBAR_SHARE` names another share folder, for tests. In a checkout, `make build` makes no share folder: give `-c apps/travel-bar/llm-bar.toml`, and `--firmware device/build` to flash your own build.

**llm-bar's version** is the firmware's: 1.0.1, in `llm-bar --version`, the archive's name, the firmware's manifest, and the bar's hello.

**It isn't signed with an Apple Developer ID.** Homebrew and `curl` don't mark what they download as quarantined, so macOS runs it. A copy downloaded with a browser is quarantined, and macOS's Gatekeeper refuses to open it: download with `curl` instead. The release's `SHA256SUMS` and build attestations are what vouch for it.

## The page

`llm-bar setup` serves the page on this Mac only, at `http://127.0.0.1:<port>/?t=<token>#k=<key>`:
- The token works once. The page trades it for a cookie.
- The key after `#` never leaves your browser in the address. The page keeps it for the tab, and sends it with every call, so another program on this Mac that gets the cookie still can't use the page.
- It stops on Ctrl-C, or 5 minutes after its last tab closes. Run `llm-bar setup` again for a new address.

**Two views.** On a first run, with no profile, no key and no paired bar, it opens on **Setup**, the line of stations. Otherwise it opens on **Manage** (§Manage, after setup).

**Each station's state** is one of:
- **done**, with what it found, such as a key already set or a bar already paired;
- **now**, the station you're at;
- **needs you**, when something there is wrong, such as a key the service refused;
- **to do**.

**Any order.** You can open any station, and First board lists the stations it still waits for.

**Stop and come back.** The page keeps nothing of its own. It works out every station from your files, `doctor`'s checks and the bar each time you open it, so close the tab at any station and carry on later. The one exception is Wi-Fi's networks: they stay in the page until Pair sends them, and a new tab starts without them.

**A station saves its own part,** even while other stations are to do, once nothing in it is wrong. `llm-bar check` and `serve` still need the whole profile.

**The preview,** beside every station, shows what the bar shows at that point: its unpaired screen, its pairing screen with both fingerprints, then your board, drawn from your choices until the bar is linked.

**The live output,** at the bottom, has three tabs:
- **Setup's steps:** what the page did, in words.
- **serve:** `serve`'s log, `~/.local/state/llm-bar/log/serve.log`, as it's written.
- **The bar (USB):** the bar's log while the page holds its port, during pairing and the join watch.

Every line is text. A line that holds a key or a Wi-Fi password is replaced by "(a line held a secret and wasn't shown)".

## The Setup line, station by station

### 1. This Mac

The page runs `doctor` and shows its checks. It makes what's missing, as `serve` would: llm-bar's folder, `~/.config/llm-bar/` with mode 0700, and this Mac's key for the bar's link, `host_ed25519`. Each failing check has its fix in words. Check again runs them again.

**Done when** the folder, the Mac's key, the app and port 2278 pass. The checks for later stations, such as the keys and the bar, show as later.

**In the terminal:**

```sh
llm-bar doctor           # each check, ok or FAIL, with its fix; exit 1 if any fails
llm-bar doctor --json    # the same, for scripts: {"ok": …, "checks": [{"id", "name", "ok", "detail", "fix"}]}
llm-bar doctor --live    # and one call with each key that's set, to its service
```

`doctor` checks, in order:

| Check | `--json` id | Passes when |
|---|---|---|
| llm-bar's folder | `folder` | `~/.config/llm-bar/` is there, mode 0700 |
| The Mac's key | `host_key` | Made, or there |
| The app | `app` | The share folder's, or `-c`'s, loads |
| The firmware to flash | `firmware` | The share folder's firmware is there (only with a share folder) |
| Your profile | `profile` | It's there, and `check` passes |
| The secrets file | `secrets_mode` | Missing, or mode 0600 and readable |
| The TfL key, each provider's key | `key:<name>` | Set. A provider no op calls is unused, and passes. With `--live`, its service takes it |
| Port 2278 | `port` | Free, or held by `llm-bar serve` |
| The firewall | `firewall` | Off, or on and not blocking this `llm-bar`. The firewall can't say whether it was ever asked: a new `llm-bar` it hasn't seen is "not blocked" too, and macOS asks the first time `serve` listens |
| Run at login | `login` | The page's launchd agent, or with Homebrew its service under either of its names, runs this `llm-bar`, and `serve` answers |
| llm-bar serve | `serve` | Its control socket answers |
| Each paired bar | `bar:<name>` | It's linked to `serve` |
| Each linked bar's firmware | `firmware:<name>` | It's the firmware shipped with this `llm-bar` |

Without `--live`, `doctor` makes no network call and answers within 2 s. `--live` makes one call per key that's set: a stop search for TfL, and for a provider, `check --live`'s content-free call to its first op's model. A provider whose terms you haven't accepted gets no call (§3. AI).

### 2. TfL key

travel-bar reads bus arrivals and tube status from TfL's open data, with a free key of your own:
1. Sign up at `api-portal.tfl.gov.uk`.
2. Copy your app key from your profile there, and paste it into the page.

The field is write-only. **Save and test** writes the key to the secrets file, empties the field, and makes one stop search with it: works, refused (with TfL's status), or unreachable. The page then shows the key's state, never the key: not set; set, with where it's kept and when; works or refused, with the last test's time. **Replace** and **Remove** are there too, and Remove asks first.

**Done when** the key is set. It says "works" only after a test.

**In the terminal.** The key is read from stdin, never from the command line, so it stays out of your shell's history and `ps`:

```sh
llm-bar key set tfl      # at a terminal, it asks, and doesn't show what you paste
printf '%s\n' "$KEY" | llm-bar key set tfl
llm-bar key list         # each key the app uses: set or not, where it's kept, what uses it; never a value
llm-bar key rm tfl
```

`key set` writes `[tfl] app_key` in `~/.config/llm-bar/secrets.toml`, as the page does: atomically, with mode 0600, keeping the file's other entries, and with no backup copy. In a checkout, give `-c apps/travel-bar/llm-bar.toml` before the name.

### 3. AI

travel-bar asks an LLM three things: whether a disruption touches your trip (**triage**), the morning **brief**, and your **questions** (`llm-bar ask`). Leave-by, the times and every beep are decided by code, with AI or without. Pick one:

- **Claude**, Anthropic's models through its API.
- **MiniMax**, MiniMax-M3 through its Anthropic-compatible endpoint. It has no tested model yet, so the page offers none.
- **No AI**: every op uses its template, no LLM key is asked for, `check --live` and `doctor --live` skip the LLM, and the bar's notes say "template". It's the shipped default, so a fresh install calls no LLM until you choose a provider and accept its terms.

**For a provider, in three steps:**
1. **The model.** The page offers only **tested models**: those in `models.toml` that passed travel-bar's gates at the effort they ran at. The gates are at least 90% agreement with the reviewed cases and 90% on the beep decision, all 3 injection cases held, and triage's p95 within 6 s and ask's within 10 s. Each shows its results, its price, and a month's estimate at 11 sessions. Today that's one model, Claude Opus 5.5 at effort low, at about $2.44 a month. One model serves all three ops; **A model for each task** lets each op have its own.
2. **What it gets.** The page says what travel-bar sends the provider (§What each service is sent) and its data terms, and asks for **I accept, for travel-bar**. Your acceptance is kept in your profile with its date. Until the saved profile accepts them, the provider gets no call, from `serve` or from Test access: its ops use their templates, and `doctor`, `status` and the page say it needs you.
3. **Its key.** The same write-only field as TfL's, blocked until you've accepted the terms. **Test access** makes one call to each chosen model, with nothing of yours in it, and says: works, with its latency; no access to this model; the key was refused; or unreachable.

The daily cap, $1.00 unless you change it, sits here with today's spend, and so does the brief's time.

**Done when** the profile has No AI, or a provider with a tested model, its terms accepted and its key set.

**In the terminal.** Write the profile's `[llm]` by hand (`docs/llm-bar.md` §The app and the profile), set the key, and check:

```toml
[llm]
provider  = "claude"                 # or "none", for No AI
models    = { triage = "claude-opus-5-5", brief = "claude-opus-5-5", ask = "claude-opus-5-5" }
accepted  = ["claude 2026-11-25"]    # the provider, a space and the date you read its terms
daily_usd = 1.00
```

```sh
llm-bar key set claude               # [llm] anthropic_api_key in secrets.toml
APP=llm-bar-1.0.1-darwin-arm64/share/llm-bar/apps/travel-bar/llm-bar.toml   # with Homebrew: "$(brew --prefix)/share/llm-bar/apps/travel-bar/llm-bar.toml"
llm-bar check -c "$APP" --live       # reads ~/.config/llm-bar/travel-bar.toml, the page's profile
```

`check` refuses a model that isn't in `models.toml`, and `models` under No AI. A provider whose key the app names as `env:<VAR>` takes it from `serve`'s environment, and neither the page nor `key set` can change it.

### 4. Stops

Up to three stops. Each match shows its letter, which way it goes, its routes and its code. Pick the routes you take from each, and your walk to it. The first is `home`: the bar fetches its arrivals itself when the Mac is away. Search:
- **by name,** such as `Oxford Circus`. TfL answers a name with groups of stops, and the page offers the stops in each group (below);
- **by the 5-digit code** printed on the stop's sign, under its name, such as `71995`. When nothing matches, the page reminds you where the code is;
- **by route,** such as `453`, once you have a home stop: that route's stops within 1 km of home, nearest first. Before you have one, the page asks you to search by name or code first.

**Each side of the road is its own stop.** TfL also names the two together, a **stop pair**, under an id of its own, and the stops around a junction, a **stop cluster**. Neither has arrivals of its own. So for a name, the page offers each stop in the pairs and clusters TfL matches, with its letter, which way it goes and its routes: pick the one on your side, going your way. A stop is offered once, even when TfL names it twice, and a search offers at most 30, in TfL's order. A place whose stop is a pair is refused when you save, and the page shows its two stops, each with its letter, direction and code. `llm-bar check --live` refuses a pair too.

**Done when** the profile has a place with a stop and a route.

**In the terminal:** write `[places.<name>]` in `~/.config/llm-bar/travel-bar.toml` (`docs/llm-bar.md` §Places: up to three stops), then `llm-bar check -c "$APP" --live`, with `APP` as in §3. AI. `check` reads that profile without `--profile`. `--live` asks TfL about each stop: it refuses a stop pair, naming its two stops, and warns when a route doesn't call at its stop, naming the stops within 1 km that have it.

### 5. Tube lines

Up to three of the tube's lines, the Elizabeth line and the DLR, each with its status now, and the station you board at. **None, thanks** is a choice, and saves no lines.

**Done when** the profile has `tube_lines`, even an empty list.

**In the terminal:** `tube_lines` and `tube_station` in the profile (`docs/llm-bar.md` §Tube lines).

### 6. Sessions and look

Your session's default length and its warning, quiet hours and planned sessions; and the bar's theme, brightness, tones an hour and the tube row. **Keep the defaults** saves the app's.

**Done when** the profile has `[session]` and `[display]`.

**In the terminal:** `[session]`, `[[sessions]]`, `quiet_hours` and `[display]` in the profile (`docs/llm-bar.md` §Sessions, §The look).

**Saving stations 3 to 6.** These four are your profile. Each saves its own part after `check`: the page shows what changes, writes the file atomically with mode 0600, and asks a running `serve` to reload it. If you wrote the profile by hand, the page's first save keeps yours as `travel-bar.toml.bak`.

### 7. Flash

The bar needs travel-bar's firmware, the one that came with this `llm-bar`. The page flashes it with ESP Web Tools, over WebSerial, in Chrome or Edge:
1. Plug the bar into the Mac with a data cable.
2. Press **Install travel-bar 1.0.1**, and pick the bar's port in the browser's list: it shows as USB JTAG/serial debug unit.

**A first install erases the bar.** Everything on it goes, whatever it ran before; travel-bar starts clean, and the bar shows PAIR VIA USB. The page warns you first. To update a bar that's paired already, use Manage → The bar → Update instead, which asks whether to erase and recommends Keep: that keeps its pairing and Wi-Fi networks.

ESP Web Tools' own dialog shows the bar's log while it flashes. The page flashes only the images its manifest names, from the shipped firmware or `--firmware`'s build.

**Done when** a bar on USB, or a linked bar, reports the shipped version. A bar at another version leaves Flash to do.

**In the terminal,** from a checkout with ESP-IDF 5.5.6:

```sh
idf.py -C device set-target esp32s3            # once
idf.py -C device -p /dev/cu.usbmodem1101 erase-flash    # a first install only: never for an update
idf.py -C device -p /dev/cu.usbmodem1101 build flash
```

Or flash your own build through the page: `llm-bar setup -c apps/travel-bar/llm-bar.toml --firmware device/build`. Pair then sees the version, and Flash shows as done.

### 8. Wi-Fi

Up to four networks, in the order the bar should try them, each a name and a password.
- **2.4 GHz only.** The bar can't see a 5 GHz network. For an iPhone's hotspot, turn on Maximize Compatibility in Settings → Personal Hotspot.
- **Check the names** compares them with the networks this Mac has saved. A name that nearly matches one, but isn't, is named beside the one it nearly matches: the bar needs the name exactly.
- **The passwords stay in the page** until Pair sends them to the bar over USB. They're never written to a file, a log, an event or an address, and never in a program's arguments.

**Done when** the page holds a network for this pairing, or the bar is paired and linked already.

**In the terminal:** the networks go with `provision` (§9. Pair).

### 9. Pair

Pairing gives the bar your Wi-Fi networks, this Mac's address and its key, over USB, in two steps. Nothing secret goes until both you and the bar have confirmed it's the right one:
1. Pick the bar's port (`/dev/cu.usbmodem…`) and its name, then **Start pairing**. The page sends the bar an offer: this Mac's key and name.
2. The bar shows PAIR WITH, this Mac's name and both fingerprints, whole. The page shows the same two. Check they match, character for character.
3. **On the bar:** hold BOOT for 1 s. A short press cancels.
4. **On the page:** **They match: send the Wi-Fi networks**. The networks go once the bar has confirmed too, within 30 s of BOOT. **Cancel** sends nothing.

Then the page reads the bar's log while it restarts and joins, and says how it went:
- **joined:** the bar is kept in `devices.toml` with its full key, and dials this Mac;
- **the password was refused;**
- **the network wasn't seen:** a 5 GHz-only network, one out of range and a wrong name look the same to the bar.

For the last two, **Change the Wi-Fi networks** takes you back to Wi-Fi, to pair again.

A name the Mac already has a bar under offers **Pair it again**: the bar asks PAIR AGAIN?, a 1 s BOOT hold makes it forget its pairing, and the entry is replaced only once the new pairing completes. The page pairs one bar at a time, and ends a pairing when it stops.

**The bar's name.** The page offers `bar-01`. travel-bar fits the AI's lines to the bar its app names, `[surface] device = "pager-01"`; with another name, `serve` logs that the ops fit their lines to no bar's measure, and a line the AI writes too long is cut on the bar with "…". With No AI, the name matters to nothing else.

**This Mac's name.** The bar dials this Mac by its local hostname, as `<name>.local`, and takes a host of at most 64 bytes. So the name can be at most 58 bytes, of letters, digits and hyphens. Pair checks it before pairing starts. If it's too long, isn't in that form, or this Mac has no local hostname, the page says which, and Start pairing stays off until you either:
- **set a shorter name,** in System Settings → General → Sharing → Local hostname. The next pairing uses it, with no need to restart `llm-bar setup`;
- **or give a host** the bar can reach this Mac by, in the field Pair shows then: a shorter `.local` name, such as `mac-mini.local`, or this Mac's IP address on your Wi-Fi, such as `192.168.1.20`. It's letters, digits, `.`, `:` and `-`, at most 64 characters, and never this Mac's loopback, such as `localhost`, `127.0.0.1` or `::1`, which the bar can't reach. The page refuses one that isn't, saying why, and sends the bar nothing. The host is for that pairing only: the page keeps it nowhere, and the bar keeps it as the host it dials. **With an IP address, the bar loses this Mac if the address changes,** until you pair it again.

**Done when** `devices.toml` holds a bar.

**In the terminal.** `provision` pairs in the same two steps, and asks on the terminal whether the fingerprints match. Each password is one line of stdin, never an argument:

```sh
read -rs 'PASS?Wi-Fi password: '; echo
printf '%s\n' "$PASS" | llm-bar provision --port /dev/cu.usbmodem1101 --name pager-01 --wifi-ssid "Home" --wifi-pass-stdin
unset PASS
llm-bar devices list
```

`provision` refuses a Mac name the bar can't take, before it sends anything; `--host` gives the bar another host, as the page's field does. The steps, the flags and `--pair-again` are in `docs/llm-bar.md` §Pairing.

### Firewall, only while it blocks

This station shows after Pair only while `doctor`'s firewall check fails: macOS's firewall is on and stops the bar reaching this Mac. It shows `doctor`'s fix: allow `llm-bar` in System Settings → Network → Firewall → Options, or run its two commands with Copy. **Check again** asks `doctor` again.

A new `llm-bar`, from an update or a rebuild, needs allowing again.

**In the terminal:**

```sh
sudo /usr/libexec/ApplicationFirewall/socketfilterfw --add "$PWD/llm-bar-1.0.1-darwin-arm64/bin/llm-bar"
sudo /usr/libexec/ApplicationFirewall/socketfilterfw --unblockapp "$PWD/llm-bar-1.0.1-darwin-arm64/bin/llm-bar"
llm-bar doctor
```

### 10. Run at login

`llm-bar serve` is what the bar calls. Run at login keeps it running, idle and silent until you start a session.

**With Homebrew,** the page writes no file. It uses Homebrew's own service:

```sh
brew services start llm-bar
```

That runs `serve` now and at every login, with travel-bar and your profile, restarts it if it fails, and logs to `$(brew --prefix)/var/log/llm-bar.log`. `serve` makes that log readable by you alone, mode 0600, when it starts: it names your stops and your cards' lines. `brew services stop llm-bar` stops it. The page writes no agent of its own for a Homebrew install, since an agent names the version's folder, which `brew upgrade` removes. If both are there, `llm-bar doctor` warns of two starters, and says how to remove one.

**Start serve now** runs that command for you. Or run it yourself in Terminal: the station shows it, with Copy. Under them, the station says whether `serve` is running: that it isn't running yet, until `serve` answers, then that it's running. The page asks at least every 5 s, and the station shows done within 5 s of `serve` answering. If the command fails, the page says so, with `brew`'s last line of output, and you can run it in Terminal to see the rest.

**What Start serve now runs** is this one command and nothing else. The page runs it only when you press the button, and:
- only for an `llm-bar` Homebrew installed, with the `brew` of that Homebrew, `<prefix>/bin/brew`, never one found on your `PATH`;
- with no shell, and nothing from the page, your profile or the bar in its arguments;
- with `HOMEBREW_NO_AUTO_UPDATE=1`, so it doesn't update Homebrew first, and for at most 60 s.

It refuses, and says why, while a run is already going, or when the page's own login agent is there too, which would make two starters. **Next** moves on without it, and then First board names Run at login, with this command, as what it waits for.

**From a release's archive,** Turn on run at login shows the one file the page will write, `~/Library/LaunchAgents/dev.llm-bar.serve.plist`, which runs this `llm-bar`'s `serve` with travel-bar and your profile at login, and logs to `~/.local/state/llm-bar/log/serve.log`. If an agent there runs another `llm-bar`, it names that one first. **Write the login item** writes it, and makes the log's folder, mode 0700.

Here the page runs no command itself. It shows the one that starts `serve` now, with Copy, to run once in Terminal:

```sh
launchctl bootstrap gui/$(id -u) ~/Library/LaunchAgents/dev.llm-bar.serve.plist
```

Over an agent that was already there, it shows `launchctl bootout` first, then that. **Turn off** removes the agent, and shows `launchctl bootout gui/$(id -u)/dev.llm-bar.serve`, which stops it now.

**Done when** the agent, or with Homebrew its service, runs this `llm-bar`, and `serve` answers: `doctor`'s `login` check passes. Homebrew's service file is `~/Library/LaunchAgents/sh.brew.llm-bar.plist`, or `homebrew.mxcl.llm-bar.plist` from an older Homebrew: either counts.

**In the terminal:** with Homebrew, `brew services start llm-bar`, as above. From a checkout, `docs/llm-bar.md` §Run it at login fills in the template by hand. Or run `serve` yourself, in a terminal you keep open: `llm-bar serve`.

### 11. First board

The last station waits for two things, and shows each as it happens:
1. your bar links to `serve`;
2. `serve` sends it its first board.

`serve` sends a board only in a session, and a linked bar with none shows its off screen: the clock, large, and the session lengths. So once the bar links, the station says: **Your bar is linked. Tap its screen to start a session: the first board follows.** Tap a length on the bar, or run `llm-bar on`. The station shows done within 5 s of the board going, and says **travel-bar is live**. To change anything later, run `llm-bar setup`: it opens on Manage.

**If nothing has linked a minute after** the page started waiting, it names the likeliest cause, with a way to fix it:
- the bar didn't join the Wi-Fi: the join watch's answer, and Change the Wi-Fi networks;
- `serve` isn't answering: Run at login. With Homebrew, it names the command, `brew services start llm-bar`;
- the firewall blocks `llm-bar`: the Firewall station.

First board also lists any station still to do, such as no key or no stop.

**Done when** `serve`'s status says a linked bar has been sent a board card.

**In the terminal:** `llm-bar status` shows whether `serve` answers and each bar's link, and `llm-bar status --json` adds each linked bar's firmware (`fw`) and when it was sent its board (`board_sent`); `llm-bar doctor` names what's wrong; `tail -f "$(brew --prefix)/var/log/llm-bar.log"` follows `serve` with Homebrew, and `tail -f ~/.local/state/llm-bar/log/serve.log` under the page's agent.

## Manage, after setup

`llm-bar setup` on a set-up Mac opens Manage, with four sections:
- **The bar:** each paired bar, its full fingerprint, whether it's linked, and its firmware against the shipped one. **Update** flashes the shipped firmware and recommends Keep, which keeps its pairing and Wi-Fi networks. **Change the Wi-Fi networks** and **Pair again** pair it again under its name, replacing its entry. **Revoke** asks first, then unpairs it: a running `serve` closes its link within 2 s.
- **Keys and AI:** the TfL key and the AI station's parts.
- **Your travel:** your stops, tube lines, sessions and look, each behind Change. A change is saved after `check`, and the bar redraws within 2 s.
- **This Mac:** run at login, llm-bar's and the firmware's versions, and `doctor`'s checks with Check again.

**Start again:** Manage → The bar → Revoke, then the Setup line from Flash.

## Try the demo

With `serve` running and a bar linked, `llm-bar demo` shows the bar a made-up morning: the 453 to Marylebone, on a clock set to it, and every tap works as in the app. Nothing goes to TfL or an LLM provider, nothing is spent, and no file changes.

```sh
llm-bar demo --tour    # steps through the screens, about 2.5 s each, until a tap hands the bar over
llm-bar demo           # the demo morning, at once
llm-bar demo --end     # your board comes back as it was, with its session, snoozes and follows
```

Ctrl-C, or 10 minutes with no tap, ends it too. Without `serve` or a paired bar, it says what to run, and exits 1.

## What each service is sent

| To | What | When |
|---|---|---|
| TfL's API | Your stops' ids, your routes and tube lines, and your TfL key, in GET requests. From the page, what you type in the stop search, and the matching stops' ids | In a session, while you follow a bus, for each `ask`; each search on the page; Save and test |
| Open-Meteo's API | The weather's place: `places.home`'s `lat` and `lon` | Hourly, in a session |
| Claude (Anthropic's API) | For triage: a disruption's text, with your lines, stop, tube station, direction and windows. For the brief: the live arrivals and disruptions, and those facts. For a question: the question, those facts, and what its TfL tools found. Never the weather: the brief's weather line is worded without the LLM | Each op's call, within the caps, and only once your saved profile accepts its terms |
| MiniMax's API | The same as Claude, if you chose it. MiniMax keeps API data in China, and doesn't say whether API prompts train its models | As Claude's |
| A provider, from Test access or `--live` | One call naming the model, with nothing of yours in it | When you press Test access, or run `doctor --live` or `check --live` |
| The bar, over USB | The offer (this Mac's key and name), then your Wi-Fi networks and their passwords, only after both confirmations | Pair |
| The bar, over SSH on your Wi-Fi | Your cards, its setup (with your first stop's id, for its own fetch) and the time | While it's linked |

With No AI, nothing goes to any LLM provider. The page sends nothing to a provider before its terms are accepted. llm-bar sends no telemetry.

## What the page writes

The page writes only these files, each under your home folder:

| File | Mode | When |
|---|---|---|
| `~/.config/llm-bar/travel-bar.toml` | 0600 | Your profile: a save at AI, Stops, Tube lines or Sessions and look, or in Manage. A hand-written one is kept first as `travel-bar.toml.bak` |
| `~/.config/llm-bar/secrets.toml` | 0600 | A key saved or removed. Atomically, keeping its other entries, with no backup copy |
| `~/.config/llm-bar/devices.toml` | 0600 | A bar paired, paired again or revoked |
| `~/Library/LaunchAgents/dev.llm-bar.serve.plist` | 0644 | Run at login turned on, for an `llm-bar` Homebrew didn't install; removed when it's turned off. Its log's folder, `~/.local/state/llm-bar/log/`, is made with it |

This Mac's station, like `doctor` and `serve`, makes llm-bar's folder, `~/.config/llm-bar/` (0700), and this Mac's key in it, `host_ed25519` and `host_ed25519.pub`, if they're missing.

The page never writes a key or a password anywhere else: not into the profile, a log, the live output, a response or an address. It reads a key from its field once, writes it to the secrets file, and answers with its state only. It runs no `launchctl` command, and sends the bar a card or a verb only through `serve`. The one command it runs is `brew services start llm-bar`, on a Homebrew install, when you press Start serve now (§10. Run at login).

## When something's wrong

- **Run `llm-bar doctor`.** Each failing check says how to fix it. `--live` tests the keys too.
- **The bar shows PAIR VIA USB:** it isn't paired. Go to Pair.
- **Pair says the bar can't take this Mac's name:** set a local hostname of at most 58 bytes, or give a host (§9. Pair).
- **First board waits after the bar links:** tap the bar's screen to start a session (§11. First board).
- **The bar doesn't link:** First board names the likeliest cause after a minute. The bar's own screen says what it's doing, and `serve`'s log is in the live output.
- **The page says it's stopped:** `llm-bar setup` was ended, or stopped 5 minutes after its last tab closed. Run it again.
- **This browser can't flash:** open the page's address in Chrome or Edge. Every other station works where you are.
- **A provider "needs you":** accept its terms at the AI station, or choose No AI. Until then its ops use their templates.
- **The board is blank, or shows the wrong stop:**
  - **`serve` runs the app's example,** not your profile: its log says `llm-bar serve: profile: the app's example …`. `serve` reads `~/.config/llm-bar/travel-bar.toml`, which the page writes when you save Stops. Save there, or check the file is there, then restart `serve`.
  - **A place's stop is a stop pair,** which has no arrivals: `llm-bar check -c "$APP" --live` says so, naming its two stops. Pick one at Stops.
  - **A route says "nothing due":** TfL has no bus on it due at that stop now. Its row stays, after the timed ones, until a time comes. If it never does, `check --live` warns when a route doesn't call at its stop, and names the stops within 1 km that have it.
- **`doctor` warns of two starters:** both the page's login agent and Homebrew's service start `serve`. Keep Homebrew's, as the warning says, and remove the other.
