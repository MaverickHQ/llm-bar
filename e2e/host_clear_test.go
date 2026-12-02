package e2e

import (
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// TestServeForwardsClear (S1-13, R4.6, task 15.14, review F4): a card the
// pipeline clears is cleared on the pager within 5 s.
//
// The card is LTZ1294's leave-now interrupt (TestLeaveNowInterruptInWindow's
// worked example). The app's arrivals expire after 2 s here, not 60 s, so the
// card expires 2 s after the poll that made it, and the pager must get its
// clear within 2 + 5 = 7 s of getting the card.
func TestServeForwardsClear(t *testing.T) {
	r := newRigShifted(t, toMonday)
	r.app = r.writeApp(t, func(app string) string {
		return replaceOnce(t, app, `arrivals = "60s" }`, `arrivals = "2s" }`)
	})
	r.serve(t, "--clock", "2026-11-02T08:16:30Z")
	d := r.pagerOn(t)

	c := cardFor(t, d, ltz1294)
	got := time.Now()
	if c.Class != "interrupt" || !strings.Contains(c.Lines[0], "leave now") {
		t.Fatalf("card %s is %s %q; want the leave-now interrupt", c.ID, c.Class, c.Lines)
	}
	clearWithin(t, d, ltz1294, time.Until(got.Add(7*time.Second)))
}

// clearWithin reads the pager's lines until the clear for id comes, and
// fails the test if it doesn't within d.
func clearWithin(t *testing.T, d interface {
	Recv(time.Duration) (string, error)
}, id string, d0 time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d0)
	var seen []string
	for time.Now().Before(deadline) {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		seen = append(seen, line)
		if m, err := protocol.Decode([]byte(line)); err == nil {
			if c, ok := m.(protocol.Clear); ok && c.ID == id {
				return
			}
		}
	}
	t.Fatalf("no clear for %s came within %v; the pager got:\n%s", id, d0.Round(time.Millisecond), strings.Join(seen, "\n"))
}

// TestAckKeepsTheRowGone (S1-13, R4.8, ADR 0020's decision 2, task 17.4f):
// BOOT held on the board's first row sends ack on LTZ1294's card (as the
// example maps BOOT.hold); devsim gets a clear for it, and the row stays
// gone across the next two polls. The arrivals are polled every 2 s here,
// not 30 s, and expire after 60 s, so the vehicle, still in the feed at
// each poll, keeps the dismissal going.
func TestAckKeepsTheRowGone(t *testing.T) {
	r := newRig(t)
	r.app = r.writeApp(t, func(app string) string {
		return replaceOnce(t, app, "places = \"${profile.places}\"    # each place's stop, in one request (phase 2's R10.2)\nevery  = \"30s\"", "places = \"${profile.places}\"\nevery  = \"2s\"")
	})
	r.serve(t, "--clock", fixtureTime)
	d := r.pagerOn(t) // the example app has a [session] (phase 2's R1)
	cardFor(t, d, ltz1294)

	if err := d.Send(`{"t":"verb","verb":"ack","card":"` + ltz1294 + `"}`); err != nil {
		t.Fatal(err)
	}
	polls := func() int {
		n := 0
		for _, q := range r.fx.Requests() {
			if q.Path == arrivalsURL {
				n++
			}
		}
		return n
	}
	cleared := false
	until := -1
	deadline := time.Now().Add(waitFor)
	for (!cleared || polls() < until) && time.Now().Before(deadline) {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		m, err := protocol.Decode([]byte(line))
		if err != nil {
			t.Fatalf("serve sent a line the protocol rejects: %v\n%s", err, line)
		}
		switch v := m.(type) {
		case protocol.Clear:
			if v.ID == ltz1294 && !cleared {
				cleared, until = true, polls()+2
			}
		case protocol.CardMsg:
			if cleared && v.Card.ID == ltz1294 {
				t.Errorf("after ack and its clear, the row %s came back as %q", ltz1294, v.Card.Lines)
			}
		}
	}
	if !cleared {
		t.Fatalf("no clear for %s within %v of ack", ltz1294, waitFor)
	}
	if polls() < until {
		t.Fatalf("serve polled the arrivals %d times within %v; want two more after the clear", polls(), waitFor)
	}
}
