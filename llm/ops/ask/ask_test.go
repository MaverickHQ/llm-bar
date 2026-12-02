package ask_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/llm"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
	"github.com/MaverickHQ/llm-bar/llm/ledger"
	"github.com/MaverickHQ/llm-bar/llm/ops"
	"github.com/MaverickHQ/llm-bar/llm/ops/ask"
)

// at is the recording's time, 2026-10-31 23:14:01 UTC.
var at = time.Date(2026, 10, 31, 23, 14, 1, 0, time.UTC)

// recorded453s are the 453 entries of recorded arrivals_1.json (task 1.3),
// as JSON: what a read-only arrivals tool would return. Due in 117, 484, 716
// and 1149 s. The fixture's path names its pack, so it's found by pattern:
// the llm tree never names a domain (R10.1).
func recorded453s(t *testing.T) json.RawMessage {
	t.Helper()
	paths, err := filepath.Glob("../../../testdata/*/arrivals_1.json")
	if err != nil || len(paths) != 1 {
		t.Fatalf("recorded arrivals: %v, %v; want one file", paths, err)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	var all []map[string]any
	if err := json.Unmarshal(data, &all); err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, a := range all {
		if a["lineName"] == "453" {
			out = append(out, map[string]any{
				"vehicleId": a["vehicleId"], "lineName": a["lineName"], "destinationName": a["destinationName"],
				"timeToStation": a["timeToStation"], "expectedArrival": a["expectedArrival"],
			})
		}
	}
	data, err = json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// tool is a read-only tool for ask that returns a fixed result and records
// its calls: a test tool, as core's tests use test processors.
type tool struct {
	name   string
	result json.RawMessage

	mu    sync.Mutex
	calls []json.RawMessage
}

func (t *tool) Name() string { return t.name }
func (t *tool) Schema() json.RawMessage {
	return json.RawMessage(`{"type":"object","properties":{"stop":{"type":"string"}},"required":["stop"],"additionalProperties":false}`)
}
func (t *tool) Call(ctx context.Context, in json.RawMessage) (json.RawMessage, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.calls = append(t.calls, in)
	return t.result, nil
}

func (t *tool) Calls() []json.RawMessage {
	t.mu.Lock()
	defer t.mu.Unlock()
	return append([]json.RawMessage(nil), t.calls...)
}

// turns answers an ask's call i from script i. fakellm keys a line on the
// hash of the whole request, and an ask's turns differ only by what the op
// appends, so each turn has its own script with one "*" line; every call is
// still answered and recorded by fakellm.
type turns struct {
	mu      sync.Mutex
	scripts []*fakellm.Fake
	n       int
}

func newTurns(t *testing.T, lines ...string) *turns {
	t.Helper()
	ts := &turns{}
	for _, l := range lines {
		f, err := fakellm.Parse(strings.NewReader(l))
		if err != nil {
			t.Fatal(err)
		}
		f.Strict(t)
		ts.scripts = append(ts.scripts, f)
	}
	return ts
}

func (ts *turns) Do(ctx context.Context, req llm.Request) (llm.Response, error) {
	ts.mu.Lock()
	i := min(ts.n, len(ts.scripts)-1)
	ts.n++
	ts.mu.Unlock()
	return ts.scripts[i].Do(ctx, req)
}

// Requests are the calls made, oldest first.
func (ts *turns) Requests() []llm.Request {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	var out []llm.Request
	for _, f := range ts.scripts {
		for _, c := range f.Calls() {
			out = append(out, c.Request)
		}
	}
	return out
}

func newOp(client llm.Client, tools ...*tool) *ask.Op {
	cfg := ask.Config{
		Client: client,
		Model:  "claude-opus-5-5",
		Effort: "medium",
		Profile: ops.Profile{
			Timezone:  "Europe/London",
			Lines:     []string{"453", "88"},
			Stop:      "Oxford Circus Stn / Regent St",
			Direction: "towards Marylebone",
		},
	}
	for _, t := range tools {
		cfg.Tools = append(cfg.Tools, t)
	}
	return ask.New(cfg)
}

const toolUse = `{"op":"ask","input_sha256":"*","tool_use":[{"name":"arrivals","input":{"stop":"490000173RC"}}]}`

// TestAskUnderstoodFirst checks R7.1 and R7.2 (S1-5): ask calls a tool the
// model asks for, sends the model its result, and answers in lines whose
// first begins with what was understood. Every number in the answer is in
// the tool's result: 453, and 2 and 8 minutes from 117 s and 484 s. When
// the model's first line already begins with it, it isn't said twice.
func TestAskUnderstoodFirst(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	for _, answer := range []string{
		`{"understood":"To Marylebone:","lines":["453 in 2 and 8 min"]}`,
		`{"understood":"To Marylebone:","lines":["To Marylebone: 453 in 2 and 8 min"]}`,
	} {
		arrivals := &tool{name: "arrivals", result: recorded453s(t)}
		client := newTurns(t, toolUse, `{"op":"ask","input_sha256":"*","output":`+answer+`}`)

		out, fb := newOp(client, arrivals).Run(context.Background(), ask.Input{Question: "When's the next 453 to Marylebone?", Now: at})

		if fb != nil {
			t.Fatalf("%s: fell back: %v", answer, fb)
		}
		want := []string{"To Marylebone: 453 in 2 and 8 min"}
		if out.Understood != "To Marylebone:" || strings.Join(out.Lines, "|") != strings.Join(want, "|") {
			t.Errorf("%s: gave %+v; want understood %q and lines %q", answer, out, "To Marylebone:", want)
		}
		if c := arrivals.Calls(); len(c) != 1 || string(c[0]) != `{"stop":"490000173RC"}` {
			t.Errorf("%s: the tool's calls are %s; want one, with the model's input", answer, c)
		}
		reqs := client.Requests()
		if len(reqs) != 2 {
			t.Fatalf("%s: %d calls to the model; want 2", answer, len(reqs))
		}
		if q := reqs[0].Messages[0].Text; !strings.Contains(q, "When's the next 453 to Marylebone?") {
			t.Errorf("%s: the first request doesn't hold the question: %q", answer, q)
		}
		if len(reqs[0].Tools) != 1 || reqs[0].Tools[0].Name != "arrivals" {
			t.Errorf("%s: the first request offers tools %+v; want arrivals", answer, reqs[0].Tools)
		}
		last := reqs[1].Messages[len(reqs[1].Messages)-1]
		if len(last.ToolResults) != 1 || !strings.Contains(last.ToolResults[0].Content, "LTZ1294") {
			t.Errorf("%s: the second request's last message isn't the tool's result: %+v", answer, last)
		}
	}
}

// TestAskStopsAfterFourToolCalls checks R7.1's limit (S1-5): ask makes at
// most 4 tool calls. A model that asks for the tool every turn gets it 4
// times; its 5th ask isn't run, and the op falls back. A model that asks
// for 3 at a time gets the first 3, and not the next 3, which would make 6.
// The context's second is only so that an op without the limit fails
// rather than hangs.
func TestAskStopsAfterFourToolCalls(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	for _, c := range []struct {
		script     string
		toolCalls  int
		modelCalls int
	}{
		{toolUse, 4, 5},
		{`{"op":"ask","input_sha256":"*","tool_use":[{"name":"arrivals","input":{"stop":"490000173RC"}},{"name":"arrivals","input":{"stop":"490000173RC"}},{"name":"arrivals","input":{"stop":"490000173RC"}}]}`, 3, 2},
	} {
		arrivals := &tool{name: "arrivals", result: recorded453s(t)}
		client := newTurns(t, c.script)
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)

		out, fb := newOp(client, arrivals).Run(ctx, ask.Input{Question: "When's the next 453 to Marylebone?", Now: at})
		cancel()

		if n := len(arrivals.Calls()); n != c.toolCalls {
			t.Errorf("the tool was called %d times; want %d", n, c.toolCalls)
		}
		if n := len(client.Requests()); n != c.modelCalls {
			t.Errorf("the model was called %d times; want %d", n, c.modelCalls)
		}
		if fb == nil || fb.Reason != ops.ReasonTools {
			t.Errorf("gave %+v, fallback %v; want a fallback for the tool calls", out, fb)
		}
	}
}

// TestAskGuardsFallBack checks ask's other guards (R8.2, R8.3, R7.1, S1-5),
// added by the lane's review: a refusal, an answer outside ask's schema
// (design §Op schemas: understood, and 1 or 2 lines), and a line too long
// for the caps each give the reply "Can't answer that from live data". Fit
// counts the understood prefix: with caps of [38,38], "Here: " and a
// 32-character line make 38 and are shown, and 33 make 39 and fall back.
// None of the answers has a number, so grounding passes without tools.
func TestAskGuardsFallBack(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	for _, c := range []struct {
		name   string
		script string
		reason ops.Reason // "": shown
		lines  []string
	}{
		{"a refusal", `{"op":"ask","input_sha256":"*","refusal":true}`, ops.ReasonRefusal, nil},
		{"3 lines", `{"op":"ask","input_sha256":"*","output":{"understood":"Here:","lines":["One","Two","Three"]}}`, ops.ReasonSchema, nil},
		{"no understood", `{"op":"ask","input_sha256":"*","output":{"lines":["Nothing is due"]}}`, ops.ReasonSchema, nil},
		{"38 characters", `{"op":"ask","input_sha256":"*","output":{"understood":"Here:","lines":["Nothing is due at the stop today"]}}`, "", []string{"Here: Nothing is due at the stop today"}},
		{"39 characters", `{"op":"ask","input_sha256":"*","output":{"understood":"Here:","lines":["Nothing is due at the stop today."]}}`, ops.ReasonFit, nil},
	} {
		client := newTurns(t, c.script)

		out, fb := newOp(client).Run(context.Background(), ask.Input{Question: "Anything due?", Caps: protocol.Caps{Chars: []int{38, 38}}, Now: at})

		switch {
		case c.reason == "" && (fb != nil || strings.Join(out.Lines, "|") != strings.Join(c.lines, "|")):
			t.Errorf("%s: gave %q, fallback %v; want %q shown", c.name, out.Lines, fb, c.lines)
		case c.reason != "" && (fb == nil || fb.Reason != c.reason):
			t.Errorf("%s: gave %q, fallback %v; want a %s fallback", c.name, out.Lines, fb, c.reason)
		case c.reason != "" && (len(out.Lines) != 1 || out.Lines[0] != ask.CantAnswer):
			t.Errorf("%s: the reply is %q; want %q", c.name, out.Lines, ask.CantAnswer)
		}
		if n := len(client.Requests()); n != 1 {
			t.Errorf("%s: %d calls to the model; want 1", c.name, n)
		}
	}
}

// TestAskUngroundedReply checks R7.3 (S1-5): an answer that fails grounding
// is replaced by "Can't answer that from live data", and the rejected
// answer comes back with the fallback for the log. No 4 is in the tool's
// result: its numbers are 453, the vehicles' 1292, 1294, 1849 and 1881,
// 117, 484, 716 and 1149 s (so 1, 2, 8, 9, 11, 12, 19 and 20 min), and the
// digits of its timestamps.
func TestAskUngroundedReply(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	arrivals := &tool{name: "arrivals", result: recorded453s(t)}
	client := newTurns(t, toolUse, `{"op":"ask","input_sha256":"*","output":{"understood":"To Marylebone:","lines":["453 in 4 min"]}}`)

	out, fb := newOp(client, arrivals).Run(context.Background(), ask.Input{Question: "When's the next 453 to Marylebone?", Now: at})

	if fb == nil || fb.Reason != ops.ReasonGrounding {
		t.Fatalf("gave %+v, fallback %v; want a grounding fallback", out, fb)
	}
	if want := []string{"Can't answer that from live data"}; len(out.Lines) != 1 || out.Lines[0] != want[0] {
		t.Errorf("the reply is %q; want %q", out.Lines, want)
	}
	if !strings.Contains(string(fb.Rejected), "453 in 4 min") {
		t.Errorf("the fallback's rejected answer is %q; want the model's answer, for the log", fb.Rejected)
	}
}

// stalled is a client at the LLM boundary that never answers: it waits
// until the call's ctx ends, as a stalled API does, or the test does.
type stalled struct{ done chan struct{} }

func (s stalled) Do(ctx context.Context, _ llm.Request) (llm.Response, error) {
	select {
	case <-ctx.Done():
		return llm.Response{}, ctx.Err()
	case <-s.done:
		return llm.Response{}, context.Canceled
	}
}

// TestAskGivesUpAtItsDeadline (S1-5, F9): ask has its own deadline, whatever
// its caller's ctx, so a stalled API never holds the control socket's
// handler: with Timeout 200 ms, Run gives "Can't answer that from live data"
// and an error fallback within 1 s, though the ctx it's given never ends.
func TestAskGivesUpAtItsDeadline(t *testing.T) {
	llmc := stalled{make(chan struct{})}
	t.Cleanup(func() { close(llmc.done) })
	cfg := ask.Config{
		Client: llmc, Model: "claude-opus-5-5", Effort: "medium",
		Profile: ops.Profile{Timezone: "Europe/London"},
		Timeout: 200 * time.Millisecond,
	}
	op := ask.New(cfg)
	type ran struct {
		out ask.Output
		fb  *ops.Fallback
	}
	got := make(chan ran, 1)
	begin := time.Now()
	go func() {
		out, fb := op.Run(context.Background(), ask.Input{Question: "When's the next 453?", Now: at})
		got <- ran{out, fb}
	}()
	select {
	case r := <-got:
		if took := time.Since(begin); took > time.Second {
			t.Errorf("Run took %v; want within 1 s of its 200 ms deadline", took)
		}
		if r.fb == nil || r.fb.Reason != ops.ReasonError || len(r.out.Lines) != 1 || r.out.Lines[0] != ask.CantAnswer {
			t.Errorf("Run gave %q, %v; want %q and an error fallback", r.out.Lines, r.fb, ask.CantAnswer)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Run hadn't returned 3 s after its 200 ms deadline, with the API stalled")
	}
}

// TestAskCapsToolResults (S1-5, F16): a tool's result goes to the model cut
// to 8 KiB at most, saying it was cut, however much the tool gave: here a
// 64 KiB answer.
func TestAskCapsToolResults(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	big, _ := json.Marshal([]string{strings.Repeat("x", 64<<10)})
	arrivals := &tool{name: "arrivals", result: big}
	client := newTurns(t, toolUse, `{"op":"ask","input_sha256":"*","output":{"understood":"To Marylebone:","lines":["No 453 now"]}}`)

	newOp(client, arrivals).Run(context.Background(), ask.Input{Question: "When's the next 453?", Now: at})

	reqs := client.Requests()
	if len(reqs) != 2 {
		t.Fatalf("%d calls to the model; want 2", len(reqs))
	}
	last := reqs[1].Messages[len(reqs[1].Messages)-1]
	if len(last.ToolResults) != 1 {
		t.Fatalf("the second request's last message is %+v; want the tool's result", last)
	}
	if c := last.ToolResults[0].Content; len(c) > 8<<10 || !strings.Contains(c, "cut") {
		t.Errorf("the tool's 64 KiB result went to the model as %d bytes, ending %q; want at most 8 KiB, saying it was cut", len(c), c[max(0, len(c)-60):])
	}
}

// TestAskHourlyCapCountsQuestions (S1-5, R8.5, task 18.1's review, L4): an
// op's per_hour counts its runs, one question however many turns it takes,
// as the ledger's Allow says; the day's cap is still checked every turn.
// With per_hour 2, two questions of two turns each are both answered, and a
// third in the hour falls back for the hour.
func TestAskHourlyCapCountsQuestions(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	led := ledger.New(ledger.Config{
		Now:      func() time.Time { return at },
		Prices:   map[string]ledger.Price{"claude-opus-5-5": {Input: 4, Output: 20}},
		DailyUSD: 1.00,
		PerHour:  map[string]int{"ask": 2},
	})
	arrivals := &tool{name: "arrivals", result: recorded453s(t)}
	tool := `{"op":"ask","input_sha256":"*","tool_use":[{"name":"arrivals","input":{"stop":"490000173RC"}}]}`
	answer := `{"op":"ask","input_sha256":"*","output":{"understood":"To Marylebone:","lines":["453 in 2 min"]}}`
	client := newTurns(t, tool, answer, tool, answer)
	op := ask.New(ask.Config{
		Client: client, Ledger: led, Model: "claude-opus-5-5", Effort: "medium",
		Profile: ops.Profile{Timezone: "Europe/London"}, Tools: []kit.Tool{arrivals},
	})
	for i := range 2 {
		if _, fb := op.Run(context.Background(), ask.Input{Question: "When's the next 453?", Now: at}); fb != nil {
			t.Errorf("question %d of 2 in the hour fell back: %v; want it answered", i+1, fb)
		}
	}
	if _, fb := op.Run(context.Background(), ask.Input{Question: "When's the next 453?", Now: at}); fb == nil || fb.Reason != ops.ReasonHourly {
		t.Errorf("a third question in the hour: fallback %v; want the hour's", fb)
	}
}

// TestAskChecksBudgetEachTurn (S1-5, F16, R8.4): the day's cap is checked
// before every turn, not once per question. With daily_usd 0.01 and the
// first turn costing $0.02 (5,000 input tokens at $4 per million), the
// second turn isn't made, and ask falls back for the budget.
func TestAskChecksBudgetEachTurn(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	led := ledger.New(ledger.Config{
		Now:      func() time.Time { return at },
		Prices:   map[string]ledger.Price{"claude-opus-5-5": {Input: 4, Output: 20}},
		DailyUSD: 0.01,
	})
	arrivals := &tool{name: "arrivals", result: recorded453s(t)}
	client := newTurns(t,
		`{"op":"ask","input_sha256":"*","tool_use":[{"name":"arrivals","input":{"stop":"490000173RC"}}],"usage":{"input_tokens":5000,"output_tokens":0}}`,
		`{"op":"ask","input_sha256":"*","output":{"understood":"To Marylebone:","lines":["453 in 2 min"]}}`)
	cfg := ask.Config{
		Client: client, Ledger: led, Model: "claude-opus-5-5", Effort: "medium",
		Profile: ops.Profile{Timezone: "Europe/London"}, Tools: []kit.Tool{arrivals},
	}

	_, fb := ask.New(cfg).Run(context.Background(), ask.Input{Question: "When's the next 453?", Now: at})

	if n := len(client.Requests()); n != 1 {
		t.Errorf("%d calls to the model; want 1, the turn that spent the day's budget", n)
	}
	if fb == nil || fb.Reason != ops.ReasonBudget {
		t.Errorf("fallback %v; want the budget's", fb)
	}
}
