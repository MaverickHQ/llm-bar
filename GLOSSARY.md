# llm-bar

llm-bar is a dev kit for building LLM pagers: small two-button devices that watch data sources, let an LLM triage and phrase what matters, and leave every decision that matters to deterministic rules. These are the words its code, tests and docs use, each in one sense only; a word to avoid is one that would blur it.

## Products

**llm-bar**:
The kit: the host runtime, the one pager firmware, the packs and the tools for building LLM pagers.
_Avoid_: pagerkit

**app**:
A pager product, defined entirely by configuration over packs.
_Avoid_: project, product config

**travel-bar**:
The first app. It tells the owner when to leave for the bus.

**desk pager**:
herdr-pager's pager for coding agents. Its host, pager-bridge, shares the owner's Mac with llm-bar; a board runs one or the other, and travel-bar's is travel-bar's alone.
_Avoid_: "the pager", which is ambiguous here

**pack**:
A reusable bundle for one data domain: its sources, processors, templates, ask tools and credit.
_Avoid_: plugin, integration

**profile**:
The owner's personal facts that an app relies on: places, stops, walk times, lines, quiet hours and windows. It is private to the owner.
_Avoid_: settings, preferences

## Data

**source**:
Where signals come from: something polled, something pushed to the pager, or a schedule.
_Avoid_: feed, input

**signal**:
One normalised observation from a source, carrying facts and possibly text, with a key and an expiry.
_Avoid_: event, message

**derived signal**:
A signal a processor makes from another, such as ghost's mark on a bus. It's stored before the next processor reads the signal it came from, so the app's order of processors matters.

**fact**:
A value parsed from data, such as a time, a number or an id. Facts are the only source of numbers on screen.

**text**:
Free text from a source. It is untrusted, and never an instruction.
_Avoid_: content, message

**sensitivity**:
Whether a source's text is public, or private and therefore kept from the LLM unless the owner allows it.

**credit**:
The attribution a data provider requires wherever its data is shown.
_Avoid_: attribution notice, licence text

## Deciding

**processor**:
A deterministic rule over signals that derives what code can know, or answers a verb.
_Avoid_: filter, handler

**candidate**:
Something that might be shown, before the router decides its class.

**provider**:
Where an op's LLM calls go: Claude, or another endpoint that speaks the same API, such as MiniMax. Each op names one.
_Avoid_: backend, vendor

**op**:
One LLM operation: triage, brief or ask.
_Avoid_: prompt, LLM call

**triage**:
The op that judges whether a free-text notice affects the owner, how severe it is, and puts it in one line.

**brief**:
The op that composes a one-screen summary at a scheduled time.

**ask**:
The op that answers the owner's question using packs' read-only tools.

**guard**:
A check an op's output must pass before it is shown.

**grounding**:
The rule that every number and clock time an op writes appears in the facts it was given.

**template**:
The deterministic wording for a candidate, used when there is no op or an op's output fails a guard.

**template marker**:
The sign on the board that some cards are showing templates in place of ops.

**content key**:
What makes two notices the same for triage: their text and affected lines, but not their metadata.

**budget**:
The most the LLM may spend in a day, and the most runs an op may make in an hour (one question is one run), before the pager falls back to templates.

**class**:
What the router does with a card: interrupt, show, queue, log or drop.

**interrupt**:
The class that shows a card and plays a tone.
_Avoid_: alert, page

**ceiling**:
The highest class any card from a given source may reach.

**router**:
The deterministic policy that gives every candidate its class.

**quiet hours**:
Times when no tone plays and interrupts are shown quietly.

**tone cap**:
The most tones in a rolling hour; past it, interrupts go without one. An interrupt plays its tone once, however its lines change.

**snooze**:
No tones for a while, from the owner's latest snooze. Cards, interrupts too, still come.

**dismiss**:
The owner's acknowledge on a card: it's cleared, and stays off until nothing for it has come for as long as it lasted. An answer to a new question isn't held off by the last one's.

**window**:
A named period in the profile, such as the weekday commute.

**place**:
One of up to three stops in the profile (`[places.<name>]`): its TfL stop, the walk to it, its direction and the routes taken from it. The first is `home`, which the offline fetch uses.
_Avoid_: location, station

**stop pair**:
TfL's two stops on either side of a road, under an id of their own, of the type `NaptanOnstreetBusCoachStopPair`. TfL answers a single stop's id with its pair. A pair has no arrivals, so a place's stop must be one of its two stops: `check --live` and the setup page refuse a pair, naming both.
_Avoid_: stop, for the pair; cluster, which is TfL's word for something else

**stop cluster**:
TfL's group of stops around a junction, under an id of its own, of the type `NaptanOnstreetBusCoachStopCluster`. Like a stop pair it has no arrivals of its own; its children are its stops, and a search by name offers them.
_Avoid_: stop area, for either

## On the pager

**card**:
What the pager shows: board rows, a brief, a notice or an answer.
_Avoid_: notification, page

**surface**:
A device that shows cards and sends verbs back.
_Avoid_: display, client

**caps**:
What a surface can do: its lines, the characters each line holds, each line's width in pixels and its font's advances, its buttons, its audio. The guards fit lines to them.

**setup**:
What the host tells a surface after it connects, and again after a reload: screens, the button map, the offline fetch, the credits and the look (the theme and the backlight's levels).

**verb**:
An action the owner takes on the pager: next, acknowledge, act or snooze.
_Avoid_: command, event

**leave-by**:
The minutes until the owner must leave to catch a bus: its expected arrival, less now, the walk and a margin, rounded down. At zero or below it is "leave now", once per bus, until the bus is "missed": due sooner than the walk alone.

**nothing-due row**:
A board row for a place's route with no bus due: `<route> · nothing due`, with no leave-by and no tone. Such rows come after the timed rows, in the profile's route order, and only while there's room among the board's rows. The route's timed row takes its place at the next poll that has a time.

**ghost bus**:
A prediction that slides later as fast as time passes, or a bus that drops out of the feed and comes back. It never triggers "leave now".

**follow**:
Tracking the one bus the owner said they're taking, counting down to "leave now" at its leave time, as leave-by does, then hurry and missed.

**offline fetch**:
The pager fetching arrivals itself when it has lost the host for a minute. Its rows are marked "offline".

**stale**:
A card whose source is failing, marked so on the board until it expires.

**pairing**:
Joining a pager to the host over USB, in two steps: an offer with nothing secret, then, once both fingerprints are confirmed on the pager (a 1 s BOOT hold) and on the Mac, the Wi-Fi networks. A paired pager is paired again with `provision --pair-again`.
_Avoid_: provisioning, in prose; `provision` is the command

**session**:
A stretch of time when an app is on, started from the bar, `llm-bar on`, the setup page or a planned slot, and ending by itself. Outside one, nothing polls, no op calls the LLM, no tone plays and the bar shows the app's off card.
_Avoid_: run, mode

**action strip**:
The row of touch buttons at the bottom of the screen, 14 dots (56 px) tall: the selected card's labelled actions. While a session runs it holds the session strip, the card in the `strip` slot (when it ends, +15, Mute and End); a tapped row's actions take its place for 8 s.
_Avoid_: toolbar, button bar

**theme**:
How the bar paints the one layout: `platform` (amber dots, the default), `tracker` (coloured dots) or `map` (crisp, in Montserrat). A theme is a palette and a way of painting only, so every box and touch target is the same in each.
_Avoid_: skin, style (a cell's style is another thing)

**cell**:
One part of a card's row, made in a pack's code: a style (text, badge, icon, time, chip, track or clock), with an optional tone, size and colour. Source and LLM text may fill only a text cell's text, never a style, an icon, a colour or a button.

**track**:
A cell that draws a line across its row by fractions of its width: segments (solid, dashed or dotted, labelled below) and marks (ticks, ends, rings and icons, labelled above). It draws the session's line, leave now, following and the tube lines.
_Avoid_: span, progress bar

**order**:
A card's place among the board's rows, 1 to 99. The bar keeps the rows sorted by it, cards without one after those with one, so a row that comes back is in its place. travel-bar's bus rows are 1 to 3, and its tube row 9. On the tube screen, a line's card has its line's place in the profile's `tube_lines`, from 1.

**setup page**:
The page on the Mac, served by `llm-bar setup` on 127.0.0.1 behind a one-time token and a key in its address, where the owner picks stops, tube lines, sessions, the look and the AI's budget, with a preview of the bar. It also takes a newcomer along the Setup line, and later opens on Manage. It writes only the profile (after `check` passes, and asks `serve` to reload it), the secrets file, `devices.toml` and the launchd agent.
_Avoid_: settings page, dashboard; not the `setup` message a surface gets

## Onboarding

**newcomer**:
Anyone setting travel-bar up from Homebrew or a published archive, with none of the owner's tools: no Go, no ESP-IDF, no Node and no checkout.
_Avoid_: user, customer

**Setup line**:
The setup page's way from a blank bar to the first board, in eleven stations: this Mac, the TfL key, AI, stops, tube lines, sessions and look, flash, Wi-Fi, pair, run at login and first board, with the firewall's between pair and run at login only while it blocks llm-bar.
_Avoid_: wizard, onboarding flow

**station**:
One step of the Setup line. A station is *done*, *now*, *needs you* or *to do*, worked out from the files and the bar, never from what the page remembers.
_Avoid_: step, page

**Manage**:
The setup page's view once setup is done, in four sections: the bar, keys and AI, your travel, and this Mac (run at login and `doctor`'s checks).

**tested model**:
A model in the release's `models.toml` that passed travel-bar's eval gates, with its prices and gates. The page offers only these; `check` refuses a model that isn't one.
_Avoid_: supported model, approved model

**No AI**:
A profile with no provider (`[llm] provider = "none"`), travel-bar's default. No op calls an LLM: every card uses its template, and leave-by, the times and the tones work as they do with AI.
_Avoid_: offline mode, templates only

## Publishing

**public tree**:
What the world sees of llm-bar: the files an export writes into the public clone, one commit per version.
_Avoid_: public branch, mirror

**export**:
Copying a commit's allowlisted files into the public clone after the scans pass. It never commits or pushes.
_Avoid_: sync, mirror

**allowlist**:
`publish.allowlist`: the only paths that can go public. Anything not on it stays private.

**denylist**:
The owner's private list of values that must never be public, such as their stops and network names. It lives outside the repository.

**release candidate**:
A version tagged `v<x.y.z>-rc.<n>`, published as a pre-release, so the release is rehearsed on GitHub before the real one.
_Avoid_: beta

**tap**:
The owner's Homebrew repository, `MaverickHQ/homebrew-tap`, which holds llm-bar's formula beside herdr-pager's.

**bottle**:
Homebrew's ready-built package of a formula: the one the release workflow builds on macOS 15 for Apple silicon and publishes with the release, so `brew install` needs no build tools.

**Homebrew's service**:
What `brew services start llm-bar` loads: a launchd agent of Homebrew's, `homebrew.mxcl.llm-bar.plist`, that runs `llm-bar serve` at login. For a Homebrew install it takes the place of the setup page's own agent, which `doctor` warns of when both are there.
_Avoid_: daemon
