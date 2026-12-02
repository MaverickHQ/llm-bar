package tfl

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/MaverickHQ/llm-bar/kit"
)

// tube is tfl.tube (phase 2's R4.1, R9.2, R9.3): from the status source's
// signals, one for each of the profile's tube lines, it proposes the line's
// card on the tube screen (tubeLine), keyed as its signal, and, where
// tube_on_board is true (the profile's [display] tube_on_board, false
// unless set, as leave_by takes it), the board's tube row, one board card
// that sums every line up (tubeRow).
type tube struct {
	onBoard bool
}

func newTube(p kit.Params) (kit.Processor, error) {
	var t tube
	if p.Has("tube_on_board") {
		var err error
		if t.onBoard, err = p.Bool("tube_on_board"); err != nil {
			return nil, err
		}
	}
	return t, nil
}

func (tube) Name() string { return "tfl.tube" }

// tubeKey is the board's tube row's key, and so its card's ID.
const tubeKey = "tfl:tube"

func (t tube) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	if s.Kind != "tfl.status" {
		return nil, nil, nil
	}
	cands := []kit.Candidate{
		{Key: s.Key, Source: s.Source, Template: "tfl.tube_line", Class: kit.Show, Facts: maps.Clone(s.Facts), Text: s.Text},
	}
	if t.onBoard {
		cands = append(cands, kit.Candidate{Key: tubeKey, Source: s.Source, Template: "tfl.tube", Class: kit.Show, Facts: map[string]any{}})
	}
	return nil, cands, nil
}

func (tube) OnVerb(context.Context, kit.Verb, kit.State) ([]kit.Candidate, error) {
	return nil, nil
}

// A lineStatus is one line's live status signal, as the tube's cards show
// it.
type lineStatus struct {
	line   Line
	status string
	// disrupted is whether the status is other than Good Service (R9.2).
	disrupted bool
}

// tone is the tone of the line's status: warn when disrupted (R9.2), and
// dim for Good Service, as the approved mockup's board has it.
func (l lineStatus) tone() string {
	if l.disrupted {
		return "warn"
	}
	return "dim"
}

// tubeStatuses are the live status signals of source, in the profile's
// order (the facts' order).
func tubeStatuses(st kit.State, source string) []lineStatus {
	var sigs []kit.Signal
	for _, s := range st.Signals(source) {
		if s.Kind == "tfl.status" {
			sigs = append(sigs, s)
		}
	}
	slices.SortStableFunc(sigs, func(a, b kit.Signal) int {
		oa, _ := a.Facts["order"].(int64)
		ob, _ := b.Facts["order"].(int64)
		return cmp.Compare(oa, ob)
	})
	out := make([]lineStatus, 0, len(sigs))
	for _, s := range sigs {
		out = append(out, statusOf(s.Facts))
	}
	return out
}

// statusOf is a line's status from its status signal's facts. A line the
// pack has no table entry for keeps TfL's name, and no colour.
func statusOf(facts map[string]any) lineStatus {
	id, _ := facts["line"].(string)
	status, _ := facts["status"].(string)
	l, ok := lineTable[id]
	if !ok {
		name, _ := facts["name"].(string)
		if name == "" {
			name = id
		}
		l = Line{ID: id, Name: name, Short: name}
	}
	severity, _ := facts["severity"].(int64)
	return lineStatus{line: l, status: status, disrupted: severity != goodService}
}

// tubeTitle is the tube screen's title, the approved mockup's.
const tubeTitle = "tube · your lines"

// tubeTicks are the marks on a tube line's track: the mockup's two stops,
// at x 8 and 17 of its line from 2 to 24.
var tubeTicks = []kit.Mark{{At: 0.2727, Kind: "tick"}, {At: 0.6818, Kind: "tick"}}

// tubeLine is tfl.tube's template for one line's card on the tube screen
// (R9.3, D35), as the approved mockup's tube screen draws it: a short track
// in the line's colour, 3 dots wide, dashed when the line is disrupted; its
// name; and its status as a time cell, dim, or warn after a warn icon when
// disrupted. A disrupted line's card offers its notice. Its order is its
// line's place in the profile's tube_lines, from 1 (the status signal's
// order fact is from 0), so the bar keeps the tube screen's rows in the
// profile's order, not in the order their cards came (ADR 0021's decision
// 3; F10, the owner's checkpoint).
type tubeLine struct{}

func (tubeLine) Type() string { return kit.CardBoard }

func (r tubeLine) Render(c kit.Candidate, st kit.State) ([]string, error) {
	cd, err := r.Card(c, st)
	return cd.Lines, err
}

// Card is one line's card: on screen tube, with its title, its lines and
// its row.
func (tubeLine) Card(c kit.Candidate, _ kit.State) (kit.Card, error) {
	l := statusOf(c.Facts)
	if l.line.ID == "" {
		return kit.Card{}, fmt.Errorf("tfl.tube_line: %s has no line", c.Key)
	}
	seg := kit.Seg{To: 1, W: 3, Color: l.line.Colour}
	if l.disrupted {
		seg.Kind = "dash"
	}
	cells := []kit.Cell{
		{Style: "track", Track: &kit.Track{Segs: []kit.Seg{seg}, Marks: slices.Clone(tubeTicks)}},
		{Style: "text", Text: l.line.Name},
	}
	var actions []kit.Action
	if l.disrupted {
		cells = append(cells, kit.Cell{Style: "icon", Icon: "warn", Tone: "warn"})
		actions = []kit.Action{{ID: "notice", Verb: kit.VerbAct, Label: "Notice"}}
	}
	cells = append(cells, kit.Cell{Style: "time", Text: l.status, Tone: l.tone()})
	cd := kit.Card{
		Type: kit.CardBoard, Screen: "tube", Title: tubeTitle,
		Lines:   []string{l.line.Name + ": " + l.status},
		Rows:    []kit.Row{{Cells: cells}},
		Actions: actions,
	}
	if order, ok := c.Facts["order"].(int64); ok {
		cd.Order = int(order) + 1
	}
	return cd, nil
}

// tubeRowLines is how many lines the board's tube row holds, as the
// approved mockup's board does: a row is at most six cells (R8.6), two for
// each line.
const tubeRowLines = 3

// tubeRow is tfl.tube's template: the board's tube row (R9.2). Each line has
// a chip in its colour, then its name and its status, in small type. Two
// lines sharing the row give their short names, as the mockup's board does:
// two full names and statuses are over the row's 158 dots. Three share it
// as a chip and a short name each, their statuses in the card's lines. Its
// lines are "Victoria: Good Service · Central: Minor Delays".
//
// A disrupted line's chip is dashed, and its status has tone warn; with
// three lines, its name has. A good line's status is dim.
type tubeRow struct{}

func (tubeRow) Type() string { return kit.CardBoard }

func (r tubeRow) Render(c kit.Candidate, st kit.State) ([]string, error) {
	cd, err := r.Card(c, st)
	return cd.Lines, err
}

// Card is the board's tube row's card: its lines, its row of cells, and
// order tubeOrder, after the bus rows.
func (tubeRow) Card(c kit.Candidate, st kit.State) (kit.Card, error) {
	ls := tubeStatuses(st, c.Source)
	if len(ls) == 0 {
		return kit.Card{}, fmt.Errorf("tfl.tube: no line's status is live")
	}
	ls = ls[:min(len(ls), tubeRowLines)]
	// A full row of lines has room for each one's chip and name alone.
	full := len(ls) == tubeRowLines
	var text []string
	var cells []kit.Cell
	for _, l := range ls {
		text = append(text, l.line.Name+": "+l.status)
		name := kit.Cell{Style: "text", Text: l.line.Name, Size: "small"}
		if len(ls) > 1 {
			name.Text = l.line.Short
		}
		chip := kit.Cell{Style: "chip", Color: l.line.Colour, Dash: l.disrupted}
		if !full {
			cells = append(cells, chip, name, kit.Cell{Style: "text", Text: l.status, Size: "small", Tone: l.tone()})
			continue
		}
		// With no room for its status, a disrupted line's name takes its tone.
		if l.disrupted {
			name.Tone = l.tone()
		}
		cells = append(cells, chip, name)
	}
	return kit.Card{
		Type:  kit.CardBoard,
		Lines: []string{strings.Join(text, " · ")},
		Rows:  []kit.Row{{Cells: cells}},
		Order: tubeOrder,
	}, nil
}
