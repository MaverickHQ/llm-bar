package e2e

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// isFollow is whether a card is a follow card, by its line's phase.
func isFollow(c protocol.Card) bool {
	l := strings.Join(c.Lines, " ")
	return strings.Contains(l, "  walk  ") || strings.Contains(l, "  hurry  ") || strings.HasSuffix(l, "  missed")
}

// TestGoingStartsFollow (S1-13, R3.5 amended, ADR 0020's decision 5, task
// 17.4e): the owner presses "I'm going" on LTZ1294's board card, the board's
// first row (act going, as the example maps BOOT.short), and serve sends the
// follow card in that row's place: with the arrival's own id, so the pager
// replaces the row rather than adding one. At the next poll the arrival's
// line doesn't come back. The arrivals are polled every 2 s here, not 30 s,
// so the next poll comes soon.
//
// Worked by hand: at 23:14:00, LTZ1294 is due at 23:22:05, in ⌊8m05s⌋ = 8
// min; leave-in is ⌊8m05s − 4m − 1m⌋ = 3, not below 0, and the bus hasn't
// come, so follow's phase is "walk".
func TestGoingStartsFollow(t *testing.T) {
	r := newRig(t)
	r.app = r.writeApp(t, func(app string) string {
		return replaceOnce(t, app, "places = \"${profile.places}\"    # each place's stop, in one request (phase 2's R10.2)\nevery  = \"30s\"", "places = \"${profile.places}\"\nevery  = \"2s\"")
	})
	r.serve(t, "--clock", fixtureTime)
	d := r.pagerOn(t)
	arrival := cardFor(t, d, ltz1294)
	if want := []string{"453 Marylebone  leave in 3  due 8"}; !slices.Equal(arrival.Lines, want) {
		t.Fatalf("board card %s's lines are %q; want %q", arrival.ID, arrival.Lines, want)
	}

	if err := d.Send(`{"t":"verb","verb":"act","card":"` + ltz1294 + `","action":"going"}`); err != nil {
		t.Fatal(err)
	}
	c := cardWhere(t, d, ltz1294, isFollow)
	if want := []string{"453 Marylebone  walk  due 8"}; !slices.Equal(c.Lines, want) {
		t.Errorf("follow card %s's lines are %q; want %q", c.ID, c.Lines, want)
	}
	if c.Type != "board" {
		t.Errorf("follow card %s is a %s card; want board", c.ID, c.Type)
	}

	// The next polls: whatever comes for the row is follow's, never the
	// arrival's line again.
	polls := func() int {
		n := 0
		for _, q := range r.fx.Requests() {
			if q.Path == arrivalsURL {
				n++
			}
		}
		return n
	}
	until := polls() + 2
	deadline := time.Now().Add(waitFor)
	for polls() < until && time.Now().Before(deadline) {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		m, err := protocol.Decode([]byte(line))
		if err != nil {
			t.Fatalf("serve sent a line the protocol rejects: %v\n%s", err, line)
		}
		if cm, ok := m.(protocol.CardMsg); ok && cm.Card.ID == ltz1294 && !isFollow(cm.Card) {
			t.Errorf("after act going, the row %s came back as %q; want follow's card in its place", ltz1294, cm.Card.Lines)
		}
	}
	if polls() < until {
		t.Fatalf("serve polled the arrivals %d times within %v; want two more after act going", polls(), waitFor)
	}
}
