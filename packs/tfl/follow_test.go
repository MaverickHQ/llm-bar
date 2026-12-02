package tfl_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// followed is the key of follow's card for vehicle at the example stop: the
// arrival's own, so it takes the arrival's row (ADR 0020's decision 5).
func followed(vehicle string) string { return "tfl:arr:" + stop + ":" + vehicle }

// newFollow makes follow as the example app configures it, with no settings
// of its own.
func newFollow(t *testing.T) kit.Processor {
	t.Helper()
	return processor(t, "tfl.follow", kit.Params{"use": "tfl.follow", "from": "arrivals"})
}

// followState is a state at now holding leave_by's walk for the example stop,
// built by hand (walkSignal): the example app configures the walk once, on
// leave_by, and the pipeline stores what leave_by derives.
func followState(now time.Time) *state { return newState(now, walkSignal(now)) }

// feed is one poll of sigs at now: into the state, then through follow,
// giving follow's candidates.
func feed(t *testing.T, st *state, now time.Time, follow kit.Processor, sigs ...kit.Signal) []kit.Candidate {
	t.Helper()
	st.now = now
	var out []kit.Candidate
	for _, s := range sigs {
		s.At = now
		st.put(s)
		_, cands, err := follow.Process(context.Background(), s, st)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, cands...)
	}
	return out
}

// wantPhase checks that cands is one follow card for vehicle in phase, with
// leave-in in, and leave now as leaveNow.
func wantPhase(t *testing.T, at string, cands []kit.Candidate, vehicle, phase string, in int64, leaveNow bool) {
	t.Helper()
	if len(cands) != 1 {
		t.Fatalf("%s: %d follow candidates; want 1, %s", at, len(cands), phase)
	}
	c := cands[0]
	if c.Key != followed(vehicle) || c.Source != "arrivals" || c.Template != "tfl.follow" || c.Class != kit.Show {
		t.Errorf("%s: candidate %q from %q, template %q, class %v; want %s from arrivals, tfl.follow, show",
			at, c.Key, c.Source, c.Template, c.Class, followed(vehicle))
	}
	if c.Facts["phase"] != phase || c.Facts["leave_in"] != in || c.Facts["vehicleId"] != vehicle || c.Facts["lineName"] != "453" {
		t.Errorf("%s: phase %v, leave_in %v, vehicle %v, line %v; want %s, %d, %s, 453",
			at, c.Facts["phase"], c.Facts["leave_in"], c.Facts["vehicleId"], c.Facts["lineName"], phase, in, vehicle)
	}
	// The example policy reads these of every arrivals candidate; follow
	// raises leave now as leave_by does (checkpoint 11.2's F5).
	if c.Facts["leave_now"] != leaveNow || c.Facts["unreliable"] != false {
		t.Errorf("%s: leave_now %v, unreliable %v; want %v, false", at, c.Facts["leave_now"], c.Facts["unreliable"], leaveNow)
	}
}

// TestFollowCountsDown (S1-3): after act going on LTZ1294's card, follow's
// card counts down (R3.5). The bus is due at 08:12:30, W is 4 m and M 1 m,
// worked by hand: at 08:05:00 leave-in is 2, "walk"; at 08:08:00 it's −1 and
// the bus hasn't come, "hurry"; at 08:12:30 the bus is due, "missed".
func TestFollowCountsDown(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	follow := newFollow(t)
	bus := arrival(t, "LTZ1294", "08:12:30", 450)
	st := followState(clock(t, "08:05:00"))
	if got := feed(t, st, clock(t, "08:05:00"), follow, bus); len(got) != 0 {
		t.Fatalf("before act going, follow proposed %v; want nothing", got)
	}

	// Other verbs, and act with another action, start nothing.
	for _, v := range []kit.Verb{
		{Verb: kit.VerbAck, Card: bus.Key},
		{Verb: kit.VerbAct, Card: bus.Key, Action: "dismiss"},
		{Verb: kit.VerbNext},
	} {
		if got, err := follow.OnVerb(context.Background(), v, st); err != nil || len(got) != 0 {
			t.Errorf("verb %+v: %v, %v; want nothing", v, got, err)
		}
	}

	got, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAct, Card: bus.Key, Action: "going"}, st)
	if err != nil {
		t.Fatal(err)
	}
	wantPhase(t, "08:05:00, act going", got, "LTZ1294", "walk", 2, false)

	// 4m30s to go, over the walk of 4: leave now (11.2's F5); then missed.
	wantPhase(t, "08:08:00", feed(t, st, clock(t, "08:08:00"), follow, bus), "LTZ1294", "hurry", -1, true)
	wantPhase(t, "08:12:30", feed(t, st, clock(t, "08:12:30"), follow, bus), "LTZ1294", "missed", -5, false)

	// Other vehicles at the stop get no follow card.
	other := arrival(t, "LTZ1849", "08:20:00", 900)
	if got := feed(t, st, clock(t, "08:12:30"), follow, other); len(got) != 0 {
		t.Errorf("LTZ1849, not followed: %v; want nothing", got)
	}
}

// goingAfterFirstPoll feeds the first of p, then sends act going on vehicle's
// card, and gives the processors and the state.
func goingAfterFirstPoll(t *testing.T, p [][]kit.Signal, vehicle string) (follow kit.Processor, st *state) {
	t.Helper()
	follow = newFollow(t)
	st = followState(pollTimes[0])
	feed(t, st, pollTimes[0], follow, p[0]...)
	got, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAct, Card: "tfl:arr:" + stop + ":" + vehicle, Action: "going"}, st)
	if err != nil || len(got) != 1 || got[0].Key != followed(vehicle) {
		t.Fatalf("act going on %s: %v, %v; want its follow card", vehicle, got, err)
	}
	return follow, st
}

// TestFollowStopsWhenVehicleLeaves (S1-3): follow stops when the vehicle
// leaves the feed (R3.5), and doesn't start again if it comes back. In the
// real captures, with LTZ1294 followed from the first poll, the follow card
// is proposed at each poll; with LTZ1294 taken out of the second poll, it
// isn't proposed at the third, though LTZ1294 is back.
func TestFollowStopsWhenVehicleLeaves(t *testing.T) {
	p := polls(t, "arrivals_1.json", "arrivals_2.json", "arrivals_3.json")
	follow, st := goingAfterFirstPoll(t, p, "LTZ1294")
	for i := 1; i < 3; i++ {
		got := feed(t, st, pollTimes[i], follow, p[i]...)
		if len(got) != 1 || got[0].Key != followed("LTZ1294") {
			t.Errorf("staying in the feed, poll %d: %v; want LTZ1294's follow card", i+1, got)
		}
	}

	p = polls(t, "arrivals_1.json", "arrivals_2.json", "arrivals_3.json")
	p[1] = without(p[1], "LTZ1294")
	follow, st = goingAfterFirstPoll(t, p, "LTZ1294")
	if got := feed(t, st, pollTimes[1], follow, p[1]...); len(got) != 0 {
		t.Errorf("gone from the second poll: %v; want nothing", got)
	}
	if got := feed(t, st, pollTimes[2], follow, p[2]...); len(got) != 0 {
		t.Errorf("back at the third poll, after leaving: %v; want nothing", got)
	}
}

// TestFollowStopsAfterThirtyMinutes (S1-3): follow stops 30 min after act
// going (R3.5), though the vehicle is still in the feed. Going at 08:05:00
// on a bus due 08:50:00: the card is there at 08:34:59 and not at 08:35:00.
func TestFollowStopsAfterThirtyMinutes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	follow := newFollow(t)
	bus := arrival(t, "LTZ1294", "08:50:00", 2700)
	st := followState(clock(t, "08:05:00"))
	feed(t, st, clock(t, "08:05:00"), follow, bus)
	got, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAct, Card: bus.Key, Action: "going"}, st)
	if err != nil || len(got) != 1 {
		t.Fatalf("act going: %v, %v; want the follow card", got, err)
	}

	for _, tc := range []struct {
		at   string
		want int
	}{
		{"08:20:00", 1},
		{"08:34:59", 1}, // 29 m 59 s
		{"08:35:00", 0}, // 30 m
		{"08:35:30", 0},
	} {
		if got := feed(t, st, clock(t, tc.at), follow, bus); len(got) != tc.want {
			t.Errorf("%s: %d follow cards %v; want %d", tc.at, len(got), got, tc.want)
		}
	}
}

// TestFollowTakesTheArrivalsPlace (S1-3, R3.5 amended, ADR 0020's decision
// 5, task 17.4e): after act going on arrival K, every candidate with key K
// is tfl.follow's, so the follow card takes the arrival's row on the bar,
// and leave_by proposes none for that vehicle, until the follow ends. Then
// K is the arrival's again, since the vehicle is still in the feed. leave_by
// and follow are made from one registry, as the app builds them, so they
// share the pack's follow state. The bus is due at 08:50:00, so the follow
// ends at followFor, 30 min after act going at 08:05:00, with the bus still
// to come; LTZ1849, not followed, keeps leave_by's card throughout.
func TestFollowTakesTheArrivalsPlace(t *testing.T) {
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
	leaveBy := build("tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "1m"})
	follow := build("tfl.follow", kit.Params{"use": "tfl.follow", "from": "arrivals"})
	bus := arrival(t, "LTZ1294", "08:50:00", 2700)
	other := arrival(t, "LTZ1849", "08:20:00", 900)

	// poll is one poll at hms, through leave_by then follow, as the example
	// app orders them: the templates of their candidates, by key.
	poll := func(hms string) map[string][]string {
		now := clock(t, hms)
		st := followState(now)
		got := map[string][]string{}
		for _, s := range []kit.Signal{bus, other} {
			s.At = now
			st.put(s)
			for _, p := range []kit.Processor{leaveBy, follow} {
				_, cands, err := p.Process(context.Background(), s, st)
				if err != nil {
					t.Fatal(err)
				}
				for _, c := range cands {
					got[c.Key] = append(got[c.Key], c.Template)
				}
			}
		}
		return got
	}
	want := func(hms string, got map[string][]string, key string, templates ...string) {
		t.Helper()
		if !slices.Equal(got[key], templates) {
			t.Errorf("%s: %s's candidates are %q; want %q", hms, key, got[key], templates)
		}
	}

	got := poll("08:05:00")
	want("08:05:00", got, bus.Key, "tfl.board")
	st := followState(clock(t, "08:05:00"))
	stored := bus
	stored.At = clock(t, "08:05:00") // as the pipeline stores it, from the poll
	st.put(stored)
	cands, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAct, Card: bus.Key, Action: "going"}, st)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 || cands[0].Key != bus.Key || cands[0].Template != "tfl.follow" {
		t.Fatalf("act going on %s gave %+v; want one tfl.follow candidate with the arrival's key", bus.Key, cands)
	}
	for _, hms := range []string{"08:05:30", "08:20:00", "08:34:30"} {
		got := poll(hms)
		want(hms, got, bus.Key, "tfl.follow")
		want(hms, got, other.Key, "tfl.board")
	}
	got = poll("08:35:00") // followFor after act going: the follow ends
	want("08:35:00", got, bus.Key, "tfl.board")
}

// TestAckEndsTheFollow (S1-3, R4.8, ADR 0020's decision 2, task 17.4f):
// dismissing a followed vehicle's card, ack on its key, ends the follow:
// at the next poll follow proposes nothing for it, and leave_by proposes
// the arrival's card again, which the pipeline then keeps off as dismissed
// (core/pipeline's TestAckClearsAndKeepsTheCardOff).
func TestAckEndsTheFollow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	reg := registry(t)
	build := func(name string, p kit.Params) kit.Processor {
		f, _ := reg.Processor(name)
		proc, err := f(p)
		if err != nil {
			t.Fatal(err)
		}
		return proc
	}
	leaveBy := build("tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "1m"})
	follow := build("tfl.follow", kit.Params{"use": "tfl.follow", "from": "arrivals"})
	bus := arrival(t, "LTZ1294", "08:50:00", 2700)
	now := clock(t, "08:05:00")
	bus.At = now
	st := followState(now)
	st.put(bus)
	if cands, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAct, Card: bus.Key, Action: "going"}, st); err != nil || len(cands) != 1 {
		t.Fatalf("act going: %v, %v", cands, err)
	}
	if cands, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAck, Card: bus.Key}, st); err != nil || len(cands) != 0 {
		t.Fatalf("ack: %v, %v; want no candidate", cands, err)
	}
	next := clock(t, "08:05:30")
	bus.At = next
	st = followState(next)
	st.put(bus)
	var templates []string
	for _, p := range []kit.Processor{leaveBy, follow} {
		_, cands, err := p.Process(context.Background(), bus, st)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cands {
			templates = append(templates, c.Template)
		}
	}
	if !slices.Equal(templates, []string{"tfl.board"}) {
		t.Errorf("the poll after ack gave candidates %q; want leave_by's alone, [tfl.board]: the follow ended", templates)
	}
}
