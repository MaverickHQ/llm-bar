package pipeline_test

import (
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// longCarder is a test carder (a template that also makes its card's
// look) that puts its signal's text, uncut, into a cell, a track's
// segment and mark, and an action's label, as a pack might put a source's
// text there.
type longCarder struct{}

func (longCarder) Type() string { return kit.CardBoard }
func (longCarder) Render(c kit.Candidate, _ kit.State) ([]string, error) {
	return []string{"a long one"}, nil
}
func (longCarder) Card(c kit.Candidate, _ kit.State) (kit.Card, error) {
	text, _ := c.Facts["text"].(string)
	label, _ := c.Facts["label"].(string)
	return kit.Card{
		Type: kit.CardBoard, Lines: []string{"a long one"},
		Rows: []kit.Row{
			{Cells: []kit.Cell{{Style: "badge", Text: "1"}, {Style: "text", Text: text}}},
			{Cells: []kit.Cell{{Style: "track", Track: &kit.Track{
				Segs:  []kit.Seg{{To: 1, Label: text}},
				Marks: []kit.Mark{{At: 1, Kind: "ring", Label: text}},
			}}}},
		},
		Actions: []kit.Action{{ID: "remind", Verb: kit.VerbAct, Label: label}},
	}, nil
}

// TestLookCutsEveryCarderRow (S1-3, through the pipeline; ADR 0021's
// decision 15): the cut is the pipeline's, for every carder, not one
// pack's. A test carder's cell text, track labels and action label over
// MaxText (40) are cut with "…", each to what the protocol carries: a
// cell's text and a track's labels to MaxText, an action's label to
// MaxLabel (12). The card goes out. Worked by hand: the 45-character
// "Heathrow Airport Terminal 5 via Hounslow West" is its first 39
// characters and "…"; the 41-character label "Remind me when the next one
// is due please" is its first 11 and "…".
func TestLookCutsEveryCarderRow(t *testing.T) {
	const (
		text45   = "Heathrow Airport Terminal 5 via Hounslow West"
		textCut  = "Heathrow Airport Terminal 5 via Hounslo…"
		label41  = "Remind me when the next one is due please"
		labelCut = "Remind me w…"
	)
	for s, n := range map[string]int{text45: 45, textCut: protocol.MaxText, label41: 41, labelCut: protocol.MaxLabel} {
		if got := utf8.RuneCountInString(s); got != n {
			t.Fatalf("the test's %q is %d characters; want %d", s, got, n)
		}
	}
	t.Setenv("HOME", t.TempDir())
	reg := registry()
	reg.AddTemplate("test.carder", longCarder{})
	p, err := pipeline.New(pipeline.App{
		Registry:   reg,
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.carder"}}},
	}, newClock(t0))
	if err != nil {
		t.Fatal(err)
	}
	got := feed(t, p, signalEvent(kit.Signal{
		ID: "s1", Source: "src", Kind: "test.thing", Key: "test:long:1",
		At: t0, Expires: t0.Add(10 * time.Minute), Sensitivity: kit.Public,
		Facts: map[string]any{"text": text45, "label": label41},
	}))
	if len(got) != 1 || got[0].Card == nil {
		t.Fatalf("the carder's signal gave %s; want its card", show(got))
	}
	cd := *got[0].Card
	if _, err := protocol.Encode(protocol.CardMsg{Card: cd.Wire()}); err != nil {
		t.Errorf("the card doesn't go out: %v", err)
	}
	if len(cd.Rows) != 2 || len(cd.Rows[0].Cells) != 2 || len(cd.Rows[1].Cells) != 1 || cd.Rows[1].Cells[0].Track == nil {
		t.Fatalf("rows %+v; want the carder's two", cd.Rows)
	}
	if c := cd.Rows[0].Cells[1].Text; c != textCut {
		t.Errorf("the cell's text is %q; want %q", c, textCut)
	}
	tr := cd.Rows[1].Cells[0].Track
	if len(tr.Segs) != 1 || tr.Segs[0].Label != textCut || len(tr.Marks) != 1 || tr.Marks[0].Label != textCut {
		t.Errorf("the track is %+v; want its segment and mark labelled %q", *tr, textCut)
	}
	if len(cd.Actions) != 1 || cd.Actions[0].Label != labelCut {
		t.Errorf("the actions are %+v; want remind labelled %q", cd.Actions, labelCut)
	}
}

// TestLookCleansEveryCarderCell is the security review's note 3: a carder's
// cell text, track labels, title and action labels may hold a source's text
// (a destination, a line's name), so the pipeline cleans them as core/card
// cleans a template's lines: each control character a space, and invalid
// UTF-8 "?". The card goes out.
func TestLookCleansEveryCarderCell(t *testing.T) {
	const (
		dirty = "Victoria\x1b[2J\nMarylebone\x00\xff"
		clean = "Victoria [2J Marylebone ?"
	)
	t.Setenv("HOME", t.TempDir())
	reg := registry()
	reg.AddTemplate("test.carder", longCarder{})
	p, err := pipeline.New(pipeline.App{
		Registry:   reg,
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.carder"}}},
	}, newClock(t0))
	if err != nil {
		t.Fatal(err)
	}
	got := feed(t, p, signalEvent(kit.Signal{
		ID: "s1", Source: "src", Kind: "test.thing", Key: "test:dirty:1",
		At: t0, Expires: t0.Add(10 * time.Minute), Sensitivity: kit.Public,
		Facts: map[string]any{"text": dirty, "label": "Go\tnow"},
	}))
	if len(got) != 1 || got[0].Card == nil {
		t.Fatalf("the carder's signal gave %s; want its card", show(got))
	}
	cd := *got[0].Card
	if _, err := protocol.Encode(protocol.CardMsg{Card: cd.Wire()}); err != nil {
		t.Errorf("the card doesn't go out: %v", err)
	}
	if c := cd.Rows[0].Cells[1].Text; c != clean {
		t.Errorf("the cell's text is %q; want %q", c, clean)
	}
	tr := cd.Rows[1].Cells[0].Track
	if tr.Segs[0].Label != clean || tr.Marks[0].Label != clean {
		t.Errorf("the track is %+v; want its segment and mark labelled %q", *tr, clean)
	}
	if cd.Actions[0].Label != "Go now" {
		t.Errorf("the action's label is %q; want %q", cd.Actions[0].Label, "Go now")
	}
}
