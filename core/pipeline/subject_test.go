package pipeline_test

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit"
)

// slotted is a test processor whose candidates are keyed by a place,
// test:slot:1, as phase 2's board rows are, with the signal's key as their
// subject: what the card is about.
type slotted struct{ passThrough }

func (s slotted) Process(ctx context.Context, sig kit.Signal, st kit.State) ([]kit.Signal, []kit.Candidate, error) {
	_, cands, err := s.passThrough.Process(ctx, sig, st)
	for i := range cands {
		cands[i].Key, cands[i].Subject = "test:slot:1", sig.Key
	}
	return nil, cands, err
}

// TestAckKeepsTheSubjectOff (S1-4, R4.8, ADR 0020's decision 2; the move,
// with phase 2's rows keyed by place, ADR 0012): ack on a card whose key is
// a place clears it and keeps its subject off, not the place: thing 1 in
// the slot stays off at the next poll, and thing 2 in the same slot shows.
// A reload (phase 2's R12.9) keeps the dismissal and a snooze.
func TestAckKeepsTheSubjectOff(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	app := pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "arrivals", Processor: slotted{passThrough{template: "test.line"}}}},
		Expire:     map[string]time.Duration{"arrivals": 60 * time.Second, "default": 15 * time.Minute},
		Policy:     map[kit.Class][]string{kit.Interrupt: {`c.source == "arrivals"`}},
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	poll := func(at time.Duration, id string) []pipeline.Out {
		clk.set(t0.Add(at))
		return feed(t, p, signalEvent(thing("arrivals", id, 7, t0.Add(at), time.Time{})))
	}
	if got := poll(0, "1"); len(got) != 1 || got[0].Card == nil || got[0].Card.ID != "test:slot:1" {
		t.Fatalf("the first poll gave %s; want thing 1's card in the slot", show(got))
	}
	clk.set(t0.Add(5 * time.Second))
	want := []pipeline.Out{{Clear: "test:slot:1"}}
	if got := feed(t, p, verbEvent(kit.Verb{Verb: kit.VerbAck, Card: "test:slot:1"})); !reflect.DeepEqual(got, want) {
		t.Errorf("ack gave %s; want %s", show(got), show(want))
	}
	if got := poll(30*time.Second, "1"); len(got) != 0 {
		t.Errorf("thing 1 again, after ack, gave %s; want nothing", show(got))
	}
	got := poll(35*time.Second, "2")
	if len(got) != 1 || got[0].Card == nil || got[0].Card.ID != "test:slot:1" || got[0].Card.Lines[0] != "Thing 2 due 7" {
		t.Errorf("thing 2 in the slot gave %s; want its card: the dismissal is thing 1's, not the slot's", show(got))
	}

	// A reload keeps the owner's presses: the dismissal and a snooze.
	feed(t, p, verbEvent(kit.Verb{Verb: kit.VerbSnooze, Mins: 30}))
	if _, err := p.Reload(app); err != nil {
		t.Fatal(err)
	}
	if got := poll(40*time.Second, "1"); len(got) != 0 {
		t.Errorf("thing 1 after a reload gave %s; want nothing, still dismissed", show(got))
	}
	got = poll(45*time.Second, "3")
	if len(got) != 1 || got[0].Card == nil || got[0].Card.Class != kit.Interrupt || got[0].Card.Tone != "" {
		t.Errorf("thing 3 after a reload, snoozed, gave %s; want an interrupt with no tone", show(got))
	}
	if until := p.SnoozedUntil(); !until.Equal(t0.Add(35*time.Second + 30*time.Minute)) {
		t.Errorf("after a reload the snooze ends at %v; want 30 min after it was asked", until)
	}
}
