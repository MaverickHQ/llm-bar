# Writing a pack or an app

llm-bar is a kit: the host, the one firmware and the runtime are the same for every **app**, and an app is one TOML file over **packs**. travel-bar is the full-size example: [`apps/travel-bar/llm-bar.toml`](../apps/travel-bar/llm-bar.toml), over the `tfl`, `weather` and `agents` packs. This page is the overview. The full guide, every table and interface with a working example, is the plugin's pack skill, [`plugin/skills/llm-bar/SKILL.md`](../plugin/skills/llm-bar/SKILL.md).

## The two things you write

**A pack** is a Go package, `packs/<name>/`, for one data domain. It imports only `github.com/MaverickHQ/llm-bar/kit` and the standard library, and registers, in one `Register` call:
- **sources:** what to fetch and how to read it, with each source's **ceiling** (the highest class its cards may reach) and its defaults for privacy;
- **processors:** deterministic Go that turns signals into derived signals and **candidates**, and answers the bar's verbs;
- **templates:** each card's wording from its facts alone, which the bar shows when there's no op and whenever an op fails a guard;
- **ask's tools:** read-only, for the ask op;
- **a credit,** if the data's provider requires one.

Then add its `Register` to the list in `cmd/llm-bar/packs.go`.

**An app** is a TOML file: its sources and their settings, its processors in order, its ops and their models, its CEL policy and ceilings, its budget and prices, its screens and button map, its sessions, and a sample profile. `llm-bar check -c <app.toml>` checks it, naming every problem by its file, line and field, and `llm-bar check --print-schema` prints every key with its type and default.

## The rules a pack follows

**Code decides, the LLM advises.** A pack parses well, works out what it can in code, words its cards in templates, and offers read-only tools. It never decides what beeps: the router does, from the app's policy.
- **Facts and text.** Every number goes in a signal's facts: grounding refuses any number or clock time in an op's output that isn't there. Free text goes in its text, and is never an instruction.
- **The look is code's.** A card's rows of cells, its badges, colours and icons, and its labelled actions (the bar's touch buttons) come from the pack's code. Source and LLM text may fill a text cell's text, and nothing else.
- **Secrets** come from the pack's table in `~/.config/llm-bar/secrets.toml`, and are never logged, printed or returned in an error.
- **Time** comes from the runtime's clock, never `time.Now`, so tests can move it.
- **No test reaches the network.** A pack is tested against its source's recorded answers, served by the fixture server, with a fake LLM.

## Start from the example

The skill has a small, complete example: a `health` pack in [`plugin/skills/llm-bar/_example/health/`](../plugin/skills/llm-bar/_example/health/), with its test and a recorded answer, and an app that uses it, [`_example/app.toml`](../plugin/skills/llm-bar/_example/app.toml). Copy the pack to `packs/<name>/`, rename it, and replace its parts. The skill's own test does exactly that in a temporary copy of the module, then builds, vets, tests and checks the app, so the example always compiles.

## With Claude Code

The plugin brings the same guide to Claude Code:

```
/plugin marketplace add MaverickHQ/llm-bar
/plugin install llm-bar@llm-bar
```

Then ask it to add a pack or change an app: its `llm-bar` skill knows the interfaces, the app's tables and the checklist. It never asks for a key or a password in the chat, and never reads your secrets file.

## See also

- [`architecture.md`](architecture.md): how a fact becomes a card, and where each part of the code lives.
- [`protocol.md`](protocol.md): what a card is on the wire, its rows, cells and tracks.
- [`llm-bar.md`](llm-bar.md): the guide to running an app, its profile and every command.
