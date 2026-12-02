package tfl_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// TestFollowedRouteKeepsItsRow (S1-3; ADR 0020's decision 5; phase 4's
// review C32): a followed vehicle keeps its route's row whatever its
// leave-in, so follow's countdown keeps its place. So the board gives a
// followed route its row first, and fills the rest by leave-in, soonest
// first; the rows are then in leave-in order as ever.
//
// Worked by hand with threePlaces (home 453 and 88, walk 4; main 453 and 13,
// walk 8; work 30, walk 2) and margin 1. At 08:05:00:
//   - V453 at home, 08:12:00: leave in ⌊7m − 5m⌋ = 2;
//   - V88 at home, 08:20:30: ⌊15m30s − 5m⌋ = 10;
//   - V13 at main, 08:25:00: ⌊20m − 9m⌋ = 11;
//   - V30 at work, 08:30:00: ⌊25m − 3m⌋ = 22: fourth, not on the board.
//
// The owner follows V13, in row 3. At 08:06:00 a new 30, V30b at work at
// 08:12:00, leaves in ⌊6m − 3m⌋ = 3; V453 in ⌊6m − 5m⌋ = 1, V88 in 9, V13 in
// 10. By leave-in alone, the board is 453, 30 and 88, and V13's row is gone.
// With V13 followed, its row stays: 453 (1), 30 (3), then V13 (10).
func TestFollowedRouteKeepsItsRow(t *testing.T) {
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

	// poll is TestFollowTakesItsRow's: each signal to leave_by, then follow,
	// stored with what they derive, as the pipeline does.
	poll := func(hms string, sigs ...kit.Signal) {
		t.Helper()
		at := clock(t, hms)
		st.now = at
		for _, s := range append(slices.Clone(sigs), polled(time.Time{})) {
			s.At = at
			st.put(s)
			for _, p := range []kit.Processor{leaveBy, follow} {
				derived, _, err := p.Process(context.Background(), s, st)
				if err != nil {
					t.Fatal(err)
				}
				for _, d := range derived {
					d.At = at
					st.put(d)
				}
			}
		}
	}
	rows := func() []string {
		var out []string
		for n := 1; n <= 3; n++ {
			s, _ := st.Get("tfl:row:" + string(rune('0'+n)))
			arr, _ := s.Facts["arrival"].(string)
			out = append(out, arr)
		}
		return out
	}

	poll("08:05:00",
		arrivalAt(t, stopHome, "453", "V453", "08:12:00"),
		arrivalAt(t, stopHome, "88", "V88", "08:20:30"),
		arrivalAt(t, stopMain, "13", "V13", "08:25:00"),
		arrivalAt(t, stopWork, "30", "V30", "08:30:00"),
	)
	if got, want := rows(), []string{key(stopHome, "V453"), key(stopHome, "V88"), key(stopMain, "V13")}; !slices.Equal(got, want) {
		t.Fatalf("08:05:00: the rows hold %q; want %q", got, want)
	}
	if _, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAct, Card: "tfl:row:3", Action: "going"}, st); err != nil {
		t.Fatal(err)
	}

	poll("08:06:00",
		arrivalAt(t, stopHome, "453", "V453", "08:12:00"),
		arrivalAt(t, stopHome, "88", "V88", "08:20:30"),
		arrivalAt(t, stopMain, "13", "V13", "08:25:00"),
		arrivalAt(t, stopWork, "30", "V30", "08:30:00"),
		arrivalAt(t, stopWork, "30", "V30b", "08:12:00"),
	)
	if got, want := rows(), []string{key(stopHome, "V453"), key(stopWork, "V30b"), key(stopMain, "V13")}; !slices.Equal(got, want) {
		t.Errorf("08:06:00, following V13: the rows hold %q; want %q: the followed route keeps its row", got, want)
	}
}
