package tfl_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// rowSignal is leave_by's signal for the board's row n, which holds the
// arrival with key arr, derived at the poll at at: written by hand from the
// contract follow reads (leave_by.go's rowKey), as walkSignal is.
func rowSignal(n int, arr string, at time.Time) kit.Signal {
	return kit.Signal{
		Source: "arrivals", Kind: "tfl.row", Key: fmt.Sprintf("tfl:row:%d", n), At: at, Sensitivity: kit.Public,
		Facts: map[string]any{"arrival": arr},
	}
}

// pollRows gives a poll's sigs to leave_by p one at a time, as the pipeline
// does, storing each in st first, then the poll's end; each signal's At is
// set to at. It gives the candidates proposed and the signals derived, in
// order.
func pollRows(t *testing.T, p kit.Processor, st *state, at time.Time, sigs ...kit.Signal) ([]kit.Candidate, []kit.Signal) {
	t.Helper()
	st.now = at
	var cands []kit.Candidate
	var derived []kit.Signal
	for _, s := range append(slices.Clone(sigs), polled(time.Time{})) {
		s.At = at
		st.put(s)
		ds, cs, err := p.Process(context.Background(), s, st)
		if err != nil {
			t.Fatalf("%s: %v", s.Key, err)
		}
		cands = append(cands, cs...)
		derived = append(derived, ds...)
	}
	return cands, derived
}

// A boardRow is what the test checks of one row's candidate: its key, the
// arrival it holds, by the card's facts, and its leave-in and leave now.
type boardRow struct {
	key, arrival string
	leaveIn      int64
	leaveNow     bool
}

func (r boardRow) String() string {
	return fmt.Sprintf("%s: %s, leave in %d, leave now %v", r.key, r.arrival, r.leaveIn, r.leaveNow)
}

// checkRows checks the poll's candidates are want's rows, in order, each a
// tfl.board candidate, and that leave_by derived each row's signal, naming
// its arrival.
func checkRows(t *testing.T, what string, cands []kit.Candidate, derived []kit.Signal, at time.Time, want []boardRow) {
	t.Helper()
	var got []boardRow
	for _, c := range cands {
		arr, _ := c.Facts["arrival"].(string)
		in, _ := c.Facts["leave_in"].(int64)
		got = append(got, boardRow{c.Key, arr, in, c.Facts["leave_now"] == true})
		if c.Template != "tfl.board" || c.Source != "arrivals" {
			t.Errorf("%s: %s is template %q from %q; want tfl.board from arrivals", what, c.Key, c.Template, c.Source)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: the board's rows are\n  %v\nwant\n  %v", what, rowsText(got), rowsText(want))
	}
	var rows []kit.Signal
	for _, d := range derived {
		if d.Kind == "tfl.row" {
			rows = append(rows, d)
		}
	}
	for i, w := range want {
		if i >= len(rows) {
			t.Errorf("%s: no row signal for %s; leave_by derived %q", what, w.key, keysOf(derived))
			continue
		}
		if r, ws := rows[i], rowSignal(i+1, w.arrival, at); r.Key != ws.Key || r.Source != ws.Source || !r.At.Equal(at) ||
			r.Sensitivity != ws.Sensitivity || r.Facts["arrival"] != w.arrival || len(r.Facts) != 1 {
			t.Errorf("%s: row signal %+v; want %+v", what, r, ws)
		}
	}
	if len(rows) > len(want) {
		t.Errorf("%s: row signals %q; want %d", what, keysOf(rows), len(want))
	}
}

func rowsText(rows []boardRow) string {
	var out []string
	for _, r := range rows {
		out = append(out, r.String())
	}
	return strings.Join(out, "\n  ")
}

// TestMissedRowIsReplaced (S1-3, phase 2's R10.3, R11.1, ADR 0012): the
// board's rows are keyed by their place on it, tfl:row:1 to tfl:row:3, so
// each poll's rows replace the last's. A row whose bus is missed, or drops
// out of the soonest three, is replaced by the next poll's row, and a
// leave-now row stops being one once its bus can't be caught. I'm going on a
// row finds its vehicle through the row's signal, the card's facts, and its
// card takes the row.
//
// Worked by hand with threePlaces (home 453 and 88, walk 4; main 453 and
// 13, walk 8; work 30, walk 2) and margin 1. The first poll, at 08:05:00:
//   - V88a, an 88 at home at 08:10:30, leaves in ⌊5m30s − 5m⌋ = 0: leave now;
//   - V13, a 13 at main at 08:17:30, in ⌊12m30s − 9m⌋ = 3;
//   - V30, a 30 at work at 08:12:30, in ⌊7m30s − 3m⌋ = 4;
//   - V453m, a 453 at main at 08:19:30, in ⌊14m30s − 9m⌋ = 5, and V453, a
//     453 at home at 08:20:30, in ⌊15m30s − 5m⌋ = 10: the 453's row is
//     V453m's, fourth, so not on the board.
//
// The next poll, at 08:06:00, has no V453m, V30 has slid to 08:25:30, and
// V88a has come 60 s sooner, to 08:09:30:
//   - V88a is due in 3m30s, sooner than the walk alone (4m): missed (ADR
//     0020's decision 4), so not a row;
//   - V13 in ⌊11m30s − 9m⌋ = 2;
//   - V88b, a new 88 at home at 08:14:30, in ⌊8m30s − 5m⌋ = 3;
//   - V453 in ⌊14m30s − 5m⌋ = 9 (V453m, still in the store from the first
//     poll, would leave in ⌊13m30s − 9m⌋ = 4, but this poll doesn't give it);
//   - V30 in ⌊19m30s − 3m⌋ = 16: out of the soonest three.
func TestMissedRowIsReplaced(t *testing.T) {
	lb := placesLeaveBy(t, nil)
	key := func(stop, vehicle string) string { return "tfl:arr:" + stop + ":" + vehicle }
	at1, at2 := clock(t, "08:05:00"), clock(t, "08:06:00")
	st := newState(at1)

	cands, derived := pollRows(t, lb, st, at1,
		arrivalAt(t, stopWork, "30", "V30", "08:12:30"),
		arrivalAt(t, stopHome, "453", "V453", "08:20:30"),
		arrivalAt(t, stopMain, "453", "V453m", "08:19:30"),
		arrivalAt(t, stopHome, "88", "V88a", "08:10:30"),
		arrivalAt(t, stopMain, "13", "V13", "08:17:30"),
	)
	checkRows(t, "the first poll", cands, derived, at1, []boardRow{
		{"tfl:row:1", key(stopHome, "V88a"), 0, true},
		{"tfl:row:2", key(stopMain, "V13"), 3, false},
		{"tfl:row:3", key(stopWork, "V30"), 4, false},
	})

	cands, derived = pollRows(t, lb, st, at2,
		arrivalAt(t, stopWork, "30", "V30", "08:25:30"),
		arrivalAt(t, stopHome, "453", "V453", "08:20:30"),
		arrivalAt(t, stopHome, "88", "V88b", "08:14:30"),
		arrivalAt(t, stopHome, "88", "V88a", "08:09:30"),
		arrivalAt(t, stopMain, "13", "V13", "08:17:30"),
	)
	checkRows(t, "the next poll", cands, derived, at2, []boardRow{
		{"tfl:row:1", key(stopMain, "V13"), 2, false},
		{"tfl:row:2", key(stopHome, "V88b"), 3, false},
		{"tfl:row:3", key(stopHome, "V453"), 9, false},
	})

	// I'm going on the first row, once the next poll has made it V13's.
	st.put(rowSignal(1, key(stopMain, "V13"), at2))
	follow := processor(t, "tfl.follow", kit.Params{"use": "tfl.follow", "from": "arrivals"})
	fc, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAct, Card: "tfl:row:1", Action: "going"}, st)
	if err != nil {
		t.Fatal(err)
	}
	// The follow card takes the row it was asked on, V13's, with V13 as its
	// subject (ADR 0020's decisions 2 and 5).
	if len(fc) != 1 || fc[0].Key != "tfl:row:1" || fc[0].Subject != key(stopMain, "V13") || fc[0].Template != "tfl.follow" {
		t.Errorf("I'm going on tfl:row:1: candidates %+v; want V13's follow card, in tfl:row:1, about %s", fc, key(stopMain, "V13"))
	}
}
