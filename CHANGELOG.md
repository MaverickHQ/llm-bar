# Changelog

Each version's entry is its release's notes: what it added, changed and fixed, its security changes, and its known problems. The newest comes first. Versions follow [semantic versioning](https://semver.org): llm-bar's version is its firmware's, and `llm-bar --version`, the release's archive and the bar's hello all say it.

## Unreleased

### Security

- Dependencies updated (Dependabot's #1 and #2): `golang.org/x/crypto` v0.59.0, the first tagged version with GO-2026-5932's fix, in place of 1.0.0's untagged commit; `cel-go` v0.33.4, `go-toml/v2` v2.4.3, `golang.org/x/sys` v0.50.0 and, for the tests, `golang.org/x/mod` v0.43.0; and `actions/setup-go` v7.1.0 in CI and the release, pinned by its commit. Their licences are unchanged.

## 1.0.0 (2026-12-03)

The first published version. Versions 0.1.0 to 0.3.0 were built and run on the maintainer's Mac and bar only, and never published; **Changed** and **Fixed** are against 0.3.0.

### Added

- **travel-bar**, a TfL bus pager for the Waveshare ESP32-S3-Touch-LCD-3.49B, on the llm-bar kit:
  - when to leave for each route, and "leave now" with a tone, in your commute window only;
  - ghost buses filtered, and the bus you're taking followed;
  - disruptions triaged by an LLM into one line, a morning brief, and answers to typed questions (`llm-bar ask`);
  - the offline fetch: the bar fetches TfL's Countdown feed itself when the Mac goes quiet;
  - sessions, touch controls, tube lines, up to three stops, and three themes;
  - notices from your coding agents (`llm-bar notify`), private by default;
  - No AI: every card in code's words, with no LLM.
- **The setup page,** `llm-bar setup`: from a blank bar to the first board, along the Setup line, with flashing and two-step pairing over USB, then Manage. Also `llm-bar doctor`, write-only keys, tested models, and the demo (`llm-bar demo`).
- **Homebrew:** `brew install maverickhq/tap/llm-bar`, with a bottle for macOS 15 on Apple silicon, and `brew services start llm-bar` to run `serve` at login.
- **The release:** each version is built by CI from its tag. Its archive holds the host and the bar's firmware, with `SHA256SUMS`, build attestations, `THIRD_PARTY.md` and libssh's source with how to relink it.
- **The Claude Code plugin:** `/plugin marketplace add MaverickHQ/llm-bar`, then `/plugin install llm-bar@llm-bar`. Its `llm-bar-setup` skill sets up and checks the bar; its `llm-bar` skill writes packs and apps. It's skills only: no hooks and no MCP server.
- **The licences:** a row in `THIRD_PARTY.md` and a text in `licenses/` for every component of the host, the firmware and the setup page's flasher, Go, ESP-IDF, LVGL, libssh and the Montserrat font among them.
- **Search by route** on the setup page: a route's stops within 1 km of your home stop, nearest first.
- **A row for a route with nothing due,** after the timed rows and within the board's three. A time takes its place at the next poll.
- **`llm-bar doctor` warns of two starters:** both llm-bar's own launchd agent and Homebrew's service, with how to remove one.
- CI on every push, the emulator every night, and Dependabot for the Go modules and the workflows' actions.

### Changed

- **`serve` and `check` use the profile `llm-bar setup` writes,** `~/.config/llm-bar/travel-bar.toml`, when no `--profile` is given, and `serve` logs which profile it runs. Without one, it says it runs the app's example, and to run `llm-bar setup`. `--profile` still overrides.
- **Run at login, on a Homebrew install,** gives `brew services start llm-bar` instead of writing a launchd agent, whose path `brew upgrade` would remove. `llm-bar doctor`'s `login` check, and the page's station, count Homebrew's service as they count the agent.
- **When no stop matches a search,** the page says where a stop's 5-digit code is: printed on its sign, under its name.
- **The Go module is `github.com/MaverickHQ/llm-bar`,** so `go install github.com/MaverickHQ/llm-bar/cmd/llm-bar@v1.0.0` works. The firmware takes lcd349-kit from its public repository, at `v0.2.2`, and its component lock is committed.
- **Go 1.26.11** is the toolchain `go.mod` pins.
- **The version is 1.0.0,** in `llm-bar --version`, the archive's name, the firmware's manifest and the bar's hello.

### Fixed

- **A stop pair gave a blank board.** TfL answers a stop pair, the two stops on either side of a road, with no arrivals. Choosing one is now refused, naming both of its stops with their direction and code, on the setup page and in `llm-bar check --live`.
- **A route that doesn't call at its stop gave no row,** and no reason. `llm-bar check --live` now warns, naming the stops within 1 km that have it.

### Security

- `golang.org/x/crypto` moves to a fix for GO-2026-5932, and OpenTelemetry to 1.47.0: govulncheck reports nothing the binary reaches.
- Every GitHub Action is pinned by its commit, and the ESP-IDF container by its digest. Only the release's publish job can write, and only on a pushed tag.
- Every release's firmware image is checked for a credential before it's packed.
- Test keys are built at run time, so no secret scanner reads a key in the source.

### Known problems

- **The bar's storage isn't encrypted.** Whoever holds the bar can read its Wi-Fi passwords and its key. If it's lost, revoke it (`llm-bar devices revoke <name>`) and change those passwords.
- **llm-bar isn't signed with an Apple Developer ID.** A copy downloaded with a browser is quarantined, and macOS refuses to open it. Homebrew and curl don't quarantine what they download, and the checksums and attestations vouch for the release.
- **On a Wi-Fi network with several access points on one channel,** an access point sometimes drops the bar, or refuses it after a reset. The bar joins again at its next try, about a minute later.
- **One tested model.** travel-bar's profile can choose only Claude Opus 5.5, the one model that passed its gates. Without it, travel-bar runs on No AI.
