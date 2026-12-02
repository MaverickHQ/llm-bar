package tfl_test

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
	pollsource "github.com/MaverickHQ/llm-bar/source/poll"
	"github.com/MaverickHQ/llm-bar/source/sourcetest"
)

// The example places' stops: Oxford Circus RC (the example stop), and two
// made up. They aren't NaPTAN ids: the repository names no stop but the
// example's (internal/repocheck, R13.3).
const (
	stopHome = stop
	stopMain = "MAINSTOP"
	stopWork = "WORKSTOP"
)

// threePlaces is the profile's [places.*] as the config loader gives
// "${profile.places}": a table of tables.
func threePlaces() map[string]any {
	return map[string]any{
		"home": map[string]any{"tfl_stop": stopHome, "walk": "4m", "direction": "towards Marylebone", "routes": []any{"453", "88"}},
		"main": map[string]any{"tfl_stop": stopMain, "walk": "8m", "direction": "towards Victoria", "routes": []any{"453", "13"}},
		"work": map[string]any{"tfl_stop": stopWork, "walk": "2m", "direction": "towards Euston", "routes": []any{"30"}},
	}
}

// gate is a session's gate on a poll source, opened and shut by the test.
type gate struct {
	mu      sync.Mutex
	open    bool
	changed chan struct{}
}

func newGate(open bool) *gate { return &gate{open: open, changed: make(chan struct{})} }

func (g *gate) State() (bool, <-chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.open, g.changed
}

func (g *gate) set(open bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.open = open
	close(g.changed)
	g.changed = make(chan struct{})
}

// arrivalAt is an arrival of line's vehicle at a stop, expected at the
// given "15:04:05" on 2 November, from source "arrivals": made by hand, as
// the arrivals source gives it.
func arrivalAt(t *testing.T, at, line, vehicle, expected string) kit.Signal {
	t.Helper()
	return kit.Signal{
		Source: "arrivals", Kind: "tfl.arrivals", Key: "tfl:arr:" + at + ":" + vehicle, Sensitivity: kit.Public,
		Facts: map[string]any{
			"vehicleId": vehicle, "lineName": line, "destinationName": "Somewhere",
			"expectedArrival": clock(t, expected).Format(time.RFC3339),
		},
	}
}

// placesLeaveBy is leave_by as an app with places has it: each place's walk
// and routes, and a margin of 1 m.
func placesLeaveBy(t *testing.T, extra kit.Params) kit.Processor {
	t.Helper()
	p := kit.Params{"use": "tfl.leave_by", "from": "arrivals", "places": threePlaces(), "margin": "1m"}
	for k, v := range extra {
		p[k] = v
	}
	return processor(t, "tfl.leave_by", p)
}

// polled is the signal that ends a poll at at, from source "arrivals", as
// the arrivals source with places gives it after the poll's arrivals.
func polled(at time.Time) kit.Signal {
	return kit.Signal{
		Source: "arrivals", Kind: "tfl.poll", Key: "tfl:poll:" + stopHome + "," + stopMain + "," + stopWork, At: at,
		Sensitivity: kit.Public, Facts: map[string]any{},
	}
}

// board gives each of sigs to leave_by, in order, then the poll's end (the
// arrivals' At is the zero time), with all of them in the state at now, and
// gives the candidates it proposes by key, and the signals it derives by
// key.
func board(t *testing.T, p kit.Processor, now time.Time, sigs ...kit.Signal) (map[string]kit.Candidate, map[string]kit.Signal) {
	t.Helper()
	sigs = append(slices.Clone(sigs), polled(time.Time{}))
	st := newState(now, sigs...)
	cands, derived := map[string]kit.Candidate{}, map[string]kit.Signal{}
	for _, s := range sigs {
		ds, cs, err := p.Process(context.Background(), s, st)
		if err != nil {
			t.Fatalf("%s: %v", s.Key, err)
		}
		for _, c := range cs {
			cands[c.Key] = c
		}
		for _, d := range ds {
			derived[d.Key] = d
		}
	}
	return cands, derived
}

// TestLeaveByUsesThePlacesWalk (S1-3, phase 2's R10.3, D36): the 453 calls
// at home (walk 4) and at main (walk 8). The board has one row for it: the
// arrival with the soonest leave that can still be caught, with its place's
// walk. Worked by hand at 08:05:00 with margin 1:
//   - home's at 08:12:30 leaves in ⌊7m30s − 5m⌋ = 2, main's at 08:20:00 in
//     ⌊15m − 9m⌋ = 6: home's, leave in 2;
//   - home's at 08:08:30 leaves in ⌊3m30s − 5m⌋ = −2, and is missed, due
//     sooner than the walk alone (ADR 0020's decision 4): main's, in 6. (At
//     08:09:00 it would be due in the walk exactly, not missed, and leave
//     now.)
//
// Each stop's walk, for follow, is its place's: 240 s and 480 s.
//
// The places' other routes, the 88, the 13 and the 30, have nothing in the
// poll, so the board's other two rows say the 88 and the 13 have nothing
// due, in the profile's route order (phase 4's R13, D66: until then the
// board had the 453's row alone).
func TestLeaveByUsesThePlacesWalk(t *testing.T) {
	now := clock(t, "08:05:00")
	main := arrivalAt(t, stopMain, "453", "LTZ1881", "08:20:00")
	for _, tc := range []struct {
		home    string
		want    string
		leaveIn int64
	}{
		{"08:12:30", "tfl:arr:" + stopHome + ":LTZ1294", 2},
		{"08:08:30", main.Key, 6},
	} {
		home := arrivalAt(t, stopHome, "453", "LTZ1294", tc.home)
		cands, derived := board(t, placesLeaveBy(t, nil), now, home, main)
		if len(cands) != 3 {
			t.Fatalf("home's at %s: candidates %q; want three, the 453's row, then the 88's and the 13's with nothing due",
				tc.home, slices.Sorted(maps.Keys(cands)))
		}
		// The board's first row (ADR 0012) holds the arrival its facts name.
		c, ok := cands["tfl:row:1"]
		if !ok || c.Facts["arrival"] != tc.want || c.Facts["leave_in"] != tc.leaveIn || c.Template != "tfl.board" {
			t.Errorf("home's at %s: %+v; want %s, leave in %d", tc.home, cands, tc.want, tc.leaveIn)
		}
		for n, route := range []string{"88", "13"} {
			if c := cands[fmt.Sprintf("tfl:row:%d", n+2)]; c.Facts["lineName"] != route || c.Facts["due"] != "none" || c.Template != "tfl.board" {
				t.Errorf("home's at %s: row %d %+v; want the %s's, nothing due", tc.home, n+2, c, route)
			}
		}
		for stop, walk := range map[string]int64{stopHome: 240, stopMain: 480} {
			if w, ok := derived["tfl:walk:"+stop]; !ok || w.Facts["walk_s"] != walk || w.Facts["margin_s"] != int64(60) {
				t.Errorf("home's at %s: walk for %s %+v; want walk_s %d, margin_s 60", tc.home, stop, w, walk)
			}
		}
	}
}

// TestBoardShowsSoonestThree (S1-3, phase 2's R10.3, R9.2): with five
// routes, the board has the three with the soonest leave; with the tube row
// on the board (tube_on_board, and a tube line's status live), two. Worked
// by hand at 08:05:00 with margin 1: 88 at home (walk 4) at 08:12:00 leaves
// in 2; 13 at main (walk 8) at 08:17:30 in 3; 30 at work (walk 2) at
// 08:12:00 in 4; 453 at home at 08:20:00 in 10; 139 at main at 08:25:00 in
// 11. The rows are keyed by their place on the board, soonest first
// (tfl:row:<n>, ADR 0012), each naming its arrival in its facts.
func TestBoardShowsSoonestThree(t *testing.T) {
	now := clock(t, "08:05:00")
	places := map[string]any{
		"home": map[string]any{"tfl_stop": stopHome, "walk": "4m", "routes": []any{"453", "88"}},
		"main": map[string]any{"tfl_stop": stopMain, "walk": "8m", "routes": []any{"13", "139"}},
		"work": map[string]any{"tfl_stop": stopWork, "walk": "2m", "routes": []any{"30"}},
	}
	sigs := []kit.Signal{
		arrivalAt(t, stopHome, "453", "V453", "08:20:00"),
		arrivalAt(t, stopHome, "88", "V88", "08:12:00"),
		arrivalAt(t, stopMain, "13", "V13", "08:17:30"),
		arrivalAt(t, stopMain, "139", "V139", "08:25:00"),
		arrivalAt(t, stopWork, "30", "V30", "08:12:00"),
	}
	status := kit.Signal{
		Source: "status", Kind: "tfl.status", Key: "tfl:status:victoria", Sensitivity: kit.Public,
		Facts: map[string]any{"line": "victoria", "status": "Good Service", "severity": int64(10), "order": int64(0)},
	}
	key := func(stop, vehicle string) string { return "tfl:arr:" + stop + ":" + vehicle }
	three := []string{key(stopHome, "V88"), key(stopMain, "V13"), key(stopWork, "V30")}
	two := []string{key(stopHome, "V88"), key(stopMain, "V13")}

	for _, tc := range []struct {
		what    string
		onBoard bool
		sigs    []kit.Signal
		want    []string
	}{
		{"no tube row", false, sigs, three},
		{"tube_on_board, but no tube line's status", true, sigs, three},
		{"the tube row", true, append(slices.Clone(sigs), status), two},
		{"a tube line's status, but not on the board", false, append(slices.Clone(sigs), status), three},
	} {
		p := processor(t, "tfl.leave_by", kit.Params{
			"use": "tfl.leave_by", "from": "arrivals", "places": places, "margin": "1m", "tube_on_board": tc.onBoard,
		})
		cands, _ := board(t, p, now, tc.sigs...)
		var got []string // the arrival of each row, tfl:row:1 first
		for n := 1; n <= len(cands); n++ {
			c := cands[fmt.Sprintf("tfl:row:%d", n)]
			arr, _ := c.Facts["arrival"].(string)
			got = append(got, arr)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: the board's rows %q (candidates %q); want %q", tc.what, got, slices.Sorted(maps.Keys(cands)), tc.want)
		}
	}
}

// TestArrivalsPollsEachPlace (S1-2, phase 2's R10.2, D36; checkpoint 11.2's
// F9): with three places, the arrivals source asks for each place's stop
// once a poll, one GET each, /StopPoint/{stop}/Arrivals, as the live TfL
// answers a list of stops with 404 (fixturesrv does too), every 30 s while
// the session is on, and not at all while it's off. The stops are in the
// places' names' order. A poll's signals are every place's arrivals, merged,
// then the poll's end: from home's arrivals_1.json, 16 (testdata/README.md);
// from main's, written here by hand, one, the V13 on the 453; from work's,
// none.
func TestArrivalsPollsEachPlace(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	recorded, err := os.ReadFile("../../testdata/tfl/arrivals_1.json")
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"home.json": string(recorded),
		"main.json": `[{"vehicleId":"V13","naptanId":"` + stopMain + `","platformName":"M","lineName":"453","destinationName":"Somewhere","expectedArrival":"2026-11-02T07:50:00Z","timeToStation":600}]`,
		"work.json": `[]`,
	} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	srv, err := fixturesrv.Start(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	paths := []string{"/StopPoint/" + stopHome + "/Arrivals", "/StopPoint/" + stopMain + "/Arrivals", "/StopPoint/" + stopWork + "/Arrivals"}
	for i, file := range []string{"home.json", "main.json", "work.json"} {
		srv.Script(paths[i], fixturesrv.Reply{File: file})
	}
	def, _ := registry(t).Source("tfl.arrivals")
	src, err := def.Poll(kit.Params{"places": threePlaces(), "base_url": srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}

	clk := sourcetest.NewClock(time.Date(2026, 11, 2, 7, 40, 0, 0, time.UTC))
	g := newGate(true)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	var mu sync.Mutex
	var sigs []kit.Signal
	go func() {
		done <- pollsource.New(pollsource.Config{Name: "arrivals", Poll: src, Every: 30 * time.Second, Clock: clk, Gate: g}).
			Run(ctx, func(s kit.Signal) { mu.Lock(); sigs = append(sigs, s); mu.Unlock() })
	}()
	defer func() { cancel(); <-done }()

	clk.Wait(t) // the first fetch is done
	for step := 1; step <= 3; step++ {
		if step > 1 {
			for range clk.Advance(30 * time.Second) {
				clk.Wait(t)
			}
		}
		reqs := srv.Requests()
		if len(reqs) != 3*step {
			t.Fatalf("at %d s, fixturesrv saw %d requests; want %d, one a place a poll", (step-1)*30, len(reqs), 3*step)
		}
		for i, r := range reqs[3*(step-1):] {
			if r.Method != "GET" || r.Path != paths[i] {
				t.Fatalf("poll %d, request %d: %s %s; want GET %s", step, i+1, r.Method, r.Path, paths[i])
			}
		}
	}

	mu.Lock()
	first := slices.Clone(sigs[:min(len(sigs), 18)])
	mu.Unlock()
	var stops []string
	for _, s := range first {
		if s.Kind == "tfl.arrivals" {
			stops = append(stops, strings.Split(s.Key, ":")[2])
		}
	}
	if len(first) != 18 || len(stops) != 17 || !first[17].PollEnd ||
		slices.Index(stops, stopMain) != 16 || slices.ContainsFunc(stops[:16], func(s string) bool { return s != stopHome }) {
		t.Errorf("the first poll's signals are %v; want home's 16 arrivals, main's V13, then the poll's end", keysOf(first))
	}

	// The session ends. A shut gate holds the source whether it takes the
	// change or its next tick first: it fetches only once the gate is open.
	g.set(false)
	clk.Advance(5 * time.Minute)
	if n := len(srv.Requests()); n != 9 {
		t.Errorf("off for 5 minutes, fixturesrv saw %d requests in all; want the 9 from while it was on", n)
	}
}
