package pipeline_test

import (
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit"
)

// TestDemotedCardIsCleared is the code review's C27: a card that went to
// the bar at show, then routed below it under the same ID (by the policy,
// as when triage judges a notice again), is cleared from the bar. serve
// sends only show and above, so without the clear the bar keeps the old
// card until it expires. One that was never shown isn't cleared.
func TestDemotedCardIsCleared(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
		Policy:     map[kit.Class][]string{kit.Log: {`c.facts.due > 5`}},
	}
	p, err := pipeline.New(app, newClock(t0))
	if err != nil {
		t.Fatal(err)
	}
	b := board{}
	shown := func(outs []pipeline.Out) {
		for _, o := range outs {
			if o.Card != nil && o.Card.Class < kit.Show {
				continue // serve logs it: the bar never gets it
			}
			b.apply([]pipeline.Out{o})
		}
	}
	end := t0.Add(10 * time.Minute)
	shown(feed(t, p, signalEvent(thing("src", "1", 2, t0, end))))
	if _, ok := b["test:thing:1"]; !ok {
		t.Fatalf("due 2 isn't on the bar: %v", b)
	}
	got := feed(t, p, signalEvent(thing("src", "1", 9, t0, end)))
	shown(got)
	if cd, ok := b["test:thing:1"]; ok {
		t.Errorf("routed to log, the card stays on the bar as %+v; the pipeline gave %s", cd, show(got))
	}
	got = feed(t, p, signalEvent(thing("src", "2", 9, t0, end)))
	for _, o := range got {
		if o.Clear != "" {
			t.Errorf("a card never shown was cleared: %s", show(got))
		}
	}
}
