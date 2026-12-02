package tfl_test

import (
	"context"
	"maps"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
)

// The three polls' times: the captures' own timestamps (testdata/README.md),
// 30.06 s and then 30.30 s apart.
var pollTimes = []time.Time{
	time.Date(2026, 10, 31, 23, 14, 1, 910515900, time.UTC),
	time.Date(2026, 10, 31, 23, 14, 31, 970000000, time.UTC),
	time.Date(2026, 10, 31, 23, 15, 2, 270000000, time.UTC),
}

// polls decodes files, one poll each at pollTimes, through the arrivals
// source against fixturesrv, as the runtime would, from source "arrivals".
func polls(t *testing.T, files ...string) [][]kit.Signal {
	t.Helper()
	srv := fixtures(t)
	replies := make([]fixturesrv.Reply, len(files))
	for i, f := range files {
		replies[i] = fixturesrv.Reply{File: "tfl/" + f}
	}
	srv.Script("/StopPoint/"+stop+"/Arrivals", replies...)
	def, _ := registry(t).Source("tfl.arrivals")
	src, err := def.Poll(kit.Params{"stop": stop, "base_url": srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := make([][]kit.Signal, len(files))
	for i := range files {
		out[i] = fetch(t, src, pollTimes[i])
		for j := range out[i] {
			out[i][j].Source = "arrivals"
		}
	}
	return out
}

// ghostRun feeds each poll's signals through p, with each poll's signals in
// the state, and gives what it derived at each poll. What it derives isn't
// put in the state: that's the pipeline's job.
func ghostRun(t *testing.T, p kit.Processor, polls [][]kit.Signal) [][]kit.Signal {
	t.Helper()
	st := newState(time.Time{})
	out := make([][]kit.Signal, len(polls))
	for i, sigs := range polls {
		st.now = pollTimes[i]
		st.put(sigs...)
		for _, s := range sigs {
			derived, cands, err := p.Process(context.Background(), s, st)
			if err != nil {
				t.Fatalf("poll %d, %s: %v", i+1, s.Key, err)
			}
			if len(cands) != 0 {
				t.Errorf("poll %d, %s: ghost proposed %d candidates; want none", i+1, s.Key, len(cands))
			}
			out[i] = append(out[i], derived...)
		}
	}
	return out
}

// wantGhost checks that got marks exactly the vehicles in want unreliable.
func wantGhost(t *testing.T, poll int, got []kit.Signal, want ...string) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("poll %d: ghost derived %v; want marks for %v", poll, keysOf(got), want)
		return
	}
	for i, v := range want {
		s := got[i]
		if s.Key != "tfl:ghost:"+stop+":"+v || s.Kind != "tfl.ghost" || s.Source != "arrivals" ||
			s.Facts["vehicleId"] != v || s.Facts["unreliable"] != true {
			t.Errorf("poll %d: ghost derived %+v; want key tfl:ghost:%s:%s, kind tfl.ghost, from arrivals, vehicleId %s, unreliable",
				poll, s, stop, v, v)
		}
	}
}

// TestGhostSlidingPrediction (S1-3): in the hand-made series, LTZ1294's
// prediction slides 30 s later at each of three polls about 30 s apart, which
// is over R3.3's 80%, so ghost marks it at the third poll and not before. In
// the real captures it slides only once, so nothing is marked.
func TestGhostSlidingPrediction(t *testing.T) {
	newGhost := func() kit.Processor {
		return processor(t, "tfl.ghost", kit.Params{"use": "tfl.ghost", "from": "arrivals"})
	}

	got := ghostRun(t, newGhost(), polls(t, "arrivals_ghost_1.json", "arrivals_ghost_2.json", "arrivals_ghost_3.json"))
	wantGhost(t, 1, got[0])
	wantGhost(t, 2, got[1])
	wantGhost(t, 3, got[2], "LTZ1294")

	got = ghostRun(t, newGhost(), polls(t, "arrivals_1.json", "arrivals_2.json", "arrivals_3.json"))
	for i := range got {
		wantGhost(t, i+1, got[i])
	}
}

// TestGhostNeverRaisesLeaveNow (S1-3): once ghost has marked LTZ1294 at the
// hand-made series' third poll, leave_by doesn't raise "leave now" for it at
// 23:17:30, when it would otherwise: its expectedArrival is 23:23:05, and
// 5 m 35 s less the walk (4 m) and the margin (1 m) is leave-in 0 (R3.2, R3.3).
func TestGhostNeverRaisesLeaveNow(t *testing.T) {
	ghost := processor(t, "tfl.ghost", kit.Params{"use": "tfl.ghost", "from": "arrivals"})
	leaveBy := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "1m"})
	p := polls(t, "arrivals_ghost_1.json", "arrivals_ghost_2.json", "arrivals_ghost_3.json")
	marks := ghostRun(t, ghost, p)[2]
	bus, ok := byKey(p[2], "tfl:arr:"+stop+":LTZ1294")
	if !ok || bus.Facts["expectedArrival"] != "2026-10-31T23:23:05Z" || len(marks) != 1 {
		t.Fatalf("the third poll has LTZ1294 %v and marks %v; want it at 23:23:05, marked", bus.Facts, keysOf(marks))
	}
	now := time.Date(2026, 10, 31, 23, 17, 30, 0, time.UTC)

	check := func(what string, cands []kit.Candidate, leaveNow, unreliable bool) {
		t.Helper()
		if len(cands) != 1 || cands[0].Key != bus.Key {
			t.Fatalf("%s: candidates %+v; want one for %s", what, cands, bus.Key)
		}
		f := cands[0].Facts
		if f["leave_in"] != int64(0) || f["leave_now"] != leaveNow || f["unreliable"] != unreliable {
			t.Errorf("%s: leave_in %v, leave_now %v, unreliable %v; want 0, %v, %v",
				what, f["leave_in"], f["leave_now"], f["unreliable"], leaveNow, unreliable)
		}
	}

	// Without the mark, it's leave now, and reliable.
	_, cands, err := leaveBy.Process(context.Background(), bus, newState(now, bus))
	if err != nil {
		t.Fatal(err)
	}
	check("unmarked", cands, true, false)

	// With the mark in the store, it isn't leave now. The mark is built by
	// hand (ghostMark); TestGhostSlidingPrediction checks that ghost derives
	// exactly that, and the pipeline stores it.
	mark := ghostMark("LTZ1294", pollTimes[2])
	st := newState(now, bus, mark)
	_, cands, err = leaveBy.Process(context.Background(), bus, st)
	if err != nil {
		t.Fatal(err)
	}
	check("marked", cands, false, true)

	// The mark itself, if it reaches leave_by after the arrival did (the
	// example app lists leave_by before ghost), proposes the arrival's
	// candidate again, unreliable.
	_, cands, err = leaveBy.Process(context.Background(), mark, st)
	if err != nil {
		t.Fatal(err)
	}
	check("the mark", cands, false, true)
}

// without is sigs without vehicle's signal, as a poll it was missing from.
func without(sigs []kit.Signal, vehicle string) []kit.Signal {
	var out []kit.Signal
	for _, s := range sigs {
		if s.Facts["vehicleId"] != vehicle {
			out = append(out, s)
		}
	}
	return out
}

// expecting is sigs with vehicle's expectedArrival set to at, the rest as
// they are.
func expecting(sigs []kit.Signal, vehicle string, at time.Time) []kit.Signal {
	out := make([]kit.Signal, len(sigs))
	for i, s := range sigs {
		if s.Facts["vehicleId"] == vehicle {
			s.Facts = maps.Clone(s.Facts)
			s.Facts["expectedArrival"] = at.Format(time.RFC3339)
		}
		out[i] = s
	}
	return out
}

// at is sigs re-stamped as a poll at t.
func at(sigs []kit.Signal, t time.Time) []kit.Signal {
	out := make([]kit.Signal, len(sigs))
	for i, s := range sigs {
		s.At = t
		out[i] = s
	}
	return out
}

// TestGhostNextTripAndClears (S1-3, F30): a bus that left the feed because it
// reached the stop, and comes back on its next trip, isn't a ghost; and a
// mark clears once the bus's last three polls are steady.
//
// Worked by hand. The next trip: LTZ1849 is due at poll 1 + 20 s, so it has
// arrived by poll 2, where it isn't; at poll 3 it's back, due in 40 min: no
// mark. The mark: in the hand-made series LTZ1294 slides 30 s a poll and is
// marked at poll 3; polls 4 to 6 come 30 s apart with its expectedArrival
// held at poll 3's. At poll 4 its last three polls still hold a slide, so it
// stays marked; at poll 5 the last three (3, 4, 5) are steady, so the mark
// goes: derived once more with unreliable false, then no more.
func TestGhostNextTripAndClears(t *testing.T) {
	g := processor(t, "tfl.ghost", kit.Params{"use": "tfl.ghost", "from": "arrivals"})
	p := polls(t, "arrivals_1.json", "arrivals_2.json", "arrivals_3.json")
	p[0] = expecting(p[0], "LTZ1849", pollTimes[0].Add(20*time.Second))
	p[1] = without(p[1], "LTZ1849")
	p[2] = expecting(p[2], "LTZ1849", pollTimes[2].Add(40*time.Minute))
	got := ghostRun(t, g, p)
	wantGhost(t, 3, got[2])

	g = processor(t, "tfl.ghost", kit.Params{"use": "tfl.ghost", "from": "arrivals"})
	p = polls(t, "arrivals_ghost_1.json", "arrivals_ghost_2.json", "arrivals_ghost_3.json")
	got = ghostRun(t, g, p)
	wantGhost(t, 3, got[2], "LTZ1294")
	for i, want := range [][]string{{"LTZ1294"}, nil, nil} {
		poll := at(p[2], pollTimes[2].Add(time.Duration(i+1)*30*time.Second))
		var derived []kit.Signal
		for _, s := range poll {
			d, _, err := g.Process(context.Background(), s, nil)
			if err != nil {
				t.Fatal(err)
			}
			derived = append(derived, d...)
		}
		if i == 1 {
			// The poll that clears the mark derives it once more,
			// unreliable false, so the store's clears (review C31).
			if len(derived) != 1 || derived[0].Key != "tfl:ghost:"+stop+":LTZ1294" || derived[0].Facts["unreliable"] != false {
				t.Errorf("poll 5: ghost derived %+v; want LTZ1294's mark, unreliable false", derived)
			}
			continue
		}
		wantGhost(t, i+4, derived, want...)
	}
}

// TestGhostReappearing (S1-3): a vehicle that leaves the feed and comes back
// is marked when it comes back (R3.3). The real captures, with LTZ1849 taken
// out of the second poll, give that; a vehicle first seen at the second poll
// is new, not back.
func TestGhostReappearing(t *testing.T) {
	newGhost := func() kit.Processor {
		return processor(t, "tfl.ghost", kit.Params{"use": "tfl.ghost", "from": "arrivals"})
	}

	p := polls(t, "arrivals_1.json", "arrivals_2.json", "arrivals_3.json")
	p[1] = without(p[1], "LTZ1849")
	got := ghostRun(t, newGhost(), p)
	wantGhost(t, 1, got[0])
	wantGhost(t, 2, got[1])
	wantGhost(t, 3, got[2], "LTZ1849")

	p = polls(t, "arrivals_1.json", "arrivals_2.json", "arrivals_3.json")
	p[0] = without(p[0], "LTZ1849")
	got = ghostRun(t, newGhost(), p)
	for i := range got {
		wantGhost(t, i+1, got[i])
	}
}
