# llm-bar's docs

Start with the [README](../README.md): what llm-bar and travel-bar are, how to install them, and why to trust them. The terms in **bold** throughout are in [`GLOSSARY.md`](../GLOSSARY.md).

## Using travel-bar

- [`setup.md`](setup.md): setting up from a release or Homebrew, from a blank bar to the first board, station by station along the setup page's Setup line, with the terminal's way for each.
- [`llm-bar.md`](llm-bar.md): the guide, with your profile and its places, sessions, touch, the look, keys and providers, pairing, every command, run at login, and what leaves the Mac.
- [`hardware.md`](hardware.md): the board, its power, Wi-Fi, its flash and USB.

## How it's built

- [`architecture.md`](architecture.md): the three pieces, how a fact becomes a card on the bar, and where each part of the code lives.
- [`protocol.md`](protocol.md): the lines of JSON between the Mac and the bar, over SSH.
- [`threat-model.md`](threat-model.md): what llm-bar trusts, what it defends against and how, and the risks it accepts.
- [`measurements.md`](measurements.md): the board's checks, and every measurement against its budget.
- [`packs.md`](packs.md): writing a pack or an app, with the plugin's pack skill.

## Elsewhere in the repository

- [`CHANGELOG.md`](../CHANGELOG.md): what changed in each version.
- [`CONTRIBUTING.md`](../CONTRIBUTING.md): issues, how to build and test, and what the IDs in comments mean.
- [`SECURITY.md`](../SECURITY.md): how to report a security problem privately.
- [`THIRD_PARTY.md`](../THIRD_PARTY.md): the third-party software, and its licences.
- [`plugin/skills/llm-bar-setup/SKILL.md`](../plugin/skills/llm-bar-setup/SKILL.md): the plugin's setup skill, for Claude Code.
