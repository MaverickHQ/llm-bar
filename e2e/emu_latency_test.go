package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

// An emuGate stands in front of fixturesrv for the latency test: it holds
// each arrivals request until the test hands it a body, answers with that,
// and says when.
type emuGate struct {
	bodies chan []byte
	sent   chan time.Time
}

func newEmuGate(t *testing.T, r *rig) (*emuGate, *httptest.Server) {
	g := &emuGate{bodies: make(chan []byte), sent: make(chan time.Time, 1)}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == arrivalsURL {
			select {
			case body := <-g.bodies:
				w.Header().Set("Content-Type", "application/json")
				at := time.Now()
				w.Write(body)
				g.sent <- at
			case <-req.Context().Done():
			}
			return
		}
		resp, err := http.Get(r.fx.URL + req.URL.RequestURI())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		w.WriteHeader(resp.StatusCode)
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return g, srv
}

// arrival is one arrivals body: a 453 vehicle to dest, expected at at, at
// the example's stop, Oxford Circus RC, with its naptanId and platformName
// as every entry of arrivals_1.json has them: with places, the tfl pack
// refuses a prediction at a stop that isn't a place's (phase 2's R10.2).
func arrival(t *testing.T, vehicle, dest string, at, now time.Time) []byte {
	b, err := json.Marshal([]map[string]any{{
		"vehicleId": vehicle, "naptanId": stop, "platformName": "RC", "lineName": "453", "destinationName": dest,
		"expectedArrival": at.UTC().Format(time.RFC3339), "timeToStation": int64(at.Sub(now) / time.Second),
	}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestInterruptLatency (S1-10, N1): emulator end to end, with no op in the
// path, the time from fixturesrv's arrivals reaching serve to the interrupt
// on the device's screen is at most 2 s at p95 over 30 interrupts.
//
// serve polls the arrivals every 100 ms through a gate the test opens once
// per interrupt. Each opening serves a leave-now arrival in the commute
// window (the example's first interrupt rule), and the device must show it.
// To tell each one on screen, the vehicle's destination changes each time,
// so its card is replaced in place; its expectedArrival stays put, so
// tfl.ghost never marks it unreliable (it would if the arrival slid later),
// and a new vehicle comes every 10.
//
// Worked by hand: a vehicle expected 5m40s after serve's clock is due in
// ⌊5m40s⌋ = 5 min, and with the walk of 4 m and the margin of 1 m its
// leave-in is ⌊40s⌋ = 0: leave now. That holds for the 40 s after it's
// first served, and each vehicle serves 10 interrupts, well inside that.
//
// Phase 2: the example app is off until a session runs, and nothing polls
// while it's off (R1.1, R1.3), so a one-hour session starts once the device
// shows the off screen, and its first poll is the empty feed. The leave-now
// card holds the whole screen (R7.9, R11.1), with the route's badge and
// the destination in its row; the destination is looked for on the canvas
// (emu_screen_test.go), which adds up to one screenshot's time to each.
func TestInterruptLatency(t *testing.T) {
	e := newEmu(t)
	e.inRange(t)
	e.waitUnpaired(t)
	r := newEmuRig(t)
	g, proxy := newEmuGate(t, r)
	r.writeEmuApp(t, func(app string) string {
		app = strings.ReplaceAll(app, r.fx.URL, proxy.URL)
		return replaceOnce(t, app, `every  = "30s"`, `every  = "100ms"`)
	})
	e.provision(t, r)
	clock, err := time.Parse(time.RFC3339, inCommute)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now()
	r.serve(t, "--clock", inCommute)
	serveNow := func() time.Time { return clock.Add(time.Since(started)) }

	// Connected, past the credits, then on, with an empty feed: the strip,
	// on until 09:16, an hour from 08:16:30.
	e.waitShown(t, 30*time.Second, "travel-bar is off")
	r.on(t, "--for", "1h")
	g.bodies <- []byte("[]")
	<-g.sent
	e.waitShown(t, 10*time.Second, "on until 09:16", "End")

	const n = 30
	var lat []time.Duration
	var vehicle string
	var due time.Time
	for i := range n {
		if i%10 == 0 {
			vehicle = fmt.Sprintf("EMU%02d", i/10)
			due = serveNow().Add(5*time.Minute + 40*time.Second)
		}
		dest := fmt.Sprintf("Stop %02d", i)
		g.bodies <- arrival(t, vehicle, dest, due, serveNow())
		sent := <-g.sent
		e.waitShown(t, 10*time.Second, dest)
		lat = append(lat, time.Since(sent))
		if i == 0 {
			// The firmware logs each tone it plays and the kit's answer (R4.7,
			// ADR 0020, task 17.4j): the first leave now's interrupt tone.
			e.waitLog(t, `exec: tone interrupt: ok$`, 0, 5*time.Second)
		}
		// It's the 453's leave now, out of the time: its headline, GO,
		// blinks once a second (R7.7), on for half of it.
		e.waitShown(t, 2*time.Second, "453", "GO")
	}
	slices.Sort(lat)
	p95 := lat[(n*95+99)/100-1]
	t.Logf("interrupt latency in the emulator over %d: p50 %v, p95 %v, max %v", n, lat[n/2-1], p95, lat[n-1])
	if p95 > 2*time.Second {
		t.Errorf("interrupt latency at p95 is %v; want at most 2 s (N1)", p95)
	}
}

// TestEmuTapLatency (S1-10, phase 2's N1): a tap lifts, and its verb reaches
// serve, at p95 ≤ 300 ms over 30 taps, in the emulator.
//
// Each tap is on one of the off screen's four lengths, in turn (lane
// controls' off card: 30 min, 1 h, 90 min, 2 h), at the middle of its label
// on the canvas. Its verb, act start:<length>, starts a session that long
// (R3.1), so serve has the verb once its status says a session is on, and
// the session's length says it was that tap's: its end is the length after
// its start. Status is asked over the control socket every 2 ms, as `llm-bar
// status` asks it, without a process each time.
//
// The time runs from just before `lcd349 touch tap` starts to the first
// status with the session: it holds the CLI's start, the press, the lift,
// the touch's way through the kit and the app core, the link, serve's
// handling, and up to 2 ms over, so it's at least the time from the lift.
// `llm-bar off` then ends the session, out of the time, and the next tap
// waits for the off screen and an idle display.
func TestEmuTapLatency(t *testing.T) {
	e, r := pairedOff(t)
	path, err := ctl.Path()
	if err != nil {
		t.Fatal(err)
	}
	session := func() *ctl.SessionStatus {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		reply, err := ctl.Call(ctx, path, ctl.Request{T: ctl.TypeStatus})
		if err != nil || !reply.OK || reply.Status == nil {
			t.Fatalf("status over the control socket: %+v, %v", reply, err)
		}
		return reply.Status.Session
	}
	lengths := []struct {
		label string
		d     time.Duration
	}{{"30 min", 30 * time.Minute}, {"1 h", time.Hour}, {"90 min", 90 * time.Minute}, {"2 h", 2 * time.Hour}}

	const n = 30
	var lat []time.Duration
	for i := range n {
		l := lengths[i%len(lengths)]
		x, y := e.waitShown(t, 10*time.Second, "travel-bar is off", l.label).once(t, l.label).centre()
		e.must(t, "wait", e.id, "--idle", "300", "--timeout", "5000")

		tapped := time.Now()
		e.must(t, "touch", e.id, "tap", strconv.Itoa(x), strconv.Itoa(y))
		for {
			ss := session()
			if ss != nil && ss.On {
				if ss.Started == nil || ss.Ends == nil || ss.Ends.Sub(*ss.Started) != l.d {
					t.Fatalf("after the tap on %s, status's session is %+v; want one of %v", l.label, ss, l.d)
				}
				break
			}
			if time.Since(tapped) > 5*time.Second {
				t.Fatalf("5 s after the tap on %s, status says no session runs", l.label)
			}
			time.Sleep(2 * time.Millisecond)
		}
		lat = append(lat, time.Since(tapped))

		if _, stderr, code := r.llmBarCLI(t, "off"); code != 0 {
			t.Fatalf("off: exit %d, stderr %q", code, stderr)
		}
	}
	slices.Sort(lat)
	p95 := lat[(n*95+99)/100-1]
	t.Logf("tap latency in the emulator over %d: p50 %v, p95 %v, max %v", n, lat[n/2-1], p95, lat[n-1])
	if p95 > 300*time.Millisecond {
		t.Errorf("tap latency at p95 is %v; want at most 300 ms (N1)", p95)
	}
}
