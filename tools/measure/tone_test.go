package measure

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// toneClock is a Monday in the commute window and outside quiet hours:
// 08:16:30 in London, which is on GMT in November (e2e's leave-now time).
const toneClock = "2026-11-02T08:16:30Z"

const (
	toneCards = 20               // task 16.3: over 20 cards with a tone
	pollEvery = 30 * time.Second // the shipped app's arrivals source
	toneLimit = 500              // ms, R9.5
)

// ltz1294 is LTZ1294's prediction in tfl/arrivals_1.json, a 453 towards
// Marylebone: the template for the check's own arrivals.
func ltz1294(t testing.TB) map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(RepoDir(), "testdata", "tfl", "arrivals_1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all []map[string]any
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	for _, e := range all {
		if e["vehicleId"] == "LTZ1294" {
			return e
		}
	}
	t.Fatal("tfl/arrivals_1.json has no LTZ1294")
	return nil
}

// leaveNow is an arrivals reply holding one prediction, LTZ1294's with
// another vehicle, polled at at and expected 5 m 30 s later. Worked by hand,
// with the profile's walk of 4 m and the app's margin of 1 m: due in ⌊5m30s⌋
// = 5, leave in ⌊30 s⌋ = 0, so "leave now", which in the commute window is
// an interrupt with a tone, for as long as the poll comes within 30 s of at.
// A new vehicle at each poll makes a new card each time, and one ghost never
// marks (it marks a vehicle that slides later or leaves and comes back).
func leaveNow(t testing.TB, tmpl map[string]any, vehicle string, at time.Time) []byte {
	t.Helper()
	e := map[string]any{}
	for k, v := range tmpl {
		e[k] = v
	}
	expected := at.Add(5*time.Minute + 30*time.Second)
	e["id"] = vehicle
	e["vehicleId"] = vehicle
	e["timestamp"] = at.Format(time.RFC3339)
	e["timeToStation"] = 330
	e["expectedArrival"] = expected.Format(time.RFC3339)
	e["timeToLive"] = expected.Add(30 * time.Second).Format(time.RFC3339)
	b, err := json.Marshal([]map[string]any{e})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// toneLead is how far before serve's clock, as the rig reckons it, the first
// leave-now card's poll time is set: the rig reckons a little ahead (serve's
// start-up), and the poll comes a little after `llm-bar on`, so the poll
// lands inside its card's 30 s.
const toneLead = 3 * time.Second

// ToneServe pairs the board and serves it a new leave-now card at each
// arrivals poll, n of them. The rig's app is the shipped one with two
// changes, both the host's (R4.4), as the check is the device's:
//   - the tone cap raised from 4 to 60 an hour. Since phase 2 the cap is the
//     profile's display.tones_per_hour, which the app's [profile.display]
//     sets to 4;
//   - the arrivals' cards expiring 20 s after their poll, not 60 s. Since
//     phase 2 a board row's card is keyed by its place, tfl:row:1 (ADR
//     0012), not by its vehicle, and a card sent again while its live one is
//     an interrupt plays no tone. So each poll's card must find row 1's last
//     one gone, expired before this poll, to be a new interrupt with its tone.
//
// Since phase 2, too, serve polls nothing while the bar is off (phase 2's
// R1.1), so the polls start with a session (R1.3), `llm-bar on`, once the board has
// its setup: by then it has said hello (a card made before the hello comes
// after it without its tone, task 15.13). Each card's poll time is set from
// serve's clock as the session starts, 30 s apart.
func ToneServe(t *testing.T, name string, n int) *Serial {
	t.Helper()
	clock0, err := time.Parse(time.RFC3339, toneClock)
	if err != nil {
		t.Fatal(err)
	}
	s, r := PairAndServe(t, name, toneClock, func(r *Rig) {
		r.EditApp(`tones_per_hour = 4`, `tones_per_hour = 60`)
		r.EditApp(`arrivals = "60s"`, `arrivals = "20s"`)
	})
	tmpl := ltz1294(t)
	r.Fixture("tfl/none.json", []byte("[]"))
	first := r.ClockNow(clock0).Add(-toneLead)
	var replies []fixturesrv.Reply
	for i := 0; i < n; i++ {
		rel := fmt.Sprintf("tfl/leave_now_%02d.json", i)
		r.Fixture(rel, leaveNow(t, tmpl, fmt.Sprintf("LBT%04d", i), first.Add(time.Duration(i)*pollEvery)))
		replies = append(replies, fixturesrv.Reply{File: rel})
	}
	r.Fx.Script("/StopPoint/490000173RC/Arrivals", append(replies, fixturesrv.Reply{File: "tfl/none.json"})...)
	r.Session("on", "--for", "1h")
	return s
}

var (
	recvToneCard = regexp.MustCompile(`@L (\d+) recv card \S+$`)
	toneLine     = regexp.MustCompile(`@L (\d+) tone (\S+)$`)
)

// tonePairs pairs each tone with the card that asked for it: the last card
// line before it that names a tone, which the test hooks log as "recv card
// <tone>" (just "recv card" for a card that asks for none). Since
// phase 4 a poll brings two or three cards about 10 ms apart, and a tone's
// line can come after a later card's: pairing with the last card of any kind
// measured 8.1's tone 20 at -1 ms (2026-12-01). The zero value is ready to
// use.
type tonePairs struct {
	recv  int64 // the last such card's time on the device's clock
	asked bool  // whether a card has asked for a tone since the last tone
}

// line takes one serial line. A tone gives its latency in ms and ok; any
// other line, not ok. A tone with no card asking for one since the last tone
// is an error.
func (p *tonePairs) line(text string) (ms int64, ok bool, err error) {
	if m := recvToneCard.FindStringSubmatch(text); m != nil {
		p.recv, _ = strconv.ParseInt(m[1], 10, 64)
		p.asked = true
		return 0, false, nil
	}
	m := toneLine.FindStringSubmatch(text)
	if m == nil {
		return 0, false, nil
	}
	if !p.asked {
		return 0, false, fmt.Errorf("%q: a tone with no card asking for one received before it", text)
	}
	at, _ := strconv.ParseInt(m[1], 10, 64)
	p.asked = false
	return at - p.recv, true, nil
}

// ToneLatencies reads n tones from s, each paired with the card that asked
// for it (tonePairs), and returns each one's latency in ms on the device's
// clock: from the link's receiving the card line (its callback, the moment
// the line is the device's) to the kit's taking the tone (lcd349_tone_seq
// returned; the kit's audio task then opens the codec and switches the
// amplifier on, which isn't measured). A tone with no card asking for one
// received since the last is a failure.
func ToneLatencies(t testing.TB, s *Serial, n int, within time.Duration) []int64 {
	t.Helper()
	var lat []int64
	var p tonePairs
	deadline := time.Now().Add(within)
	for len(lat) < n {
		l, ok := s.WaitFor(recvToneCard.String()+"|"+toneLine.String(), time.Until(deadline))
		if !ok {
			t.Fatalf("%d tones of %d within %v (the serial log is %s)", len(lat), n, within, s.LogPath())
		}
		ms, tone, err := p.line(l.Text)
		if err != nil {
			t.Fatalf("tone %d: %v (the serial log is %s)", len(lat)+1, err, s.LogPath())
		}
		if tone {
			lat = append(lat, ms)
		}
	}
	return lat
}

// TestTonePairsTakeTheCardThatAskedForIt needs no board. Its lines are 8.1's
// tone 20 (2026-12-01, 02:50), with the card's tone the hooks now add: a card
// 6 s before the poll, then the poll's burst, whose second card's line came
// before the tone's though it was stamped 1 ms after. Pairing with the last
// card of any kind gave -1 ms; the card that asked for the tone gives 11.
func TestTonePairsTakeTheCardThatAskedForIt(t *testing.T) {
	var p tonePairs
	var lat []int64
	for _, line := range []string{
		"I (571359) testhooks: @L 570619 recv card",
		"I (573999) testhooks: @L 573259 recv pong",
		"I (577299) testhooks: @L 576559 recv card interrupt",
		"I (577308) exec: tone interrupt: ok",
		"I (577311) testhooks: @L 576571 recv card",
		"I (577310) testhooks: @L 576570 tone interrupt",
	} {
		ms, ok, err := p.line(line)
		if err != nil {
			t.Fatalf("%q: %v", line, err)
		}
		if ok {
			lat = append(lat, ms)
		}
	}
	if len(lat) != 1 || lat[0] != 11 {
		t.Errorf("latencies %v; want [11]", lat)
	}
	// A tone with no card asking for one since the last tone is an error.
	if _, _, err := p.line("I (607310) testhooks: @L 606570 tone interrupt"); err == nil {
		t.Error("a second tone with no card asking for one before it: no error")
	}
	p = tonePairs{}
	p.line("I (577311) testhooks: @L 576571 recv card")
	if _, _, err := p.line("I (577310) testhooks: @L 576570 tone interrupt"); err == nil {
		t.Error("a tone after only a card that asked for none: no error")
	}
}

// TestBoardToneWithin500ms is R9.5 on the board (task 16.3): over 20 cards
// with a tone, from the fixed serve over SSH, each tone starts within 500 ms
// of the device receiving its card.
func TestBoardToneWithin500ms(t *testing.T) {
	Require(t)
	// Six cards to spare. Phase 1's check needed them while the board joined Wi-Fi, as a card made
	// before its hello comes without a tone; the session now starts after the board's setup, so
	// they're only a margin.
	s := ToneServe(t, "tone_within_500ms", toneCards+6)
	lat := ToneLatencies(t, s, toneCards, time.Duration(toneCards+8)*pollEvery)
	worst := int64(0)
	for i, ms := range lat {
		worst = max(worst, ms)
		if ms < 0 || ms > toneLimit {
			t.Errorf("tone %d started %d ms after its card; want 0-%d", i+1, ms, toneLimit)
		}
	}
	t.Logf("%d tones, ms after the card: %v; the worst %d ms (the serial log is %s)", len(lat), lat, worst, s.LogPath())
}
