package protocol_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// decodeFixture is the message in testdata/protocol/<rel>.
func decodeFixture(t *testing.T, rel string) protocol.Message {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(fixtureDir, rel))
	if err != nil {
		t.Fatal(err)
	}
	m, err := protocol.Decode(data)
	if err != nil {
		t.Fatalf("%s: %v", rel, err)
	}
	return m
}

// TestFlatKeepsAnAnswersWholeLines (S1-0; the pre-board review's P1): phase
// 1's firmware takes lines of up to 48 characters, but look cuts a text
// row to MaxText (40) with an ellipsis. Where a card's rows are only its
// lines as look made them (one text cell a line, the first plain and the
// rest dim, each cut), a device without cells keeps the card's own lines.
// Rows with another look (a badge, a second cell) still flatten.
func TestFlatKeepsAnAnswersWholeLines(t *testing.T) {
	old := decodeFixture(t, "to-host/valid/hello.ndjson").(protocol.Hello).Caps
	long := strings.Repeat("x", 45)
	second := strings.Repeat("y", 41)
	c := protocol.Card{
		ID: "ans:1", Type: "answer", Class: "show", Expires: 1793470370,
		Lines: []string{long, second, "short"},
		Rows: []protocol.Row{
			{Cells: []protocol.Cell{{Style: "text", Text: strings.Repeat("x", 39) + "…"}}},
			{Cells: []protocol.Cell{{Style: "text", Text: strings.Repeat("y", 39) + "…", Tone: "dim"}}},
			{Cells: []protocol.Cell{{Style: "text", Text: "short", Tone: "dim"}}},
		},
	}
	got := protocol.ForCaps(c, old)
	if want := []string{long, second, "short"}; !slices.Equal(got.Lines, want) {
		t.Errorf("an answer for an old device: lines %q; want its own %q", got.Lines, want)
	}

	c.Rows = []protocol.Row{{Cells: []protocol.Cell{{Style: "badge", Text: "453"}, {Style: "text", Text: "Marylebone"}}}}
	if got := protocol.ForCaps(c, old); !slices.Equal(got.Lines, []string{"453 Marylebone"}) {
		t.Errorf("a card with a badge row: lines %q; want %q", got.Lines, []string{"453 Marylebone"})
	}
}

// TestFlattenForOldDevice checks R8.4 (seam S1-0): a card with rows, sent to
// a device whose hello has no caps.cells (hello.ndjson, phase 1's), arrives
// as text lines only, one a row: its cells' texts and a track's labels, in
// order along it, joined by spaces. A row with no text gives no line, and a
// card none of whose rows has text keeps its lines. A device with caps.cells
// (hello-cells.ndjson) gets the card as it is. The lines are worked by hand
// from the fixtures.
func TestFlattenForOldDevice(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	old := decodeFixture(t, "to-host/valid/hello.ndjson").(protocol.Hello).Caps
	cells := decodeFixture(t, "to-host/valid/hello-cells.ndjson").(protocol.Hello).Caps

	for _, tc := range []struct {
		fixture string
		want    []string
	}{
		// badge 453, Marylebone, the walk icon's 3, 8 min.
		{"card-board-cells.ndjson", []string{"453 Marylebone 3 8 min"}},
		// GO, 453, Marylebone; then the track's labels in order along it:
		// walk 4 min under 0-0.4's middle (0.2), stop rc over 0.4, due 6 min
		// under 0.4-1's middle (0.7).
		{"card-leave-cells.ndjson", []string{"GO 453 Marylebone", "walk 4 min stop rc due 6 min"}},
		// on until 08:45 and a clock, which has no text; the track has no
		// labels, so its row gives no line.
		{"card-strip-cells.ndjson", []string{"on until 08:45"}},
		// The track has no labels, then Central and Minor Delays.
		{"card-tube-screen-cells.ndjson", []string{"Central Minor Delays"}},
	} {
		c := decodeFixture(t, "to-device/valid/"+tc.fixture).(protocol.CardMsg).Card
		flat := protocol.ForCaps(c, old)
		if !slices.Equal(flat.Lines, tc.want) {
			t.Errorf("%s for an old device: lines %q; want %q", tc.fixture, flat.Lines, tc.want)
		}
		if flat.Rows != nil || flat.Title != "" || flat.Note != "" || flat.Screen != "" || flat.Slot != "" {
			t.Errorf("%s for an old device keeps phase 2's look: %+v", tc.fixture, flat)
		}
		if _, err := protocol.Encode(protocol.CardMsg{Card: flat}); err != nil {
			t.Errorf("%s for an old device doesn't encode: %v", tc.fixture, err)
		}
		if got := protocol.ForCaps(c, cells); !slices.Equal(got.Lines, c.Lines) || len(got.Rows) != len(c.Rows) || got.Title != c.Title {
			t.Errorf("%s for a device with cells: %+v; want it as it is", tc.fixture, got)
		}
	}

	// No row has text: the card's own lines stay.
	clock := protocol.Card{Lines: []string{"On until 08:45"}, Rows: []protocol.Row{{Cells: []protocol.Cell{{Style: "clock"}}}}}
	if got := protocol.ForCaps(clock, old).Lines; !slices.Equal(got, clock.Lines) {
		t.Errorf("a card of a clock alone, for an old device: lines %q; want its own, %q", got, clock.Lines)
	}

	// A line is at most 128 bytes, cut at a whole character: two cells of
	// 40 middle dots (2 bytes each) make 80 + 1 + 80 bytes, cut to 80 + 1 +
	// 46, since 47 would split a dot.
	dots := strings.Repeat("·", 40)
	long := protocol.Card{Lines: []string{"x"}, Rows: []protocol.Row{{Cells: []protocol.Cell{{Style: "text", Text: dots}, {Style: "text", Text: dots}}}}}
	want := dots + " " + strings.Repeat("·", 23)
	if got := protocol.ForCaps(long, old).Lines; len(got) != 1 || got[0] != want {
		t.Errorf("a long row, for an old device: lines %q; want %q (%d bytes)", got, want, len(want))
	}
}

// TestFlatFitsPhase1 checks ADR 0021's decision 11 (seam S1-0; the code
// review's C8): what a device without cells gets (hello.ndjson, phase 1's)
// fits phase 1's codec (git show main:device/main/app/codec.c), which takes
// at most 2 actions on a card (:111) and only the card types as a setup's
// screens (:225). card-off-labelled.ndjson, the off card with four lengths,
// keeps its first two; setup-display.ndjson, travel-bar's screens board,
// tube, brief and notice, loses tube. A device with cells
// (hello-cells.ndjson) gets both as they are.
func TestFlatFitsPhase1(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	old := decodeFixture(t, "to-host/valid/hello.ndjson").(protocol.Hello).Caps
	cells := decodeFixture(t, "to-host/valid/hello-cells.ndjson").(protocol.Hello).Caps
	off := decodeFixture(t, "to-device/valid/card-off-labelled.ndjson").(protocol.CardMsg).Card
	setup := decodeFixture(t, "to-device/valid/setup-display.ndjson").(protocol.Setup)

	if got := protocol.ForCaps(off, old).Actions; !slices.Equal(got, off.Actions[:2]) {
		t.Errorf("the off card's actions, for phase 1's firmware: %+v; want its first two, %+v", got, off.Actions[:2])
	}
	if got := protocol.ForCaps(off, cells).Actions; !slices.Equal(got, off.Actions) {
		t.Errorf("the off card's actions, for a device with cells: %+v; want all four", got)
	}
	if got, want := protocol.SetupForCaps(setup, old).Screens, []string{"board", "brief", "notice"}; !slices.Equal(got, want) {
		t.Errorf("travel-bar's screens, for phase 1's firmware: %q; want %q", got, want)
	}
	if got := protocol.SetupForCaps(setup, cells).Screens; !slices.Equal(got, setup.Screens) {
		t.Errorf("travel-bar's screens, for a device with cells: %q; want %q", got, setup.Screens)
	}
	if !slices.Contains(setup.Screens, "tube") {
		t.Errorf("SetupForCaps changed its setup's screens: %q", setup.Screens)
	}
}

// TestOrderOnlyForCells checks ADR 0021's decision 3 (seam S1-0): a card's
// order goes to a device that draws cells (hello-cells.ndjson), as
// card-order.ndjson gives it, and not to one without them (hello.ndjson,
// phase 1's), whose codec doesn't know it. Checked on the line each gets.
func TestOrderOnlyForCells(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	old := decodeFixture(t, "to-host/valid/hello.ndjson").(protocol.Hello).Caps
	cells := decodeFixture(t, "to-host/valid/hello-cells.ndjson").(protocol.Hello).Caps
	data, err := os.ReadFile(filepath.Join(fixtureDir, "to-device/valid/card-order.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	c := decodeFixture(t, "to-device/valid/card-order.ndjson").(protocol.CardMsg).Card

	got, err := protocol.Encode(protocol.CardMsg{Card: protocol.ForCaps(c, cells)})
	if want := strings.TrimSuffix(string(data), "\n"); err != nil || string(got) != want {
		t.Errorf("for a device with cells: %s, %v; want\n%s", got, err, want)
	}
	got, err = protocol.Encode(protocol.CardMsg{Card: protocol.ForCaps(c, old)})
	if err != nil || strings.Contains(string(got), `"order"`) {
		t.Errorf("for an old device: %s, %v; want it without its order", got, err)
	}
}
