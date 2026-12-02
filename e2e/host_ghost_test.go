package e2e

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// TestGhostNeverLeaveNow (S1-13, R3.3, task 15.15, review F5): serve never
// sends an interrupt for the fixture's hand-made ghost bus, LTZ1294 in
// tfl/arrivals_ghost_1.json, _2 and _3 (testdata/README.md). Each is moved
// to the Monday's commute window (toMonday), and fixturesrv serves them in
// order, then _3 again and again. serve's clock runs at 10 times the real
// rate, so the 30 s polls come every 3 s.
//
// Worked by hand, with the walk of 4 m and the margin of 1 m. LTZ1294 is
// expected at 08:22:05, 08:22:35 and then 08:23:05, sliding 30 s a poll. The
// clock starts at 08:15:40, and the polls start with the session, d later
// (the pager's hello and `llm-bar on`: a few seconds of serve's clock):
//   - polls 1–3, at 08:15:40 + d, + 30 s and + 60 s: due in 6m25s − d each
//     time, so leave-in is ⌊1m25s − d⌋ = 1 for d up to 25 s. ghost marks the
//     bus at poll 3 (R3.3).
//   - poll 4, at 08:17:10 + d, _3 again: due in 5m55s − d, so leave-in is
//     ⌊55s − d⌋ = 0. That's leave now, an interrupt in the commute window,
//     unless leave_by knows ghost's mark. With it the card reads "leave in 0
//     due 5", a show card.
//
// The ghost bus's card is the 453's row on the board (phase 2's R10.3): its
// other 453s are missed (LTZ1849) or later. Rows are keyed by their place on
// the board, and the 88's BD65EWS can take row 1 (from poll 2 it's expected
// first), so the test follows the 453's row by its lines.
func TestGhostNeverLeaveNow(t *testing.T) {
	r := newRig(t)
	var replies []fixturesrv.Reply
	for i := 1; i <= 3; i++ {
		rel := fmt.Sprintf("tfl/arrivals_ghost_%d.json", i)
		b, err := os.ReadFile(filepath.Join("..", "testdata", rel))
		if err != nil {
			t.Fatal(err)
		}
		r.fixture(t, rel, shiftArrivals(t, b, toMonday))
		replies = append(replies, fixturesrv.Reply{File: rel})
	}
	r.fx.Script(arrivalsURL, replies...)
	r.serve(t, "--clock", "2026-11-02T08:15:40Z", "--speed", "10")
	d := r.pagerOn(t)

	deadline := time.Now().Add(waitFor)
	var seen []string
	for time.Now().Before(deadline) {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		m, err := protocol.Decode([]byte(line))
		c, ok := m.(protocol.CardMsg)
		if err != nil || !ok || !strings.HasPrefix(c.Card.ID, "tfl:row:") || !strings.HasPrefix(c.Card.Lines[0], "453 ") {
			continue
		}
		seen = append(seen, line)
		if c.Card.Class == "interrupt" || strings.Contains(c.Card.Lines[0], "leave now") {
			t.Fatalf("serve sent the ghost bus as %s %q; want never an interrupt. Its cards:\n%s", c.Card.Class, c.Card.Lines, strings.Join(seen, "\n"))
		}
		if slices.Equal(c.Card.Lines, []string{"453 Marylebone  leave in 0  due 5"}) {
			return // poll 4: leave-in 0, and not leave now
		}
	}
	t.Fatalf("no card for the ghost bus with leave-in 0 came within %v; its cards:\n%s", waitFor, strings.Join(seen, "\n"))
}

// TestFollowSaysHurry (S1-13, R3.5, task 15.15, review F5): going on a bus
// that the example's 4-minute walk can no longer catch, though it hasn't
// come, shows "hurry". follow counts down with the walk and margin that
// leave_by derives for the stop.
//
// The board's rows are only buses that can still be caught (phase 2's
// R10.3), so the owner goes on LTZ1294's row (ltz1294) while it can be, and
// serve's clock, at 20 times the real rate, runs on until it can't. Worked
// by hand: LTZ1294 is expected at 23:22:05. Leave-in is 0 or below from
// 23:17:05, so from then the follow card is leave now's, as leave_by's row
// would be (checkpoint 11.2's F5), until the bus is due sooner than the
// walk, after 23:18:05. So the first follow card to say hurry is a poll's
// in the 30 s after that: due in ⌊3m30s⌋ to ⌊4m⌋, less than 4 min, so 3,
// and leave-in ⌊due − 4m − 1m⌋ = −2. Without the walk and margin it would
// be 3, "walk".
func TestFollowSaysHurry(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", fixtureTime, "--speed", "20")
	d := r.pagerOn(t)
	cardFor(t, d, ltz1294)

	if err := d.Send(`{"t":"verb","verb":"act","card":"` + ltz1294 + `","action":"going"}`); err != nil {
		t.Fatal(err)
	}
	// Leave now first, in the arrival's row (11.2's F5), then hurry.
	if c := cardWhere(t, d, ltz1294, func(c protocol.Card) bool { return strings.Contains(c.Lines[0], "leave now") }); len(c.Rows) == 0 || c.Rows[0].Cells[0].Text != "GO" {
		t.Errorf("follow card %s at leave now has rows %+v; want leave now's, GO first", c.ID, c.Rows)
	}
	c := cardWhere(t, d, ltz1294, func(c protocol.Card) bool { return strings.Contains(c.Lines[0], "hurry") }) // in the arrival's row (17.4e, ADR 0020's decision 5)
	if want := []string{"453 Marylebone  hurry  due 3"}; !slices.Equal(c.Lines, want) {
		t.Errorf("follow card %s's lines are %q; want %q", c.ID, c.Lines, want)
	}
}
