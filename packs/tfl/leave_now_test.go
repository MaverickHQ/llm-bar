package tfl_test

import (
	"os"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// fixtureCard is the card in testdata/protocol/to-device/valid/<name>.
func fixtureCard(t *testing.T, name string) protocol.Card {
	t.Helper()
	data, err := os.ReadFile("../../testdata/protocol/to-device/valid/" + name)
	if err != nil {
		t.Fatal(err)
	}
	m, err := protocol.Decode(data[:len(data)-1])
	if err != nil {
		t.Fatal(err)
	}
	cm, ok := m.(protocol.CardMsg)
	if !ok {
		t.Fatalf("%s holds a %T; want a card", name, m)
	}
	return cm.Card
}

// TestLeaveNowCard (S1-3, phase 2's R11.1): the leave-now interrupt for walk
// 4 and due 6 is the design's leave-now card (§Cells and tracks), as the
// foundation's testdata/protocol/to-device/valid/card-leave-cells.ndjson
// has it: "GO", huge, warn and blinking, the badge and destination; a track
// with a dotted segment to 0.4 labelled "walk 4 min", a ring at 0.4
// labelled with the stop's letter, and a segment in #DC241F labelled "due 6
// min" ending in the bus icon; I'm going and Dismiss (an ack, as phase 1
// dismisses). Worked by hand from R11.1: the ring is at 4 ÷ (4 + 6) = 0.4.
//
// From the recorded arrivals_1.json: LTZ1294, the 453 to Marylebone at stop
// RC (its platformName), expected at 23:22:05. At 23:15:35 it's due in
// ⌊6m30s⌋ = 6; with walk 4 and a margin of 2, leave-in is ⌊30s⌋ = 0: leave
// now. Its lines stay phase 1's.
func TestLeaveNowCard(t *testing.T) {
	sigs := polls(t, "arrivals_1.json")[0]
	st := newState(time.Date(2026, 10, 31, 23, 15, 35, 0, time.UTC), sigs...)
	leaveBy := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "2m"})
	s, _ := st.Get("tfl:arr:" + stop + ":LTZ1294")
	_, cands, err := leaveBy.Process(t.Context(), s, st)
	if err != nil || len(cands) != 1 || cands[0].Facts["leave_now"] != true {
		t.Fatalf("leave_by: %+v, %v; want one candidate, leave now", cands, err)
	}
	cd := look(t, "tfl.board", cands[0], st)

	want := fixtureCard(t, "card-leave-cells.ndjson")
	if !reflect.DeepEqual(cd.Rows, want.Rows) {
		t.Errorf("rows:\n %+v\nwant\n %+v", cd.Rows, want.Rows)
	}
	var acts []protocol.Action
	for _, a := range cd.Actions {
		acts = append(acts, protocol.Action{ID: a.ID, Verb: a.Verb, Label: a.Label})
	}
	if !slices.Equal(acts, want.Actions) {
		t.Errorf("actions %+v; want %+v", acts, want.Actions)
	}
	if want := []string{"453 Marylebone  leave now  due 6"}; !slices.Equal(cd.Lines, want) {
		t.Errorf("lines %q; want %q", cd.Lines, want)
	}
}

// TestArrivalsReadNullAsNoLetter (S1-2, S1-3, phase 2's R11.1; checkpoint
// 11.2's F6): at a stop with no letter TfL sends platformName as the string
// "null", so leave now's ring read "stop null". The hand-made
// arrivals_null_letter.json (testdata/README.md) holds arrivals_1.json's
// LTZ1449, the 12 expected at 23:33:10, with platformName "null". Its signal
// has no letter, and at 23:27:00, due ⌊6m10s⌋ = 6, walk 4 and margin 2, its
// leave now's ring has no label.
func TestArrivalsReadNullAsNoLetter(t *testing.T) {
	sigs := polls(t, "arrivals_null_letter.json")[0]
	key := "tfl:arr:" + stop + ":LTZ1449"
	s, ok := byKey(sigs, key)
	if !ok {
		t.Fatalf("no signal %s; keys are %v", key, keysOf(sigs))
	}
	if letter := s.Facts["platformName"]; letter != "" {
		t.Errorf("platformName is %q; want \"\", no letter", letter)
	}
	st := newState(time.Date(2026, 10, 31, 23, 27, 0, 0, time.UTC), sigs...)
	leaveBy := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "2m"})
	_, cands, err := leaveBy.Process(t.Context(), s, st)
	if err != nil || len(cands) != 1 || cands[0].Facts["leave_now"] != true {
		t.Fatalf("leave_by: %+v, %v; want one candidate, leave now", cands, err)
	}
	cd := look(t, "tfl.board", cands[0], st)
	if len(cd.Rows) != 2 || len(cd.Rows[1].Cells) != 1 || cd.Rows[1].Cells[0].Track == nil {
		t.Fatalf("rows %+v; want the leave-now card's two, a track second", cd.Rows)
	}
	for _, m := range cd.Rows[1].Cells[0].Track.Marks {
		if m.Kind == "ring" && m.Label != "" {
			t.Errorf("the ring's label is %q; want none, as the stop has no letter", m.Label)
		}
	}
}

// TestLeaveNowRingHeldInRange (S1-3, phase 2's R11.1): the ring is at walk
// ÷ (walk + due), held between 0.3 and 0.7: walk 1 with due 20 is 0.048,
// held at 0.3; walk 20 with due 1 is 0.952, held at 0.7. The walk segment
// ends at the ring.
func TestLeaveNowRingHeldInRange(t *testing.T) {
	st := newState(clock(t, "08:05:00"))
	for _, tc := range []struct {
		walk, due int64
		ring      kit.Frac
	}{
		{1, 20, 0.3},
		{20, 1, 0.7},
	} {
		c := kit.Candidate{Key: "tfl:arr:" + stop + ":LTZ1294", Source: "arrivals", Template: "tfl.board", Facts: map[string]any{
			"lineName": "453", "destinationName": "Marylebone", "platformName": "RC",
			"walk": tc.walk, "due": tc.due, "leave_in": int64(0), "leave_now": true, "missed": false, "unreliable": false,
		}}
		cd := look(t, "tfl.board", c, st)
		if len(cd.Rows) != 2 || len(cd.Rows[1].Cells) != 1 || cd.Rows[1].Cells[0].Track == nil {
			t.Fatalf("walk %d, due %d: rows %+v; want the leave-now card's two, a track second", tc.walk, tc.due, cd.Rows)
		}
		tr := cd.Rows[1].Cells[0].Track
		ring := slices.IndexFunc(tr.Marks, func(m kit.Mark) bool { return m.Kind == "ring" })
		if ring < 0 || tr.Marks[ring].At != tc.ring || len(tr.Segs) == 0 || tr.Segs[0].To != tc.ring {
			t.Errorf("walk %d, due %d: track %+v; want the ring and the walk's end at %v", tc.walk, tc.due, *tr, tc.ring)
		}
	}
}
