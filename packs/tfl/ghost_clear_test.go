package tfl_test

import (
	"context"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// TestGhostClearedMarkLetsLeaveNow (S1-3, F30; phase 4's review C31): a
// mark clears once the bus's last three polls are steady, and the store must
// learn it, or the last mark stays live until it expires and leave now waits
// for it. So the poll that clears the mark derives it again, unreliable
// false, and leave_by then raises leave now.
//
// Worked by hand. The hand-made series marks LTZ1294 at its third poll
// (TestGhostSlidingPrediction), with its expectedArrival 23:23:05. Two more
// polls hold it there: 30 s after the third (still marked: its last three
// hold a slide) and 3 min after it, at 23:18:02.27, when the last three are
// steady. Then it's due in 5 m 2.73 s, less the walk (4 m) and the margin
// (1 m): leave-in 0, so leave now, and reliable.
func TestGhostClearedMarkLetsLeaveNow(t *testing.T) {
	g := processor(t, "tfl.ghost", kit.Params{"use": "tfl.ghost", "from": "arrivals"})
	leaveBy := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "1m"})
	p := polls(t, "arrivals_ghost_1.json", "arrivals_ghost_2.json", "arrivals_ghost_3.json")
	times := append(append([]time.Time(nil), pollTimes...), pollTimes[2].Add(30*time.Second), pollTimes[2].Add(3*time.Minute))
	p = append(p, at(p[2], times[3]), at(p[2], times[4]))

	// The pipeline stores each arrival, and each signal ghost derives from it.
	st := newState(time.Time{})
	for i, sigs := range p {
		st.now = times[i]
		for _, s := range sigs {
			st.put(s)
			derived, _, err := g.Process(context.Background(), s, st)
			if err != nil {
				t.Fatalf("poll %d, %s: %v", i+1, s.Key, err)
			}
			st.put(derived...)
		}
		mark, _ := st.Get("tfl:ghost:" + stop + ":LTZ1294")
		if want := i >= 2 && i < 4; (mark.Facts["unreliable"] == true) != want {
			t.Errorf("after poll %d, the store's mark on LTZ1294 is %v; want unreliable %v", i+1, mark.Facts, want)
		}
	}

	bus, ok := byKey(p[4], "tfl:arr:"+stop+":LTZ1294")
	if !ok || bus.Facts["expectedArrival"] != "2026-10-31T23:23:05Z" {
		t.Fatalf("the fifth poll has LTZ1294 %v; want it at 23:23:05", bus.Facts)
	}
	_, cands, err := leaveBy.Process(context.Background(), bus, st)
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 {
		t.Fatalf("leave_by proposed %+v; want LTZ1294's candidate", cands)
	}
	if f := cands[0].Facts; f["leave_in"] != int64(0) || f["unreliable"] != false || f["leave_now"] != true {
		t.Errorf("at the fifth poll, leave_in %v, unreliable %v, leave_now %v; want 0, false, true: the mark has cleared", f["leave_in"], f["unreliable"], f["leave_now"])
	}
}
