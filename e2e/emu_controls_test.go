package e2e

import (
	"testing"
	"time"
)

// Lane goldens' controls in the emulator (S1-10, phase 2's R2, R3): the
// firmware, built for the kit's emulator and paired with serve, is tapped
// through with `lcd349 touch tap`, as the owner taps the bar, and what it
// shows is read from its canvas as dots (emu_screen_test.go).

// TestEmuTapStartsSession is lane goldens' tracer bullet (S1-10, R2.2,
// R3.1). A fresh instance, paired with a serve on the example app with no
// session, shows the off screen: its title, the clock, large, and that
// travel-bar is off, over the four lengths of the app's session.choices
// (lane controls' off card, design §Protocol (the controls)).
//
// The clock is serve's: it starts at fixtureTime, 23:14 on Saturday, and
// the device's RTC is set from serve's time line at its hello. That's UTC,
// which is London's after 25 October, and the device dials within serve's
// first minute, so the clock reads 23:14.
//
// A tap at the middle of "1 h" sends act start:1h on the lift (R2.2), which
// starts a one-hour session (R3.1): the board shows the example place's
// rows, the 453 to Marylebone and the 88 to Parliament Hill Fields (the
// arrivals' lineName and destinationName; the 88's is cut with an ellipsis
// to fit, so only its first word is looked for), and the session strip, on
// until 00:14,
// with +15, Mute and End; and status says the session ends an hour after it
// started.
func TestEmuTapStartsSession(t *testing.T) {
	e, r := pairedOff(t)
	e.waitShown(t, 10*time.Second, "start travel-bar for", "23:14", "travel-bar is off", "30 min", "1 h", "90 min", "2 h")

	e.tapText(t, "1 h")
	e.waitShown(t, 30*time.Second, "453", "Marylebone", "88", "Parliament", "on until 00:14", "+15", "Mute", "End")
	s := statusSession(t, r)
	if s == nil || s.On == nil || !*s.On || s.Started == nil || s.Ends == nil || !s.Ends.Equal(s.Started.Add(time.Hour)) {
		t.Errorf("after the tap on 1 h, status's session is %+v; want on, ending an hour after it started", s)
	}
}

// sessionOff is whether status says no session runs.
func sessionOff(t *testing.T, r *rig) bool {
	t.Helper()
	s := statusSession(t, r)
	return s != nil && s.On != nil && !*s.On
}

// TestEmuEndConfirm (S1-10, R3.2, D18): in a session started by a tap, a tap
// on the strip's End gives the confirm screen, which holds the screen as
// lane controls' confirm card does: "End travel-bar now?" over the
// session's track, with No and Yes, end. A tap on Yes, end ends the
// session, and the off screen is back.
func TestEmuEndConfirm(t *testing.T) {
	e, r := pairedOff(t)
	e.tapText(t, "1 h")
	e.waitShown(t, 30*time.Second, "on until 00:14", "End")

	e.tapText(t, "End")
	e.waitShown(t, 10*time.Second, "End travel-bar now?", "No", "Yes, end")
	e.tapText(t, "Yes, end")
	e.waitShown(t, 10*time.Second, "travel-bar is off", "30 min", "1 h", "90 min", "2 h")
	if !sessionOff(t, r) {
		t.Errorf("after Yes, end, status's session is %+v; want off", statusSession(t, r))
	}
}

// TestEmuSessionTimesOut (S1-10, R1.4): serve's clock runs 60 times the real
// rate (serve --speed 60), so a tap on 30 min starts a session that ends 30
// s later. The strip shows while it runs; then the session ends by itself,
// with no tap and no command, and the off screen is back.
func TestEmuSessionTimesOut(t *testing.T) {
	e, r := pairedOffServing(t, func(*rig) []string { return []string{"--speed", "60"} })
	e.tapText(t, "30 min")
	e.waitShown(t, 10*time.Second, "on until", "+15", "Mute", "End")

	e.waitShown(t, 90*time.Second, "travel-bar is off", "30 min", "1 h", "90 min", "2 h")
	if !sessionOff(t, r) {
		t.Errorf("after the session's 30 minutes, status's session is %+v; want off", statusSession(t, r))
	}
}

// TestEmuRowTapShowsActions (S1-10, R7.3, R2.2): on the board, a tap on the
// first row (LTZ1294's, at its destination) selects it and puts its
// labelled action, I'm going, in the strip beside ×, where the session's
// +15, Mute and End were. A tap on I'm going sends act going for the row's
// card, which serve answers with the follow card: TestGoingStartsFollow's,
// with no stops away in the rig (fixturesrv has no vehicle arrivals), so its
// text row, "453 Marylebone  walk  due 8": its phase, walk, is on no other
// screen.
func TestEmuRowTapShowsActions(t *testing.T) {
	e, _ := pairedWithBoard(t)

	e.tapText(t, "Marylebone")
	e.waitShown(t, 5*time.Second, "I'm going", "×")
	e.tapText(t, "I'm going")
	e.waitShown(t, 10*time.Second, "walk")
}
