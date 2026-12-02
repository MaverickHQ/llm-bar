package tfl_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
	pollsrc "github.com/MaverickHQ/llm-bar/source/poll"
	"github.com/MaverickHQ/llm-bar/source/sourcetest"
)

// TestStopsAwayIsASource (S1-2 and S1-3; ADR 0021's decision 10, the code
// review's C7; phase 2's R11.2, D37): follow's stops away come from a
// source, so the pipeline's only inputs stay its events and its clock.
//   - The tfl.vehicles source, made from the registry follow is made from,
//     runs as serve runs it (source/poll, every 30 s, on a fake clock).
//     While no vehicle is followed, it makes no request.
//   - I'm going on LK64EHD starts its poll at once, the clock not moved: a
//     GET of /Vehicle/LK64EHD/Arrivals, whose answer comes back as a signal.
//   - With that signal live, follow's card for LK64EHD has the stops away,
//     11: the example stop is the 12th of the 17 predictions in the recorded
//     vehicle_arrivals.json (TestFollowStopsAway's, worked by hand in
//     testdata/README.md).
//   - Follow made no request: the source's GET is the only one, after
//     OnVerb and after Process.
func TestStopsAwayIsASource(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/StopPoint/"+stop+"/Arrivals", fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	srv.Script("/Vehicle/LK64EHD/Arrivals", fixturesrv.Reply{File: "tfl/vehicle_arrivals.json"})
	vehicleGETs := func() int {
		n := 0
		for _, r := range srv.Requests() {
			if strings.HasPrefix(r.Path, "/Vehicle/") {
				n++
			}
		}
		return n
	}

	r := registry(t)
	arrDef, _ := r.Source("tfl.arrivals")
	arrivals, err := arrDef.Poll(kit.Params{"stop": stop, "base_url": srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	sigs := fetch(t, arrivals, pollTimes[0])
	for i := range sigs {
		sigs[i].Source = "arrivals"
	}
	vehDef, ok := r.Source("tfl.vehicles")
	if !ok || vehDef.Kind != kit.KindPoll || vehDef.Poll == nil {
		t.Fatalf("tfl.vehicles is %+v (registered %v); want a poll source", vehDef, ok)
	}
	vehicles, err := vehDef.Poll(kit.Params{"base_url": srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	newFollow, _ := r.Processor("tfl.follow")
	follow, err := newFollow(kit.Params{"use": "tfl.follow", "from": "arrivals"})
	if err != nil {
		t.Fatal(err)
	}

	clk := sourcetest.NewClock(pollTimes[0])
	got := make(chan kit.Signal, 16)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- pollsrc.New(pollsrc.Config{Name: "vehicles", Poll: vehicles, Every: 30 * time.Second, Clock: clk}).
			Run(ctx, func(s kit.Signal) { got <- s })
	}()
	t.Cleanup(func() { cancel(); <-done })
	clk.Wait(t) // its first turn, with nothing to fetch
	if n := vehicleGETs(); n != 0 {
		t.Fatalf("with no vehicle followed, the vehicles source made %d requests; want none", n)
	}

	st := newState(pollTimes[0], append(sigs, walkSignal(pollTimes[0]))...)
	if _, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAct, Card: lk64ehd, Action: "going"}, st); err != nil {
		t.Fatal(err)
	}
	var vehicle kit.Signal
	select {
	case vehicle = <-got:
	case <-time.After(5 * time.Second):
		t.Fatalf("I'm going on LK64EHD didn't start its poll: fixturesrv saw %+v", srv.Requests())
	}
	if n := vehicleGETs(); n != 1 {
		t.Errorf("after I'm going, fixturesrv saw %d vehicle requests; want 1, the source's", n)
	}

	st.put(vehicle)
	arr, _ := byKey(sigs, lk64ehd)
	_, cands, err := follow.Process(context.Background(), arr, st)
	if err != nil || len(cands) != 1 {
		t.Fatalf("follow on LK64EHD's arrival: %+v, %v; want its card", cands, err)
	}
	cd := look(t, "tfl.follow", cands[0], st)
	if len(cd.Rows) == 0 || len(cd.Rows[0].Cells) < 2 || cd.Rows[0].Cells[1].Text != "11 stops away" {
		t.Errorf("the follow card's rows are %+v; want its first row to say 11 stops away", cd.Rows)
	}
	if n := vehicleGETs(); n != 1 {
		t.Errorf("after follow's Process, fixturesrv saw %d vehicle requests; want still 1, the source's", n)
	}
}
