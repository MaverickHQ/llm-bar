# Security

## Reporting a vulnerability

Report it privately, through GitHub: the repository's **Security** tab, then **Report a vulnerability**. Please don't open a public issue for it. llm-bar is one person's project, so expect an answer within a week or two, not hours.

Say:
- what you found;
- which part it's in: the host (`llm-bar serve` and its packs), the firmware, the pairing, or the LLM guards;
- what someone could do with it;
- how to reproduce it, ideally with `llm-bar --version`, `llm-bar doctor --json` and the serve log, with anything secret taken out.

The same private form takes reports under the [code of conduct](CODE_OF_CONDUCT.md).

## What llm-bar is, and isn't

llm-bar is an **attention device, not a security gate**. It shows bus times, briefs and notices, and its buttons send verbs: next, acknowledge, act, snooze. Nothing it does approves or runs anything on the Mac.

Every decision that matters is deterministic code:
- the times on screen;
- whether a card interrupts;
- quiet hours;
- the budget.

The LLM only triages free text, phrases briefs and answers questions. Every op's output passes guards first: a schema, grounding, fit and refusal check. If it fails, the card falls back to a template, and the board shows the template marker.

## In scope

- **The host's SSH server:** getting past either end's key check, so that a device or host that isn't paired completes an SSH session.
- **Pairing:** pairing a device without the owner confirming it on the device, or pairing over anything but USB.
- **Argv injection:** source, device or LLM text reaching a subprocess as an argument.
- **Ungrounded content:** an op's output reaching the screen with a number or a clock time that isn't in its facts, or with control characters, despite the guards.
- **Prompt injection:** a source's text (a TfL notice, an agent notification) making an op call a tool it wasn't given, or spend past the budget.
- **Privacy:** the text of a source marked private reaching the LLM without the owner's opt-in, or a recording, a log or `status`.
- **Secrets:** the TfL key, the Anthropic credential or the host key leaving its file, reaching a log, an error, `status` or a recording, or being stored with a mode wider than 0600.
- **The control socket:** reaching `~/.local/state/llm-bar/ctl.sock` as another user.
- **The setup page:** another web page or program on the Mac driving `llm-bar setup`'s page, or reading a key or a Wi-Fi password from it. It listens on 127.0.0.1 only, behind a one-time token and a key that stays in the browser.
- **The release:** an archive, a bottle or a formula that isn't what this repository's CI built from its tag, or a firmware image that holds a credential.
- **Remote crashes:** crashing or hanging `serve` or the firmware from the network before a session is authenticated, or with a hostile HTTP response to a poll or the offline fetch.

## Known, and out of scope

- **The device's storage isn't encrypted.** Someone holding the board can read its Wi-Fi passwords and its SSH key. Revoke a lost device with `llm-bar devices revoke <name>`.
- **Triage is a judgement.** A notice can be misjudged. The guards bound what reaches the screen, not whether the LLM's judgement is right.
- **Any process running as the Mac's user** can already post notices with `llm-bar notify` and read the profile.

## How it's checked

- **Every push, in CI:** `go vet`, the Go tests (including the repository's rules in `internal/repocheck`: no live hosts, no profile, no source text in argv and no local paths), staticcheck, shellcheck and govulncheck on macOS; and the firmware's host tests, the board build and the image check in the pinned ESP-IDF container. Every action is pinned by its commit.
- **Every night, in CI:** the firmware in the kit's emulator, every screen against its golden image.
- **Each version, before it's published:** a code review and a security review of the whole public tree, and an export that refuses any file holding a secret scanner's finding, a home folder's path or a private value, then needs a clean valvur scan (secrets, dependency CVEs and code patterns).
- **Each release, in CI, from its tag:** the firmware's credential check, then the archive, `SHA256SUMS`, build attestations and libssh's source. `gh attestation verify` checks that an archive was built by this repository's CI.
- **On a Mac:** `make security` (govulncheck and a valvur scan), `make lint` and `make image-check` run the same checks by hand.

## Supported versions

| Version | Security fixes |
|---|---|
| 1.0.x, the latest release | Yes |
| Anything older | No |

A fix comes out as a new version, never as a change to an old one. Update with `brew upgrade llm-bar`, then update the bar's firmware from `llm-bar setup`.
