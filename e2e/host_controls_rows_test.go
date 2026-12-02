package e2e

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// Lane controls' 6.4a (S1-13, phase 2's R10.3, ADR 0012): the board's rows
// with places, as the example app runs them: its arrivals source polls each
// place's stop, and leave_by takes each place's walk and routes.

// The places' other stops, made up: the repository names no stop but the
// example's (internal/repocheck, R13.3).
const (
	stopMain = "MAINSTOP"
	stopWork = "WORKSTOP"
)

// arrivalsOf is the arrivals source's request for one place's stop: one a
// place, as the live TfL answers a list of stops with 404 (checkpoint
// 11.2's F9), and fixturesrv does too.
func arrivalsOf(stop string) string { return "/StopPoint/" + stop + "/Arrivals" }

// placesProfile is testProfile with three places, each with its walk and
// routes (phase 2's R10.1).
const placesProfile = `timezone    = "Europe/London"
quiet_hours = "22:30-06:45"
lines       = ["453", "88"]

[windows.commute]
days = "Mon-Fri"
at   = "07:30-09:00"

[places.home]
tfl_stop  = "490000173RC"
walk      = "4m"
direction = "towards Marylebone"
routes    = ["453", "88"]

[places.main]
tfl_stop  = "MAINSTOP"
walk      = "8m"
direction = "towards Victoria"
routes    = ["13", "139"]

[places.work]
tfl_stop  = "WORKSTOP"
walk      = "2m"
direction = "towards Euston"
routes    = ["30"]
`

// noon is 12:00 on Monday 2 November 2026, in London (UTC in November):
// outside the commute window and quiet hours, so no row interrupts.
const noon = "2026-11-02T12:00:00Z"

// A prediction is one entry of a hand-made arrivals answer.
type prediction struct {
	vehicle, stop, line, dest, expected string // expected is "15:04:05" on 2 November
}

// arrivalsJSON is TfL's /StopPoint/{ids}/Arrivals answer holding arrs, in
// their order, as the arrivals source reads it.
func arrivalsJSON(t *testing.T, arrs ...prediction) []byte {
	t.Helper()
	var out []map[string]any
	for _, a := range arrs {
		exp, err := time.Parse(time.RFC3339, "2026-11-02T"+a.expected+"Z")
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, map[string]any{
			"vehicleId": a.vehicle, "naptanId": a.stop, "platformName": "X", "lineName": a.line,
			"destinationName": a.dest, "expectedArrival": exp.Format(time.RFC3339),
			"timeToStation": int64(exp.Sub(time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)) / time.Second),
		})
	}
	b, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// isBusRow is whether a card is a bus row on the board: leave_by's, keyed
// tfl:row:<n> with places, or tfl:arr:<stop>:<vehicle> in phase 1's form.
func isBusRow(c protocol.Card) bool {
	return c.Type == "board" && (strings.HasPrefix(c.ID, "tfl:row:") || strings.HasPrefix(c.ID, "tfl:arr:"))
}

// A board is the bus rows a pager holds, as its lines come: each card adds
// or replaces a row, and each clear takes one away.
type board struct {
	rows map[string]protocol.Card
	most int // the most rows it has held at once
	seen []string
}

// take applies one line from serve.
func (b *board) take(t *testing.T, line string) {
	t.Helper()
	b.seen = append(b.seen, line)
	m, err := protocol.Decode([]byte(line))
	if err != nil {
		t.Fatalf("serve sent a line the protocol rejects: %v\n%s", err, line)
	}
	switch m := m.(type) {
	case protocol.CardMsg:
		if isBusRow(m.Card) {
			b.rows[m.Card.ID] = m.Card
		}
	case protocol.Clear:
		delete(b.rows, m.ID)
	}
	b.most = max(b.most, len(b.rows))
}

// TestFirstPollShowsThreeRows (S1-13, phase 2's R10.3): with three places,
// the first poll's five arrivals, one GET a stop (checkpoint 11.2's F9),
// each in an order TfL could answer in (its answer isn't sorted), put three
// bus rows on the pager, and it never holds more.
//
// Worked by hand at 12:00:00, with margin 1 (each leave-in has 30 s to
// spare, so the test's seconds don't move it):
//   - 453 at home (walk 4) at 12:15:30 leaves in ⌊15m30s − 5m⌋ = 10;
//   - 139 at main (walk 8) at 12:20:30 in ⌊20m30s − 9m⌋ = 11;
//   - 30 at work (walk 2) at 12:07:30 in ⌊7m30s − 3m⌋ = 4, due 7;
//   - 88 at home at 12:07:30 in ⌊7m30s − 5m⌋ = 2, due 7;
//   - 13 at main at 12:12:30 in ⌊12m30s − 9m⌋ = 3, due 12.
//
// The rows, the three with the soonest leave, are the 88, the 13 and the 30.
// Which card holds which is TestMissedRowIsReplaced's (packs/tfl).
func TestFirstPollShowsThreeRows(t *testing.T) {
	r := newRig(t)
	for at, arrs := range map[string][]prediction{
		stop:     {{"V453", stop, "453", "Marylebone", "12:15:30"}, {"V88", stop, "88", "Camden Town", "12:07:30"}},
		stopMain: {{"V139", stopMain, "139", "Waterloo", "12:20:30"}, {"V13", stopMain, "13", "Aldwych", "12:12:30"}},
		stopWork: {{"V30", stopWork, "30", "Hackney Wick", "12:07:30"}},
	} {
		r.fixture(t, "tfl/arrivals_"+at+".json", arrivalsJSON(t, arrs...))
		r.fx.Script(arrivalsOf(at), fixturesrv.Reply{File: "tfl/arrivals_" + at + ".json"})
	}
	r.serve(t, "--profile", r.writeProfile(t, placesProfile), "--clock", noon)
	d := r.pagerOn(t)

	want := []string{
		"13 Aldwych  leave in 3  due 12",
		"30 Hackney Wick  leave in 4  due 7",
		"88 Camden Town  leave in 2  due 7",
	}
	b := &board{rows: map[string]protocol.Card{}}
	for deadline := time.Now().Add(waitFor); !slices.Equal(b.lines(), want) && time.Now().Before(deadline); {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		b.take(t, line)
	}
	for _, line := range drain(d) {
		b.take(t, line)
	}

	if b.most > 3 {
		t.Errorf("the pager held %d bus rows at once; want three at most (R10.3)", b.most)
	}
	if got := b.lines(); !slices.Equal(got, want) {
		t.Errorf("after the first poll, the pager's bus rows read\n  %s\nwant\n  %s\nit got:\n%s",
			strings.Join(got, "\n  "), strings.Join(want, "\n  "), strings.Join(b.seen, "\n"))
	}
}

// lines are the board's rows' lines, sorted, each "id: line" when a card
// has other than one line.
func (b *board) lines() []string {
	var out []string
	for id, c := range b.rows {
		if len(c.Lines) == 1 {
			out = append(out, c.Lines[0])
		} else {
			out = append(out, fmt.Sprintf("%s: %q", id, c.Lines))
		}
	}
	slices.Sort(out)
	return out
}
