package tfl_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit"
)

// TestPollRetiresRowsNotProposed (S1-4, through the pipeline with the app's
// arrivals source, leave_by with places and follow, all from one registry;
// ADR 0021's decision 4, the code review's C11): a poll gives three rows,
// the next gives two, and tfl:row:3 is cleared at the second poll's end, not
// at its 60 s expiry. A poll that fails clears nothing.
//
// Each poll is a body the arrivals source decodes, its signals fed as serve
// feeds them, then the source's health. The app's policy.expire for
// arrivals is 60 s, so the first poll's cards, at 08:05:00, expire at
// 08:06:00; the second poll is at 08:05:30. Worked by hand, with margin 1:
// at 08:05:00 the 88 at home (walk 4) leaves in 2, the 13 at main (walk 8)
// in 3, and the 30 at work (walk 2) in 4, so three rows. At 08:05:30 the
// 30's only bus is due at 08:07:00, in 1 m 30 s, sooner than its walk of 2
// m: missed, so the 30 has a prediction but no row, and the board has two.
//
// Phase 4's R13 (D66) changed this test: a route with no prediction has a
// row saying nothing is due, so the places are three routes, one a place,
// where they were five, and a route leaving the feed no longer retires its
// row but leaves a nothing-due row in its place ("a route that leaves the
// feed"). Until then the 30 left the feed in the cases where it's now
// missed.
func TestPollRetiresRowsNotProposed(t *testing.T) {
	places := map[string]any{
		"home": map[string]any{"tfl_stop": stopHome, "walk": "4m", "routes": []any{"88"}},
		"main": map[string]any{"tfl_stop": stopMain, "walk": "8m", "routes": []any{"13"}},
		"work": map[string]any{"tfl_stop": stopWork, "walk": "2m", "routes": []any{"30"}},
	}
	type prediction struct{ stop, line, vehicle, expected string }
	all := []prediction{
		{stopHome, "88", "V88", "08:12:00"},
		{stopMain, "13", "V13", "08:17:30"},
		{stopWork, "30", "V30", "08:12:00"},
	}
	missed30 := []prediction{all[0], all[1], {stopWork, "30", "V30", "08:07:00"}}

	for _, tc := range []struct {
		what string
		// press, if set, is the owner's press between the polls.
		press *kit.Verb
		// second is the second poll's predictions; nil for a poll that fails.
		second []prediction
		// cleared are the IDs the second poll clears.
		cleared []string
		// nothingDue is whether the second poll sends tfl:row:3 saying the 30
		// has nothing due.
		nothingDue bool
	}{
		{"a poll with fewer rows", nil, missed30, []string{"tfl:row:3"}, false},
		// The 30 leaves the feed: row 3 says it has nothing due, and nothing
		// is cleared.
		{"a route that leaves the feed", nil, all[:2], nil, true},
		{"a poll that fails", nil, nil, nil, false},
		// Follow's card takes row 2's place, and follow proposes it at the
		// poll's end where leave_by doesn't: the row stays.
		{"a followed row", &kit.Verb{Verb: kit.VerbAct, Card: "tfl:row:2", Action: "going"}, missed30, []string{"tfl:row:3"}, false},
		// The owner's dismissal cleared row 3 already: it isn't cleared again.
		{"a dismissed row", &kit.Verb{Verb: kit.VerbAck, Card: "tfl:row:3"}, missed30, nil, false},
		// The owner dismissed the 30 (row 3). At 08:05:30 it's expected at
		// 08:09:30, so it leaves at 08:06:30 (walk 2, margin 1): before the 88
		// (08:07:00) and the 13 (08:08:30). It takes row 1, where it sends no
		// card, and the 88 and 13 move down. Row 1's card at the first poll was
		// the 88's, and it's stale: it's cleared now, not at 08:06:00.
		{"a dismissed vehicle that moves rows", &kit.Verb{Verb: kit.VerbAck, Card: "tfl:row:3"},
			[]prediction{all[0], all[1], {stopWork, "30", "V30", "08:09:30"}}, []string{"tfl:row:1"}, false},
	} {
		t.Run(tc.what, func(t *testing.T) {
			// The source's base is fixturesrv's, so nothing in the test can
			// reach TfL. (Follow makes no call of its own since 9a.5: the
			// vehicles source fetches the stops away, and isn't run here.)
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
			// poll feeds what one poll gives at the clock's time, as serve
			// does: its signals, then its health. ps nil is a failed fetch.
			poll := func(ps []prediction) []pipeline.Out {
				t.Helper()
				var events []pipeline.Event
				if ps != nil {
					var body []map[string]any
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
					for _, s := range sigs {
						s.Source = "arrivals"
						events = append(events, pipeline.Event{Signal: &s})
					}
				}
				events = append(events, pipeline.Event{Health: &pipeline.Health{Source: "arrivals", OK: ps != nil}})
				outs, err := p.Feed(context.Background(), events...)
				if err != nil {
					t.Fatal(err)
				}
				return outs
			}
			clears := func(outs []pipeline.Out) []string {
				var ids []string
				for _, o := range outs {
					if o.Clear != "" {
						ids = append(ids, o.Clear)
					}
				}
				return ids
			}

			first := poll(all)
			sent := map[string]bool{}
			for _, o := range first {
				if o.Card != nil {
					sent[o.Card.ID] = true
				}
			}
			if !sent["tfl:row:1"] || !sent["tfl:row:2"] || !sent["tfl:row:3"] || len(clears(first)) != 0 {
				t.Fatalf("the first poll sent %v and cleared %v; want tfl:row:1 to 3, and no clear", sent, clears(first))
			}

			if tc.press != nil {
				clk.now = clock(t, "08:05:10")
				if _, err := p.Feed(context.Background(), pipeline.Event{Verb: tc.press}); err != nil {
					t.Fatal(err)
				}
			}
			clk.now = clock(t, "08:05:30")
			second := poll(tc.second)
			got := clears(second)
			if len(got) != len(tc.cleared) || (len(got) > 0 && got[0] != tc.cleared[0]) {
				t.Errorf("at 08:05:30, before the first poll's cards expire at 08:06:00, the second poll cleared %q; want %q", got, tc.cleared)
			}
			var row3 []string
			for _, o := range second {
				if o.Card != nil && o.Card.ID == "tfl:row:3" {
					row3 = o.Card.Lines
				}
			}
			if nothingDue := len(row3) == 1 && row3[0] == "30 · nothing due"; nothingDue != tc.nothingDue {
				t.Errorf("at 08:05:30, the second poll sent tfl:row:3 as %q; want the 30 with nothing due: %v", row3, tc.nothingDue)
			}
		})
	}
}
