package tfl_test

import (
	"context"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// TestLongDestinationStillSends (S1-3, through the pipeline with the real
// leave_by and tfl.board; ADR 0021's decision 15, the security review's
// S1): TfL's strings are outside llm-bar's control, and the protocol
// refuses a cell's text or a label over MaxText, 40 characters. A bus row,
// and a leave now, whose destinationName is 52 characters, still go out as
// cards the protocol's codec accepts, the destination cut with "…" to 40;
// so do they with a 45-character lineName (the badge) and platformName
// (leave now's ring, "stop <letter>").
//
// At 08:00:00, with walk 4 min and margin 1 min: LTZ1 is expected at
// 08:20:00, leave in ⌊20 − 4 − 1⌋ = 15, a bus row; LTZ2 at 08:05:30, leave
// in ⌊5:30 − 4 − 1⌋ = 0, leave now. The cuts are worked by hand: the first
// 39 characters and "…".
func TestLongDestinationStillSends(t *testing.T) {
	const (
		destination52  = "Paddington Station Praed Street Bus Stand via Euston"
		destinationCut = "Paddington Station Praed Street Bus Sta…"
		line45         = "N453 Marylebone Deptford Bridge Night Service"
		lineCut        = "N453 Marylebone Deptford Bridge Night S…"
		platform45     = "R Oxford Circus Regent Street Northbound Side"
		ringCut        = "stop r oxford circus regent street nort…"
	)
	for s, n := range map[string]int{destination52: 52, line45: 45, platform45: 45, destinationCut: 40, lineCut: 40, ringCut: 40} {
		if got := utf8.RuneCountInString(s); got != n {
			t.Fatalf("the test's %q is %d characters; want %d", s, got, n)
		}
	}
	for _, tc := range []struct {
		name                 string
		line, dest, platform string
		wantBadge, wantDest  string
		wantRing             string
	}{
		{"a long destination", "453", destination52, "RC", "453", destinationCut, "stop rc"},
		{"a long line and stop", line45, "Marylebone", platform45, lineCut, "Marylebone", ringCut},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			reg := registry(t)
			leaveBy := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "1m"})
			now := clock(t, "08:00:00")
			p, err := pipeline.New(pipeline.App{
				Registry:   reg,
				Processors: []pipeline.Processor{{From: "arrivals", Processor: leaveBy}},
			}, &fixedClock{now: now})
			if err != nil {
				t.Fatal(err)
			}
			arrival := func(vehicle, expected string) kit.Signal {
				return kit.Signal{
					Source: "arrivals", Kind: "tfl.arrivals", Key: "tfl:arr:" + stop + ":" + vehicle, At: now,
					Expires: now.Add(time.Minute), Sensitivity: kit.Public,
					Facts: map[string]any{
						"vehicleId": vehicle, "lineName": tc.line, "destinationName": tc.dest, "platformName": tc.platform,
						"expectedArrival": clock(t, expected).Format(time.RFC3339),
					},
				}
			}
			row, leave := arrival("LTZ1", "08:20:00"), arrival("LTZ2", "08:05:30")
			outs, err := p.Feed(context.Background(), pipeline.Event{Signal: &row}, pipeline.Event{Signal: &leave})
			if err != nil {
				t.Fatal(err)
			}
			cards := map[string]kit.Card{}
			for _, o := range outs {
				if o.Card != nil {
					cards[o.Card.ID] = *o.Card
				}
			}
			for _, key := range []string{row.Key, leave.Key} {
				cd, ok := cards[key]
				if !ok {
					t.Fatalf("no card for %s in %+v", key, outs)
				}
				if _, err := protocol.Encode(protocol.CardMsg{Card: cd.Wire()}); err != nil {
					t.Errorf("%s's card doesn't go out: %v", key, err)
				}
				if len(cd.Rows) == 0 || len(cd.Rows[0].Cells) < 2 {
					t.Fatalf("%s: rows %+v; want a row of cells", key, cd.Rows)
				}
			}
			bus := cards[row.Key].Rows[0].Cells
			if bus[0].Text != tc.wantBadge || bus[1].Text != tc.wantDest {
				t.Errorf("the bus row's badge and destination are %q and %q; want %q and %q", bus[0].Text, bus[1].Text, tc.wantBadge, tc.wantDest)
			}
			ln := cards[leave.Key]
			goCells := ln.Rows[0].Cells
			if len(goCells) != 3 || goCells[1].Text != tc.wantBadge || goCells[2].Text != tc.wantDest {
				t.Errorf("leave now's first row is %+v; want GO, the badge %q and the destination %q", goCells, tc.wantBadge, tc.wantDest)
			}
			if len(ln.Rows) != 2 || len(ln.Rows[1].Cells) != 1 || ln.Rows[1].Cells[0].Track == nil {
				t.Fatalf("leave now's rows are %+v; want a track second", ln.Rows)
			}
			var ring string
			for _, m := range ln.Rows[1].Cells[0].Track.Marks {
				if m.Kind == "ring" {
					ring = m.Label
				}
			}
			if ring != tc.wantRing {
				t.Errorf("leave now's ring is labelled %q; want %q", ring, tc.wantRing)
			}
		})
	}
}
