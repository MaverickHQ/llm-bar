package session_test

import (
	"bufio"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	core "github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
	"github.com/MaverickHQ/llm-bar/packs/session"
)

// Added by lane controls' review: the controls' verbs at S1-3, below the
// host end-to-end tests (e2e/host_controls_test.go), which check the
// confirm card only for its class, actions and a track.

// mockupCard is the card id in the approved mockup's screen file name
// (testdata/screens/<name>.ndjson).
func mockupCard(t *testing.T, name, id string) protocol.Card {
	t.Helper()
	f, err := os.Open(filepath.Join("..", "..", "testdata", "screens", name+".ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		m, err := protocol.Decode(sc.Bytes())
		if err != nil {
			continue // a scene line, which the protocol doesn't carry
		}
		if c, ok := m.(protocol.CardMsg); ok && c.Card.ID == id {
			return c.Card
		}
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	t.Fatalf("testdata/screens/%s.ndjson has no card %s", name, id)
	return protocol.Card{}
}

// nov2 is 2 November 2026, the approved mockup's morning, at hh:mm in
// London, which is UTC in November.
func nov2(hh, mm int) time.Time { return time.Date(2026, 11, 2, hh, mm, 0, 0, time.UTC) }

// TestConfirmIsTheMockups (S1-3, R3.2, D18): in the mockup's session, 07:15
// to 08:45, End at 07:42 gives, over the strip (ADR 0021's decision 7), the
// approved mockup's confirm card (testdata/screens/confirm.ndjson) field for
// field: a notice
// and an interrupt with no tone, "End travel-bar now? 63 min left; it would
// end at 08:45", the session's track with the accent segment so labelled,
// No and "Yes, end", live until 08:45.
func TestConfirmIsTheMockups(t *testing.T) {
	clk := &clock{}
	_, c := onAt(t, clk, nov2(7, 15), 90*time.Minute)
	clk.at = nov2(7, 42)
	if ours, err := c.Verb(kit.Verb{Verb: kit.VerbAct, Card: session.StripID, Action: "end"}); !ours || err != nil {
		t.Fatalf("the strip's End: answered %v, err %v; want answered, no error", ours, err)
	}
	cards := c.Cards(clk.Now())
	// The strip stays under the question (ADR 0021's decision 7).
	if len(cards) != 2 || cards[0].ID != session.StripID || cards[1].ID != session.ConfirmID {
		t.Fatalf("after End, the controls' cards are %+v; want the strip and the confirm card", cards)
	}
	got, want := cards[1], mockupCard(t, "confirm", session.ConfirmID)
	if got.Type != want.Type || got.Class.String() != want.Class || got.Tone != want.Tone || got.Expires.Unix() != want.Expires {
		t.Errorf("the confirm card is a %s %s, tone %q, expiring %d; want the mockup's %s %s, tone %q, expiring %d",
			got.Class, got.Type, got.Tone, got.Expires.Unix(), want.Class, want.Type, want.Tone, want.Expires)
	}
	if !slices.Equal(got.Lines, want.Lines) {
		t.Errorf("the confirm card's lines are %q; want the mockup's %q", got.Lines, want.Lines)
	}
	if g, w := asJSON(t, got.Rows), asJSON(t, want.Rows); g != w {
		t.Errorf("the confirm card's rows are\n%s\nwant the mockup's\n%s", g, w)
	}
	var actions []protocol.Action
	for _, a := range got.Actions {
		actions = append(actions, protocol.Action{ID: a.ID, Verb: a.Verb, Label: a.Label})
	}
	if !slices.Equal(actions, want.Actions) {
		t.Errorf("the confirm card's actions are %+v; want the mockup's %+v", actions, want.Actions)
	}
	if got.Title != want.Title || got.Note != want.Note || got.Screen != want.Screen || got.Slot != want.Slot {
		t.Errorf("the confirm card's title, note, screen and slot are %q, %q, %q, %q; want the mockup's %q, %q, %q, %q",
			got.Title, got.Note, got.Screen, got.Slot, want.Title, want.Note, want.Screen, want.Slot)
	}
}

// offControls are the example's controls for a session that's off on clk.
func offControls(clk *clock) (*core.Session, *session.Controls) {
	sess := core.New(example, clk.Now)
	return sess, &session.Controls{
		App: "travel-bar", Choices: example.Choices, Default: example.Default, Step: example.Step,
		Location: time.UTC, Session: sess,
	}
}

// TestStartOnlyOfferedLengths (S1-3, R3.1, design §Threat notes): a verb
// from the bar starts only a length the off card offers, the example's
// session.choices, 30m, 1h, 90m and 2h. start:45m, which it doesn't offer,
// and start:3h, longer than session.max too, are refused, and the app stays
// off; so is start:1h on a card other than the off card. start:1h on the
// off card starts a session ending at 08:00 from 07:00.
func TestStartOnlyOfferedLengths(t *testing.T) {
	clk := &clock{at: nov2(7, 0)}
	sess, c := offControls(clk)
	for _, v := range []kit.Verb{
		{Verb: kit.VerbAct, Card: session.OffID, Action: "start:45m"},
		{Verb: kit.VerbAct, Card: session.OffID, Action: "start:3h"},
		{Verb: kit.VerbAct, Card: session.OffID, Action: "start:"},
	} {
		if ours, err := c.Verb(v); !ours || err == nil {
			t.Errorf("%s on %s: answered %v, err %v; want answered and refused", v.Action, v.Card, ours, err)
		}
		if sess.On() {
			t.Fatalf("after %s on %s, a session runs; want the app off", v.Action, v.Card)
		}
	}
	if _, err := c.Verb(kit.Verb{Verb: kit.VerbAct, Card: session.StripID, Action: "start:1h"}); err != nil || sess.On() {
		t.Errorf("start:1h on the strip: err %v, on %v; want no session and no error", err, sess.On())
	}
	if ours, err := c.Verb(kit.Verb{Verb: kit.VerbAct, Card: session.OffID, Action: "start:1h"}); !ours || err != nil {
		t.Fatalf("start:1h on the off card: answered %v, err %v; want answered, no error", ours, err)
	}
	if ends := sess.Ends(); !ends.Equal(nov2(8, 0)) {
		t.Errorf("after start:1h at 07:00, the session ends at %v; want %v", ends, nov2(8, 0))
	}
}

// TestVerbLeavesOtherCards (S1-3, R3.3): the controls don't answer the
// verbs on the app's own cards, so the processors get them: I'm going (act
// going) and Dismiss (ack) on a board row, and OK (ack) on a brief, while a
// session runs and while it's off. Only act end, from any card, is theirs
// (R3.2's PWR hold), and it ends nothing until the owner says Yes.
func TestVerbLeavesOtherCards(t *testing.T) {
	clk := &clock{}
	sess, c := onAt(t, clk, nov2(7, 15), 90*time.Minute)
	others := []kit.Verb{
		{Verb: kit.VerbAct, Card: "tfl:row:1", Action: "going"},
		{Verb: kit.VerbAck, Card: "tfl:row:1", Action: "dismiss"},
		{Verb: kit.VerbAck, Card: "tfl:brief", Action: "ok"},
	}
	for _, v := range others {
		if ours, err := c.Verb(v); ours || err != nil {
			t.Errorf("on: %s %s on %s: answered %v, err %v; want left to the processors", v.Verb, v.Action, v.Card, ours, err)
		}
	}
	if ours, err := c.Verb(kit.Verb{Verb: kit.VerbAct, Card: "tfl:row:1", Action: "end"}); !ours || err != nil || !sess.On() {
		t.Errorf("act end on a board row: answered %v, err %v, on %v; want answered, and the session running until Yes", ours, err, sess.On())
	}

	sess.End()
	for _, v := range others {
		if ours, err := c.Verb(v); ours || err != nil {
			t.Errorf("off: %s %s on %s: answered %v, err %v; want left to the processors", v.Verb, v.Action, v.Card, ours, err)
		}
	}
}
