package tfl_test

import (
	"os"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/packs/tfl"
)

// TestLineColoursTable (S1-3, phase 2's R9.6, D29): the pack's lines are
// the 13 of design §Line colours, in its order, with the names and colours
// of the foundation's copy, testdata/line-colours.tsv; and buses have its
// bus red.
func TestLineColoursTable(t *testing.T) {
	data, err := os.ReadFile("../../testdata/line-colours.tsv")
	if err != nil {
		t.Fatal(err)
	}
	rows := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(rows) != 15 || rows[0] != "id\tname\tcolour" {
		t.Fatalf("line-colours.tsv: %d lines, header %q; want a header and 14 rows", len(rows), rows[0])
	}
	var want []tfl.Line
	for _, row := range rows[1:] {
		f := strings.Split(row, "\t")
		if len(f) != 3 {
			t.Fatalf("line-colours.tsv: %q isn't three fields", row)
		}
		if f[0] == "bus" {
			if tfl.BusColour != f[2] {
				t.Errorf("BusColour %q; want %q", tfl.BusColour, f[2])
			}
			continue
		}
		want = append(want, tfl.Line{ID: f[0], Name: f[1], Colour: f[2]})
	}
	got := tfl.Lines()
	if len(got) != len(want) || len(got) != 13 {
		t.Fatalf("%d lines; want %d, the table's 13", len(got), len(want))
	}
	for i, w := range want {
		if g := got[i]; g.ID != w.ID || g.Name != w.Name || g.Colour != w.Colour {
			t.Errorf("line %d: %s %q %s; want %s %q %s", i, g.ID, g.Name, g.Colour, w.ID, w.Name, w.Colour)
		}
		if got[i].Short == "" {
			t.Errorf("line %d (%s) has no short name", i, got[i].ID)
		}
	}
}
