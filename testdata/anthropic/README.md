# Messages API fixtures: not captured

**These responses were not captured.** They were written by hand on 2026-10-31 (task 1.5), because there was no Anthropic credential on the Mac (ADR 0003). The shapes come from the API reference as anthropic-sdk-go v1.84.0 models it (`message.go`'s `Message`, `ToolUseBlock` and `RefusalStopDetails`; `shared/shared.go`'s `ErrorResponse`). Every id, token count and message text is made up. The fake Messages API that lane llm's adapter tests use (seam S1-6, tasks 4.8 and 4.9) serves them, and `TestAnthropicFixturesDecode` (`internal/fixtures`) checks that each decodes into the SDK's types with the values below.

## Format

Each file is one HTTP response, as a fake server should give it:

```json
{"status": 200, "headers": {"content-type": "application/json", "request-id": "…"}, "body": { … }}
```

`body` is the JSON body exactly as the API would send it. Header names are lower case.

The message bodies have the fields every Messages API response has: `id`, `type`, `role`, `model`, `content`, `stop_reason`, `stop_sequence`, `stop_details` (`null` unless refused), `container` (`null`), and `usage` (`input_tokens`, the cache counts, `output_tokens`, `server_tool_use`, `service_tier`). They leave out the newer `usage` fields whose values the reference doesn't fix (`inference_geo`, `output_tokens_details`, `speed`) and `diagnostics`; the SDK reads them as absent.

## The files

| File | Status | What | Checked |
|---|---|---|---|
| `triage.json` | 200 | Triage's structured output (design §Op schemas): one text block holding `{"affects_me": true, "severity": "major", "line": "453 towards Marylebone diverted via Wigmore Street"}` | `end_turn`; the text has `affects_me`, a severity of `minor`, `major` or `severe`, and a `line` |
| `brief.json` | 200 | Brief's structured output: three `lines` | `end_turn`; 1–3 lines and no `understood` |
| `ask_tool_use.json` | 200 | Ask's first turn: one `tool_use` block calling `arrivals` with `{"stop": "490000173RC"}` | `tool_use`; a tool id, the name `arrivals`, an input object |
| `ask_answer.json` | 200 | Ask's last turn, after the tool's result: `{"understood": "To King's Cross St Pancras:", "lines": [two lines]}`, the first line starting with what was understood (R7.2) | `end_turn`; `understood`, and 1–2 lines |
| `ask_tool_use_thinking.json` | 200 | Ask's first turn when the model thinks first (F10, written 2026-11-09 in task 17.0b): a `thinking` block with its `signature`, a `redacted_thinking` block with its `data`, then the same `tool_use` as `ask_tool_use.json`. The signature and data are made up. The tool loop must send all three back unchanged | `tool_use`; the three blocks in that order |
| `minimax-tool-triage.json` | 200 | MiniMax-M3's triage through structured output's forced tool (R8.8, ADR 0007; written 2026-11-09 in task 17.0f, shaped like the 2026-11-01 probe's response, not captured): a `thinking` block, then a `tool_use` of `answer` whose input is triage's output. The model is `MiniMax-M3`, and `cache_read_input_tokens` is above 0, as the probe found caching automatic | `tool_use`; the answer tool with triage's output |
| `refusal.json` | 200 | A refusal (R8.3): `stop_reason` `refusal`, no content, and `stop_details` `{"type": "refusal", "category": "general_harms", "explanation": …}` | `refusal`; `stop_details` of type `refusal` with a category |
| `error_429.json` | 429 | `rate_limit_error`, with `retry-after: 12` | the error type, a message, a request id, and the header |
| `error_400.json` | 400 | `invalid_request_error`, which isn't retried (task 4.9) | the error type, a message and a request id |
| `error_529.json` | 529 | `overloaded_error`, which is retried (task 4.9) | the error type, a message and a request id |
| `error_401.json` | 401 | `authentication_error`: the key was refused (phase 3's 1.4, written 2026-11-24, for the page's Test access, R7.4: "the key was refused") | the error type, a message and a request id |
| `error_404.json` | 404 | `not_found_error`, naming the model: the key can't reach it (phase 3's 1.4, for Test access's "no access to this model") | the error type, a message and a request id |

Every message is from `claude-opus-5-5` with input and output tokens above 0. In `ask_answer.json`, the numbers 4 and 12 aren't grounded in any tool result here: grounding is lane llm's to test with its own fakellm scripts (S1-5), not this adapter fixture's.
