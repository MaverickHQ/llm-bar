package tfl_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// TestFollowTakesItsRow (S1-3; the move: ADR 0020's decisions 2 and 5 with
// phase 2's rows, ADR 0012): with places, the board's rows are keyed by
// their place on it, so the follow card takes the key of the row its
// vehicle holds, with the vehicle as its subject: I'm going answers in the
// row it was pressed on, and at each poll's end leave_by gives the followed
// vehicle's row its signal but no candidate, and follow proposes its card
// there. Dismissing it (ack on the row) ends the follow, and the row is
// leave_by's again. leave_by and follow are made from one registry, as the
// app builds them, so they share the pack's follow state.
//
// The polls are TestMissedRowIsReplaced's, worked by hand there: at
// 08:05:00 the rows are V88a, V13 and V30; at 08:06:00, with V88a missed,
// V13 (leave in 2), V88b (3) and V453 (9). V13 is followed from 08:05:00.
func TestFollowTakesItsRow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	reg := registry(t)
	build := func(name string, p kit.Params) kit.Processor {
		f, ok := reg.Processor(name)
		if !ok {
			t.Fatalf("no processor %s", name)
		}
		proc, err := f(p)
		if err != nil {
			t.Fatal(err)
		}
		return proc
	}
	leaveBy := build("tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "places": threePlaces(), "margin": "1m"})
	follow := build("tfl.follow", kit.Params{"use": "tfl.follow", "from": "arrivals"})
	key := func(stop, vehicle string) string { return "tfl:arr:" + stop + ":" + vehicle }
	st := newState(clock(t, "08:05:00"))

	// poll gives a poll's arrivals, then its end, to leave_by and then
	// follow, as the example app orders them, storing each signal and what
	// leave_by derives before follow sees it, as the pipeline does: the
	// candidates, by key.
	poll := func(hms string, sigs ...kit.Signal) map[string]kit.Candidate {
		t.Helper()
		at := clock(t, hms)
		st.now = at
		got := map[string]kit.Candidate{}
		for _, s := range append(slices.Clone(sigs), polled(time.Time{})) {
			s.At = at
			st.put(s)
			for _, p := range []kit.Processor{leaveBy, follow} {
				derived, cands, err := p.Process(context.Background(), s, st)
				if err != nil {
					t.Fatal(err)
				}
				for _, d := range derived {
					d.At = at
					st.put(d)
				}
				for _, c := range cands {
					got[c.Key] = c
				}
			}
		}
		return got
	}
	second := []kit.Signal{
		arrivalAt(t, stopWork, "30", "V30", "08:25:30"),
		arrivalAt(t, stopHome, "453", "V453", "08:20:30"),
		arrivalAt(t, stopHome, "88", "V88b", "08:14:30"),
		arrivalAt(t, stopHome, "88", "V88a", "08:09:30"),
		arrivalAt(t, stopMain, "13", "V13", "08:17:30"),
	}

	got := poll("08:05:00",
		arrivalAt(t, stopWork, "30", "V30", "08:12:30"),
		arrivalAt(t, stopHome, "453", "V453", "08:20:30"),
		arrivalAt(t, stopMain, "453", "V453m", "08:19:30"),
		arrivalAt(t, stopHome, "88", "V88a", "08:10:30"),
		arrivalAt(t, stopMain, "13", "V13", "08:17:30"),
	)
	if c := got["tfl:row:2"]; c.Template != "tfl.board" || c.Facts["arrival"] != key(stopMain, "V13") {
		t.Fatalf("08:05:00: row 2 is %+v; want V13's board row", c)
	}

	fc, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAct, Card: "tfl:row:2", Action: "going"}, st)
	if err != nil {
		t.Fatal(err)
	}
	if len(fc) != 1 || fc[0].Key != "tfl:row:2" || fc[0].Subject != key(stopMain, "V13") || fc[0].Template != "tfl.follow" {
		t.Fatalf("I'm going on tfl:row:2: %+v; want V13's follow card in tfl:row:2, about V13", fc)
	}

	got = poll("08:06:00", second...)
	for row, want := range map[string]struct{ template, subject string }{
		"tfl:row:1": {"tfl.follow", key(stopMain, "V13")},
		"tfl:row:2": {"tfl.board", key(stopHome, "V88b")},
		"tfl:row:3": {"tfl.board", key(stopHome, "V453")},
	} {
		if c := got[row]; c.Template != want.template || c.Subject != want.subject {
			t.Errorf("08:06:00, following V13: %s is %s about %q; want %s about %q", row, c.Template, c.Subject, want.template, want.subject)
		}
	}
	if s, ok := st.Get("tfl:row:1"); !ok || s.Facts["arrival"] != key(stopMain, "V13") {
		t.Errorf("08:06:00: row 1's signal is %+v; want it naming V13, which follow's card holds", s)
	}

	// Dismissed in its row: the follow ends, and the row is leave_by's again.
	if _, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAck, Card: "tfl:row:1"}, st); err != nil {
		t.Fatal(err)
	}
	got = poll("08:06:30", second...)
	if c := got["tfl:row:1"]; c.Template != "tfl.board" || c.Subject != key(stopMain, "V13") {
		t.Errorf("08:06:30, after ack: row 1 is %s about %q; want leave_by's board row, about V13", c.Template, c.Subject)
	}
}

// TestFollowedBusGoesAtLeaveTime (S1-3, phase 2's R11.1; checkpoint 11.2's
// F5, the owner's decision): a followed bus gives leave now's GO at its
// leave time, as leave_by's row does (ADR 0020's decision 4): from the first
// poll where its leave-in is 0 or less, until it's missed, even if TfL's
// prediction moves later. In its row, follow's card is then leave now's: GO,
// huge, warn and blinking, the badge, and the walk's track with the ring.
//
// With threePlaces and margin 1, worked by hand: V13 at main (walk 8), due
// 08:17:30, is followed from 08:05:00 in row 1.
//   - 08:07:00: leave in ⌊10m30s − 9m⌋ = 1, follow's own card;
//   - 08:08:00: leave in ⌊9m30s − 9m⌋ = 0: leave now, due ⌊9m30s⌋ = 9;
//   - 08:08:30, the prediction moved to 08:19:30: leave in ⌊11m − 9m⌋ = 2,
//     and leave now holds;
//   - 08:12:00: 7m30s to go, less than the walk of 8: missed, no leave now.
func TestFollowedBusGoesAtLeaveTime(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	reg := registry(t)
	build := func(name string, p kit.Params) kit.Processor {
		f, ok := reg.Processor(name)
		if !ok {
			t.Fatalf("no processor %s", name)
		}
		proc, err := f(p)
		if err != nil {
			t.Fatal(err)
		}
		return proc
	}
	leaveBy := build("tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "places": threePlaces(), "margin": "1m"})
	follow := build("tfl.follow", kit.Params{"use": "tfl.follow", "from": "arrivals"})
	st := newState(clock(t, "08:05:00"))
	// poll is TestFollowTakesItsRow's: the poll's signals to leave_by, then
	// follow, stored as the pipeline does; the candidates, by key.
	poll := func(hms string, sigs ...kit.Signal) map[string]kit.Candidate {
		t.Helper()
		at := clock(t, hms)
		st.now = at
		got := map[string]kit.Candidate{}
		for _, s := range append(slices.Clone(sigs), polled(time.Time{})) {
			s.At = at
			st.put(s)
			for _, p := range []kit.Processor{leaveBy, follow} {
				derived, cands, err := p.Process(context.Background(), s, st)
				if err != nil {
					t.Fatal(err)
				}
				for _, d := range derived {
					d.At = at
					st.put(d)
				}
				for _, c := range cands {
					got[c.Key] = c
				}
			}
		}
		return got
	}
	v13 := func(expected string) kit.Signal {
		s := arrivalAt(t, stopMain, "13", "V13", expected)
		s.Facts["platformName"] = "M"
		return s
	}

	if c := poll("08:05:00", v13("08:17:30"))["tfl:row:1"]; c.Facts["arrival"] != "tfl:arr:"+stopMain+":V13" {
		t.Fatalf("08:05:00: row 1 is %+v; want V13's", c)
	}
	if _, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAct, Card: "tfl:row:1", Action: "going"}, st); err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		at, expected string
		leaveNow     bool
	}{
		{"08:07:00", "08:17:30", false},
		{"08:08:00", "08:17:30", true},
		{"08:08:30", "08:19:30", true},
		{"08:12:00", "08:19:30", false},
	} {
		c, ok := poll(step.at, v13(step.expected))["tfl:row:1"]
		if !ok || c.Template != "tfl.follow" {
			t.Fatalf("%s: row 1 is %+v; want follow's card", step.at, c)
		}
		if c.Facts["leave_now"] != step.leaveNow {
			t.Errorf("%s: follow's leave_now is %v; want %v", step.at, c.Facts["leave_now"], step.leaveNow)
		}
		cd := look(t, "tfl.follow", c, st)
		if !step.leaveNow {
			continue
		}
		if len(cd.Rows) != 2 || len(cd.Rows[0].Cells) == 0 || len(cd.Rows[1].Cells) != 1 || cd.Rows[1].Cells[0].Track == nil {
			t.Errorf("%s: follow's card has rows %+v; want leave now's: GO, then the walk's track", step.at, cd.Rows)
			continue
		}
		if goCell := cd.Rows[0].Cells[0]; goCell.Text != "GO" || goCell.Size != "huge" || goCell.Tone != "warn" || !goCell.Blink {
			t.Errorf("%s: follow's first cell is %+v; want GO, huge, warn and blinking", step.at, goCell)
		}
		if cd.Order != 1 {
			t.Errorf("%s: follow's card's order is %d; want row 1's, 1", step.at, cd.Order)
		}
	}
}
