---
name: llm-bar-setup
description: Set up travel-bar, llm-bar's TfL bus pager on the Waveshare ESP32-S3-Touch-LCD-3.49B, on a Mac, and find out why it isn't working. Use when someone wants to install, set up, update or fix travel-bar or llm-bar on a Mac (`brew install maverickhq/tap/llm-bar`, `brew services`, `llm-bar setup`); when `llm-bar doctor` reports a problem; when the bar won't link, the firewall blocks it, two things start `serve`, or the board is blank, shows the example's stop instead of theirs, or says "nothing due". For writing a pack or an app, use the llm-bar skill.
---

# Setting up travel-bar

travel-bar is a bus pager. The bar, a 640 × 172 screen with two buttons, sits on a desk and says when to leave for the bus. The Mac runs `llm-bar serve`, which polls TfL's arrivals for the person's stops. The bar dials the Mac over the person's Wi-Fi and draws the board `serve` sends it. An LLM may word the briefs and answers, or none (**No AI**). Code decides the times, the leave-by and every beep.

What the person needs:
- a Mac with Apple silicon;
- the bar, a Waveshare ESP32-S3-Touch-LCD-3.49B, and a USB-C cable that carries data (some only charge);
- Chrome or Edge, to flash the bar (every other step works in any browser);
- a free TfL key, from `api-portal.tfl.gov.uk`;
- an LLM key, or none: No AI is the default, and the board, leave-by and beeps work without one;
- Wi-Fi on 2.4 GHz for the bar, which can't see a 5 GHz network.

## When to use this skill

- Someone wants travel-bar on their Mac: installing, a first setup, or an update.
- `llm-bar doctor` fails a check, or the person pastes its output.
- The bar doesn't link, its board stays empty, it shows the example's stop, or a row says "nothing due".
- Questions about Homebrew's service, run at login, the firewall or the bar's firmware.

For writing a pack, an app or its `llm-bar.toml`, use the **llm-bar** skill instead.

## Rules

- **Keys and passwords never go through the chat.** Never ask for a key, a token or a Wi-Fi password in the chat, and never write one into a command, a file or a reply. If one turns up in the chat anyway, don't use it: say it should be replaced at its service, then set again on the page.
  - **A key** (TfL's, or a provider's): the page's write-only field, at the TfL key or AI station; or `llm-bar key set tfl` in the person's own terminal, which reads it from the keyboard without showing it. `llm-bar key list` shows which are set, never a value.
  - **A Wi-Fi password:** only to the bar, through the page's Wi-Fi and Pair stations.
  - **The secrets file,** `~/.config/llm-bar/secrets.toml`, is the person's: never read it, print it or edit it. `doctor`'s `secrets_mode` and `key:<name>` checks say all there is to know.
- **The person runs `sudo` themselves**, in their own Terminal, where it asks for their password. Show the command; don't run it.
- **The setup page is the way in.** For anything missing, send the person to `llm-bar setup` rather than editing their files: the page checks each change before it saves it. Their profile, `~/.config/llm-bar/travel-bar.toml`, holds their stops, which say where they live and travel: keep its contents out of anything that leaves the Mac.
- **Never erase the bar's flash for an update.** Only a first install erases it.

## 1. Install

```sh
brew install maverickhq/tap/llm-bar
brew services start llm-bar
```

- The first line installs `llm-bar` with its share folder: travel-bar, the app, and the bar's firmware. `llm-bar --version` prints the version, which is the firmware's too.
- The second runs `llm-bar serve` now and at every login, logging to `$(brew --prefix)/var/log/llm-bar.log`. Until the person has a profile, `serve` runs the app's example and its log says so (§5). That's expected.
- **To update:** `brew upgrade llm-bar`, then `brew services restart llm-bar`. A new `llm-bar` needs allowing through the firewall again if it's on (§4), and `llm-bar doctor` says whether the bar's firmware needs the update: Manage → The bar → Update on the page, choosing Keep, which keeps the bar's pairing and Wi-Fi.
- **Without Homebrew,** the release's archive works the same way: `https://github.com/MaverickHQ/llm-bar/blob/main/docs/setup.md`.

## 2. The setup page

```sh
llm-bar setup            # prints the page's address and opens it in the browser
```

It finds travel-bar in Homebrew's share folder, so it needs no flags. It serves the page on this Mac only, and stops on Ctrl-C or 5 minutes after its last tab closes: run it again for a new address. On a first run it opens on the **Setup line**; after that, on **Manage**. Each station's state comes from the files and the bar, so the person can stop and come back, and work done in a terminal shows as done.

The stations, in order:
- **1. This Mac:** `doctor`'s checks. It makes llm-bar's folder and the Mac's key for the bar's link if they're missing.
- **2. TfL key:** the write-only field, with Save and test.
- **3. AI:** a provider with a tested model, its terms accepted and its key; or No AI, the default.
- **4. Stops:** up to three. Search by name, by the 5-digit code printed on the stop's sign under its name, or by a route such as `453` once there's a home stop (that route's stops within 1 km of home). A name search offers the single stops in the stop pairs and clusters TfL matches, each with its letter and which way it goes: the person picks the one on their side. The page refuses a stop pair (§5).
- **5. Tube lines** and **6. Sessions and look:** "None, thanks" and "Keep the defaults" are choices too.
- **7. Flash,** in Chrome or Edge, with the bar on USB. A first install erases the bar; an update keeps its pairing.
- **8. Wi-Fi:** up to four networks, 2.4 GHz only. For an iPhone's hotspot, turn on Maximize Compatibility.
- **9. Pair:** the bar and the page each show both fingerprints. The person checks they match, holds BOOT on the bar for 1 s, then sends the Wi-Fi networks. The page then says whether the bar joined. The bar dials the Mac by its local hostname, which can be at most 58 bytes, of letters, digits and hyphens: for a longer name, or one in another form, the page says so before pairing and offers two ways on. Either the person sets a shorter name in System Settings → General → Sharing → Local hostname, or gives a host the bar can reach the Mac by, such as the Mac's IP address, in the field Pair shows. With an IP address, the bar loses the Mac if the address changes.
- **Firewall:** shown only while macOS's firewall blocks `llm-bar` (§4).
- **10. Run at login:** for a Homebrew install, the page shows `brew services start llm-bar` with Copy, and a **Start serve now** button that runs it; done in §1 already if the person ran it then. The station says whether `serve` is running, and turns done within 5 s of it answering. If the button fails, the page shows `brew`'s last line: the person can run the command in their Terminal to see the rest. The page writes no launch agent of its own on a Homebrew install.
- **11. First board:** it waits for the bar to link and get its board. `serve` sends a board only in a session, so once the bar links, the page says to tap the bar's screen to start one: a tap on a session length on the bar, or `llm-bar on`. Then it says travel-bar is live. If nothing links within a minute, it names the likeliest cause; with `serve` not answering on a Homebrew install, that's Run at login, with `brew services start llm-bar`.

## 3. Check with `doctor`

```sh
llm-bar doctor           # each check, ok or FAIL, with its fix; exit 1 if any fails
llm-bar doctor --json    # {"ok": bool, "checks": [{"id", "name", "ok", "detail", "fix"}]}
```

Read the JSON, not the text. Every failing check has a `fix`, in words the person can follow: pass it on as it is. Make no check of your own beside it, and don't guess at one it doesn't make. The ids, in order: `folder`, `host_key`, `app`, `firmware`, `profile`, `secrets_mode`, `key:<name>` (`key:tfl`, `key:claude`, …), `port`, `firewall`, `login`, `starters` (only when two things start `serve`, below), `serve`, `bar:<name>`, `firmware:<name>`.

Without `--live`, `doctor` makes no network call. `llm-bar doctor --live` also calls each key's service once, so run it only with the person's say-so: it uses their keys.

**Homebrew's service file** is `~/Library/LaunchAgents/sh.brew.llm-bar.plist` from today's Homebrew, or `~/Library/LaunchAgents/homebrew.mxcl.llm-bar.plist` from an older one; `doctor`'s `login` check takes either. On a Homebrew install with neither, `login` fails, and its fix is `brew services start llm-bar`.

**Two things starting `serve`.** If both Homebrew's service (either name) and the page's own run at login (`~/Library/LaunchAgents/dev.llm-bar.serve.plist`, from an archive install) are set, `doctor` warns, under `starters`, naming both. The page's Start serve now refuses then too. Only one `serve` can hold port 2278. For a Homebrew install, keep Homebrew's: turn off the page's on Manage → This Mac → Run at login, then stop it now with `launchctl bootout gui/$(id -u)/dev.llm-bar.serve`.

## 4. The firewall

When macOS's firewall is on, it can stop the bar reaching `serve`. `doctor`'s `firewall` check says whether it does. When it fails, its fix gives two ways:
- System Settings → Network → Firewall → Options: allow `llm-bar`;
- or two commands, with this `llm-bar`'s own path, for the person to run in their Terminal:

```sh
sudo /usr/libexec/ApplicationFirewall/socketfilterfw --add <the path doctor names>
sudo /usr/libexec/ApplicationFirewall/socketfilterfw --unblockapp <the path doctor names>
```

Then `llm-bar doctor` again. "Block all incoming connections" must be off. Each `brew upgrade` installs a new `llm-bar`, which needs allowing again. If the firewall has never been asked about this `llm-bar`, macOS asks the first time `serve` listens: choose Allow.

## 5. When the board is blank

Work down this list; the first that fails is usually the cause.

1. **Is the bar linked?** `llm-bar status` shows whether `serve` answers, and each bar's link. If it isn't linked, `llm-bar doctor` names why: `serve`, `firewall` or `bar:<name>`. The bar's own screen says what it's doing; PAIR VIA USB means it isn't paired (the page's Pair station).
2. **Is a session on?** travel-bar polls only in a session. Without one, the bar shows the off screen: a large clock and the session lengths. Tap a length on the bar, or run `llm-bar on`. `llm-bar status --json` gives `session: {on, started, ends}`.
3. **Is `serve` running the person's profile?** With no `--profile`, `serve` uses `~/.config/llm-bar/travel-bar.toml` if it's there, and the app's example if not. Its log names which when it starts: `llm-bar serve: profile <path>`, or `llm-bar serve: profile: the app's example ([profile] in <app>); run llm-bar setup to make your own`. The log is `$(brew --prefix)/var/log/llm-bar.log` under Homebrew's service, or `~/.local/state/llm-bar/log/serve.log` under the page's run at login. On the example, the board shows the example's stop, not theirs: make the profile on the page (the Stops station), then `brew services restart llm-bar`.
4. **Does the stop give arrivals?** A stop id typed by hand may be a **stop pair**: one id for the stops on both sides of a road, which has no arrivals of its own. Check the profile against TfL (one call to TfL for each stop, and one to the AI provider, if there is one, with nothing of theirs in it):

   ```sh
   APP="$(brew --prefix llm-bar)/share/llm-bar/apps/travel-bar/llm-bar.toml"
   llm-bar check -c "$APP" --live
   ```

   `check --live` refuses a stop pair, naming its stops, each with its direction and the 5-digit code on its sign. The person picks the one on the side they board, on the page's Stops station, which refuses a pair the same way. A route that doesn't call at its stop gets a warning, naming the stops within 1 km where it does.
5. **A row says "nothing due".** `<route> · nothing due` means TfL has no prediction for that route at that stop just now: a quiet route, not a fault. These rows come after the rows with times, within the board's three, and a time replaces one within a poll, 30 s. If a route says nothing due all day, check it with step 4.

If none of these finds it, `llm-bar doctor` with the person, and `serve`'s log, followed with `tail -f "$(brew --prefix)/var/log/llm-bar.log"`, usually say the rest.
