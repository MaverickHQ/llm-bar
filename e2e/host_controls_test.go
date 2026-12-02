package e2e

import (
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// Lane controls' host end-to-end tests (S1-13, phase 2's R3): serve runs the
// example app with a [session], and devsim, the pager, taps the session's
// controls: it sends the verb of an action the host labelled.

// offActions are the off card's actions, as design §Protocol (the controls)
// gives them: the example's session.choices, 30m, 1h, 90m and 2h, each an
// act labelled for the touch button that sends it (R3.1).
var offActions = []protocol.Action{
	{ID: "start:30m", Verb: "act", Label: "30 min"},
	{ID: "start:1h", Verb: "act", Label: "1 h"},
	{ID: "start:90m", Verb: "act", Label: "90 min"},
	{ID: "start:2h", Verb: "act", Label: "2 h"},
}

// hasCell is whether one of c's rows holds a cell of style.
func hasCell(c protocol.Card, style string) bool {
	for _, row := range c.Rows {
		for _, cell := range row.Cells {
			if cell.Style == style {
				return true
			}
		}
	}
	return false
}

// TestOffCardStartsSession is lane controls' tracer bullet (S1-13, R3.1):
// with the app off, the pager gets the off card, offering the four session
// lengths as labelled actions, with a clock cell. Its act start:1h, the verb
// line design §Protocol (the controls) gives, starts a one-hour session:
// the off card is cleared and the board fills, and status says the session
// ends an hour after it started.
func TestOffCardStartsSession(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", fixtureTime)
	d := r.pager(t)

	off := cardFor(t, d, "session:off")
	if !slices.Equal(off.Actions, offActions) {
		t.Errorf("the off card's actions are %+v; want %+v", off.Actions, offActions)
	}
	if !hasCell(off, "clock") {
		t.Errorf("the off card's rows are %+v; want a clock cell", off.Rows)
	}

	if err := d.Send(`{"t":"verb","verb":"act","card":"session:off","action":"start:1h"}`); err != nil {
		t.Fatal(err)
	}
	untilAll(t, d, waitFor, map[string]func(protocol.Message) bool{
		"clear of the off card":  isClear("session:off"),
		"board card for LTZ1294": isCard(ltz1294),
	})
	s := statusSession(t, r)
	if s == nil || s.On == nil || !*s.On || s.Started == nil || s.Ends == nil || !s.Ends.Equal(s.Started.Add(time.Hour)) {
		t.Errorf("after start:1h, status's session is %+v; want on, ending an hour after it started", s)
	}
}

// tap sends the verb a touch on the action id of card sends (R2.2), as
// design §Protocol (the controls) writes it.
func tap(t *testing.T, d interface{ Send(string) error }, verb, card, id string) {
	t.Helper()
	if err := d.Send(`{"t":"verb","verb":"` + verb + `","card":"` + card + `","action":"` + id + `"}`); err != nil {
		t.Fatal(err)
	}
}

// sessionEnds is when status says the running session ends; the test fails
// if none runs.
func sessionEnds(t *testing.T, r *rig) time.Time {
	t.Helper()
	s := statusSession(t, r)
	if s == nil || s.On == nil || !*s.On || s.Ends == nil {
		t.Fatalf("status's session is %+v; want one running", s)
	}
	return *s.Ends
}

// stripUntil is whether a card is the session strip saying the session is
// on until ends, in London, which is UTC in November.
func stripUntil(ends time.Time) func(protocol.Card) bool {
	return func(c protocol.Card) bool {
		return c.ID == "session:strip" && slices.Equal(c.Lines, []string{"On until " + ends.UTC().Format("15:04")})
	}
}

// TestExtendAddsStep (S1-13, R1.6, R3.2): in a one-hour session, the pager
// has the strip; its +15, act extend, adds the example's session.step, 15
// minutes, to the session's end, and the strip comes again with the new
// end.
func TestExtendAddsStep(t *testing.T) {
	r, d := offRig(t)
	r.on(t, "--for", "1h")
	ends := sessionEnds(t, r)
	cardWhere(t, d, "session:strip", stripUntil(ends))
	tap(t, d, "act", "session:strip", "extend")
	want := ends.Add(15 * time.Minute)
	cardWhere(t, d, "session:strip", stripUntil(want))
	if got := sessionEnds(t, r); !got.Equal(want) {
		t.Errorf("after +15, the session ends at %v; want %v", got, want)
	}
}

// stripSays is whether a card is the session strip whose second action, the
// mute button, reads label.
func stripSays(label string) func(protocol.Card) bool {
	return func(c protocol.Card) bool {
		return c.ID == "session:strip" && len(c.Actions) == 3 && c.Actions[1].ID == "mute" && c.Actions[1].Label == label
	}
}

// TestMuteSilencesTones (S1-13, R3.2): with Mute on, a leave-now interrupt
// in the commute window sounds no tone, and the strip's mute button reads
// Sound. Mute ends with the session: the next one's strip reads Mute.
//
// The arrivals are moved to Monday, as in TestLeaveNowInterruptInWindow,
// whose worked example has LTZ1294 a leave-now interrupt, with the
// interrupt tone, from 08:16:30 for 35 s. Serve starts at 08:16:29, and the
// first arrivals reply is held for 2 s, so the session is on and muted
// before the card is made, inside those 35 s.
func TestMuteSilencesTones(t *testing.T) {
	r := newRigShifted(t, toMonday)
	r.fx.Script(arrivalsURL, fixturesrv.Reply{File: "tfl/arrivals_1.json", Delay: 2 * time.Second}, fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	r.serve(t, "--clock", "2026-11-02T08:16:29Z")
	d := r.pager(t)
	cardFor(t, d, "session:off")
	r.on(t, "--for", "1h")
	cardWhere(t, d, "session:strip", stripSays("Mute"))
	tap(t, d, "act", "session:strip", "mute")
	cardWhere(t, d, "session:strip", stripSays("Sound"))

	if c := cardFor(t, d, ltz1294); c.Class != "interrupt" || c.Tone != "" {
		t.Errorf("muted, leave-now card %s is class %q with tone %q; want an interrupt with no tone", c.ID, c.Class, c.Tone)
	}

	if _, stderr, code := r.llmBarCLI(t, "off"); code != 0 {
		t.Fatalf("off: exit %d, stderr %q", code, stderr)
	}
	cardFor(t, d, "session:off")
	r.on(t, "--for", "1h")
	cardWhere(t, d, "session:strip", stripSays("Mute"))
}

// confirmActions are the confirm card's Yes and No, as the approved
// mockup's confirm screen has them (testdata/screens/confirm.ndjson): No,
// act cancel, and Yes, act confirm:end, which reads "Yes, end" (R3.2, D18).
var confirmActions = []protocol.Action{
	{ID: "cancel", Verb: "act", Label: "No"},
	{ID: "confirm:end", Verb: "act", Label: "Yes, end"},
}

// sessionTrack is whether c holds a track from the session's start to its
// end: its ends at 0 and 1, and a ring at now.
func sessionTrack(c protocol.Card) bool {
	for _, row := range c.Rows {
		for _, cell := range row.Cells {
			if cell.Track == nil {
				continue
			}
			var start, end, ring bool
			for _, m := range cell.Track.Marks {
				start = start || m.Kind == "end" && m.At == 0
				end = end || m.Kind == "end" && m.At == 1
				ring = ring || m.Kind == "ring"
			}
			return start && end && ring
		}
	}
	return false
}

// confirmAfter sends the act end on card, and gives the confirm card that
// comes over the strip. The strip isn't cleared: the bar counts a session as
// running while it holds the strip (ADR 0021's decision 7).
func confirmAfter(t *testing.T, d *devsim.Device, card string) protocol.Card {
	t.Helper()
	tap(t, d, "act", card, "end")
	deadline := time.Now().Add(waitFor)
	for time.Now().Before(deadline) {
		switch m := lineMsg(t, d, time.Until(deadline)).(type) {
		case protocol.Clear:
			if m.ID == "session:strip" {
				t.Errorf("End on %s cleared the strip; want it kept under the question", card)
			}
		case protocol.CardMsg:
			if m.Card.ID == "session:confirm" {
				return m.Card
			}
		}
	}
	t.Fatalf("within %v of End on %s, no confirm card came", waitFor, card)
	return protocol.Card{}
}

// sessionOn is whether status says a session is running.
func sessionOn(t *testing.T, r *rig) bool {
	t.Helper()
	s := statusSession(t, r)
	return s != nil && s.On != nil && *s.On
}

// TestEndAsksThenEnds (S1-13, R3.2, D18): in a session, the strip's End, act
// end, gives a confirm card over the strip, which stays (ADR 0021's decision
// 7): an interrupt with no tone, with Yes and No and the session's track. No
// clears the question, and the session runs on, the strip still held. End
// again, then Yes, ends the session: the off card is back.
func TestEndAsksThenEnds(t *testing.T) {
	r, d := offRig(t)
	r.on(t, "--for", "1h")
	cardFor(t, d, "session:strip")

	confirm := confirmAfter(t, d, "session:strip")
	if confirm.Class != "interrupt" || confirm.Tone != "" || !slices.Equal(confirm.Actions, confirmActions) || !sessionTrack(confirm) {
		t.Errorf("the confirm card is class %q, tone %q, actions %+v, rows %+v; want an interrupt with no tone, actions %+v, and the session's track",
			confirm.Class, confirm.Tone, confirm.Actions, confirm.Rows, confirmActions)
	}
	tap(t, d, "act", "session:confirm", "cancel")
	untilAll(t, d, waitFor, map[string]func(protocol.Message) bool{
		"clear of the confirm card": isClear("session:confirm"),
	})
	if !sessionOn(t, r) {
		t.Errorf("after No, the session isn't running; want it to run on")
	}

	confirmAfter(t, d, "session:strip")
	tap(t, d, "act", "session:confirm", "confirm:end")
	untilAll(t, d, 5*time.Second, map[string]func(protocol.Message) bool{
		"clear of the confirm card": isClear("session:confirm"),
		"off card":                  isCard("session:off"),
	})
	if sessionOn(t, r) {
		t.Errorf("after Yes, a session is running; want none")
	}
}

// setupFor reads the pager's lines until serve's setup comes, and gives it.
func setupFor(t *testing.T, d *devsim.Device) protocol.Setup {
	t.Helper()
	deadline := time.Now().Add(waitFor)
	for time.Now().Before(deadline) {
		if s, ok := lineMsg(t, d, time.Until(deadline)).(protocol.Setup); ok {
			return s
		}
	}
	t.Fatalf("no setup came within %v", waitFor)
	return protocol.Setup{}
}

// lineMsg is the pager's next line, decoded, or nil if none comes within
// within.
func lineMsg(t *testing.T, d *devsim.Device, within time.Duration) protocol.Message {
	t.Helper()
	line, err := d.Recv(within)
	if err != nil {
		return nil
	}
	m, err := protocol.Decode([]byte(line))
	if err != nil {
		t.Fatalf("serve sent a line the protocol rejects: %v\n%s", err, line)
	}
	return m
}

// TestPwrHoldEndsAfterAsking (S1-13, R3.2, R3.4): travel-bar's button map
// sends act:end for a PWR hold, in place of phase 1's snooze. The bar sends
// it on the card it has selected, such as a board row, and serve asks first:
// the confirm card comes over the strip, and the session runs on.
func TestPwrHoldEndsAfterAsking(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", fixtureTime)
	d := r.pager(t)
	if s := setupFor(t, d); s.Buttons["PWR.hold"] != "act:end" {
		t.Errorf("the setup's PWR.hold is %q; want act:end", s.Buttons["PWR.hold"])
	}
	cardFor(t, d, "session:off")
	r.on(t, "--for", "1h")
	cardFor(t, d, ltz1294)
	confirmAfter(t, d, ltz1294)
	if !sessionOn(t, r) {
		t.Errorf("after a PWR hold, the session has ended; want it to ask first")
	}
}

// TestBootHoldStartsDefaultSession (S1-13, R3.1, ADR 0012): the off card
// holds the bar's screen, so a BOOT hold, which travel-bar's map sends as
// ack, comes as an ack on session:off. It starts a session of the
// example's session.default, 90 minutes: the off card is cleared, the board
// fills, and status says the session ends 90 minutes after it started.
func TestBootHoldStartsDefaultSession(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", fixtureTime)
	d := r.pager(t)
	if s := setupFor(t, d); s.Buttons["BOOT.hold"] != "ack" {
		t.Errorf("the setup's BOOT.hold is %q; want ack", s.Buttons["BOOT.hold"])
	}
	cardFor(t, d, "session:off")
	if err := d.Send(`{"t":"verb","verb":"ack","card":"session:off"}`); err != nil {
		t.Fatal(err)
	}
	untilAll(t, d, waitFor, map[string]func(protocol.Message) bool{
		"clear of the off card":  isClear("session:off"),
		"board card for LTZ1294": isCard(ltz1294),
	})
	s := statusSession(t, r)
	if s == nil || s.On == nil || !*s.On || s.Started == nil || s.Ends == nil || !s.Ends.Equal(s.Started.Add(90*time.Minute)) {
		t.Errorf("after a BOOT hold, status's session is %+v; want on, ending 90 minutes after it started", s)
	}
}

// TestOffCardHoldsScreenInQuietHours (S1-13, R7.8, R7.9, ADR 0011): the off
// card is an interrupt with no tone, so it holds the bar's screen, at every
// hour. testProfile's quiet hours are 22:30–06:45, in London, which is UTC
// in November. Quiet hours lower a routed interrupt to show (phase 1's
// R4.3), and the off card stays an interrupt with no tone inside them, at
// the fixture's time, 23:14 on Saturday, as outside them, at 07:00 on
// Monday.
func TestOffCardHoldsScreenInQuietHours(t *testing.T) {
	for _, at := range []string{fixtureTime, mondayEarly} {
		r := newRig(t)
		r.serve(t, "--profile", r.profile(t), "--clock", at)
		off := cardFor(t, r.pager(t), "session:off")
		if off.Class != "interrupt" || off.Tone != "" {
			t.Errorf("at %s, the off card is class %q with tone %q; want an interrupt with no tone", at, off.Class, off.Tone)
		}
		r.stop()
	}
}
