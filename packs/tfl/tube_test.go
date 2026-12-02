package tfl_test

import (
	"context"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
)

// looker is a template that gives its card's look as well as its lines
// (phase 2's R8, design §Cells and tracks): the pack's templates have it.
type looker interface {
	Card(c kit.Candidate, st kit.State) (kit.Card, error)
}

// look is the card the registered template name makes for c: its type, its
// lines and its look. Its lines are the template's Render too.
func look(t *testing.T, name string, c kit.Candidate, st kit.State) kit.Card {
	t.Helper()
	tmpl, ok := registry(t).Template(name)
	if !ok {
		t.Fatalf("no template %s registered", name)
	}
	l, ok := tmpl.(looker)
	if !ok {
		t.Fatalf("template %s gives no card's look", name)
	}
	cd, err := l.Card(c, st)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if lines, err := tmpl.Render(c, st); err != nil || !slices.Equal(lines, cd.Lines) {
		t.Errorf("%s: Render gives %q, %v; want the card's lines %q", name, lines, err, cd.Lines)
	}
	if cd.Type != tmpl.Type() {
		t.Errorf("%s: a card of type %q; want %q", name, cd.Type, tmpl.Type())
	}
	return cd
}

// tubeLines are the profile's tube_lines in design §Profile additions.
var tubeLines = []any{"victoria", "central"}

// tubeAt is when testdata/tfl/tube_status.json was recorded
// (tfl/captured.toml): 2026-12-02 12:39:50 UTC.
var tubeAt = time.Date(2026, 12, 2, 12, 39, 50, 0, time.UTC)

// tubeStatus polls tfl.status for tubeLines at at, with file as TfL's answer,
// and gives its signals as the runtime would store them, from the app's
// source "status".
func tubeStatus(t *testing.T, file string, at time.Time) []kit.Signal {
	t.Helper()
	srv := fixtures(t)
	srv.Script("/Line/victoria,central/Status", fixturesrv.Reply{File: file})
	sigs := poll(t, "tfl.status", kit.Params{"lines": tubeLines, "base_url": srv.URL, "every": "60s"}, nil, at)
	for i := range sigs {
		sigs[i].Source = "status"
	}
	return sigs
}

// tubeRow gives sigs to tfl.tube, with the tube row on the board
// (tube_on_board), one by one, as the pipeline does, storing each first, and
// gives the board's tube row it proposes for the last.
func tubeRow(t *testing.T, sigs []kit.Signal, st *state) kit.Candidate {
	t.Helper()
	tube := processor(t, "tfl.tube", kit.Params{"use": "tfl.tube", "from": "status", "tube_on_board": true})
	var cands []kit.Candidate
	for _, s := range sigs {
		st.put(s)
		var err error
		if _, cands, err = tube.Process(context.Background(), s, st); err != nil {
			t.Fatalf("%s: %v", s.Key, err)
		}
	}
	i := slices.IndexFunc(cands, func(c kit.Candidate) bool { return c.Template == "tfl.tube" })
	if i < 0 {
		t.Fatalf("tfl.tube proposed %+v; want the board's tube row", cands)
	}
	c := cands[i]
	if c.Key != "tfl:tube" || c.Source != "status" || c.Class != kit.Show {
		t.Errorf("the tube row's candidate: key %q, source %q, class %v; want tfl:tube, status, show", c.Key, c.Source, c.Class)
	}
	return c
}

// TestTubeStatusRows (S1-3, R4.1, R9.2): with tube_lines victoria and
// central and the recorded status, the board's tube row is one board card
// with each line's chip in its colour (design §Line colours), its name and
// its status.
//
// Worked by hand from testdata/tfl/tube_status.json, which TfL answered
// Central first: Central is under "Minor Delays" (in force 11:22:18 to
// 01:29), Victoria has "Good Service". The row follows the profile's order,
// Victoria first. Two lines share the row, so each name is shortened, as the
// approved mockup's board shortens them (Vic, Cen); the card's lines name
// them in full.
func TestTubeStatusRows(t *testing.T) {
	sigs := tubeStatus(t, "tfl/tube_status.json", tubeAt)
	st := newState(tubeAt)
	cd := look(t, "tfl.tube", tubeRow(t, sigs, st), st)

	if want := []string{"Victoria: Good Service · Central: Minor Delays"}; !slices.Equal(cd.Lines, want) {
		t.Errorf("lines %q; want %q", cd.Lines, want)
	}
	if cd.Type != kit.CardBoard {
		t.Errorf("type %q; want board", cd.Type)
	}
	if len(cd.Rows) != 1 {
		t.Fatalf("%d rows; want 1: %+v", len(cd.Rows), cd.Rows)
	}
	checkCells(t, "two lines", cd.Rows[0].Cells, []struct{ style, color, text string }{
		{"chip", "#0098D4", ""}, {"text", "", "Vic"}, {"text", "", "Good Service"},
		{"chip", "#E32017", ""}, {"text", "", "Cen"}, {"text", "", "Minor Delays"},
	})

	// A row holds at most six cells (R8.6), so with three lines or more each
	// line's chip and short name share the row, and its status is in the
	// card's lines; the row holds the first three in the profile's order, as
	// the mockup's board does. The other lines are made by hand, as TfL's
	// status gives them, after the recorded two.
	more := slices.Clone(sigs)
	for i, id := range []string{"bakerloo", "circle"} {
		more = append(more, kit.Signal{
			Source: "status", Kind: "tfl.status", Key: "tfl:status:" + id, At: tubeAt, Sensitivity: kit.Public,
			Facts: map[string]any{"line": id, "status": "Good Service", "severity": int64(10), "order": int64(2 + i)},
		})
	}
	st = newState(tubeAt)
	cd = look(t, "tfl.tube", tubeRow(t, more, st), st)
	if want := []string{"Victoria: Good Service · Central: Minor Delays · Bakerloo: Good Service"}; !slices.Equal(cd.Lines, want) {
		t.Errorf("four lines: lines %q; want %q", cd.Lines, want)
	}
	if len(cd.Rows) != 1 {
		t.Fatalf("four lines: %d rows; want 1: %+v", len(cd.Rows), cd.Rows)
	}
	checkCells(t, "four lines", cd.Rows[0].Cells, []struct{ style, color, text string }{
		{"chip", "#0098D4", ""}, {"text", "", "Vic"},
		{"chip", "#E32017", ""}, {"text", "", "Cen"},
		{"chip", "#B36305", ""}, {"text", "", "Bak"},
	})
}

// TestTubeStatusIgnoresFutureClosure (S1-2, R4.1, R9.2): the status source
// keeps only the statuses in force, by their validity periods, at the
// fetch. The hand-made testdata/tfl/tube_status_minor_delays.json is the
// recording plus a Victoria Planned Closure from 04:30 on 5 December.
//
// At the recording (2 December, 12:39:50), the closure isn't shown: Victoria
// has Good Service. Central's Minor Delays (11:22:18 to 01:29) is, as a
// disrupted line: a dashed chip and its status in tone warn; a good line's
// status is dim, as the approved mockup's board has it. On 5 December at
// noon the closure is in force, so it's Victoria's status, and Central's
// delays are over, so it has no status in force and no signal.
func TestTubeStatusIgnoresFutureClosure(t *testing.T) {
	const file = "tfl/tube_status_minor_delays.json"
	sigs := tubeStatus(t, file, tubeAt)
	if vic, ok := byKey(sigs, "tfl:status:victoria"); !ok || vic.Facts["status"] != "Good Service" || vic.Text != "" {
		t.Errorf("Victoria at the recording: %+v; want Good Service, with no text", vic)
	}
	st := newState(tubeAt)
	cd := look(t, "tfl.tube", tubeRow(t, sigs, st), st)
	if want := []string{"Victoria: Good Service · Central: Minor Delays"}; !slices.Equal(cd.Lines, want) {
		t.Errorf("lines %q; want %q", cd.Lines, want)
	}
	if len(cd.Rows) != 1 {
		t.Fatalf("%d rows; want 1: %+v", len(cd.Rows), cd.Rows)
	}
	sameCells(t, "two lines", cd.Rows[0].Cells, []kit.Cell{
		{Style: "chip", Color: "#0098D4"},
		{Style: "text", Text: "Vic", Size: "small"},
		{Style: "text", Text: "Good Service", Size: "small", Tone: "dim"},
		{Style: "chip", Color: "#E32017", Dash: true},
		{Style: "text", Text: "Cen", Size: "small"},
		{Style: "text", Text: "Minor Delays", Size: "small", Tone: "warn"},
	})

	// Three lines share the row as chip and name: a disrupted line's name
	// takes its status's tone.
	bak := kit.Signal{
		Source: "status", Kind: "tfl.status", Key: "tfl:status:bakerloo", At: tubeAt, Sensitivity: kit.Public,
		Facts: map[string]any{"line": "bakerloo", "status": "Good Service", "severity": int64(10), "order": int64(2)},
	}
	st = newState(tubeAt)
	cd = look(t, "tfl.tube", tubeRow(t, append(slices.Clone(sigs), bak), st), st)
	if len(cd.Rows) != 1 {
		t.Fatalf("three lines: %d rows; want 1: %+v", len(cd.Rows), cd.Rows)
	}
	sameCells(t, "three lines", cd.Rows[0].Cells, []kit.Cell{
		{Style: "chip", Color: "#0098D4"},
		{Style: "text", Text: "Vic", Size: "small"},
		{Style: "chip", Color: "#E32017", Dash: true},
		{Style: "text", Text: "Cen", Size: "small", Tone: "warn"},
		{Style: "chip", Color: "#B36305"},
		{Style: "text", Text: "Bak", Size: "small"},
	})

	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	sigs = tubeStatus(t, file, at)
	if keys := keysOf(sigs); !slices.Equal(keys, []string{"tfl:status:victoria"}) {
		t.Fatalf("on 5 December: signals %q; want Victoria's only", keys)
	}
	if f := sigs[0].Facts; f["status"] != "Planned Closure" || f["severity"] != int64(4) ||
		!strings.HasPrefix(sigs[0].Text, "Victoria line: Saturday 5 and Sunday 6 December") {
		t.Errorf("Victoria on 5 December: %v, %.50q; want the Planned Closure, severity 4, with TfL's reason", f, sigs[0].Text)
	}
}

// TestTubeScreenRows (S1-3, phase 2's R9.3, D35): each tube line gets a
// card on screen tube, holding a short track in the line's colour, dashed
// for a disrupted line, then its name and status; a disrupted line's card
// offers its notice. From the hand-made Minor Delays fixture at the
// recording: Central is disrupted, Victoria isn't.
//
// The cells are the approved mockup's tube screen, as
// testdata/screens/tube.ndjson has it: a 3-dot track with ticks at 0.2727
// and 0.6818 (the mockup's x 8 and 17 on its line from 2 to 24), the name,
// a warn icon for a disrupted line, and the status as a time cell, dim or
// warn; the title "tube · your lines".
func TestTubeScreenRows(t *testing.T) {
	sigs := tubeStatus(t, "tfl/tube_status_minor_delays.json", tubeAt)
	st := newState(tubeAt)
	tube := processor(t, "tfl.tube", kit.Params{"use": "tfl.tube", "from": "status"})
	byID := map[string]kit.Candidate{}
	for _, s := range sigs {
		st.put(s)
		_, cands, err := tube.Process(context.Background(), s, st)
		if err != nil {
			t.Fatalf("%s: %v", s.Key, err)
		}
		for _, c := range cands {
			byID[c.Key] = c
		}
	}

	ticks := []kit.Mark{{At: 0.2727, Kind: "tick"}, {At: 0.6818, Kind: "tick"}}
	for _, tc := range []struct {
		line, name, status, colour string
		disrupted                  bool
	}{
		{"victoria", "Victoria", "Good Service", "#0098D4", false},
		{"central", "Central", "Minor Delays", "#E32017", true},
	} {
		c, ok := byID["tfl:status:"+tc.line]
		if !ok {
			t.Errorf("%s: no card; candidates %q", tc.line, slices.Sorted(maps.Keys(byID)))
			continue
		}
		if c.Template != "tfl.tube_line" || c.Source != "status" || c.Class != kit.Show {
			t.Errorf("%s: template %q, source %q, class %v; want tfl.tube_line, status, show", tc.line, c.Template, c.Source, c.Class)
		}
		cd := look(t, "tfl.tube_line", c, st)
		if cd.Screen != "tube" || cd.Title != "tube · your lines" || !slices.Equal(cd.Lines, []string{tc.name + ": " + tc.status}) {
			t.Errorf("%s: screen %q, title %q, lines %q; want tube, \"tube · your lines\", %q", tc.line, cd.Screen, cd.Title, cd.Lines, tc.name+": "+tc.status)
		}
		if len(cd.Rows) != 1 || len(cd.Rows[0].Cells) == 0 || cd.Rows[0].Cells[0].Track == nil {
			t.Fatalf("%s: rows %+v; want one row, a track first", tc.line, cd.Rows)
		}
		cells := cd.Rows[0].Cells
		seg := kit.Seg{To: 1, W: 3, Color: tc.colour}
		tone, status := "dim", []kit.Cell{{Style: "time", Text: tc.status, Tone: "dim"}}
		var actions []kit.Action
		if tc.disrupted {
			seg.Kind, tone = "dash", "warn"
			status = []kit.Cell{{Style: "icon", Icon: "warn", Tone: "warn"}, {Style: "time", Text: tc.status, Tone: tone}}
			actions = []kit.Action{{ID: "notice", Verb: kit.VerbAct, Label: "Notice"}}
		}
		if tr := cells[0].Track; len(tr.Segs) != 1 || tr.Segs[0] != seg || !slices.Equal(tr.Marks, ticks) {
			t.Errorf("%s: track %+v; want %+v with ticks %+v", tc.line, *tr, seg, ticks)
		}
		sameCells(t, tc.line, cells[1:], append([]kit.Cell{{Style: "text", Text: tc.name}}, status...))
		if !slices.Equal(cd.Actions, actions) {
			t.Errorf("%s: actions %+v; want %+v", tc.line, cd.Actions, actions)
		}
	}
}

// TestTubeLinesCarryTheProfilesOrder (S1-3, through the pipeline with the
// app's tfl.tube; phase 2's R9.3, ADR 0021's decision 3; F10, the owner's
// checkpoint, 11.2's C15): each tube line's card on the tube screen carries
// its line's place in the profile's tube_lines, from 1, as its order, so
// the bar keeps the screen's rows in the profile's order whatever order the
// cards come in. Saving a third line showed two rows, in the order their
// cards came.
//
// The profile's tube_lines are victoria and central (TfL's recorded answer
// gives Central first), then bakerloo; its status is made by hand, as TfL's
// status gives it and the status source orders it, after the recorded two.
// The signals go to the pipeline in the reverse of the profile's order:
// Bakerloo's, Central's, Victoria's.
func TestTubeLinesCarryTheProfilesOrder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	profile := append(slices.Clone(tubeLines), "bakerloo")
	sigs := tubeStatus(t, "tfl/tube_status.json", tubeAt)
	sigs = append(sigs, kit.Signal{
		Source: "status", Kind: "tfl.status", Key: "tfl:status:bakerloo", At: tubeAt, Sensitivity: kit.Public,
		Facts: map[string]any{"line": "bakerloo", "status": "Good Service", "severity": int64(10),
			"order": int64(slices.Index(profile, "bakerloo"))},
	})
	reg := registry(t)
	f, ok := reg.Processor("tfl.tube")
	if !ok {
		t.Fatal("no processor tfl.tube")
	}
	tube, err := f(kit.Params{"use": "tfl.tube", "from": "status"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := pipeline.New(pipeline.App{
		Registry:   reg,
		Processors: []pipeline.Processor{{From: "status", Processor: tube}},
	}, &fixedClock{now: tubeAt})
	if err != nil {
		t.Fatal(err)
	}
	var events []pipeline.Event
	for i := len(profile) - 1; i >= 0; i-- {
		s, ok := byKey(sigs, "tfl:status:"+profile[i].(string))
		if !ok {
			t.Fatalf("no status signal for %s: %q", profile[i], keysOf(sigs))
		}
		s.Expires = tubeAt.Add(time.Minute)
		events = append(events, pipeline.Event{Signal: &s})
	}
	outs, err := p.Feed(context.Background(), events...)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, o := range outs {
		if o.Card != nil && o.Card.Screen == "tube" {
			got[o.Card.ID] = o.Card.Wire().Order
		}
	}
	if len(got) != len(profile) {
		t.Errorf("the tube screen's cards and their orders are %v; want one for each of %q", got, profile)
	}
	for i, line := range profile {
		id := "tfl:status:" + line.(string)
		if o, ok := got[id]; !ok || o != i+1 {
			t.Errorf("%s's order is %d (sent %v); want %d, its place in the profile's tube_lines %q", id, o, ok, i+1, profile)
		}
	}
}

// TestTubeRowFollowsTubeOnBoard (S1-3, phase 2's R9.2): the board's tube
// row sums the lines up only where [display] tube_on_board is true, which
// tfl.tube takes as leave_by does, false unless set. Without it, tfl.tube
// proposes only the tube screen's line cards, keyed as their signals, and
// leave_by keeps all three rows for buses. From the recorded status:
// Victoria's and Central's.
func TestTubeRowFollowsTubeOnBoard(t *testing.T) {
	sigs := tubeStatus(t, "tfl/tube_status.json", tubeAt)
	lines := []string{"tfl:status:central", "tfl:status:victoria"}
	for _, tc := range []struct {
		what  string
		extra kit.Params
		want  []string
	}{
		{"tube_on_board = false", kit.Params{"tube_on_board": false}, lines},
		{"no tube_on_board", nil, lines},
		{"tube_on_board = true", kit.Params{"tube_on_board": true}, append(slices.Clone(lines), "tfl:tube")},
	} {
		p := kit.Params{"use": "tfl.tube", "from": "status"}
		maps.Copy(p, tc.extra)
		tube := processor(t, "tfl.tube", p)
		st := newState(tubeAt)
		keys := map[string]bool{}
		for _, s := range sigs {
			st.put(s)
			_, cands, err := tube.Process(context.Background(), s, st)
			if err != nil {
				t.Fatalf("%s: %s: %v", tc.what, s.Key, err)
			}
			for _, c := range cands {
				keys[c.Key] = true
				if c.Key != "tfl:tube" && c.Template != "tfl.tube_line" {
					t.Errorf("%s: %s has template %q; want tfl.tube_line", tc.what, c.Key, c.Template)
				}
			}
		}
		if got := slices.Sorted(maps.Keys(keys)); !slices.Equal(got, tc.want) {
			t.Errorf("%s: tfl.tube proposed %q; want %q", tc.what, got, tc.want)
		}
	}
}

// sameCells checks cells are want, field by field.
func sameCells(t *testing.T, what string, cells, want []kit.Cell) {
	t.Helper()
	if len(cells) != len(want) {
		t.Fatalf("%s: %d cells; want %d: %+v", what, len(cells), len(want), cells)
	}
	for i := range want {
		if cells[i] != want[i] {
			t.Errorf("%s: cell %d: %+v; want %+v", what, i, cells[i], want[i])
		}
	}
}

// checkCells checks each of cells has want's style, colour and text.
func checkCells(t *testing.T, what string, cells []kit.Cell, want []struct{ style, color, text string }) {
	t.Helper()
	if len(cells) != len(want) {
		t.Fatalf("%s: %d cells; want %d: %+v", what, len(cells), len(want), cells)
	}
	for i, w := range want {
		if c := cells[i]; c.Style != w.style || c.Color != w.color || c.Text != w.text {
			t.Errorf("%s: cell %d: %+v; want style %s, colour %q, text %q", what, i, c, w.style, w.color, w.text)
		}
	}
}
