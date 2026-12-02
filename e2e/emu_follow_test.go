package e2e

import (
	"testing"
	"time"
)

// TestEmuGoingShowsFollow (S1-10, R3.5, R9.4): with LTZ1294's board row
// selected (the only row, so the first), a BOOT short press through lcd349
// sends act going, as the example maps BOOT.short, and the follow card
// shows.
//
// The follow card is TestGoingStartsFollow's, worked by hand there: due in
// 8 min, and leave-in is 3, not below 0, with the bus not yet come, so its
// phase is "walk". With the arrivals moved by emuShift that holds for the
// first 30 s of serve's clock. fixturesrv has no vehicle arrivals, so it
// has no stops away, and phase 2 draws it as phase 1's line in a text row
// (R11.3): its phase is on no other screen.
func TestEmuGoingShowsFollow(t *testing.T) {
	e, _ := pairedWithBoard(t)

	e.press(t, "boot", 100)
	e.waitShown(t, 10*time.Second, "453 Marylebone", "walk", "due 8")
}
