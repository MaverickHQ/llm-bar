package tfl_test

import (
	"io"
	"net/http"
	"slices"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
)

// lk64ehd is the follow fixture's vehicle (testdata/README.md): a 139 to
// Golders Green that arrivals_1.json sees at the example stop, expected at
// 23:35:30.
const lk64ehd = "tfl:arr:" + stop + ":LK64EHD"

// goingOn follows lk64ehd as the pipeline would, and gives the follow card
// at the vehicle's next sighting, and fixturesrv:
//   - the arrivals and vehicles sources and tfl.follow are made from one
//     registry, both sources on fixturesrv, with vehicle as
//     /Vehicle/LK64EHD/Arrivals' reply;
//   - arrivals_1.json is fetched at pollTimes[0], with leave_by's walk for
//     the stop (4 m and 1 m), and act going comes on LK64EHD's card;
//   - the vehicles source then fetches the followed vehicle's arrivals (ADR
//     0021's decision 10), and its signals, if the fetch succeeds, are
//     live when follow next sees the arrival.
func goingOn(t *testing.T, vehicle fixturesrv.Reply) (kit.Card, *fixturesrv.Server) {
	t.Helper()
	srv := fixtures(t)
	srv.Script("/StopPoint/"+stop+"/Arrivals", fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	srv.Script("/Vehicle/LK64EHD/Arrivals", vehicle)
	r := registry(t)
	def, _ := r.Source("tfl.arrivals")
	src, err := def.Poll(kit.Params{"stop": stop, "base_url": srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sigs := fetch(t, src, pollTimes[0])
	for i := range sigs {
		sigs[i].Source = "arrivals"
	}
	newProc, _ := r.Processor("tfl.follow")
	follow, err := newProc(kit.Params{"use": "tfl.follow", "from": "arrivals"})
	if err != nil {
		t.Fatal(err)
	}
	st := newState(pollTimes[0], append(sigs, walkSignal(pollTimes[0]))...)
	cands, err := follow.OnVerb(t.Context(), kit.Verb{Verb: kit.VerbAct, Card: lk64ehd, Action: "going"}, st)
	if err != nil || len(cands) != 1 {
		t.Fatalf("act going: %+v, %v; want one follow card", cands, err)
	}

	vdef, _ := r.Source("tfl.vehicles")
	vsrc, err := vdef.Poll(kit.Params{"base_url": srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	req, err := vsrc.Request(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode == http.StatusOK {
		vsigs, err := vsrc.Decode(body, pollTimes[0])
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range vsigs {
			s.Source = "vehicles"
			st.put(s)
		}
	}
	arr, _ := byKey(sigs, lk64ehd)
	if _, cands, err = follow.Process(t.Context(), arr, st); err != nil || len(cands) != 1 {
		t.Fatalf("follow at the vehicle's next sighting: %+v, %v; want one follow card", cands, err)
	}
	return look(t, "tfl.follow", cands[0], st), srv
}

// TestFollowStopsAway (S1-3, phase 2's R11.2, D37): after I'm going on
// LK64EHD, the vehicles source asks /Vehicle/LK64EHD/Arrivals (ADR 0021's
// decision 10), and follow counts the predictions due before the one at
// your stop: in the recorded
// vehicle_arrivals.json the example stop is the 12th of 17, so 11 stops
// away (worked by hand, testdata/README.md). Due at 23:14:01.91 is
// ⌊21m28s⌋ = 21.
//
// The card's first row is the badge, "11 stops away" and "due 21 min"
// (live), as the approved mockup's follow screen. Its track is the route:
// the stops between as ticks, the bus, and your stop as a ring at 1,
// labelled "your stop", the segment to it in bus red. A track holds at most 12 marks (R8.6), so it
// draws the 10 stops nearest yours, at i ÷ 11, and the bus, further off,
// at 0. The lines stay phase 1's.
func TestFollowStopsAway(t *testing.T) {
	cd, srv := goingOn(t, fixturesrv.Reply{File: "tfl/vehicle_arrivals.json"})
	if !slices.ContainsFunc(srv.Requests(), func(r fixturesrv.Request) bool { return r.Path == "/Vehicle/LK64EHD/Arrivals" }) {
		t.Errorf("fixturesrv saw %+v; want GET /Vehicle/LK64EHD/Arrivals", srv.Requests())
	}
	if want := []string{"139 Golders Green  walk  due 21"}; !slices.Equal(cd.Lines, want) {
		t.Errorf("lines %q; want %q", cd.Lines, want)
	}
	if len(cd.Rows) != 2 {
		t.Fatalf("%d rows; want 2: %+v", len(cd.Rows), cd.Rows)
	}
	sameCells(t, "the first row", cd.Rows[0].Cells, []kit.Cell{
		{Style: "badge", Text: "139", Color: "#DC241F"},
		{Style: "text", Text: "11 stops away"},
		{Style: "time", Text: "due 21 min", Tone: "live"},
	})
	if len(cd.Rows[1].Cells) != 1 || cd.Rows[1].Cells[0].Track == nil {
		t.Fatalf("the second row %+v; want a track", cd.Rows[1])
	}
	tr := cd.Rows[1].Cells[0].Track
	var marks []kit.Mark
	for _, at := range []kit.Frac{0.0909, 0.1818, 0.2727, 0.3636, 0.4545, 0.5455, 0.6364, 0.7273, 0.8182, 0.9091} {
		marks = append(marks, kit.Mark{At: at, Kind: "tick"})
	}
	// "your stop" labels the ring, not the red segment, whose middle is
	// mid-line when the bus is far off (checkpoint 11.2's F4).
	marks = append(marks, kit.Mark{At: 0, Kind: "icon", Icon: "bus"}, kit.Mark{At: 1, Kind: "ring", Label: "your stop"})
	if !slices.Equal(tr.Marks, marks) {
		t.Errorf("marks %+v; want %+v", tr.Marks, marks)
	}
	if segs := []kit.Seg{{To: 1, Color: "#DC241F"}}; !slices.Equal(tr.Segs, segs) {
		t.Errorf("segments %+v; want %+v", tr.Segs, segs)
	}
}

// TestFollowFallsBackToDue (S1-3, phase 2's R11.3): when the vehicle's
// arrivals don't give the stops away, the follow card is phase 1's: its
// lines, with the due time, and no rows. Once with the hand-made
// vehicle_arrivals_past_stop.json, which no longer has your stop, and once
// with fixturesrv failing the call.
func TestFollowFallsBackToDue(t *testing.T) {
	for what, reply := range map[string]fixturesrv.Reply{
		"past your stop": {File: "tfl/vehicle_arrivals_past_stop.json"},
		"a failing call": {Status: 500},
	} {
		cd, srv := goingOn(t, reply)
		if !slices.ContainsFunc(srv.Requests(), func(r fixturesrv.Request) bool { return r.Path == "/Vehicle/LK64EHD/Arrivals" }) {
			t.Errorf("%s: fixturesrv saw no GET /Vehicle/LK64EHD/Arrivals", what)
		}
		if want := []string{"139 Golders Green  walk  due 21"}; !slices.Equal(cd.Lines, want) || cd.Rows != nil {
			t.Errorf("%s: lines %q, rows %+v; want %q and no rows", what, cd.Lines, cd.Rows, want)
		}
	}
}
