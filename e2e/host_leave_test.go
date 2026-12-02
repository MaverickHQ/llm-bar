package e2e

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// toMonday moves the recorded arrivals from Saturday 31 October 2026, 23:14
// UTC, to Monday 2 November, 08:14: inside the example's commute window
// (Mon–Fri 07:30–09:00, Europe/London, which is UTC in November) and outside
// its quiet hours (22:30–06:45).
const toMonday = 24*time.Hour + 9*time.Hour

// TestLeaveNowInterruptInWindow (S1-13, R3.2, R4.1): inside the commute
// window, the arrival the owner must leave for now is an interrupt, with
// the interrupt tone.
//
// Worked by hand: LTZ1294, moved, is expected at 08:22:05. At 08:16:30 (and
// for 35 s after) it's due in ⌊5m35s⌋ = 5 min, and with the walk of 4 m and
// the margin of 1 m, leave-in is ⌊35s⌋ = 0: leave now. The example's first
// interrupt rule holds: arrivals, leave_now, not unreliable, in_window
// ("commute").
func TestLeaveNowInterruptInWindow(t *testing.T) {
	r := newRigShifted(t, toMonday)
	r.helloFirst(arrivalsURL, "tfl/arrivals_1.json")
	r.serve(t, "--clock", "2026-11-02T08:16:30Z")
	d := r.pagerOn(t)

	c := cardFor(t, d, ltz1294)
	if want := []string{"453 Marylebone  leave now  due 5"}; !slices.Equal(c.Lines, want) {
		t.Errorf("card %s's lines are %q; want %q", c.ID, c.Lines, want)
	}
	if c.Class != "interrupt" || c.Tone != "interrupt" {
		t.Errorf("card %s is class %q with tone %q; want class interrupt with tone interrupt", c.ID, c.Class, c.Tone)
	}
}

// onePlaceProfile is testProfile with the example place's routes, the 453
// and the 88 (apps/travel-bar/llm-bar.toml's example).
const onePlaceProfile = testProfile + `routes    = ["453", "88"]
`

// TestNothingDueRowIsReplacedByItsTime (S1-13, R13.1, R13.3, D66): the
// example place's first poll has the 453 and no 88, so the board's rows
// are the 453's and one saying the 88 has nothing due. The next poll, 30 s
// later on serve's clock (the app's every = "30s"; the clock runs at five
// times the real rate), has the 88 too: its row shows its time, and no
// nothing-due row is left.
//
// Worked by hand, with walk 4 and margin 1, at noon on Monday 2 November
// (outside the commute window and quiet hours, so no row interrupts). The
// first poll comes as the session starts, between 12:00:00 and 12:00:27 on
// the clock, and the second 30 s after it, by 12:00:57, so each time has
// that much to spare:
//   - the 453 at 12:15:58 is due in 15 m and some seconds at both polls,
//     so due 15, and leaves in ⌊15 m … − 5 m⌋ = 10;
//   - the 88 at 12:07:58, at the second poll, is due 7 and leaves in 2.
//
// At the second poll the 88 leaves first, so it takes row 1 and the 453 row
// 2, where the nothing-due row was: that row isn't proposed again.
func TestNothingDueRowIsReplacedByItsTime(t *testing.T) {
	r := newRig(t)
	v453 := prediction{"V453", stop, "453", "Marylebone", "12:15:58"}
	v88 := prediction{"V88", stop, "88", "Camden Town", "12:07:58"}
	r.fixture(t, "tfl/arrivals_no88.json", arrivalsJSON(t, v453))
	r.fixture(t, "tfl/arrivals_both.json", arrivalsJSON(t, v453, v88))
	r.fx.Script(arrivalsURL, fixturesrv.Reply{File: "tfl/arrivals_no88.json"}, fixturesrv.Reply{File: "tfl/arrivals_both.json"})
	r.serve(t, "--profile", r.writeProfile(t, onePlaceProfile), "--clock", noon, "--speed", "5")
	d := r.pagerOn(t)

	polls := func() int {
		n := 0
		for _, q := range r.fx.Requests() {
			if q.Path == arrivalsURL {
				n++
			}
		}
		return n
	}
	b := &board{rows: map[string]protocol.Card{}}
	// until reads the pager's lines into b until its rows read want, and
	// gives the arrivals polls fixturesrv had seen by then.
	until := func(what string, want []string) int {
		t.Helper()
		for deadline := time.Now().Add(waitFor); !slices.Equal(b.lines(), want) && time.Now().Before(deadline); {
			line, err := d.Recv(time.Until(deadline))
			if err != nil {
				break
			}
			b.take(t, line)
		}
		if got := b.lines(); !slices.Equal(got, want) {
			t.Fatalf("%s, the pager's bus rows read\n  %s\nwant\n  %s\nit got:\n%s",
				what, strings.Join(got, "\n  "), strings.Join(want, "\n  "), strings.Join(b.seen, "\n"))
		}
		return polls()
	}

	if n := until("after the first poll", []string{
		"453 Marylebone  leave in 10  due 15",
		"88 · nothing due",
	}); n != 1 {
		t.Errorf("the first poll's rows came after %d arrivals polls; want 1", n)
	}
	if n := until("after the second poll", []string{
		"453 Marylebone  leave in 10  due 15",
		"88 Camden Town  leave in 2  due 7",
	}); n != 2 {
		t.Errorf("the 88's time came after %d arrivals polls; want 2, the next poll", n)
	}
	for _, line := range drain(d) {
		b.take(t, line)
	}
	for id, c := range b.rows {
		if strings.Contains(strings.Join(c.Lines, " "), "nothing due") {
			t.Errorf("after the second poll, row %s still reads %q", id, c.Lines)
		}
	}
	if b.most > 2 {
		t.Errorf("the pager held %d bus rows at once; want two at most, one for each of the place's routes", b.most)
	}
}
