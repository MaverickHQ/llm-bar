package tfl_test

import (
	"context"
	"testing"

	"github.com/MaverickHQ/llm-bar/kit"
)

// busCard is the board card leave_by (walk 4 m, margin 1 m, as the example
// app has it) and tfl.board make for the arrival with key, from the signals
// in st, at st's now.
func busCard(t *testing.T, st *state, key string) kit.Card {
	t.Helper()
	leaveBy := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "1m"})
	s, ok := st.Get(key)
	if !ok {
		t.Fatalf("no signal %s", key)
	}
	_, cands, err := leaveBy.Process(context.Background(), s, st)
	if err != nil || len(cands) != 1 {
		t.Fatalf("leave_by on %s: %+v, %v; want one candidate", key, cands, err)
	}
	return look(t, "tfl.board", cands[0], st)
}

// TestBusRowCells (S1-3, phase 2's R9.1): a bus row is cells, from the
// recorded arrivals at the example stop (arrivals_1.json, fetched at
// 23:14:01.91). Its 453 that can still be caught is LTZ1294, to Marylebone,
// expected at 23:22:05: due ⌊8 m 03 s⌋ = 8 min, and with walk 4 and margin 1
// the leave-in is ⌊3 m 03 s⌋ = 3. (The 453 before it, LTZ1849, is due in
// 1 m 56 s, too soon to walk to.) That's design §Cells and tracks' example
// row: the badge 453 in bus red (#DC241F, design §Line colours), the
// destination, the walk icon with 3, and "8 min" in tone live. It offers
// I'm going, as that example does. Its lines stay phase 1's.
func TestBusRowCells(t *testing.T) {
	sigs := polls(t, "arrivals_1.json")[0]
	st := newState(pollTimes[0], sigs...)
	cd := busCard(t, st, "tfl:arr:"+stop+":LTZ1294")

	if len(cd.Rows) != 1 {
		t.Fatalf("%d rows; want 1: %+v", len(cd.Rows), cd.Rows)
	}
	sameCells(t, "LTZ1294", cd.Rows[0].Cells, []kit.Cell{
		{Style: "badge", Text: "453", Color: "#DC241F"},
		{Style: "text", Text: "Marylebone"},
		{Style: "icon", Icon: "walk", Text: "3", Tone: "hi"},
		{Style: "time", Text: "8 min", Tone: "live"},
	})
	if want := []kit.Action{{ID: "going", Verb: kit.VerbAct, Label: "I'm going"}}; len(cd.Actions) != 1 || cd.Actions[0] != want[0] {
		t.Errorf("actions %+v; want %+v", cd.Actions, want)
	}
	if want := "453 Marylebone  leave in 3  due 8"; len(cd.Lines) != 1 || cd.Lines[0] != want {
		t.Errorf("lines %q; want [%q]", cd.Lines, want)
	}
}

// TestUnreliableRowIsDim (S1-3, phase 2's R9.1): a ghost (ghost's mark on
// the vehicle) has no walk icon, and its time starts with "~" and is dim;
// its destination is dim too, as the approved mockup's board draws a ghost.
// LTZ1294 as in TestBusRowCells: due 8.
func TestUnreliableRowIsDim(t *testing.T) {
	sigs := polls(t, "arrivals_1.json")[0]
	st := newState(pollTimes[0], append(sigs, ghostMark("LTZ1294", pollTimes[0]))...)
	cd := busCard(t, st, "tfl:arr:"+stop+":LTZ1294")

	if len(cd.Rows) != 1 {
		t.Fatalf("%d rows; want 1: %+v", len(cd.Rows), cd.Rows)
	}
	sameCells(t, "a ghost", cd.Rows[0].Cells, []kit.Cell{
		{Style: "badge", Text: "453", Color: "#DC241F"},
		{Style: "text", Text: "Marylebone", Tone: "dim"},
		{Style: "time", Text: "~8 min", Tone: "dim"},
	})
}

// TestLeaveAtOneSaysGo (S1-3, phase 2's R9.1): a leave-in of 1 or less
// reads "go" in tone warn, missed buses too; 2 reads "2". Worked by hand at
// 08:05:00 with walk 4 and margin 1: expected 08:12:30 gives leave-in 2,
// 08:11:30 gives 1 and 08:08:30 gives -2, missed (due sooner than the walk
// alone, ADR 0020's decision 4). A bus due now reads "due". A leave-in of
// 0 or less that isn't missed is leave now, whose card is the leave-now
// interrupt's (TestLeaveNowCard, R11.1).
func TestLeaveAtOneSaysGo(t *testing.T) {
	now := clock(t, "08:05:00")
	for _, tc := range []struct {
		expected string
		walk     kit.Cell
		due      string
	}{
		{"08:12:30", kit.Cell{Style: "icon", Icon: "walk", Text: "2", Tone: "hi"}, "7 min"},
		{"08:11:30", kit.Cell{Style: "icon", Icon: "walk", Text: "go", Tone: "warn"}, "6 min"},
		{"08:08:30", kit.Cell{Style: "icon", Icon: "walk", Text: "go", Tone: "warn"}, "3 min"},
		{"08:05:30", kit.Cell{Style: "icon", Icon: "walk", Text: "go", Tone: "warn"}, "due"},
	} {
		bus := arrival(t, "LTZ1294", tc.expected, 0)
		cd := busCard(t, newState(now, bus), bus.Key)
		if len(cd.Rows) != 1 {
			t.Fatalf("expected %s: %d rows; want 1", tc.expected, len(cd.Rows))
		}
		sameCells(t, "expected "+tc.expected, cd.Rows[0].Cells, []kit.Cell{
			{Style: "badge", Text: "453", Color: "#DC241F"},
			{Style: "text", Text: "Marylebone"},
			tc.walk,
			{Style: "time", Text: tc.due, Tone: "live"},
		})
	}
}

// TestBusRowTidiesTheComma (S1-3; the move: ADR 0020's decision 10 with
// phase 2's R9.1): TfL names some destinations with a comma, "Victoria, Bus
// Station"; the row's destination cell reads it as the board's line does,
// "Victoria Bus Station". At 08:05:00 the bus due 08:12:30 leaves in 2.
func TestBusRowTidiesTheComma(t *testing.T) {
	now := clock(t, "08:05:00")
	bus := arrival(t, "LTZ1294", "08:12:30", 0)
	bus.Facts["destinationName"] = "Victoria, Bus Station"
	cd := busCard(t, newState(now, bus), bus.Key)
	if len(cd.Rows) != 1 {
		t.Fatalf("%d rows; want 1: %+v", len(cd.Rows), cd.Rows)
	}
	sameCells(t, "Victoria, Bus Station", cd.Rows[0].Cells, []kit.Cell{
		{Style: "badge", Text: "453", Color: "#DC241F"},
		{Style: "text", Text: "Victoria Bus Station"},
		{Style: "icon", Icon: "walk", Text: "2", Tone: "hi"},
		{Style: "time", Text: "7 min", Tone: "live"},
	})
	if want := "453 Victoria Bus Station  leave in 2  due 7"; len(cd.Lines) != 1 || cd.Lines[0] != want {
		t.Errorf("lines %q; want %q", cd.Lines, want)
	}
}
