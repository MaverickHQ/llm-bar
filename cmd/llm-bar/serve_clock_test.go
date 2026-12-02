package main

import (
	"strings"
	"testing"
	"time"
)

// TestServeClockIsTheWallClock (F7): with no --clock or --speed, serve's
// clock is the wall clock. Its readings carry no monotonic reading, which
// stops while the Mac sleeps, so every Sub and comparison the pipeline makes
// with them (expiry, leave-by, the brief's time) runs on wall time; and each
// reading is the time now.
func TestServeClockIsTheWallClock(t *testing.T) {
	clk := newServeClock(time.Time{}, 1)
	time.Sleep(10 * time.Millisecond)
	before := time.Now().Round(0)
	got := clk.Now()
	after := time.Now().Round(0)
	if strings.Contains(got.String(), " m=") {
		t.Errorf("serve's clock read %s, which carries a monotonic reading; want the wall clock's time alone", got)
	}
	if got.Before(before) || got.After(after) {
		t.Errorf("serve's clock read %s; want the wall time, between %s and %s",
			got.Format(time.StampMicro), before.Format(time.StampMicro), after.Format(time.StampMicro))
	}
}
