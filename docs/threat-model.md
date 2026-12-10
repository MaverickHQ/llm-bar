# Threat model

What llm-bar trusts, what it defends against and how, and the risks it accepts and leaves to you. To report a problem, see [`SECURITY.md`](../SECURITY.md): privately, never in an issue.

## What it is, and isn't

**llm-bar is an attention device, not a security gate.** It shows bus times, briefs and notices, and its buttons change only what the bar shows and whether the app runs. Nothing it shows, and no press on the bar, approves or runs anything on your Mac. The worst a wrong card can do is make you leave early or late, so for anything that matters, check TfL.

## What's trusted

| | Trusted? |
|---|---|
| **Your own files** in `~/.config/llm-bar/`: the app, your profile, the secrets file, the paired devices | Yes. Anything running as you can read and change them, as it can any of your files |
| **Facts** a pack parses from a source's answer: times, ids, statuses | As data, checked for their shape. A wrong fact gives a wrong card, not an action |
| **Text** from a source (a disruption's description, an agent's notice) or from the LLM | Never. It's data, fenced and typed as untrusted. It's never an instruction, never a program's argument, and never HTML |
| **A paired bar** | Authenticated, by its full public key, but not trusted: it can send only verbs |
| **The Mac, to the bar** | Authenticated, by the full host key the bar was given at pairing |
| **Anything on the USB port** while pairing | Not until both fingerprints are confirmed: on the bar with a 1 s BOOT hold, and on the Mac |
| **Other processes running as you** | Trusted as you are. See the accepted risks |

## Threats, and what stops them

| Threat | What stops it |
|---|---|
| **A notice instructs the LLM** (prompt injection) | Source text is fenced and typed as untrusted, never an instruction. Triage and brief have no tools; ask's are read-only. Every output is bound to a schema. Each source has a **ceiling**, so no text can raise its card above its source's class, and only the router sets a tone. The triage eval includes injection cases, and a model must hold all of them to be a tested model |
| **The LLM invents a time or a number** | **Grounding:** every number and clock time in an op's output must be in its facts, or the template stands in, and the bar shows the template marker. Leave-by is never the LLM's |
| **Text puts a button or a colour on the bar** | A card's actions, badges, colours, icons and labels come only from a pack's code. Source and LLM text may fill a text cell's text, and nothing else. Labels are 1 to 12 characters, drawn as text |
| **Spending runs away** | A daily and an hourly budget, and a cache, so the same notice is read once. Past the budget, ops pause and templates take over (`llm-bar status` says `paused-budget`) |
| **Private text reaches the LLM provider** | A source can be marked private, and your agents' notices are, with `llm = "deny"`. `llm-bar check` lists every source whose text may go. No provider gets a call until your profile records that you accepted its terms, and none ever does under No AI. Recordings redact private text |
| **A key leaks** | Keys live only in `~/.config/llm-bar/secrets.toml`, which must be mode 0600, or it's refused. No key appears in a log, `status`, `check`, a recording or an error. The setup page's key fields are write-only: no answer of the page holds any part of a key |
| **A rogue bar, or a rogue Mac, on the network** | SSH with full public keys both ways. `serve` accepts only paired bars' keys, with no password or keyboard-interactive login. The bar accepts only the host key it was given at pairing. The bar runs no network server |
| **Something on the USB port during pairing** | Pairing is over USB only, in two steps. The first sends nothing secret: the Mac's key and name. The Wi-Fi passwords go only after both fingerprints are confirmed, on the bar with a 1 s BOOT hold, and on the Mac |
| **A web page, or another program, driving the setup page** | It listens on 127.0.0.1 only, on a port of its own, and only while `llm-bar setup` runs. A one-time token becomes a strict, HttpOnly cookie, and a key that stays in the browser's address goes with every call, so another listener on 127.0.0.1 that gets the cookie can't use the page. It checks every request's Host, against DNS rebinding, and Origin, against cross-site requests. TfL's text is set as text, never HTML, under a policy that allows no inline script |
| **The setup page writing where it shouldn't** | It writes only your profile (after `check` passes, and only if the file hasn't changed since it read it), the secrets file, the paired devices and the launchd agent. It runs no `launchctl`: it shows the one command that loads the agent, for you to run |
| **The setup page running a program** | It runs one command, `brew services start llm-bar`, and nothing else: only on a Homebrew install, only when you press Run at login's Start serve now, and only for a request that passes the page's own checks, as every change does. The `brew` is the one beside the `Cellar` this `llm-bar` runs from, `<prefix>/bin/brew`, never one found on `PATH`. It runs with no shell and fixed arguments, nothing in them from the request, your profile or the bar; with `HOMEBREW_NO_AUTO_UPDATE=1`; for at most 60 s; and one run at a time. It refuses while the page's own login agent is there, which would make two starters. A repository rule (`internal/repocheck`) allows this one call by name, and fails the build on any other program, argument or package there |
| **A host typed into the setup page** | Pair offers the field only while this Mac's name is one the bar refuses. The page checks the host before it goes anywhere: the bar's form (letters, digits, `.`, `:` and `-`, at most 64 characters), and never this Mac's loopback (`localhost` or a name ending `.localhost`, `127.0.0.0/8`, `::1`), reading an address as the bar does, so `127.1` and `2130706433` are `127.0.0.1`. A host that fails is refused, and the bar is sent nothing. One that passes goes to the bar in the offer, over USB, for that pairing only; the Mac keeps it nowhere |
| **Another user reading `serve`'s log** | `serve` makes the file it logs to readable by you alone, mode 0600, before its first line. Homebrew creates its service log readable by every user of the Mac, and the log names your stops and your cards' lines. It never holds a key |
| **A hostile answer from TfL or Open-Meteo** | Answers are parsed into facts of a known shape, and text is cleaned before the screen or the page. The bar's offline fetch reads only `https://` addresses, or `http://` to itself |
| **Source, bar or LLM text as a program's argument** | Never. A repository rule (`internal/repocheck`) fails the build on any program started with text from them |
| **A flash wiping the bar's pairing** | Updates never erase the flash, and travel-bar's partition table keeps the bar's settings where they were. Only a first install erases, and the page asks first |
| **A tampered release** | Each release is built by CI from its tag, with every action pinned by its commit, and attested: `gh attestation verify` checks an archive came from this repository's CI. `SHA256SUMS` lists every file, and the host's build is reproducible. Only the publish job can write, and only on a pushed tag |
| **A secret in the public repository** | Each version is published by an export that refuses any file holding a secret scanner's finding, a home folder's path or a private value, then needs a clean security scan. The firmware image is checked for a credential |
| **A dependency with a known hole** | govulncheck in CI on every push, Dependabot weekly, and a check of each new dependency's licence, origin and version. No GPL code; libssh is LGPL-2.1, linked as a separate library, with its source in every release |

## Accepted risks

These are known, and left as they are:
- **Any process running as you can post to llm-bar.** The control socket is in a folder only you can open, so other users can't, but your own processes can `notify` and `ask`. That's why agent notices have the ceiling `show` and never beep, and why `ask` is held by the hourly and daily caps. They can also read your files, as they can anyone's.
- **The bar's storage isn't encrypted.** Whoever holds the bar can read its Wi-Fi passwords and its key. If it's lost, run `llm-bar devices revoke <name>` (a running `serve` closes its link within 2 s), and change those networks' passwords.
- **A computer the bar is plugged into can read its flash,** keys included. Plug it only into computers you trust.
- **Triage is a judgement.** It can judge a notice that matters to you as not affecting you; that notice is logged, not shown. The guards bound what reaches the screen, not whether the judgement is right.
- **A key typed into the setup page** is in the browser's memory while the field holds it, where a browser extension with access to every site could read it. The field is a password field, it's emptied on save, and `llm-bar key set` in a terminal is offered beside it.
- **The page's address** holds its key. A process running as you could read it from the terminal or the browser, as it could read the secrets file itself.
- **llm-bar isn't signed with an Apple Developer ID.** The checksums and the build attestations are what vouch for a release.
- **MiniMax,** if an app of your own calls it, keeps API data in China, and its terms don't say whether prompts train its models. travel-bar has no tested MiniMax model, so its profile can't choose one.
