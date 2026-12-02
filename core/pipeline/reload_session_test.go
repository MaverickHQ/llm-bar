package pipeline_test

import (
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/kit"
	controls "github.com/MaverickHQ/llm-bar/packs/session"
)

// TestReloadRemakesTheOffCard (S1-4, R12.9, R7.8; the pre-board review's
// RV2): on Monday 2 November 2026 at 07:42, with the app off and nothing
// planned, the off card has no "next" row. The owner plans Tuesdays at 07:30
// on the setup page and saves, and serve reloads. The reload gives the off
// card again, with the mockup's row "next: tue 07:30"
// (testdata/screens/off.ndjson), not up to 24 h later.
func TestReloadRemakesTheOffCard(t *testing.T) {
	clk := newClock(time.Time{})
	clk.set(sessionStart.Add(27 * time.Minute)) // 07:42
	offApp := func(cfg session.Config) pipeline.App {
		sess := session.New(cfg, clk.Now)
		return pipeline.App{
			Registry:   registry(),
			Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
			Session:    sess,
			OffCard: (&controls.Controls{
				App: "app", Choices: cfg.Choices, Default: cfg.Default, Step: cfg.Step,
				Location: time.UTC, Session: sess,
			}).OffCard,
		}
	}
	p, err := pipeline.New(offApp(sessionConfig), clk)
	if err != nil {
		t.Fatal(err)
	}
	first, ok := cardIn(feed(t, p, tick()), controls.OffID)
	if !ok {
		t.Fatal("with the app off, a tick gave no off card")
	}
	if text := rowsText(first); strings.Contains(text, "next:") {
		t.Fatalf("with nothing planned, the off card says %q; want no next row", text)
	}

	tue, err := session.ParseSlot(kit.Params{"days": "Tue", "at": "07:30", "for": "90m"})
	if err != nil {
		t.Fatal(err)
	}
	planned := sessionConfig
	planned.Schedule, planned.Location = []session.Slot{tue}, time.UTC
	outs, err := p.Reload(offApp(planned))
	if err != nil {
		t.Fatal(err)
	}
	got, ok := cardIn(outs, controls.OffID)
	if !ok {
		t.Fatalf("the reload gave %s; want the off card again", show(outs))
	}
	if text := rowsText(got); !strings.Contains(text, "next: tue 07:30") {
		t.Errorf("after the reload, the off card says %q; want a row \"next: tue 07:30\"", text)
	}
}

// rowsText is the text of every cell of c's rows, one line.
func rowsText(c kit.Card) string {
	var parts []string
	for _, r := range c.Rows {
		for _, cell := range r.Cells {
			parts = append(parts, cell.Text)
		}
	}
	return strings.Join(parts, " | ")
}

// TestReloadWithoutWarningClearsIt (S1-4, R1.5, R12.5; the pre-board
// review's A4): the 07:15 to 08:45 session shows its warning at 08:35. The
// owner turns the warning off on the setup page and saves, and serve reloads
// with an app that has no warning. The reload clears the card, so it isn't
// left up with an OK that does nothing.
func TestReloadWithoutWarningClearsIt(t *testing.T) {
	clk := newClock(time.Time{})
	p, sess := sessionPipeline(t, clk)
	clk.set(sessionEnds.Add(-10 * time.Minute))
	if got := feed(t, p, tick()); !has(got, session.WarnID, false) {
		t.Fatalf("at 08:35, a tick gave %s; want the warning", show(got))
	}
	app := pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
		Location:   london(t),
		Session:    sess,
		OffCard:    controlsFor(sess).OffCard,
	}
	outs, err := p.Reload(app)
	if err != nil {
		t.Fatal(err)
	}
	if !has(outs, session.WarnID, true) {
		t.Errorf("a reload with no warning gave %s; want session:warn cleared", show(outs))
	}
	if got := feed(t, p, tick()); has(got, session.WarnID, false) {
		t.Errorf("after the reload, a tick gave %s; want no warning", show(got))
	}
}
