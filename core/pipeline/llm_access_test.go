package pipeline_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit"
)

// TestDeniedSourceRunsNoOp is the security review's S2: a source with
// llm = "deny" never has its text sent to an op, and one without
// triage = true never to triage (R2.8, R5.1). Its candidate's card is
// worded by its template and marked as one (R8.6), as when an op fails.
func TestDeniedSourceRunsNoOp(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	fake := script(t, severeScript)
	fake.Strict(t)
	triaged := passThrough{template: "test.line", op: "triage"}
	app := pipeline.App{
		Registry: registry(),
		Processors: []pipeline.Processor{
			{From: "private", Processor: triaged},
			{From: "untriaged", Processor: triaged},
			{From: "notices", Processor: triaged},
		},
		Ops: map[string]pipeline.Op{"triage": modelOp{"triage", fake}},
		LLM: map[string]pipeline.SourceLLM{
			"private":   {Deny: true, Triage: true},
			"untriaged": {},
			"notices":   {Triage: true},
		},
	}
	p, err := pipeline.New(app, newClock(t0))
	if err != nil {
		t.Fatal(err)
	}

	for _, src := range []string{"private", "untriaged"} {
		got := feed(t, p, signalEvent(notice(src, src, t0)))
		want := []pipeline.Out{{Card: &kit.Card{
			ID: "test:notice:" + src, Type: kit.CardBoard, Class: kit.Show,
			Lines: []string{"Route 1 due 0"}, Template: true, Expires: t0.Add(10 * time.Minute),
			Note: "template",
		}}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("a candidate naming triage from %q gave %s\nwant its template's card, marked: %s", src, show(got), show(want))
		}
	}
	if calls := fake.Calls(); len(calls) != 0 {
		t.Errorf("the model was called %d times for the denied sources; want none: their text went to the LLM API", len(calls))
	}

	// A source that may: triaged as before.
	got := feed(t, p, signalEvent(notice("notices", "3", t0)))
	if len(got) != 1 || got[0].Card == nil || got[0].Card.Template || got[0].Card.Note != "triaged by test-model" {
		t.Errorf("a candidate from a source with triage = true gave %s; want the op's card", show(got))
	}
	if n := len(fake.Calls()); n != 1 {
		t.Errorf("the model was called %d times; want 1, for the source that may", n)
	}
}
