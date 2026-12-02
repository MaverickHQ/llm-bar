package tfl_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
)

// examplePlace is the docs' example place (apps/travel-bar/llm-bar.toml's
// [profile.places.home]): the example stop, a walk of 4 m, and its two
// routes, 453 and 88.
func examplePlace() map[string]any {
	return map[string]any{
		"home": map[string]any{"tfl_stop": stop, "walk": "4m", "routes": []any{"453", "88"}},
	}
}

// placePoll is one poll of the arrivals source with places at pollTimes[0],
// answered with the recording file for the example stop, through
// fixturesrv, from source "arrivals": its arrivals, without the poll's end,
// which pollRows adds.
func placePoll(t *testing.T, file string, places map[string]any) []kit.Signal {
	t.Helper()
	srv := fixtures(t)
	srv.Script("/StopPoint/"+stop+"/Arrivals", fixturesrv.Reply{File: "tfl/" + file})
	def, _ := registry(t).Source("tfl.arrivals")
	src, err := def.Poll(kit.Params{"places": places, "base_url": srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
	fan, ok := src.(kit.Fanout)
	if !ok {
		t.Fatal("tfl.arrivals with places isn't a fan-out poll")
	}
	reqs, err := fan.Requests(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var bodies [][]byte
	for _, req := range reqs {
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET %s: %s, %v", req.URL, resp.Status, err)
		}
		bodies = append(bodies, body)
	}
	sigs, err := fan.DecodeAll(bodies, pollTimes[0])
	if err != nil {
		t.Fatal(err)
	}
	var out []kit.Signal
	for _, s := range sigs {
		if s.Kind == "tfl.arrivals" {
			s.Source = "arrivals"
			out = append(out, s)
		}
	}
	return out
}

// checkNothingDue checks that c is the board's row n saying route has
// nothing due (R13.1, D66): a tfl.board candidate from arrivals, shown,
// with no arrival, no leave-by and no leave now, whose card reads
// "<route> · nothing due", is the route's badge and "nothing due" with no
// tone, and has its place on the board as its order; and that leave_by
// derived its row's signal, with due "none" and no arrival, so I'm going on
// it follows no vehicle.
func checkNothingDue(t *testing.T, st kit.State, c kit.Candidate, derived []kit.Signal, n int, route string) {
	t.Helper()
	key := fmt.Sprintf("tfl:row:%d", n)
	if c.Key != key || c.Template != "tfl.board" || c.Source != "arrivals" || c.Class != kit.Show {
		t.Errorf("%s's nothing-due row: key %q, template %q, source %q, class %v; want %s, tfl.board, arrivals, show",
			route, c.Key, c.Template, c.Source, c.Class, key)
	}
	for _, f := range []string{"arrival", "leave_in", "leave_now", "walk"} {
		if v, ok := c.Facts[f]; ok {
			t.Errorf("%s's nothing-due row: fact %s is %v; want none", route, f, v)
		}
	}
	if c.Facts["due"] != "none" || c.Facts["lineName"] != route {
		t.Errorf("%s's nothing-due row: facts %v; want lineName %s and due none", route, c.Facts, route)
	}
	cd := look(t, "tfl.board", c, st)
	if want := route + " · nothing due"; !slices.Equal(cd.Lines, []string{want}) {
		t.Errorf("%s's nothing-due row reads %q; want [%q]", route, cd.Lines, want)
	}
	if len(cd.Rows) != 1 {
		t.Fatalf("%s's nothing-due row: %d rows; want 1: %+v", route, len(cd.Rows), cd.Rows)
	}
	sameCells(t, route+"'s nothing-due row", cd.Rows[0].Cells, []kit.Cell{
		{Style: "badge", Text: route, Color: "#DC241F"},
		{Style: "text", Text: "nothing due"},
	})
	if len(cd.Actions) != 0 || cd.Order != n {
		t.Errorf("%s's nothing-due row: actions %+v, order %d; want none, and %d", route, cd.Actions, cd.Order, n)
	}
	row, ok := byKey(derived, key)
	if !ok || row.Kind != "tfl.row" || row.Source != "arrivals" || !row.At.Equal(st.Now()) || row.Sensitivity != kit.Public ||
		!maps.Equal(row.Facts, map[string]any{"lineName": route, "due": "none"}) {
		t.Errorf("%s's nothing-due row: row signal %+v (found %v); want kind tfl.row from arrivals at the poll, facts lineName %s and due none",
			route, row, ok, route)
	}
}

// TestRouteWithNothingDueGetsARow (S1-13, R13.1, D66): arrivals_nothing_due.json
// is the example stop's recording at 23:14:01.91 (pollTimes[0]) with the
// 88's predictions cut out, so of the example place's two routes, only the
// 453 has anything due (testdata/README.md). The board's rows are the 453's,
// then the 88's, saying nothing is due.
//
// Worked by hand with walk 4 and margin 1: the 453's LTZ1849, due at
// 23:15:58, is due in 1 m 56 s, sooner than the walk alone, so missed;
// LTZ1294, due at 23:22:05, leaves in ⌊8 m 03 s − 5 m⌋ = 3, and LTZ1881, at
// 23:25:57, in 6. The 453's row is LTZ1294's, leave in 3.
func TestRouteWithNothingDueGetsARow(t *testing.T) {
	sigs := placePoll(t, "arrivals_nothing_due.json", examplePlace())
	lb := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "places": examplePlace(), "margin": "1m"})
	st := newState(pollTimes[0])
	cands, derived := pollRows(t, lb, st, pollTimes[0], sigs...)

	if len(cands) != 2 {
		t.Fatalf("candidates %q; want two rows, the 453's then the 88's", keysOfCands(cands))
	}
	if c := cands[0]; c.Key != "tfl:row:1" || c.Facts["arrival"] != "tfl:arr:"+stop+":LTZ1294" || c.Facts["leave_in"] != int64(3) {
		t.Errorf("row 1: %s, arrival %v, leave in %v; want tfl:row:1, LTZ1294, leave in 3", c.Key, c.Facts["arrival"], c.Facts["leave_in"])
	}
	checkNothingDue(t, st, cands[1], derived, 2, "88")
}

// keysOfCands is the keys of cands, in order.
func keysOfCands(cands []kit.Candidate) []string {
	var out []string
	for _, c := range cands {
		out = append(out, c.Key)
	}
	return out
}

// boardOf is the board cands make, row 1 first: each row's vehicle, or
// "<route> nothing due" for a nothing-due row.
func boardOf(cands []kit.Candidate) []string {
	byRow := map[string]kit.Candidate{}
	for _, c := range cands {
		byRow[c.Key] = c
	}
	var out []string
	for n := 1; n <= len(cands); n++ {
		c, ok := byRow[fmt.Sprintf("tfl:row:%d", n)]
		switch {
		case !ok:
			out = append(out, "(no row)")
		case c.Facts["due"] == "none":
			out = append(out, fmt.Sprintf("%v nothing due", c.Facts["lineName"]))
		default:
			out = append(out, fmt.Sprint(c.Facts["vehicleId"]))
		}
	}
	return out
}

// TestNothingDueRowsComeLast (S1-13, R13.2, D66): the nothing-due rows come
// after the rows with times, within the board's three rows, in the
// profile's route order: the places by name, each place's routes in its
// order. Worked by hand at 08:05:00 with margin 1: the 88 at home (walk 4)
// at 08:12:00 leaves in 2, the 13 at main (walk 8) at 08:17:30 in 3, and
// the 30 at work (walk 2) at 08:12:30 in 4.
//
// Home's routes are 88 then 453, so the profile's order isn't the routes'
// sorted order: 88, 453, 13, 30 with main; 88, 453, 30 without it.
func TestNothingDueRowsComeLast(t *testing.T) {
	now := clock(t, "08:05:00")
	four := map[string]any{
		"home": map[string]any{"tfl_stop": stopHome, "walk": "4m", "routes": []any{"88", "453"}},
		"main": map[string]any{"tfl_stop": stopMain, "walk": "8m", "routes": []any{"13"}},
		"work": map[string]any{"tfl_stop": stopWork, "walk": "2m", "routes": []any{"30"}},
	}
	three := map[string]any{
		"home": four["home"],
		"work": four["work"],
	}
	v88 := arrivalAt(t, stopHome, "88", "V88", "08:12:00")
	v13 := arrivalAt(t, stopMain, "13", "V13", "08:17:30")
	v30 := arrivalAt(t, stopWork, "30", "V30", "08:12:30")

	for _, tc := range []struct {
		what   string
		places map[string]any
		sigs   []kit.Signal
		want   []string
	}{
		{"three routes with times and one without", four, []kit.Signal{v30, v13, v88}, []string{"V88", "V13", "V30"}},
		{"one with a time and two without", three, []kit.Signal{v30}, []string{"V30", "88 nothing due", "453 nothing due"}},
		{"one with a time and three without", four, []kit.Signal{v30}, []string{"V30", "88 nothing due", "453 nothing due"}},
		{"none with a time", four, nil, []string{"88 nothing due", "453 nothing due", "13 nothing due"}},
	} {
		lb := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "places": tc.places, "margin": "1m"})
		cands, _ := pollRows(t, lb, newState(now), now, tc.sigs...)
		if got := boardOf(cands); !slices.Equal(got, tc.want) {
			t.Errorf("%s: the board is %q; want %q", tc.what, got, tc.want)
		}
	}
}

// TestNothingDueRowsBesideTheTubeRow (S1-13, R13.2, phase 2's R9.2, D66):
// with the tube row on the board (tube_on_board, and a tube line's status
// live), the board holds two bus rows, and the nothing-due rows stay within
// them. Added at lane rows' review: the lane's tests had three rows only.
//
// Worked by hand at 08:05:00 with margin 1, as TestNothingDueRowsComeLast:
// the 30 at work (walk 2) at 08:12:30 leaves in 4. Home's routes are 88
// then 453.
func TestNothingDueRowsBesideTheTubeRow(t *testing.T) {
	now := clock(t, "08:05:00")
	places := map[string]any{
		"home": map[string]any{"tfl_stop": stopHome, "walk": "4m", "routes": []any{"88", "453"}},
		"work": map[string]any{"tfl_stop": stopWork, "walk": "2m", "routes": []any{"30"}},
	}
	status := kit.Signal{
		Source: "status", Kind: "tfl.status", Key: "tfl:status:victoria", Sensitivity: kit.Public,
		Facts: map[string]any{"line": "victoria", "status": "Good Service", "severity": int64(10), "order": int64(0)},
	}
	v30 := arrivalAt(t, stopWork, "30", "V30", "08:12:30")

	for _, tc := range []struct {
		what string
		sigs []kit.Signal
		want []string
	}{
		{"one with a time and two without", []kit.Signal{v30, status}, []string{"V30", "88 nothing due"}},
		{"none with a time", []kit.Signal{status}, []string{"88 nothing due", "453 nothing due"}},
	} {
		lb := processor(t, "tfl.leave_by", kit.Params{
			"use": "tfl.leave_by", "from": "arrivals", "places": places, "margin": "1m", "tube_on_board": true,
		})
		cands, _ := pollRows(t, lb, newState(now), now, tc.sigs...)
		if got := boardOf(cands); !slices.Equal(got, tc.want) {
			t.Errorf("%s, beside the tube row: the board is %q; want %q", tc.what, got, tc.want)
		}
	}
}

// TestDismissedNothingDueRowStaysOff (S1-4, through the pipeline with the
// app's arrivals source, leave_by with places and follow, all from one
// registry, as TestPollRetiresRowsNotProposed; R4.8, R13.1, D66): a
// nothing-due row's subject is its route's, so the owner's dismissal of one
// keeps that route's nothing-due row off, not the row's place, while the
// route has nothing due; and it doesn't keep the route's time off when one
// comes. Added at lane rows' review: the lane's tests didn't dismiss one.
//
// Worked by hand with margin 1, the places home (the 88, walk 4), main (the
// 13, walk 8) and work (the 30, walk 2), so the profile's route order is
// 88, 13, 30; and the 88 at 08:12:00, the 13 at 08:17:30 and the 30 at
// 08:12:00, a poll every 30 s:
//   - at 08:05:00 the 88 has no prediction: the 13 leaves in ⌊12 m 30 s − 9
//     m⌋ = 3 (row 1), the 30 in ⌊7 m − 3 m⌋ = 4 (row 2), and row 3 says the
//     88 has nothing due. The owner dismisses row 3 at 08:05:10;
//   - at 08:05:30 only the 30 is in the feed, leaving in ⌊6 m 30 s − 3 m⌋ =
//     3: row 1 is the 30's, row 2 the 88's nothing-due row, and row 3 the
//     13's. The 88's is held off, so row 2 sends no card, and its card from
//     08:05:00, the 30's, is stale and cleared. Row 3, the place the owner
//     dismissed, shows the 13 with nothing due;
//   - at 08:06:00 all three are in the feed: the 88 leaves in ⌊6 m − 5 m⌋ =
//     1, due 6, the 13 in ⌊11 m 30 s − 9 m⌋ = 2, and the 30 in ⌊6 m − 3 m⌋ =
//     3, so row 1 is the 88's, with its time.
func TestDismissedNothingDueRowStaysOff(t *testing.T) {
	places := map[string]any{
		"home": map[string]any{"tfl_stop": stopHome, "walk": "4m", "routes": []any{"88"}},
		"main": map[string]any{"tfl_stop": stopMain, "walk": "8m", "routes": []any{"13"}},
		"work": map[string]any{"tfl_stop": stopWork, "walk": "2m", "routes": []any{"30"}},
	}
	type prediction struct{ stop, line, vehicle, expected string }
	v88 := prediction{stopHome, "88", "V88", "08:12:00"}
	v13 := prediction{stopMain, "13", "V13", "08:17:30"}
	v30 := prediction{stopWork, "30", "V30", "08:12:00"}

	// The source's base is fixturesrv's, so nothing in the test can reach
	// TfL.
	srv := fixtures(t)
	reg := registry(t)
	def, ok := reg.Source("tfl.arrivals")
	if !ok || def.Poll == nil {
		t.Fatal("no tfl.arrivals poll source")
	}
	src, err := def.Poll(kit.Params{"places": places, "base_url": srv.URL}, nil)
	if err != nil {
		t.Fatal(err)
	}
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
	clk := &fixedClock{now: clock(t, "08:05:00")}
	p, err := pipeline.New(pipeline.App{
		Registry: reg,
		Expire:   map[string]time.Duration{"default": 15 * time.Minute, "arrivals": time.Minute},
		Processors: []pipeline.Processor{
			{From: "arrivals", Processor: build("tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "places": places, "margin": "1m"})},
			{From: "arrivals", Processor: build("tfl.follow", kit.Params{"use": "tfl.follow", "from": "arrivals"})},
		},
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	// poll feeds one poll of ps at hms, as serve does: its signals, then its
	// health. It gives each row's card lines sent, by ID, and the IDs cleared.
	poll := func(hms string, ps ...prediction) (map[string][]string, []string) {
		t.Helper()
		clk.now = clock(t, hms)
		body := []map[string]any{}
		for _, x := range ps {
			body = append(body, map[string]any{
				"vehicleId": x.vehicle, "naptanId": x.stop, "lineName": x.line,
				"destinationName": "Somewhere", "expectedArrival": clock(t, x.expected).Format(time.RFC3339),
			})
		}
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		sigs, err := src.Decode(data, clk.now)
		if err != nil {
			t.Fatal(err)
		}
		var events []pipeline.Event
		for _, s := range sigs {
			s.Source = "arrivals"
			events = append(events, pipeline.Event{Signal: &s})
		}
		events = append(events, pipeline.Event{Health: &pipeline.Health{Source: "arrivals", OK: true}})
		outs, err := p.Feed(context.Background(), events...)
		if err != nil {
			t.Fatal(err)
		}
		sent := map[string][]string{}
		var cleared []string
		for _, o := range outs {
			if o.Card != nil {
				sent[o.Card.ID] = o.Card.Lines
			} else if o.Clear != "" {
				cleared = append(cleared, o.Clear)
			}
		}
		return sent, cleared
	}

	sent, cleared := poll("08:05:00", v13, v30)
	if got := sent["tfl:row:3"]; !slices.Equal(got, []string{"88 · nothing due"}) || len(cleared) != 0 {
		t.Fatalf("at 08:05:00, row 3 read %q, and the poll cleared %q; want the 88 with nothing due, and no clear", got, cleared)
	}
	clk.now = clock(t, "08:05:10")
	if _, err := p.Feed(context.Background(), pipeline.Event{Verb: &kit.Verb{Verb: kit.VerbAck, Card: "tfl:row:3"}}); err != nil {
		t.Fatal(err)
	}

	sent, cleared = poll("08:05:30", v30)
	if got, ok := sent["tfl:row:2"]; ok {
		t.Errorf("at 08:05:30, row 2 read %q; want no card: it's the 88's nothing-due row, which the owner dismissed", got)
	}
	if !slices.Equal(cleared, []string{"tfl:row:2"}) {
		t.Errorf("at 08:05:30, the poll cleared %q; want row 2 alone, the 30's card from 08:05:00, now stale", cleared)
	}
	if got := sent["tfl:row:3"]; !slices.Equal(got, []string{"13 · nothing due"}) {
		t.Errorf("at 08:05:30, row 3 read %q; want the 13 with nothing due: the dismissal is the 88's, not the row's", got)
	}

	sent, _ = poll("08:06:00", v88, v13, v30)
	if got := sent["tfl:row:1"]; !slices.Equal(got, []string{"88 Somewhere  leave in 1  due 6"}) {
		t.Errorf("at 08:06:00, row 1 read %q; want the 88's time: the dismissal was of its nothing-due row", got)
	}
}
