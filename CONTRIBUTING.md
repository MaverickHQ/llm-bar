# Contributing to llm-bar

Thank you for looking. llm-bar is one person's project, published so that others can use it too. This file says what you can send, how it's taken, and how to build and test the code.

## Issues

Issues are welcome: a bug, an idea, or a question the docs don't answer. Open one with a template from the [issues](https://github.com/MaverickHQ/llm-bar/issues/new/choose) page:
- **Bug:** llm-bar's version, your macOS, what happened, and `llm-bar doctor --json`. `doctor` never prints a key, but read its output before you paste it, and take out anything you'd rather keep to yourself, such as your stops.
- **Idea:** what you'd like, and the problem it solves.

**A security problem** never goes in an issue. Report it privately, as [`SECURITY.md`](SECURITY.md) says.

Expect an answer within a week or two, not hours.

## Pull requests

Pull requests aren't taken while publishing is export-only. This repository is published from a private working copy: each version is an export of one private commit, scanned before it's written, and it lands here as one commit. So a pull request here can't be merged, even a good one.

Send the change in an issue instead: what's wrong, what you'd change, and a diff if you have one. If it's taken, it's made in the private copy, test first, and it comes out with the next version, with your name in the CHANGELOG if you'd like it there.

Dependabot's pull requests are notices. It checks the Go modules and the workflows' actions every week. Its pull request says an update is due; the update is made in the private copy, checked there, and published with the next version. Then its pull request is closed.

## Build and test

You need a Mac with Apple silicon and Go 1.26 (`go.mod` pins the toolchain, and Go fetches it). For the firmware, ESP-IDF 5.5.6; for the emulator, the [lcd349-kit](https://github.com/MaverickHQ/lcd349-kit) `lcd349` CLI and libssh 0.12.2 through `pkg-config`.

To build and test, run `make build`, then `make check`. `make help` lists every target:

| What | Command |
|---|---|
| The host binary, `build/llm-bar` | `make build` |
| `go vet`, the Go tests and the firmware's host tests | `make check` |
| The firmware in the kit's emulator, every screen against its golden | `make e2e` |
| The board image, its size, and no credential in it | `make board-build board-size image-check` |
| staticcheck and shellcheck; govulncheck and a security scan | `make lint security` |
| All of the above but the board's size | `make gate` |
| The board checks, with the bar on USB | `LLMBAR_BOARD=1 go test -count=1 -timeout 60m ./tools/measure/...` ([`docs/measurements.md`](docs/measurements.md) says what they need) |

The tests never reach the network or your files. Each runs in a temporary `HOME`, against a fixture server holding TfL's and Open-Meteo's recorded answers (`testdata/`), a fake LLM and a simulated bar. The repository's own rules, in `internal/repocheck`, run with `go test ./...`. Among them:
- no test names a live API's host;
- no stop but the docs' example, `490000173RC`, outside the recordings;
- no source, bar or LLM text as a program's argument;
- no local path in a public file.

**How a change is made here,** so that one sent in an issue fits:
- **Test first.** Each change starts with a failing test at the boundary it changes: a program's output, the setup page over HTTP, the firmware's app core on the host, a screen in the emulator against its golden image. Fakes stand only at the edges: TfL, the LLM, the bar.
- **Expected values come from the recordings and the requirements,** never from what the code happens to return.
- **The docs' examples only:** the 453 and the 88 at Oxford Circus, stop `490000173RC`, towards Marylebone. Never your own stops, in a test, a fixture or a doc.
- **No new dependency** without a check of its licence, origin and version. No GPL code.
- `gofmt`, `go vet` and staticcheck are clean.

## The IDs in comments

The IDs in comments refer to the private design record: the requirements, designs, decisions, task lists, run logs and spikes' results (`spikes/…/RESULTS.md`) each version was built from. They aren't published, so a comment should make sense without them. [`docs/measurements.md`](docs/measurements.md) uses the same IDs, as the record of the board's checks: the phase and task that ran each one, and the requirement it measures. The ID says where a decision was recorded:

| ID | Is |
|---|---|
| `R2.5`, `N4` | A requirement, and a non-functional one, such as a latency budget |
| `D71` | A design decision |
| `S1-11`, `S4-5` | A seam under test: the boundary a test drives |
| `ADR 0024` | An architecture decision record |
| `9.3`, task `17.0g` | A task in a phase's task list |
| `O-44`, `W1` | An open item, and a scenario from an early analysis |
| "phase 3's …" | A phase's own requirement, decision or task |

## The tested models

`apps/travel-bar/models.toml` is written by a private eval, not by hand. It lists the models that passed travel-bar's gates, with their results and prices, for triage, the brief and ask: agreement with the reviewed cases, the beep decision, the prompt-injection cases, and latency. The cases and the gates' checks are in `eval/` (`llm-bar eval triage --pack tfl` scores triage on them), but the program that runs each model through the gates against its provider, and writes the file from that run, is private. So you can't regenerate the file from this repository. To suggest a model, open an issue: it's run through the gates in private, and added if it passes.

## Licence

llm-bar is Apache-2.0 ([`LICENSE`](LICENSE)). A change taken from an issue is published under the same licence.
