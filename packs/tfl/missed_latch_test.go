package tfl_test

import (
	"testing"

	"github.com/MaverickHQ/llm-bar/kit"
)

// TestMissedBusStaysDoneWithPlaces (S1-3; ADR 0020's decision 4; phase 4's
// review C3): leave now is once per bus. With places, a bus that's missed
// isn't a row, but it's still done: when TfL revises its prediction later
// and the row comes back, leave now isn't on again, so no second tone.
//
// Worked by hand with threePlaces (home 453 and 88, walk 4) and margin 1,
// polls 30 s apart, one 453 at home, V453:
//   - 08:05:00, due 08:10:30, in 5m30s: leave in ⌊5m30s − 5m⌋ = 0, leave now;
//   - 08:05:30, due 08:09:00, in 3m30s, sooner than the walk alone (4m):
//     missed, so not a row;
//   - 08:06:00, TfL revises it to 08:10:50, in 4m50s: a row again, leave in
//     ⌊4m50s − 5m⌋ = −1, and leave now stays off.
func TestMissedBusStaysDoneWithPlaces(t *testing.T) {
	lb := placesLeaveBy(t, nil)
	v453 := "tfl:arr:" + stopHome + ":V453"
	st := newState(clock(t, "08:05:00"))
	rowOf := func(cands []kit.Candidate) (kit.Candidate, bool) {
		for _, c := range cands {
			if c.Facts["arrival"] == v453 {
				return c, true
			}
		}
		return kit.Candidate{}, false
	}

	at := clock(t, "08:05:00")
	cands, _ := pollRows(t, lb, st, at, arrivalAt(t, stopHome, "453", "V453", "08:10:30"))
	if c, ok := rowOf(cands); !ok || c.Facts["leave_now"] != true || c.Facts["leave_in"] != int64(0) {
		t.Fatalf("at 08:05:00, V453's row %+v (found %v); want leave in 0, leave now", c.Facts, ok)
	}

	at = clock(t, "08:05:30")
	cands, _ = pollRows(t, lb, st, at, arrivalAt(t, stopHome, "453", "V453", "08:09:00"))
	if c, ok := rowOf(cands); ok {
		t.Fatalf("at 08:05:30, V453 is missed, yet has a row: %+v", c.Facts)
	}

	at = clock(t, "08:06:00")
	cands, _ = pollRows(t, lb, st, at, arrivalAt(t, stopHome, "453", "V453", "08:10:50"))
	c, ok := rowOf(cands)
	if !ok || c.Facts["leave_in"] != int64(-1) {
		t.Fatalf("at 08:06:00, V453's row %+v (found %v); want it back, leave in -1", c.Facts, ok)
	}
	if c.Facts["leave_now"] == true {
		t.Errorf("at 08:06:00, V453's revised row has leave now on again, after it was missed at 08:05:30; want it done: one leave now per bus")
	}
}
