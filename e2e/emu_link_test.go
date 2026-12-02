package e2e

import (
	"strings"
	"testing"
	"time"
)

// idleFor is how long TestEmuIdleLinkStaysUp leaves the link with nothing to
// carry: past the device's 150 s silence check (device/main/net/ssh_link.c).
const idleFor = 200 * time.Second

// TestEmuWifiLossClosesLink (S1-10, F29): when the device's network goes out
// of range, it closes its link at once, rather than keep a session whose
// packets have nowhere to go; once the network is back, it dials again and
// says hello again. In the emulator the firmware's sockets are the Mac's, so
// a link the device didn't close would survive, and there'd be one hello.
func TestEmuWifiLossClosesLink(t *testing.T) {
	e := newEmu(t)
	e.inRange(t)
	e.waitUnpaired(t) // on phase 2's canvas, as TestEmuIdleLinkStaysUp waits
	r := newEmuRig(t)
	e.provision(t, r)
	r.serve(t, "--clock", fixtureTime)
	e.waitLog(t, `exec: hello \{"t":"hello"`, 0, 60*time.Second)

	e.must(t, "state", e.id, "set", `wifi.networks=[]`)
	e.waitLog(t, `no network: closing the link`, 0, 30*time.Second)
	e.inRange(t)
	deadline := time.Now().Add(60 * time.Second)
	for {
		out := e.must(t, "logs", e.id, "-n", "0", "--grep", `exec: hello \{`)
		if strings.Count(out, "exec: hello {") >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("no second hello within 60 s of the network coming back:\n%s", out)
		}
		time.Sleep(time.Second)
	}
}

// TestEmuIdleLinkStaysUp (S1-10, R9.2, task 15.12): paired with a serve that
// has nothing to send after the device's hello (no arrivals at the stop, no
// disruptions, and weather words no card), the link stays up for 200 s, and
// the serial log shows exactly one hello. The device pings every 60 s and
// drops a link that's been silent for 150 s, so a serve that never answered
// would be dialled again, and the device would say hello twice.
func TestEmuIdleLinkStaysUp(t *testing.T) {
	e := newEmu(t)
	e.inRange(t)
	e.waitUnpaired(t)
	r := newEmuRig(t)
	r.fixture(t, "tfl/arrivals_1.json", []byte("[]\n"))
	e.provision(t, r)
	r.serve(t, "--clock", fixtureTime)
	e.waitLog(t, `exec: hello \{"t":"hello"`, 0, 60*time.Second)

	time.Sleep(idleFor)
	out := e.must(t, "logs", e.id, "-n", "0", "--grep", `exec: hello \{`)
	hellos := strings.Count(out, "exec: hello {")
	if hellos != 1 {
		dials := e.must(t, "logs", e.id, "-n", "0", "--grep", `ssh_link|dialling|silent|closed`)
		t.Errorf("the serial log shows %d hellos over %v idle; want exactly 1:\n%s\nthe link's lines:\n%s", hellos, idleFor, out, dials)
	}
}
