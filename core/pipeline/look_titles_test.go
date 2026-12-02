package pipeline_test

import (
	"context"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// A long title, a long model id, or a long app name, 45 characters: more
// than a title or a note holds (MaxText, 40). Its cut is its first 39
// characters and "…", worked by hand.
const (
	longName    = "claude-opus-4-8-with-a-very-long-model-id-x"
	longNameCut = "claude-opus-4-8-with-a-very-long-model-…"
)

// titledCarder is a test carder that gives its card a title as long as
// longName, as an app's long name would make one.
type titledCarder struct{}

func (titledCarder) Type() string { return kit.CardBoard }
func (titledCarder) Render(kit.Candidate, kit.State) ([]string, error) {
	return []string{"a line"}, nil
}
func (titledCarder) Card(kit.Candidate, kit.State) (kit.Card, error) {
	return kit.Card{Type: kit.CardBoard, Lines: []string{"a line"}, Title: longName + "xx"}, nil
}

// longModelOp is a test op whose model has a long id.
type longModelOp struct{}

func (longModelOp) Run(context.Context, kit.Candidate, kit.State, time.Time) (pipeline.OpResult, error) {
	return pipeline.OpResult{Lines: []string{"All running to time"}, Model: longName + "xx"}, nil
}

// TestLookCutsATitleAndANote (S1-3, through the pipeline; the pre-board
// review's P4): a title over MaxText characters, from a carder or from the
// session's own cards (the off card's "start <app> for"), and a note over
// it, an op's "triaged by <a long model id>", are cut with "…" like a row's
// text, so each card goes out. Before, the protocol refused the card and the
// bar never showed it.
func TestLookCutsATitleAndANote(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for s, n := range map[string]int{longName: 43, longNameCut: protocol.MaxText} {
		if got := utf8.RuneCountInString(s); got != n {
			t.Fatalf("the test's %q is %d characters; want %d", s, got, n)
		}
	}
	clk := newClock(t0)
	reg := registry()
	reg.AddTemplate("test.titled", titledCarder{})
	sess := session.New(sessionConfig, clk.Now) // never started: the app is off
	app := pipeline.App{
		Registry: reg,
		Processors: []pipeline.Processor{
			{From: "titled", Processor: passThrough{template: "test.titled"}},
			{From: "noted", Processor: passThrough{template: "test.line", op: "brief"}},
		},
		Ops:     map[string]pipeline.Op{"brief": longModelOp{}},
		Session: sess,
		OffCard: func(now time.Time) kit.Card {
			return kit.Card{
				ID: "session:off", Type: kit.CardNotice, Class: kit.Show, Lines: []string{"off"},
				Title: "start " + longName + " for", Expires: now.Add(24 * time.Hour),
			}
		},
		SessionCards: func(now time.Time) []kit.Card {
			return []kit.Card{{
				ID: "session:strip", Type: kit.CardNotice, Class: kit.Show, Lines: []string{"on"},
				Title: longName + "xx", Expires: now.Add(time.Hour),
			}}
		},
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	check := func(what string, cd kit.Card, title, note string) {
		t.Helper()
		if _, err := protocol.Encode(protocol.CardMsg{Card: cd.Wire()}); err != nil {
			t.Errorf("%s: the card doesn't go out: %v", what, err)
		}
		if title != "" && cd.Title != title {
			t.Errorf("%s: title %q; want %q", what, cd.Title, title)
		}
		if note != "" && cd.Note != note {
			t.Errorf("%s: note %q; want %q", what, cd.Note, note)
		}
	}
	off, ok := cardIn(feed(t, p, tick()), "session:off")
	if !ok {
		t.Fatal("the off app gave no off card")
	}
	check("the off card", off, "start claude-opus-4-8-with-a-very-long-…", "")

	if err := sess.Start(0); err != nil {
		t.Fatal(err)
	}
	strip, ok := cardIn(feed(t, p, tick()), "session:strip")
	if !ok {
		t.Fatal("the running app gave no session card")
	}
	check("the session's card", strip, longNameCut, "")

	got := feed(t, p,
		signalEvent(kit.Signal{ID: "a", Source: "titled", Kind: "test.thing", Key: "test:titled:1", At: t0,
			Expires: t0.Add(10 * time.Minute), Sensitivity: kit.Public, Facts: map[string]any{}}),
		signalEvent(kit.Signal{ID: "b", Source: "noted", Kind: "test.thing", Key: "test:noted:1", At: t0,
			Expires: t0.Add(10 * time.Minute), Sensitivity: kit.Public, Facts: map[string]any{"name": "N", "due": 1}}),
	)
	titled, ok := cardIn(got, "test:titled:1")
	if !ok {
		t.Fatalf("the titled signal gave %s; want its card", show(got))
	}
	check("a carder's card", titled, longNameCut, "")
	noted, ok := cardIn(got, "test:noted:1")
	if !ok {
		t.Fatalf("the noted signal gave %s; want its card", show(got))
	}
	check("an op's card", noted, "", "brief by claude-opus-4-8-with-a-very-lo…")
}
