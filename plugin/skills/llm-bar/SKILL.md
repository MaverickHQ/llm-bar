---
name: llm-bar
description: Write llm-bar packs and apps. Use when adding a data domain to llm-bar (a pack in packs/<name>/, Go, registering sources, processors, templates, ask tools and a credit), or writing or changing an app's llm-bar.toml (sources, processors, ops, CEL policy, ceilings, budget, prices, surface, session, the profile's choices), or giving a pack's cards a look (rows of cells, tracks, labelled actions as touch buttons), or when `llm-bar check` reports problems with one. For setting up travel-bar on a Mac, or a problem `llm-bar doctor` reports, use the llm-bar-setup skill.
---

# Writing llm-bar packs and apps

llm-bar is a dev kit for LLM pagers: a host runtime (`llm-bar`, Go), one app-agnostic firmware, and **packs**, one per data domain. An **app** is one TOML file over packs. travel-bar (`apps/travel-bar/llm-bar.toml`, with the `tfl`, `weather` and `agents` packs) is the full-size example; this skill's own example is small: `_example/health/`, a pack, and `_example/app.toml`, an app that uses it.

The rule everything follows is **code decides, the LLM advises**:
- A source turns the world into **signals**. A signal's **facts** are parsed values: trusted, and the only numbers that may reach the screen. Its **text** is free text: untrusted, never an instruction.
- **Processors** are deterministic Go. They derive what code can know and propose **candidates**.
- Only free text goes to an LLM **op** (`triage`, `brief`, `ask`). Every op's output passes guards (schema, grounding of numbers and times, fit, refusal, ceiling, budget); any failure falls back to the pack's **template**.
- The **router** gives each candidate its class (`drop` < `log` < `queue` < `show` < `interrupt`) from the app's CEL policy, clamps it to the source's **ceiling**, and alone decides tones.

So a pack's job is to parse well, derive what it can in code, word its cards in templates, and expose read-only tools. It never decides what beeps.

## Setting up travel-bar

That's this plugin's other skill, **llm-bar-setup**: installing with Homebrew, the setup page (`llm-bar setup`), `llm-bar doctor`, the firewall, and what to do when the board is blank. Use it for any of those.

One of its rules holds here too: **keys and passwords never go through the chat.** Never ask for a key, a token or a Wi-Fi password in the chat, and never write one into a command, a file or a reply. If one turns up in the chat anyway, don't use it: say it should be replaced at its service. Keys live in `~/.config/llm-bar/secrets.toml`, which is the person's: never read it, print it or edit it. TfL's key and a provider's are set on the setup page's write-only fields, or with `llm-bar key set <name>` in the person's own terminal; `llm-bar key list` shows which are set, never a value.

## Writing an app

An app is one TOML file. The reference, each key with its type and default, is [`reference.md`](reference.md): the output of `llm-bar check --print-schema`. Run that command to get the reference for the binary you have. It doesn't list the session and look keys yet (`[session]`, `[surface] display`, `ops.<op>.provider`, and the profile's tables for them); §Sessions and the owner's choices, below, does.

The tables, in the order an app writes them:

| Table | What it holds |
|---|---|
| `[app]` | `name`. |
| `[server]` | `listen`, default `"0.0.0.0:2278"`. |
| `[profile]` | The owner's facts and choices: `timezone`, `quiet_hours`, `lines`, `windows.<name>` (`days`, `at`), `places.<name>.<setting>`, and the choices below (`[session]`, `[[sessions]]`, `[display]`, `[llm]`). An example and the defaults only: the owner's real profile lives in `~/.config/llm-bar/<app>.toml` and overrides this with `--profile`. Never commit a real one. |
| `[session]` | Optional: `default`, `max`, `step` and `choices`. With it, the app runs only in a session (below). |
| `[sources.<name>]` | One source: `pack = "<pack>.<source>"`, `every`, `base_url`, `sensitivity`, `llm`, `triage`, and the pack's own settings. `<name>` is what policy sees as `c.source`. |
| `[[processors]]` | One processor, in order: `use` (`"<pack>.<processor>"` or a core one: `match`, `threshold`, `delta`, `dedupe`, `digest`), `from` (a source's name), and its settings. |
| `[ops.<op>]` | `triage`, `brief` or `ask`: `model`, `effort`, `per_hour`; `brief` adds `at`, `days`, `uses`; `ask` adds `tools`. |
| `[policy]` | A list of CEL expressions per class, `expire`, `tones.max_per_hour`, and `ceilings.<source>`. |
| `[budget]` | `daily_usd` (default 1.00). |
| `[prices]` | USD per million tokens for every model an op uses, with the date of the source in a comment. No price is built in, and an op whose model has no price is a problem. |
| `[surface]` | `device`, `screens` (up to 4 screens' names, in order, such as travel-bar's `["board", "tube", "brief", "notice"]`), `buttons` (`"BOOT.short" = "act:going"` and so on), `display` (`theme`, `bright`, `dim`: usually `"${profile.display}"`) and `offline` (`url`, `format`, `every_s`). |

**References.** Any string setting may refer to another key: `stop = "${profile.places.home.tfl_stop}"`. A setting that is only a reference takes the value's type, so `lines = "${profile.lines}"` is a list.

**The owner's lines.** Give the profile's `lines` to every setting that takes lines, so the app watches only the owner's buses. travel-bar gives them to its disruptions source, which asks TfL about those lines only, and to `tfl.leave_by`, which then makes board cards for those lines' arrivals only. Without `lines` on `tfl.leave_by`, every bus at the stop gets a card and can interrupt.

```toml
[[processors]]
use  = "tfl.ghost"
from = "arrivals"
[[processors]]
use    = "tfl.leave_by"
from   = "arrivals"
walk   = "${profile.places.home.walk}"
margin = "1m"
lines  = "${profile.lines}"
```

**`tfl.ghost` before `tfl.leave_by`.** Processors run in the app's order, and a processor's derived signal is stored before the next one reads the arrival. With ghost first, leave_by sees a bus that has come back into the feed as a ghost at that same poll, so it raises no leave now and no tone; with ghost second, the tone has already gone (task 18.1's review).

**Policy.** Each class takes a list of CEL expressions; a candidate any of whose expressions is true gets that class, and one that no expression matches is `show`. The expressions see:
- `c.source`, the source's name in this app;
- `c.class`, the class a processor proposed;
- `c.facts`, the candidate's facts;
- `c.op`, the op's output, such as triage's `affects_me`, `severity` and `line`;
- `in_window("<name>")`, whether the profile's window is open now.

They must type-check as bools when the config loads. The router then clamps each class to the source's ceiling, sends no tone in quiet hours (interrupts go out as `show`), and stops tones past `tones.max_per_hour` in a rolling hour.

```toml
[policy]
interrupt = [
  'c.source == "checks" && c.facts.failing_polls >= 4 && in_window("work")',
]
expire = { default = "2m" }
tones  = { max_per_hour = 4 }
[policy.ceilings]
checks = "interrupt"
```

### Sessions and the owner's choices

**A session.** An app with a `[session]` is off unless a session is running: while it's off, no source polls, no signal reaches a processor (so no triage or brief runs), no tone plays, and the pager shows the off card. A session ends by itself. An app without one is always on. Sessions are the kit's (`core/session`), and so are their controls (`packs/session`): an app with a `[session]` gets the off card with its lengths as buttons, the session strip (+15, Mute, End), the warning 10 minutes before the end, and End's question. The app sets only the lengths and the button map:

```toml
[session]
default = "${profile.session.default}"   # on without --for, and ack on the off card
max     = "2h"                           # the longest from a session's start; on refuses longer
choices = ["30m", "1h", "90m", "2h"]     # the off card's buttons; these four unless set
step    = "15m"                          # what +15 adds

[surface]
buttons = { "PWR.short" = "next", "BOOT.short" = "act:going", "BOOT.hold" = "ack", "PWR.hold" = "act:end" }
```

- `default`, `max` and `step` are required. `check` refuses a `default` longer than `max` or not among the `choices`, a choice longer than `max`, and any other key.
- The controls answer their own verbs before any processor sees them: `ack` on the off card starts a session of `default`, and `act end` on any card asks before ending the session. So map a hold to `act:end` for End, and keep `ack` on a button for the off card.
- The owner starts and ends sessions with `llm-bar on [--for <d>]` and `llm-bar off`, from the bar, from the setup page, or by the profile's planned `[[sessions]]` (`days`, `at`, `for`). `status --json` reports `session: {on, started, ends}`.
- Packs see the session through `kit.Session` (`On`, `Ends`, `Muted`), read-only.

**The owner's choices.** Everything the owner picks lives in their profile, so the setup page can write it, and the app reads it through `${profile.…}`. A reference that is a whole value takes the value's type, so a table or a number arrives as one. The app's own `[profile]` holds the default for each:

| Profile key | What it is | travel-bar reads it as |
|---|---|---|
| `[session] default`, `warn` | The owner's length, and whether to warn before the end (true unless false) | `[session] default = "${profile.session.default}"`; `warn` is the runtime's |
| `[[sessions]]` | Planned sessions: `days` (`"Tue,Thu"`, `"Mon-Fri"`, or none for every day), `at` (`"HH:MM"`), `for` | the runtime's schedule |
| `[display] theme`, `bright`, `dim` | `platform`, `tracker` or `map`, and the backlight's percent on and dimmed (0–100) | `[surface] display = "${profile.display}"` |
| `[display] tones_per_hour`, `tube_on_board` | The tone cap, and whether the board's last row is the tube's | `[policy] tones = { max_per_hour = "${profile.display.tones_per_hour}" }`; `tube_on_board = "${profile.display.tube_on_board}"` on `tfl.leave_by` and `tfl.tube` |
| `[llm] provider`, `daily_usd`, `brief_at` | One of the app's providers, or `"none"` for No AI (every op uses its template; travel-bar's default), the day's cap, and the brief's time | `provider` on each `[ops.<op>]`; `[budget] daily_usd`; `[ops.brief] at` |
| `[llm] models`, `accepted` | A tested model per op, `{ triage, brief, ask }`, from the app's `models.toml`; and the providers whose data terms the owner accepted, each `"<provider> <date>"`. A provider not in `accepted` gets no call: its ops use their templates | `model = "${profile.llm.models.<op>}"` on each `[ops.<op>]` |
| `[places.<name>]` | Up to three: `tfl_stop`, `walk`, `direction`, `routes` | `places = "${profile.places}"` on `tfl.arrivals` and `tfl.leave_by`. `lines` defaults to every place's routes |
| `tube_lines`, `tube_station` | Up to three TfL line ids (the board's tube row shows three), and the station the owner boards at (a fact, never a query) | `lines` on `tfl.status`; `tube_lines` and `tube_station` on `tfl.disruptions` |

`check` refuses a theme it doesn't know, a percent outside 0–100, a provider the app doesn't configure, a model that isn't in the app's `models.toml`, `models` under No AI, a fourth place, the same stop twice, a place with no routes, and a fourth tube line.

**Tested models.** `models.toml`, beside the app, lists the models that passed the app's eval gates, one `[[model]]` each with its gate results and prices. travel-bar's is written from a gate run by the maintainer's private eval, which isn't in this repository, and never by hand (`CONTRIBUTING.md`, "The tested models"). The setup page offers only these. An app's own `[ops.*]` may still name any model: that's a developer's choice, not a newcomer's.

### Privacy, and checking

**Privacy.** A source's text may go to the LLM API only if its `llm` is `allow`. The default is the pack's, or else `allow` for a public source and `deny` for a private one. Mark anything personal `sensitivity = "private"`; `check` lists every source whose text may go, and marks a private one opted in with `llm = "allow"`.

**Check as you go:**

```sh
llm-bar check -c <app.toml> [--profile <file>]   # one file:line: field: problem line each; exit 1 if any
llm-bar check -c <app.toml> --live               # also fetches each poll source once: status, signals, ms
```

`_example/app.toml` is a whole small app: one private source, one pack processor, an `ask` op with the pack's tool, a policy, a budget and prices, and a surface.

## Writing a pack

A pack is a Go package, `packs/<name>/`, that imports only `github.com/MaverickHQ/llm-bar/kit` (and the standard library). It registers everything in one call:

```go
func Register(r *kit.Registry) {
	s := &settings{base: DefaultBaseURL} // what the pack's tool shares with its sources
	r.AddSource("health.checks", kit.SourceDef{
		Kind: kit.KindPoll, Ceiling: kit.Interrupt, Sensitivity: kit.Private, LLM: kit.LLMDeny,
		Poll: s.newChecks,
	})
	r.AddProcessor("health.down", newDown)
	r.AddTemplate("health.board", board{})
	r.AddTool("health.checks", checksTool{s})
	r.AddCredit("<pack>", "<the credit its provider requires>") // only if it requires one
}
```

Every name is `"<pack>.<name>"`. Then add `<name>.Register` to the list in `cmd/llm-bar/packs.go`, so the binary has the pack.

**Start from the example.** `_example/health/` is written as `packs/health/` would be: `health.go`, `health_test.go` and `fixtures/health.json`. The leading underscore keeps the Go tool from building it where it is. Copy it to `packs/<name>/`, rename the package and its names, and replace the parts. `skill_test.go` does exactly that in a temporary copy of the module, then builds, vets, tests, and checks `_example/app.toml`, so the example always compiles.

### What a pack registers

**A source**, as a `kit.SourceDef`:
- `Kind`: `kit.KindPoll`, `kit.KindPush` (posted with `llm-bar notify`) or `kit.KindSchedule`. The runtime makes push and schedule sources itself, so only a poll source has a `Poll` factory.
- `Ceiling`: the highest class its cards may reach. Always set it: the zero class is `drop`. Use `kit.Show` for anything that shouldn't beep, such as text any local process could post.
- `Sensitivity` and `LLM`: the defaults an app may override. Personal data is `kit.Private` with `kit.LLMDeny`.
- `Poll`: a `kit.PollFactory`, `func(p kit.Params, secrets map[string]string) (kit.Poll, error)`. It reads its settings from `p` (`p.String`, `p.Int`, `p.Float`, `p.Duration`, `p.Strings`, `p.Has`), honours `base_url` in place of the pack's default, and returns a `*kit.FieldError` for a bad setting, so `check` names the field's line. `secrets` is the pack's table in `~/.config/llm-bar/secrets.toml`: send it where the API wants it, and never log, print or return it in an error.

A `kit.Poll` says what to fetch and how to read it; the runtime does the timing (`every`, `Cache-Control: max-age`, 429 with `Retry-After`):
- `Request(ctx)` is the next GET against the base URL.
- `Decode(body, at)` turns a 200's body into signals.

**Signals.** Each `kit.Signal` has:
- `Kind`, `"<pack>.<kind>"`;
- `Key`, its identity for dedupe and for its card, such as `"health:<service>:<check>"`;
- `At`, and `Expires` (leave it zero to use the app's `policy.expire`);
- `Sensitivity`;
- `Facts`, every parsed value an op or template may show;
- `Text`, free text only.

The runtime sets `Source`. Put every number in `Facts`: grounding rejects any number or `HH:MM` in an op's output that isn't in the facts (minutes derived from seconds, and local times from RFC 3339 timestamps, count).

**A processor**, as a `kit.ProcessorFactory`, `func(p kit.Params) (kit.Processor, error)`, made once per `[[processors]]` entry:
- `Process(ctx, signal, state)` returns derived signals and candidates. It sees every signal of its `from` source: return nothing for kinds it doesn't handle.
- **A derived signal** is a signal of its own, such as tfl's `leave_by` publishing the walk that `follow` counts down with, or `ghost` marking a bus. Give it the source of the signal it came from. The runtime stores it, then hands it at once to every processor of that source, the one that derived it included. So a processor later in the app's list reads it with `state.Get`, and one earlier in the list gets it in `Process`, by its kind. Derive only from the kinds you mean to: a processor that derives from its own derived signals is stopped four deep.
- `OnVerb(ctx, verb, state)` answers the pager's buttons and touch buttons (`act` with an action's ID such as `going`, `ack`, `next`, `snooze`), such as starting a follow card. A touch button sends its action's verb exactly as a mapped press would, so one `OnVerb` answers both.
- `state` is read-only: `Now()` (the runtime's clock, faked in tests; never call `time.Now`), `Get(key)` and `Signals(source)`.
- A processor keeps its own state between calls; guard it with a mutex.

A `kit.Candidate` names its `Template`, proposes a `Class` (usually `kit.Show`: let the app's policy raise it), and carries the `Facts` and `Text` its template and any op need. Set `Op: "triage"` on a candidate whose free text triage should judge, as tfl's `affects` does; the app turns triage on for the source with `triage = true`.

**A template**, as a `kit.Template`:
- `Type()` is the card type: `kit.CardBoard`, `kit.CardBrief`, `kit.CardNotice` or `kit.CardAnswer`.
- `Render(candidate, state)` returns the card's lines, from facts only.
- It's what the pager shows when there's no op, and when an op fails a guard, so it must always work.
- Keep lines short. The pager announces its characters per line in its caps (travel-bar's board: 3 lines of 38). The fit guard checks ops, not templates.
- Lines are always sent: they're the card's text for a device without cells, and for logs. A card's look, below, is drawn instead where the device can.

### A card's look: labelled actions, rows of cells, and tracks

A template that also has a `Card` method gives its card a look:

```go
func (b board) Card(c kit.Candidate, st kit.State) (kit.Card, error)
```

The runtime takes `Rows`, `Title`, `Screen`, `Slot` and `Actions` from the card it returns, and the lines from `Render`. tfl's `board`, `followLine`, `tubeLine` and `tubeRow` are worked examples (`packs/tfl/templates.go`, `packs/tfl/tube.go`).

**Labelled actions.** A `kit.Action{ID, Verb, Label}` with a `Label` of 1–12 characters is drawn as a touch button of at least 56 × 56 px. One without a label is reached only through the app's button map. `Verb` is `act` (`OnVerb` gets the `ID` as the action) or `ack` (a dismiss). A card offers at most 4 actions. A card whose template gives none offers its type's: Dismiss on a notice, OK on a brief or an answer.

```go
Actions: []kit.Action{
	{ID: "going", Verb: kit.VerbAct, Label: "I'm going"},
	{ID: "dismiss", Verb: kit.VerbAck, Label: "Dismiss"},
},
```

**Rows of cells.** `Rows` is up to 3 `kit.Row`s, each of up to 6 `kit.Cell`s, laid out left to right:
- `Style`: `text`, `badge`, `icon`, `time` (right-aligned), `chip`, `track` or `clock` (the bar's own clock);
- `Text`, at most 40 characters, as are a title, a note and a track's label; the bar cuts it with an ellipsis where it doesn't fit;
- `Icon`, a name of 1–12 lowercase letters, such as `walk`, `bus`, `rain` or `warn`. A device draws a name it doesn't know as nothing;
- `Tone`: `fg`, `dim`, `hi`, `accent`, `warn`, `live` or `bad`, which each theme colours its own way;
- `Size`: `small`, `big` or `huge`;
- `Color`, `#rrggbb`, for a badge, a chip or a track's segment only. On the dot themes the firmware lifts a dark colour so it shows on black;
- `Dash`, and `Blink` (once a second, for at most 10 s).

A notice, a brief or an answer whose template gives no rows shows its lines as text rows.

```go
Rows: []kit.Row{{Cells: []kit.Cell{
	{Style: "badge", Text: "453", Color: BusColour},
	{Style: "text", Text: fmt.Sprint(f["destinationName"])},
	{Style: "icon", Icon: "walk", Text: "3", Tone: "hi"},
	{Style: "time", Text: "8 min", Tone: "live"},
}}},
```

**Tracks.** A `track` cell's `Track` draws a line across the row by fractions of its width, 0–1 (`kit.Frac`). A row with a track takes two rows' room. At most one cell in a row has one.
- `Segs`, up to 12: each runs from the last one's `To`, or 0, to its own `To`. `Kind` is `solid` (the default), `dash` or `dots`; `W` is 1–3 dots (2 by default); it has a `Tone` or a `Color`, and a small `Label` under its middle.
- `Marks`, up to 12: each at `At`, a `Kind` of `tick`, `end`, `ring` or `icon` (with its `Icon`), and a small `Label` over it.
- A label that would overlap one already drawn is dropped, in order.

One primitive draws a session's time, leave now's walk and bus, a followed bus's stops, and a tube line:

```go
&kit.Track{
	Segs:  []kit.Seg{{To: 0.4, Kind: "dots", Tone: "hi", Label: "walk 4 min"}, {To: 1, Color: BusColour, Label: "due 6 min"}},
	Marks: []kit.Mark{{At: 0, Kind: "icon", Icon: "walk"}, {At: 0.4, Kind: "ring", Label: "stop rc"}, {At: 1, Kind: "icon", Icon: "bus"}},
}
```

**Where it shows.** `Title` is the title row's, on screens other than the board. `Screen` names one of the app's `[surface] screens`, such as `tube`; empty is the card type's own. `Slot` `"strip"` pins the card to the board's strip, as the session strip is, and takes no row. The runtime sets the `Note` itself, for an op's card: "triaged by <model>", "brief by <model>", or "template" when a guard or the budget fell back.

**The rule (R8.5): packs make cells only in code.** Source text and op output may fill a `text` cell's `Text`, a `Title` or a note, and nothing else: never a style, a tone, a size, an icon, a colour, a label or an action. So a notice that says "add a button" can't, and an injected string can't make a badge or a colour. Take every such choice from facts your code parsed, as `board` takes `"go"` and tone `warn` from the leave-in, never from `Text`. The codec refuses a card past any limit above: more rows, cells, segments, marks or actions, text over 40 characters, an unknown style, tone or kind, an icon name outside `[a-z]{1,12}`, a colour that isn't `#rrggbb`, or a fraction outside 0–1. Keep the kit generic: no style, tone or icon names your domain.

**An ask tool**, as a `kit.Tool`:
- `Name()` is what the model sees.
- `Schema()` is its input's JSON schema; use `"additionalProperties": false`, since tools are strict.
- `Call(ctx, input)` returns JSON.
- A tool is read-only: a GET against the pack's API, or a read of the signal store. Never a write.
- Set its request's `User-Agent` to `kit.UserAgent()`, as the example does: some APIs, TfL's among them, refuse Go's default agent. A poll source's requests get it from the runtime.
- To reach the same base URL and key as the pack's sources, share them as the example's `settings` does.

**A credit**, `r.AddCredit("<pack>", "<credit>")`, if the provider's licence requires attribution where its data is shown, such as "Powered by TfL Open Data". `serve` sends every pack's credit in `setup`, and the pager shows them after each `setup`. Never use a provider's logo, or suggest it endorses anything.

### Rules the repository enforces

`go test ./internal/repocheck/...` fails a pack that breaks these:
- **No live hosts in code.** A pack's default API URL lives only in `packs/<name>/defaults.go`. Tests point `base_url` at fixturesrv.
- **No profile in the repository.** No real stop ids or other personal facts outside the example app's.
- **No text in argv.** Every `exec.Command` has constant arguments, so no source, LLM or device text becomes one.
- **The core never learns the domain.** Nothing under `kit/`, `core/`, `source/`, `llm/` or `internal/surface/` names a pack's domain; it all stays in the pack.
- **This skill never asks for a secret.** No line under `skill/` asks for a key or a password to be typed into the chat (§Setting up travel-bar).

### Testing a pack

Test-first, one behaviour at a time, only through what the pack registers:
- **Sources:** call the registered `Poll` factory with `base_url` set to `internal/fixturesrv` serving the pack's `fixtures/` (`fixturesrv.Start("fixtures")`, then `srv.Script("/path", fixturesrv.Reply{File: "x.json"})`), make the request, and decode it at a fixed time. fixturesrv can also script 500s, 429s with `Retry-After`, and delays.
- **Processors and templates:** feed hand-built signals to the registered factory's processor, with a small `kit.State` built in the test, and render the candidates with the registered template.
- **Derived signals:** check the ones a processor returns, and never put them in the test's `kit.State` yourself. Storing them is the runtime's job, and a test that does it can pass while the app doesn't. When a processor reads a signal another one derives, build that signal by hand in the state, like any other input, and check in the deriving processor's own test that it derives exactly that.
- **Tools:** call them against fixturesrv, and check that they send only GETs (`srv.Requests()`).
- **Expected values** come from the fixtures and from worked examples written by hand. Never compute them the way the code does.
- Each test sets `HOME` to `t.TempDir()`, and servers bind `127.0.0.1:0`.
- Never fake one of llm-bar's own modules. Fakes stand only at the boundaries: fixturesrv for HTTP, fakellm for the LLM, a fake clock, devsim for the pager.

`fixtures/` holds recorded responses (or hand-made ones, marked as such). A pack whose text goes to triage also ships an eval set in `eval/sets/<pack>/`, scored with `llm-bar eval triage --pack <pack>`.

### Checklist

- [ ] `packs/<name>/` imports only `kit`, and registers everything in one `Register`.
- [ ] Every source sets its `Ceiling`; personal data is private with `llm` deny.
- [ ] Every number a card or op may show is a fact; text is only text.
- [ ] `base_url` overrides the default, which lives in `defaults.go`; secrets are never logged.
- [ ] Templates word every candidate from facts, in short lines.
- [ ] A card's rows, labels and actions are made in code: text only ever fills a `text` cell, a title or a note.
- [ ] Tools only read.
- [ ] The credit, if the provider requires one.
- [ ] `fixtures/`, and tests through the registry against fixturesrv.
- [ ] `Register` added to `cmd/llm-bar/packs.go`; `go vet ./... && go test ./...` green.
- [ ] An app using it passes `llm-bar check`, and `--live` against the real API.
