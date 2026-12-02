package surface_test

import (
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
	controls "github.com/MaverickHQ/llm-bar/packs/session"
)

// TestPhase1FirmwareGetsNoAppScreenCards (S1-8; the pre-board review's P3):
// a card on the app's own screen, such as the tube's, is sent to a device
// with cells only. Phase 1's firmware, whose setup left that screen out,
// would show it on its board, so it gets no such card, after its hello or as
// the card comes; the board's card after it comes through.
func TestPhase1FirmwareGetsNoAppScreenCards(t *testing.T) {
	r := start(t, "bar-01")
	if err := r.srv.Setup(decoded(t, "to-device/valid/setup-display.ndjson").(protocol.Setup)); err != nil {
		t.Fatal(err)
	}
	tube := kit.Card{
		ID:      "tube:victoria",
		Type:    kit.CardBoard,
		Class:   kit.Show,
		Lines:   []string{"Victoria: good service"},
		Screen:  "tube",
		Expires: time.Unix(1793470370, 0),
	}
	if err := r.srv.Send(tube); err != nil {
		t.Fatal(err)
	}
	old := r.dial(t)
	old.Limits = &devsim.Phase1
	if err := old.Send(fixture(t, "to-host/valid/hello.ndjson")); err != nil {
		t.Fatal(err)
	}
	for _, what := range []string{"setup", "time"} {
		if _, err := old.Recv(recvTimeout); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	if err := r.srv.Send(tube); err != nil { // as it comes, too
		t.Fatal(err)
	}
	if err := r.srv.Send(boardCard); err != nil {
		t.Fatal(err)
	}
	line, err := old.Recv(recvTimeout)
	if err != nil {
		t.Fatal(err)
	}
	if want := fixture(t, "to-device/valid/card-board.ndjson"); line != want {
		t.Errorf("phase 1's firmware's next line was\n%s\nwant the board card only, no tube card:\n%s", line, want)
	}
}

// TestPhase1FirmwareTakesTheFlatPath (S1-8, with devsim held to phase 1's
// firmware's limits; phase 2's R8.4, ADR 0021's decision 11, the code
// review's C8): a device whose hello is phase 1's (hello.ndjson, no cells)
// gets only what phase 1's codec takes, so it shows travel-bar's off card
// and keeps its setup.
//   - travel-bar's setup (setup-display.ndjson: screens board, tube, brief
//     and notice) comes without tube, the screen phase 1 doesn't know;
//   - travel-bar's off card, the controls' with its four lengths, comes with
//     its first two, 30 min and 1 h.
//
// Both after the hello and as they come. A device with cells
// (hello-cells.ndjson) gets the setup's four screens.
func TestPhase1FirmwareTakesTheFlatPath(t *testing.T) {
	r := start(t, "bar-01")
	setup := decoded(t, "to-device/valid/setup-display.ndjson").(protocol.Setup)
	if err := r.srv.Setup(setup); err != nil {
		t.Fatal(err)
	}
	c := &controls.Controls{App: "travel-bar", Choices: session.DefaultChoices}
	off := c.OffCard(hostTime)
	if err := r.srv.Send(off); err != nil {
		t.Fatal(err)
	}
	old := r.dial(t)
	old.Limits = &devsim.Phase1
	if err := old.Send(fixture(t, "to-host/valid/hello.ndjson")); err != nil {
		t.Fatal(err)
	}
	next := func(what string) protocol.Message {
		t.Helper()
		line, err := old.Recv(recvTimeout)
		if err != nil {
			t.Fatalf("%s: %v\n%s", what, err, line)
		}
		m, err := protocol.Decode([]byte(line))
		if err != nil {
			t.Fatalf("%s: %v\n%s", what, err, line)
		}
		return m
	}
	wantScreens := []string{"board", "brief", "notice"}
	wantActions := []protocol.Action{
		{ID: "start:30m", Verb: "act", Label: "30 min"},
		{ID: "start:1h", Verb: "act", Label: "1 h"},
	}
	if s, ok := next("setup").(protocol.Setup); !ok || !slices.Equal(s.Screens, wantScreens) {
		t.Errorf("after its hello, phase 1's firmware got setup %+v; want screens %q", s, wantScreens)
	}
	next("time")
	if m, ok := next("the off card").(protocol.CardMsg); !ok || !slices.Equal(m.Card.Actions, wantActions) {
		t.Errorf("after its hello, phase 1's firmware got %+v; want the off card with actions %+v", m, wantActions)
	}

	if err := r.srv.Send(c.OffCard(hostTime.Add(1))); err != nil {
		t.Fatal(err)
	}
	if m, ok := next("the off card, sent again").(protocol.CardMsg); !ok || !slices.Equal(m.Card.Actions, wantActions) {
		t.Errorf("as it came, phase 1's firmware got %+v; want the off card with actions %+v", m, wantActions)
	}
	if err := r.srv.Setup(setup); err != nil {
		t.Fatal(err)
	}
	if s, ok := next("setup, sent again").(protocol.Setup); !ok || !slices.Equal(s.Screens, wantScreens) {
		t.Errorf("as it came, phase 1's firmware got setup %+v; want screens %q", s, wantScreens)
	}

	cells, err := devsim.Dial(r.addr, r.pair(t, "bar-02"), r.host.PublicKey())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cells.Close() })
	if err := cells.Send(fixture(t, "to-host/valid/hello-cells.ndjson")); err != nil {
		t.Fatal(err)
	}
	expect(t, cells, "the setup, whole", fixture(t, "to-device/valid/setup-display.ndjson"))
}
