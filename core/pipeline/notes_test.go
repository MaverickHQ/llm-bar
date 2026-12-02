package pipeline_test

import (
	"testing"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/kit"
)

// TestOpCardsCarryANote (phase 2's R9.5, R7.4, S1-4, fakellm): an op card's
// note names who wrote it. A triaged notice's says "triaged by <model>" and
// a brief's "brief by <model>", with the model the op asked. A card its
// template worded, after the model refused, says "template".
func TestOpCardsCarryANote(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	refusedNotice := notice("notices", "R", t0)
	refusedNotice.Text = "Route 1 is closed."
	refused := fakellm.InputSHA256(modelOp{name: "triage"}.request(kit.Candidate{Text: refusedNotice.Text}))
	fake := script(t, `{"op": "triage", "input_sha256": "`+refused+`", "refusal": true}`+"\n"+severeScript+"\n"+
		`{"op": "brief", "input_sha256": "*", "output": {"line": "All running to time"}}`)
	fake.Strict(t)
	app := pipeline.App{
		Registry: registry(),
		Processors: []pipeline.Processor{
			{From: "notices", Processor: passThrough{template: "test.line", op: "triage"}},
			{From: "briefs", Processor: passThrough{template: "test.line", op: "brief"}},
		},
		Ops: map[string]pipeline.Op{"triage": modelOp{"triage", fake}, "brief": modelOp{"brief", fake}},
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	b := board{}
	b.apply(feed(t, p,
		signalEvent(notice("notices", "A", t0)),
		signalEvent(refusedNotice),
		signalEvent(notice("briefs", "M", t0)),
	))
	for id, want := range map[string]string{
		"test:notice:A": "triaged by test-model",
		"test:notice:M": "brief by test-model",
		"test:notice:R": "template",
	} {
		if cd, ok := b[id]; !ok || cd.Note != want {
			t.Errorf("card %s is %+v; want it with the note %q", id, cd, want)
		}
	}
}
