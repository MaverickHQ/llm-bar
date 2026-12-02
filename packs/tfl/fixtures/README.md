# The tfl pack's own fixtures

The recorded TfL responses are in the repository's `testdata/tfl/` (see its README). This directory holds what the pack's tests need beyond them (R10.4). Tests serve it with `fixturesrv.Start("fixtures")`.

## `line_disruption_453_88.json`: hand-made, not captured

The recorded `/Line/453,88/Disruption` (`testdata/tfl/line_disruption.json`) is `[]`: neither line had a disruption on 2026-10-31. So this file stands in for that request's answer when a test needs disruptions on the profile's lines (tasks 5.4 and 5.6).

It's four entries copied from the real `testdata/tfl/mode_bus_disruption.json`, recorded 2026-10-31. **Only the route names in each `description` were edited by hand.** Every other byte of each entry is the real one's, including `created` and `lastUpdate`.

| # | Copy of | Edit | Names |
|---|---|---|---|
| 1 | PEMBRIDGE ROAD, W8 | `ROUTE 31` → `ROUTE 453` | 453 |
| 2 | NOTTINGHAM ROAD, SOUTH CROYDON | `Route 468` → `Route 88` | 88 |
| 3 | LONSDALE AVENUE | `ROUTES 104 and 304` → `ROUTES 88 and 453` | both |
| 4 | MAIN ROAD, Knockholt | `ROUTES R5 and R10 are` → `Buses are` | neither |

Entry 1 also has a time in its text ("until 18:00"), which the content-key test changes.
