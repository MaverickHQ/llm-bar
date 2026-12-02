# How llm-bar is built

llm-bar is a kit for **LLM pagers**: a small screen with two buttons that watches some data, lets an LLM read and phrase what needs reading, and leaves every decision that matters to plain code. Its first app, **travel-bar**, is a TfL bus pager. This page is the map of the code: the pieces, how a fact becomes a card on the bar, and where each part lives. The words in **bold** are in [`GLOSSARY.md`](../GLOSSARY.md).

## The rule: code decides, the LLM advises

Everything that can be worked out is worked out by code: when to leave, whether a bus is a ghost, which card interrupts you, quiet hours, the budget. The LLM is asked only for what needs reading or phrasing:
- **triage** reads a free-text notice and says, in one line, whether it affects you;
- **brief** writes a one-screen summary at a set time;
- **ask** answers a typed question, with read-only tools.

Whatever the LLM writes passes **guards** before it's shown. If it fails one, the card's **template**, code's own wording, stands in. So the bar works the same with no LLM at all: that's **No AI**.

## The three pieces

```
  TfL · Open-Meteo · your agents · a schedule
                     │ signals
                     ▼
 ┌──────────────── llm-bar serve (Go, on the Mac) ────────────────┐
 │ sources → processors → candidates → ops? → guards → router     │──► the LLM provider
 │                                    (templates)        │ cards  │    (only for ops)
 └───────────────────────────────────────────────────────┼────────┘
                                         SSH, NDJSON :2278│ ▲ verbs
                                                          ▼ │
                                  ┌──── the bar (C, ESP-IDF) ────┐
                                  │ screens, buttons, touch, tones│──► TfL's Countdown feed
                                  └──────────────────────────────┘    (when the Mac is away)
```

**`llm-bar serve`** is one Go binary on your Mac. It loads an **app** (a TOML file over **packs**) and your **profile**, polls the sources, decides what to show, and sends **cards** to the bar.

**The bar** is the Waveshare ESP32-S3-Touch-LCD-3.49B, running one firmware for every app. It dials `serve` over SSH, draws the cards it's sent, plays tones, and sends **verbs** back when you press or tap. It holds no app's code: at connect, `serve` tells it its screens, its button map, its look and its **offline fetch**.

**The setup page** is `llm-bar setup`: a page served on 127.0.0.1 while it runs, which flashes and pairs the bar, saves your keys and your profile, and writes the agent that runs `serve` at login.

## From a fact to a card

1. **Sources** produce **signals**. A source is a poll on a timer (TfL's arrivals every 30 s, the weather hourly), a push (`llm-bar notify`, from a hook), or a schedule (the brief's time). A signal holds **facts**, parsed and trusted, such as a bus's expected arrival, and sometimes **text**, free and untrusted, such as a disruption's description. Text is never an instruction to anything.
2. **Processors** turn signals into **candidates**. travel-bar's are the pack's own (leave-by, ghost buses, following a bus, the board's rows, the tube row) and the core's (match, threshold, delta, dedupe, digest).
3. **Ops** run only for a candidate that needs words code can't give: a notice to triage, the brief, an answer. Each calls the LLM provider your profile names, within the daily and hourly **budget**. A response is cached by its op, model and content, so the same notice is read once.
4. **Guards** check every op's output: its schema; **grounding**, so that every number and clock time is in the op's facts; that it fits the bar's lines, measured in the bar's own font; refusal; and the budget. A failure means the template stands in, and the bar shows the **template marker**.
5. **The router** gives each candidate a **class**: interrupt, show, queue, log or drop. It uses the app's CEL policy, each source's **ceiling** (so a notice can't make itself an interrupt), **quiet hours**, a **tone cap** and expiry. Only interrupt and show reach the bar.
6. **Cards** go to the bar as one line of JSON each. A card carries its lines, its rows of **cells** (badges, times, icons, **tracks**), its tone and its actions. Its actions, badges, colours and icons come only from a pack's code: source text or an LLM's output can fill a text cell, and nothing else.
7. **Verbs** come back: next, acknowledge, act or snooze, never text. An act names one of the card's own actions, such as "I'm going", which the pack answers by following that bus.

Outside a **session**, nothing polls, no op runs and no tone plays: the app is off, and the bar shows its off card until you start one.

## The bar's side

The firmware is C on ESP-IDF 5.5, with LVGL 9, and reaches the hardware only through [lcd349-kit](https://github.com/MaverickHQ/lcd349-kit), the board's SDK and emulator. Its parts:
- **the app core** (`device/main/app/`), pure C with no hardware: the card store, the screens' state, the buttons' rules, and the protocol's codec. It's tested on the Mac with Unity and a fake clock;
- **the screens** (`device/main/ui/`): the board, the cards and the action strip, painted on a dot canvas in one of three **themes**;
- **the link** (`device/main/net/`): libssh, dialling `serve` on port 2278 and checking the Mac's full host key, the one it was given at **pairing**;
- **the offline fetch** (`device/main/fetch/`): when the link has been down a minute, the bar fetches TfL's Countdown feed for your home stop itself, over HTTPS, and shows those rows marked offline;
- **pairing** (`device/main/prov/`): over USB only, in two steps, confirmed with a 1 s BOOT hold.

The same firmware builds for the kit's emulator, where the end-to-end tests drive it against a real `serve` and compare every screen with a golden image.

## Where the code lives

| Path | What |
|---|---|
| `cmd/llm-bar/` | The one binary and its commands: `setup`, `doctor`, `serve`, `check`, `on`, `off`, `ask`, `notify`, `status`, `demo`, `key`, `devices`, `provision`, `replay`, `eval` |
| `kit/` | The contract packs and the core share: signals, candidates, cards and verbs; the interfaces a pack implements and the registry it registers them in. `kit/llm` is the boundary to the model; `kit/protocol` is the bar's protocol |
| `core/` | The deterministic runtime: `config` (the app, the profile and secrets, with every problem named by file, line and field), `signal`, `proc`, `router`, `card`, `session` and `pipeline`, which wires them |
| `llm/` | The client (the Anthropic Go SDK, for Claude and for MiniMax's compatible API), the ops (`triage`, `brief`, `ask`), the guards, and the ledger (the cache and the budget) |
| `packs/` | `tfl` (arrivals, disruptions, line status, stops, and ask's tools), `weather` (Open-Meteo), `agents` (notices from your own processes) and `session` (the session's cards) |
| `source/` | The source kinds: `poll`, `push` and `schedule` |
| `internal/surface`, `internal/link/` | The host's side of the bar: the SSH server, the paired devices, pairing over USB, and a simulated bar for tests |
| `internal/setup`, `internal/doctor` | The setup page, and this Mac's checks |
| `internal/ctl` | The control socket between the commands and a running `serve`, in a folder only you can open |
| `apps/travel-bar/` | travel-bar: its TOML and its tested models |
| `device/` | The firmware |
| `e2e/`, `eval/`, `testdata/` | The end-to-end tests and their goldens, the triage eval, and the recorded answers the tests run against |

## How it's tested

Each part is tested at its boundary, with fakes only at the edges: a fixture server for TfL and Open-Meteo, holding their recorded answers at the docs' example stop; a fake LLM that answers from a script; a simulated bar; a temporary `HOME`. No test reaches the network or your files. The firmware's core runs on the Mac under Unity, the whole firmware runs in the kit's emulator against its golden screens, and the board checks in `tools/measure/` run on the real bar ([`measurements.md`](measurements.md)).

The protocol between the two sides is in [`protocol.md`](protocol.md); what it defends against is in [`threat-model.md`](threat-model.md); writing a pack or an app is in [`packs.md`](packs.md).
