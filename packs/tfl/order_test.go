package tfl_test

import (
	"context"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit"
)

// TestBoardRowsCarryTheirOrder (S1-3, through the pipeline with the app's
// leave_by, follow and tube made from one registry; ADR 0021's decision 3,
// the code review's C5): the tfl carders give each bus row its place on the
// board as its order, tfl:row:<n> order n, and the tube row order 9, so the
// bar keeps them in that order when a row is cleared and comes back.
// Follow's card, in the row its vehicle held, keeps that row's order.
//
// The arrivals are TestBoardShowsSoonestThree's, worked by hand there: at
// 08:05:00 with margin 1, 88 at home leaves in 2, 13 at main in 3, 30 at
// work in 4. With the tube row on the board the bus rows are two: 88 and
// 13. Then I'm going on row 2 follows the 13 there.
func TestBoardRowsCarryTheirOrder(t *testing.T) {
	now := clock(t, "08:05:00")
	places := map[string]any{
		"home": map[string]any{"tfl_stop": stopHome, "walk": "4m", "routes": []any{"453", "88"}},
		"main": map[string]any{"tfl_stop": stopMain, "walk": "8m", "routes": []any{"13", "139"}},
		"work": map[string]any{"tfl_stop": stopWork, "walk": "2m", "routes": []any{"30"}},
	}
	for _, tc := range []struct {
		what    string
		onBoard bool
		want    map[string]int // card id to its order
	}{
		{"no tube row", false, map[string]int{"tfl:row:1": 1, "tfl:row:2": 2, "tfl:row:3": 3}},
		{"the tube row", true, map[string]int{"tfl:row:1": 1, "tfl:row:2": 2, "tfl:tube": 9}},
	} {
		t.Run(tc.what, func(t *testing.T) {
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
			p, err := pipeline.New(pipeline.App{
				Registry: reg,
				Processors: []pipeline.Processor{
					{From: "arrivals", Processor: build("tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "places": places, "margin": "1m", "tube_on_board": tc.onBoard})},
					{From: "arrivals", Processor: build("tfl.follow", kit.Params{"use": "tfl.follow", "from": "arrivals"})},
					{From: "status", Processor: build("tfl.tube", kit.Params{"use": "tfl.tube", "from": "status", "tube_on_board": tc.onBoard})},
				},
			}, &fixedClock{now: now})
			if err != nil {
				t.Fatal(err)
			}
			status := kit.Signal{
				Source: "status", Kind: "tfl.status", Key: "tfl:status:victoria", Sensitivity: kit.Public,
				Facts: map[string]any{"line": "victoria", "status": "Good Service", "severity": int64(10), "order": int64(0)},
			}
			var events []pipeline.Event
			for _, s := range []kit.Signal{
				status,
				arrivalAt(t, stopHome, "453", "V453", "08:20:00"),
				arrivalAt(t, stopHome, "88", "V88", "08:12:00"),
				arrivalAt(t, stopMain, "13", "V13", "08:17:30"),
				arrivalAt(t, stopMain, "139", "V139", "08:25:00"),
				arrivalAt(t, stopWork, "30", "V30", "08:12:00"),
				polled(now),
			} {
				s.At, s.Expires = now, now.Add(time.Minute)
				events = append(events, pipeline.Event{Signal: &s})
			}
			outs, err := p.Feed(context.Background(), events...)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]int{}
			for _, o := range outs {
				if o.Card != nil && o.Card.Type == kit.CardBoard && o.Card.Screen == "" {
					got[o.Card.ID] = o.Card.Wire().Order
				}
			}
			if len(got) != len(tc.want) {
				t.Errorf("the board's cards and their orders are %v; want %v", got, tc.want)
			}
			for id, n := range tc.want {
				if o, ok := got[id]; !ok || o != n {
					t.Errorf("%s's order is %d (sent %v); want %d", id, o, ok, n)
				}
			}
			if !tc.onBoard {
				return
			}

			outs, err = p.Feed(context.Background(), pipeline.Event{Verb: &kit.Verb{Verb: kit.VerbAct, Card: "tfl:row:2", Action: "going"}})
			if err != nil {
				t.Fatal(err)
			}
			var follow *kit.Card
			for _, o := range outs {
				if o.Card != nil && o.Card.ID == "tfl:row:2" {
					follow = o.Card
				}
			}
			if follow == nil || len(follow.Actions) != 0 {
				t.Fatalf("I'm going on tfl:row:2 gave %+v; want follow's card there", outs)
			}
			if o := follow.Wire().Order; o != 2 {
				t.Errorf("follow's card in row 2, %q, has order %d; want 2", follow.Lines, o)
			}
		})
	}
}
