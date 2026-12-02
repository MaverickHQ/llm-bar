package pipeline_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/core/router"
	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/llm"
)

// t0 is the fake clock's start: a Saturday at noon.
var t0 = time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)

// fakeClock is the clock at the boundary: the test moves it.
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time          { return c.now }
func (c *fakeClock) advance(d time.Duration) { c.now = c.now.Add(d) }
func (c *fakeClock) set(t time.Time)         { c.now = t }

func newClock(t time.Time) *fakeClock         { return &fakeClock{now: t} }
func signalEvent(s kit.Signal) pipeline.Event { return pipeline.Event{Signal: &s} }
func tick() pipeline.Event                    { return pipeline.Event{Tick: true} }

func script(t *testing.T, s string) *fakellm.Fake {
	t.Helper()
	f, err := fakellm.Parse(strings.NewReader(s))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// passThrough is a test processor: each signal of its source becomes one
// candidate with the signal's key, facts and text, worded by template,
// proposing class, and for op.
type passThrough struct {
	template string
	class    kit.Class
	op       string
}

func (passThrough) Name() string { return "test.pass" }
func (p passThrough) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	return nil, []kit.Candidate{{Key: s.Key, Source: s.Source, Template: p.template, Class: p.class, Op: p.op, Facts: s.Facts, Text: s.Text}}, nil
}
func (passThrough) OnVerb(context.Context, kit.Verb, kit.State) ([]kit.Candidate, error) {
	return nil, nil
}

// follower is a test processor like passThrough that also answers act going
// on a signal's card with a follow candidate for that signal.
type follower struct{ passThrough }

func (f follower) OnVerb(_ context.Context, v kit.Verb, st kit.State) ([]kit.Candidate, error) {
	if v.Verb != kit.VerbAct || v.Action != "going" {
		return nil, nil
	}
	s, ok := st.Get(v.Card)
	if !ok {
		return nil, nil
	}
	return []kit.Candidate{{Key: "test:follow:" + s.ID, Source: s.Source, Template: f.template, Facts: s.Facts}}, nil
}

func verbEvent(v kit.Verb) pipeline.Event { return pipeline.Event{Verb: &v} }

// modelOp is a test op: it asks the model, through client, about the
// candidate's text and takes the line of its structured output, the shape
// design §Op schemas gives triage's.
type modelOp struct {
	name   string
	client llm.Client
}

// request is the call the op makes for c.
func (o modelOp) request(c kit.Candidate) llm.Request {
	return llm.Request{
		Op: o.name, Model: "test-model", Effort: "low", MaxTokens: 200,
		System:   []string{"A test op."},
		Messages: []llm.Message{{Role: llm.User, Text: c.Text}},
		Schema:   json.RawMessage(`{"type":"object"}`),
	}
}

func (o modelOp) Run(ctx context.Context, c kit.Candidate, _ kit.State, _ time.Time) (pipeline.OpResult, error) {
	resp, err := o.client.Do(ctx, o.request(c))
	if err != nil {
		return pipeline.OpResult{}, err
	}
	if resp.StopReason != llm.StopEndTurn {
		return pipeline.OpResult{}, fmt.Errorf("stop reason %s", resp.StopReason)
	}
	var out map[string]any
	if err := json.Unmarshal(resp.Output, &out); err != nil {
		return pipeline.OpResult{}, err
	}
	line, _ := out["line"].(string)
	return pipeline.OpResult{Out: out, Lines: []string{line}, Model: o.request(c).Model}, nil
}

// lineTemplate is a test template: one board line, "<name> due <due>".
type lineTemplate struct{}

func (lineTemplate) Type() string { return kit.CardBoard }
func (lineTemplate) Render(c kit.Candidate, _ kit.State) ([]string, error) {
	return []string{fmt.Sprintf("%v due %v", c.Facts["name"], c.Facts["due"])}, nil
}

func registry() *kit.Registry {
	r := &kit.Registry{}
	r.AddTemplate("test.line", lineTemplate{})
	return r
}

func feed(t *testing.T, p *pipeline.Pipeline, events ...pipeline.Event) []pipeline.Out {
	t.Helper()
	out, err := p.Feed(context.Background(), events...)
	if err != nil {
		t.Fatalf("Feed: %v", err)
	}
	return out
}

func show(outs []pipeline.Out) string {
	var b strings.Builder
	for _, o := range outs {
		if o.Card != nil {
			fmt.Fprintf(&b, "\n  card %+v", *o.Card)
		} else {
			fmt.Fprintf(&b, "\n  clear %q", o.Clear)
		}
	}
	if b.Len() == 0 {
		return "nothing"
	}
	return b.String()
}

func TestPipelineSignalToCard(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
	}
	p, err := pipeline.New(app, newClock(t0))
	if err != nil {
		t.Fatal(err)
	}

	got := feed(t, p, signalEvent(kit.Signal{
		ID: "s1", Source: "src", Kind: "test.thing", Key: "test:thing:1",
		At: t0, Expires: t0.Add(10 * time.Minute), Sensitivity: kit.Public,
		Facts: map[string]any{"name": "Alpha", "due": 7},
	}))

	want := []pipeline.Out{{Card: &kit.Card{
		ID: "test:thing:1", Type: kit.CardBoard, Class: kit.Show,
		Lines: []string{"Alpha due 7"}, Expires: t0.Add(10 * time.Minute),
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("one signal gave %s\nwant %s", show(got), show(want))
	}
}

// marker is a test processor that derives a signal and proposes nothing: for
// each test.thing, a test.mark of the same source, keyed test:mark:<id>, with
// the thing's name and its due plus 10.
type marker struct{}

func (marker) Name() string { return "test.marker" }
func (marker) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	if s.Kind != "test.thing" {
		return nil, nil, nil
	}
	due, _ := s.Facts["due"].(int)
	return []kit.Signal{{
		ID: "m" + s.ID, Source: s.Source, Kind: "test.mark", Key: "test:mark:" + s.ID, At: s.At, Sensitivity: kit.Public,
		Facts: map[string]any{"name": s.Facts["name"], "due": due + 10},
	}}, nil, nil
}
func (marker) OnVerb(context.Context, kit.Verb, kit.State) ([]kit.Candidate, error) { return nil, nil }

// markReader is a test processor after marker: it proposes a card for each
// test.mark it's given, keyed test:seen:<id>, and for each test.thing a card
// keyed test:read:<id> with the facts of the thing's mark as the store holds
// it, if it holds one.
type markReader struct{}

func (markReader) Name() string { return "test.mark_reader" }
func (markReader) Process(_ context.Context, s kit.Signal, st kit.State) ([]kit.Signal, []kit.Candidate, error) {
	switch s.Kind {
	case "test.mark":
		id := strings.TrimPrefix(s.Key, "test:mark:")
		return nil, []kit.Candidate{{Key: "test:seen:" + id, Source: s.Source, Template: "test.line", Facts: s.Facts}}, nil
	case "test.thing":
		id := strings.TrimPrefix(s.Key, "test:thing:")
		if m, ok := st.Get("test:mark:" + id); ok {
			return nil, []kit.Candidate{{Key: "test:read:" + id, Source: s.Source, Template: "test.line", Facts: m.Facts}}, nil
		}
	}
	return nil, nil, nil
}
func (markReader) OnVerb(context.Context, kit.Verb, kit.State) ([]kit.Candidate, error) {
	return nil, nil
}

// TestDerivedSignalsAreProcessed (S1-4, R3.3, R3.5, task 15.15, review F5):
// a signal a processor derives is stored, as the signals of its source are,
// and it reaches the processors of its source. Here marker derives Thing 1's
// mark (due 7 + 10 = 17), and markReader, after it, both gets the mark and
// reads it from the store for the thing itself. Both cards expire with the
// app's expire for the source, 5 min after the thing's At.
func TestDerivedSignalsAreProcessed(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := pipeline.App{
		Registry: registry(),
		Expire:   map[string]time.Duration{"default": 5 * time.Minute},
		Processors: []pipeline.Processor{
			{From: "things", Processor: marker{}},
			{From: "things", Processor: markReader{}},
		},
	}
	p, err := pipeline.New(app, newClock(t0))
	if err != nil {
		t.Fatal(err)
	}

	got := board{}
	got.apply(feed(t, p, signalEvent(thing("things", "1", 7, t0, time.Time{}))))
	expires := t0.Add(5 * time.Minute)
	want := board{
		"test:seen:1": {ID: "test:seen:1", Type: kit.CardBoard, Class: kit.Show, Lines: []string{"Thing 1 due 17"}, Expires: expires},
		"test:read:1": {ID: "test:read:1", Type: kit.CardBoard, Class: kit.Show, Lines: []string{"Thing 1 due 17"}, Expires: expires},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a thing whose processor derives a mark gave\n%+v\nwant\n%+v", got, want)
	}
}

// thing is a signal of source src with key test:thing:<id>, due in due
// minutes, observed at at and expiring at expires (zero: the app's expire).
func thing(src, id string, due int, at, expires time.Time) kit.Signal {
	return kit.Signal{
		ID: id, Source: src, Kind: "test.thing", Key: "test:thing:" + id,
		At: at, Expires: expires, Sensitivity: kit.Public,
		Facts: map[string]any{"name": "Thing " + id, "due": due},
	}
}

func TestExpiredSignalClearsItsCard(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct {
		name    string
		expires time.Time     // the signal's own
		expire  time.Duration // policy.expire for its source, if any
		live    time.Duration // how long its card is live
	}{
		{"its own expiry", t0.Add(60 * time.Second), 0, 60 * time.Second},
		{"the app's expire for its source", time.Time{}, 30 * time.Second, 30 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clk := newClock(t0)
			app := pipeline.App{
				Registry:   registry(),
				Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
				Expire:     map[string]time.Duration{"default": 15 * time.Minute},
			}
			if tc.expire != 0 {
				app.Expire["src"] = tc.expire
			}
			p, err := pipeline.New(app, clk)
			if err != nil {
				t.Fatal(err)
			}
			got := feed(t, p, signalEvent(thing("src", "1", 7, t0, tc.expires)))
			if len(got) != 1 || got[0].Card == nil || !got[0].Card.Expires.Equal(t0.Add(tc.live)) {
				t.Fatalf("the signal gave %s\nwant one card expiring at %v", show(got), t0.Add(tc.live))
			}

			clk.advance(tc.live - time.Second)
			if got := feed(t, p, tick()); len(got) != 0 {
				t.Errorf("a tick 1 s before the expiry gave %s; want nothing", show(got))
			}
			clk.advance(time.Second)
			want := []pipeline.Out{{Clear: "test:thing:1"}}
			if got := feed(t, p, tick()); !reflect.DeepEqual(got, want) {
				t.Errorf("a tick at the expiry gave %s\nwant %s", show(got), show(want))
			}
		})
	}
}

func health(source string, ok bool) pipeline.Event {
	return pipeline.Event{Health: &pipeline.Health{Source: source, OK: ok}}
}

func TestSourceFailureMarksItsCardsStale(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	app := pipeline.App{
		Registry: registry(),
		Processors: []pipeline.Processor{
			{From: "src", Processor: passThrough{template: "test.line"}},
			{From: "other", Processor: passThrough{template: "test.line"}},
		},
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	expires := t0.Add(10 * time.Minute)
	feed(t, p, signalEvent(thing("src", "1", 7, t0, expires)), signalEvent(thing("other", "2", 9, t0, expires)))
	card := func(stale bool) []pipeline.Out {
		return []pipeline.Out{{Card: &kit.Card{
			ID: "test:thing:1", Type: kit.CardBoard, Class: kit.Show,
			Lines: []string{"Thing 1 due 7"}, Stale: stale, Expires: expires,
		}}}
	}

	if got, want := feed(t, p, health("src", false)), card(true); !reflect.DeepEqual(got, want) {
		t.Errorf("src failing gave %s\nwant its card again, stale: %s", show(got), show(want))
	}
	if got := feed(t, p, health("src", false)); len(got) != 0 {
		t.Errorf("src still failing gave %s; want nothing new", show(got))
	}
	clk.advance(5 * time.Minute)
	if got := feed(t, p, tick()); len(got) != 0 {
		t.Errorf("a tick before the expiry, src failing, gave %s; want its card kept", show(got))
	}
	if got, want := feed(t, p, health("src", true)), card(false); !reflect.DeepEqual(got, want) {
		t.Errorf("src healthy again gave %s\nwant its card again, not stale: %s", show(got), show(want))
	}
}

// TestStaleResendCarriesNoTone (S1-4, R2.6, R4.3, R4.4, R4.9, task 18.1's
// review, C4): when a source fails, its live cards go again, marked stale.
// The resend of an interrupt carries no tone: its tone was spent when it
// first went, and a resend mustn't sound past a snooze, quiet hours or the
// cap, as a hello's resend doesn't (task 15.13).
func TestStaleResendCarriesNoTone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	loc := london(t)
	clk := newClock(time.Date(2026, 11, 2, 8, 0, 0, 0, loc)) // Monday, in the commute window
	p, err := pipeline.New(pipeline.App{
		Registry:        registry(),
		Processors:      []pipeline.Processor{{From: "arrivals", Processor: passThrough{template: "test.line"}}},
		Policy:          map[kit.Class][]string{kit.Interrupt: {arrivalsInterrupt}},
		Windows:         commute(t),
		Location:        loc,
		MaxTonesPerHour: 4,
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	s := kit.Signal{ID: "a1", Source: "arrivals", Kind: "test.arrival", Key: "test:arr:1",
		Facts: map[string]any{"name": "Route 1", "due": 5, "leave_now": true, "unreliable": false}}
	first := feed(t, p, signalEvent(s))
	if len(first) != 1 || first[0].Card == nil || first[0].Card.Tone == "" {
		t.Fatalf("leave now in the window gave %s; want its interrupt, with its tone", show(first))
	}
	again := feed(t, p, health("arrivals", false))
	if len(again) != 1 || again[0].Card == nil || !again[0].Card.Stale || again[0].Card.Class != kit.Interrupt {
		t.Fatalf("arrivals failing gave %s; want the interrupt again, stale", show(again))
	}
	if tone := again[0].Card.Tone; tone != "" {
		t.Errorf("the stale resend carries tone %q; want none", tone)
	}
}

// TestTemplateLinesFitTheWire (S1-4, R8.7, task 18.1's review, P6 and K5):
// a template words untrusted text, such as a notify's, and the protocol
// refuses a card with a line over 128 bytes or a control character, so a
// template's line is cut to 128 bytes, at a character's start, and its
// control characters are spaces: the card still goes, and encodes. Worked
// by hand: "Bell", a bell character, 200 é (2 bytes each) and " due 7" is
// "Bell " (5 bytes) and 61 é (122 bytes); a 62nd would make 129.
func TestTemplateLinesFitTheWire(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p, err := pipeline.New(pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
	}, newClock(t0))
	if err != nil {
		t.Fatal(err)
	}
	got := feed(t, p, signalEvent(kit.Signal{
		ID: "s1", Source: "src", Kind: "test.thing", Key: "test:thing:1",
		At: t0, Expires: t0.Add(10 * time.Minute), Sensitivity: kit.Public,
		Facts: map[string]any{"name": "Bell\x07" + strings.Repeat("é", 200), "due": 7},
	}))
	if len(got) != 1 || got[0].Card == nil {
		t.Fatalf("a long template line gave %s; want its card", show(got))
	}
	want := "Bell " + strings.Repeat("é", 61)
	if line := got[0].Card.Lines[0]; line != want {
		t.Errorf("the line is %q (%d bytes); want %q (%d bytes)", line, len(line), want, len(want))
	}
	if err := pipeline.WriteStream(io.Discard, got); err != nil {
		t.Errorf("the card doesn't encode: %v", err)
	}
}

// arrivalsInterrupt is the example app's arrivals policy expression, as
// design §App config writes it.
const arrivalsInterrupt = `c.source == "arrivals" && c.facts.leave_now && !c.facts.unreliable && in_window("commute")`

// london is the example profile's timezone.
func london(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// commute is the example profile's window: Mon-Fri, 07:30-09:00.
func commute(t *testing.T) map[string]router.Window {
	t.Helper()
	w, err := router.ParseWindow("Mon-Fri", "07:30-09:00")
	if err != nil {
		t.Fatal(err)
	}
	return map[string]router.Window{"commute": w}
}

// cardOf feeds one signal at now and gives the one card it makes.
func cardOf(t *testing.T, p *pipeline.Pipeline, clk *fakeClock, now time.Time, s kit.Signal) kit.Card {
	t.Helper()
	clk.now = now
	s.At, s.Expires = now, now.Add(time.Minute)
	got := feed(t, p, signalEvent(s))
	if len(got) != 1 || got[0].Card == nil {
		t.Fatalf("%s at %v gave %s; want one card", s.Key, now, show(got))
	}
	return *got[0].Card
}

// classOf feeds one signal at now and gives the class of the one card it
// makes.
func classOf(t *testing.T, p *pipeline.Pipeline, clk *fakeClock, now time.Time, s kit.Signal) kit.Class {
	t.Helper()
	return cardOf(t, p, clk, now, s).Class
}

func TestPolicyInterruptExpression(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	loc := london(t)
	clk := newClock(t0)
	app := pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "arrivals", Processor: passThrough{template: "test.line"}}},
		Policy:     map[kit.Class][]string{kit.Interrupt: {arrivalsInterrupt}},
		Windows:    commute(t),
		Location:   loc,
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	arrival := func(leaveNow, unreliable bool) kit.Signal {
		return kit.Signal{
			ID: "a1", Source: "arrivals", Kind: "test.arrival", Key: "test:arr:1",
			Facts: map[string]any{"name": "Route 1", "due": 5, "leave_now": leaveNow, "unreliable": unreliable},
		}
	}
	for _, tc := range []struct {
		name       string
		now        time.Time
		leaveNow   bool
		unreliable bool
		want       kit.Class
	}{
		{"Monday 08:00, in the window", time.Date(2026, 11, 2, 8, 0, 0, 0, loc), true, false, kit.Interrupt},
		{"Monday 07:30, the window opening", time.Date(2026, 11, 2, 7, 30, 0, 0, loc), true, false, kit.Interrupt},
		{"Friday 07:45 BST, 06:45 UTC, in the window", time.Date(2026, 10, 23, 6, 45, 0, 0, time.UTC), true, false, kit.Interrupt},
		{"Monday 09:00, the window closed", time.Date(2026, 11, 2, 9, 0, 0, 0, loc), true, false, kit.Show},
		{"Monday 07:29", time.Date(2026, 11, 2, 7, 29, 0, 0, loc), true, false, kit.Show},
		{"Saturday 08:00", time.Date(2026, 10, 31, 8, 0, 0, 0, loc), true, false, kit.Show},
		{"Monday 08:00, not leave now", time.Date(2026, 11, 2, 8, 0, 0, 0, loc), false, false, kit.Show},
		{"Monday 08:00, unreliable", time.Date(2026, 11, 2, 8, 0, 0, 0, loc), true, true, kit.Show},
	} {
		if got := classOf(t, p, clk, tc.now, arrival(tc.leaveNow, tc.unreliable)); got != tc.want {
			t.Errorf("%s: class %v; want %v", tc.name, got, tc.want)
		}
	}
}

func TestNoMatchIsShow(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	app := pipeline.App{
		Registry: registry(),
		// The processor proposes interrupt, which no expression takes up.
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line", class: kit.Interrupt}}},
		Policy: map[kit.Class][]string{
			kit.Drop:      {`c.source == "elsewhere"`},
			kit.Log:       {`c.facts.level > 3`},                               // no level fact on the first signal
			kit.Interrupt: {`c.op.severity == "severe"`, `c.class == "queue"`}, // no op output
		},
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	for _, facts := range []map[string]any{
		{"name": "Alpha", "due": 7},
		{"name": "Beta", "due": 9, "level": 2},
	} {
		s := kit.Signal{ID: "s", Source: "src", Kind: "test.thing", Key: "test:thing:s", Facts: facts}
		if got := classOf(t, p, clk, t0, s); got != kit.Show {
			t.Errorf("facts %v, which no expression matches: class %v; want show", facts, got)
		}
	}
}

// severeScript has the model say every triage affects me and is severe.
const severeScript = `{"op": "triage", "input_sha256": "*", "output": {"affects_me": true, "severity": "severe", "line": "Route 1 diverted at the market"}}`

// notice is a signal of source src with free text.
func notice(src, id string, at time.Time) kit.Signal {
	return kit.Signal{
		ID: id, Source: src, Kind: "test.notice", Key: "test:notice:" + id,
		At: at, Expires: at.Add(10 * time.Minute), Sensitivity: kit.Public,
		Facts: map[string]any{"name": "Route 1", "due": 0},
		Text:  "Route 1 is diverted at the market until further notice.",
	}
}

func TestCeilingClampsOpOutput(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	fake := script(t, severeScript)
	fake.Strict(t)
	triaged := passThrough{template: "test.line", op: "triage"}
	app := pipeline.App{
		Registry: registry(),
		Processors: []pipeline.Processor{
			{From: "notices", Processor: triaged},
			{From: "alerts", Processor: triaged},
		},
		Policy:   map[kit.Class][]string{kit.Interrupt: {`c.op.affects_me && c.op.severity in ["major", "severe"]`}},
		Ceilings: map[string]kit.Class{"notices": kit.Show, "alerts": kit.Interrupt},
		Ops:      map[string]pipeline.Op{"triage": modelOp{"triage", fake}},
	}
	p, err := pipeline.New(app, newClock(t0))
	if err != nil {
		t.Fatal(err)
	}

	got := feed(t, p, signalEvent(notice("notices", "1", t0)))
	want := []pipeline.Out{{Card: &kit.Card{
		ID: "test:notice:1", Type: kit.CardBoard, Class: kit.Show,
		Lines: []string{"Route 1 diverted at the market"}, Expires: t0.Add(10 * time.Minute),
		Note: "triaged by test-model", // phase 2's R9.5
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("severe on a show-ceiling source gave %s\nwant show, with no tone: %s", show(got), show(want))
	}
	// The same op output on a source whose ceiling is interrupt.
	got = feed(t, p, signalEvent(notice("alerts", "2", t0)))
	if len(got) != 1 || got[0].Card == nil || got[0].Card.Class != kit.Interrupt {
		t.Errorf("severe on an interrupt-ceiling source gave %s; want one interrupt card", show(got))
	}
	if n := len(fake.Calls()); n != 2 {
		t.Errorf("the model was called %d times; want 2, once for each candidate", n)
	}
}

// alwaysInterrupt is a policy that makes every candidate of src an interrupt.
var alwaysInterrupt = map[kit.Class][]string{kit.Interrupt: {`c.source == "src"`}}

func TestQuietHoursNoTone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	loc := london(t)
	quiet, err := router.ParseWindow("", "22:30-06:45") // the example profile's quiet_hours
	if err != nil {
		t.Fatal(err)
	}
	clk := newClock(t0)
	app := pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
		Policy:     alwaysInterrupt,
		QuietHours: quiet,
		Location:   loc,
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		name  string
		now   time.Time
		class kit.Class
		tone  string
	}{
		{"23:00, in quiet hours", time.Date(2026, 10, 31, 23, 0, 0, 0, loc), kit.Show, ""},
		{"06:00, in quiet hours past midnight", time.Date(2026, 11, 1, 6, 0, 0, 0, loc), kit.Show, ""},
		{"22:30, as quiet hours start", time.Date(2026, 11, 1, 22, 30, 0, 0, loc), kit.Show, ""},
		{"21:00", time.Date(2026, 10, 31, 21, 0, 0, 0, loc), kit.Interrupt, "interrupt"},
		{"06:45, as quiet hours end", time.Date(2026, 11, 1, 6, 45, 0, 0, loc), kit.Interrupt, "interrupt"},
		// The clocks' change days, read by the wall clock, not by the time
		// since midnight (task 18.1's review, C7): on 25 October 06:00 is 7 h
		// after midnight, and on 29 March 06:50 is 5 h 50 after it.
		{"06:00 on the day the clocks go back", time.Date(2026, 10, 25, 6, 0, 0, 0, loc), kit.Show, ""},
		{"06:50 on the day the clocks go forward", time.Date(2026, 3, 29, 6, 50, 0, 0, loc), kit.Interrupt, "interrupt"},
	} {
		cd := cardOf(t, p, clk, tc.now, thing("src", fmt.Sprint(i), 7, time.Time{}, time.Time{}))
		if cd.Class != tc.class || cd.Tone != tc.tone {
			t.Errorf("an interrupt at %s went out as %v with tone %q; want %v with tone %q", tc.name, cd.Class, cd.Tone, tc.class, tc.tone)
		}
	}
}

func TestToneCapRollingHour(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	app := pipeline.App{
		Registry:        registry(),
		Processors:      []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
		Policy:          alwaysInterrupt,
		MaxTonesPerHour: 4,
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		after time.Duration // the first interrupt
		tone  string
	}{
		{0, "interrupt"},
		{10 * time.Minute, "interrupt"},
		{20 * time.Minute, "interrupt"},
		{30 * time.Minute, "interrupt"},
		{50 * time.Minute, ""},          // the 5th within 50 min
		{61 * time.Minute, "interrupt"}, // the first has left the rolling hour
	} {
		cd := cardOf(t, p, clk, t0.Add(tc.after), thing("src", fmt.Sprint(i), 7, time.Time{}, time.Time{}))
		if cd.Class != kit.Interrupt || cd.Tone != tc.tone {
			t.Errorf("interrupt %d, %v after the first, went out as %v with tone %q; want interrupt with tone %q", i+1, tc.after, cd.Class, cd.Tone, tc.tone)
		}
	}
}

// TestUnchangedInterruptSpendsNoTone (S1-4, R4.4; lane goldens' note on
// 15.13): an interrupt sent again unchanged on every poll, as a pack's
// "leave now" is, sounds once and spends one tone of the cap, not one a poll. With a
// cap of 4, thing 0 comes every 30 s for 5 minutes, unchanged: its first
// card has the tone and the rest none; then thing 1, a new interrupt, still
// gets one.
func TestUnchangedInterruptSpendsNoTone(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	app := pipeline.App{
		Registry:        registry(),
		Processors:      []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
		Policy:          alwaysInterrupt,
		MaxTonesPerHour: 4,
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	for i := range 10 {
		cd := cardOf(t, p, clk, t0.Add(time.Duration(i)*30*time.Second), thing("src", "0", 7, time.Time{}, time.Time{}))
		want := ""
		if i == 0 {
			want = "interrupt"
		}
		if cd.Tone != want {
			t.Errorf("thing 0's card %d went out with tone %q; want %q", i+1, cd.Tone, want)
		}
	}
	if cd := cardOf(t, p, clk, t0.Add(5*time.Minute), thing("src", "1", 7, time.Time{}, time.Time{})); cd.Tone != "interrupt" {
		t.Errorf("a new interrupt after thing 0's ten went out with tone %q; want interrupt: the cap isn't spent", cd.Tone)
	}
}

// tickEvery feeds a tick every step until the clock reaches end, and gives
// the times each card ID was cleared at, and the cards sent.
func tickEvery(t *testing.T, p *pipeline.Pipeline, clk *fakeClock, step time.Duration, end time.Time) (map[string][]time.Time, []kit.Card) {
	t.Helper()
	clears := map[string][]time.Time{}
	var sent []kit.Card
	for clk.now.Before(end) {
		clk.advance(step)
		for _, o := range feed(t, p, tick()) {
			if o.Card != nil {
				sent = append(sent, *o.Card)
			} else {
				clears[o.Clear] = append(clears[o.Clear], clk.now)
			}
		}
	}
	return clears, sent
}

func TestExpiredCardClearedWithinFiveSeconds(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	app := pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: follower{passThrough{template: "test.line"}}}},
		Expire:     map[string]time.Duration{"default": 15 * time.Minute, "src": 45 * time.Second},
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	// A card from a signal, which expires with it, at t0+90s; and, 10 s
	// later, a card in answer to a verb, which has no signal: it expires by
	// the app's expire for its source, 45 s, at t0+55s.
	feed(t, p, signalEvent(thing("src", "1", 7, t0, t0.Add(90*time.Second))))
	clk.advance(10 * time.Second)
	feed(t, p, verbEvent(kit.Verb{Verb: kit.VerbAct, Card: "test:thing:1", Action: "going"}))
	expiries := map[string]time.Time{
		"test:thing:1":  t0.Add(90 * time.Second),
		"test:follow:1": t0.Add(55 * time.Second),
	}

	// The runtime ticks every second.
	clears, _ := tickEvery(t, p, clk, time.Second, t0.Add(2*time.Minute))
	for id, exp := range expiries {
		got := clears[id]
		if len(got) != 1 || got[0].Before(exp) || got[0].After(exp.Add(5*time.Second)) {
			t.Errorf("%s, expiring at %v, was cleared at %v; want once, within 5 s of its expiry", id, exp.Format(time.TimeOnly), got)
		}
	}
}

func TestClearedCardNeverResent(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	app := pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: follower{passThrough{template: "test.line"}}}},
		Expire:     map[string]time.Duration{"default": 15 * time.Minute},
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	expires := t0.Add(60 * time.Second)
	feed(t, p, signalEvent(thing("src", "1", 7, t0, expires)))
	clk.set(expires)
	if got, want := feed(t, p, tick()), []pipeline.Out{{Clear: "test:thing:1"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("the tick at its expiry gave %s\nwant %s", show(got), show(want))
	}

	// Nothing brings the cleared card back.
	clk.advance(time.Second)
	for _, step := range []struct {
		name string
		e    pipeline.Event
	}{
		{"its source failing", health("src", false)},
		{"its source healthy again", health("src", true)},
		{"a tick", tick()},
		{"its signal again, late, with the expiry that has passed", signalEvent(thing("src", "1", 7, t0, expires))},
		{"act going on it", verbEvent(kit.Verb{Verb: kit.VerbAct, Card: "test:thing:1", Action: "going"})},
		{"another tick", tick()},
	} {
		if got := feed(t, p, step.e); len(got) != 0 {
			t.Errorf("after the clear, %s gave %s; want nothing", step.name, show(got))
		}
		clk.advance(time.Second)
	}

	// A new signal with its key and a later expiry is a new card.
	later := clk.now.Add(60 * time.Second)
	got := feed(t, p, signalEvent(thing("src", "1", 6, clk.now, later)))
	if len(got) != 1 || got[0].Card == nil || got[0].Card.ID != "test:thing:1" || !got[0].Card.Expires.Equal(later) {
		t.Errorf("a new signal with the key, expiring at %v, gave %s; want its new card", later, show(got))
	}
}

// board is the pager's view of the card stream: the live cards by ID.
type board map[string]kit.Card

func (b board) apply(outs []pipeline.Out) {
	for _, o := range outs {
		if o.Card != nil {
			b[o.Card.ID] = *o.Card
		} else {
			delete(b, o.Clear)
		}
	}
}

// marker is whether the board shows the template marker: whether any live
// card is a template standing in for an op (R8.6).
func (b board) marker() bool {
	for _, cd := range b {
		if cd.Template {
			return true
		}
	}
	return false
}

func TestTemplateFallbackSetsMarker(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	triaged := passThrough{template: "test.line", op: "triage"}
	// The model refuses notice A's call, and answers every other.
	a := notice("notices", "A", t0)
	a.Text, a.Expires = "Route 1 is closed.", t0.Add(5*time.Minute)
	refused := fakellm.InputSHA256(modelOp{name: "triage"}.request(kit.Candidate{Text: a.Text}))
	fake := script(t, `{"op": "triage", "input_sha256": "`+refused+`", "refusal": true}`+"\n"+severeScript)
	fake.Strict(t)
	app := pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "notices", Processor: triaged}},
		Ops:        map[string]pipeline.Op{"triage": modelOp{"triage", fake}},
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	b := board{}

	got := feed(t, p, signalEvent(a))
	b.apply(got)
	want := []pipeline.Out{{Card: &kit.Card{
		ID: "test:notice:A", Type: kit.CardBoard, Class: kit.Show,
		Lines: []string{"Route 1 due 0"}, Template: true, Expires: t0.Add(5 * time.Minute),
		Note: "template", // phase 2's R9.5
	}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("a refused op gave %s\nwant its template's card, marked: %s", show(got), show(want))
	}
	b.apply(feed(t, p, signalEvent(notice("notices", "B", t0)))) // the model answers B: no template
	if cd := b["test:notice:B"]; cd.Template || !reflect.DeepEqual(cd.Lines, []string{"Route 1 diverted at the market"}) {
		t.Errorf("an answered op gave %+v; want the op's line, not marked", cd)
	}
	if !b.marker() {
		t.Errorf("with A's template card live, the board %v has no marker", b)
	}

	// A's card goes out again stale, still a template: the marker stays.
	clk.advance(2 * time.Minute)
	b.apply(feed(t, p, health("notices", false)))
	if !b["test:notice:A"].Stale || !b.marker() {
		t.Errorf("with A's card stale and live, the board %v has no marker", b)
	}
	// A expires, and only B, the op's card, is left: no marker.
	clk.set(t0.Add(5 * time.Minute))
	b.apply(feed(t, p, tick()))
	if _, live := b["test:notice:A"]; live || b.marker() {
		t.Errorf("with A cleared and only B live, the board %v has a marker", b)
	}
}

// stalled is a client at the LLM boundary that never answers: it waits until
// the call's ctx ends, as a stalled API does, or the test does.
type stalled struct{ done chan struct{} }

func (s stalled) Do(ctx context.Context, _ llm.Request) (llm.Response, error) {
	select {
	case <-ctx.Done():
		return llm.Response{}, ctx.Err()
	case <-s.done:
		return llm.Response{}, fmt.Errorf("the test ended")
	}
}

// TestOpDeadlineSendsTemplate (S1-4, F9): with triage's timeout 200 ms and an
// API that never answers, Feed gives the notice's card, worded by its
// template and marked, within a second, so a stalled API can't hold up every
// other card.
func TestOpDeadlineSendsTemplate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	llmc := stalled{make(chan struct{})}
	t.Cleanup(func() { close(llmc.done) })
	app := pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "notices", Processor: passThrough{template: "test.line", op: "triage"}}},
		Ops:        map[string]pipeline.Op{"triage": modelOp{"triage", llmc}},
		OpTimeouts: map[string]time.Duration{"triage": 200 * time.Millisecond},
	}
	p, err := pipeline.New(app, newClock(t0))
	if err != nil {
		t.Fatal(err)
	}
	a := notice("notices", "A", t0)
	a.Text, a.Expires = "Route 1 is closed.", t0.Add(5*time.Minute)

	type fed struct {
		outs []pipeline.Out
		err  error
	}
	got := make(chan fed, 1)
	begin := time.Now()
	go func() {
		outs, err := p.Feed(context.Background(), signalEvent(a))
		got <- fed{outs, err}
	}()
	select {
	case f := <-got:
		if took := time.Since(begin); took > time.Second {
			t.Errorf("Feed took %v; want the template card within 1 s of the op's 200 ms deadline", took)
		}
		want := []pipeline.Out{{Card: &kit.Card{
			ID: "test:notice:A", Type: kit.CardBoard, Class: kit.Show,
			Lines: []string{"Route 1 due 0"}, Template: true, Expires: t0.Add(5 * time.Minute),
			Note: "template", // phase 2's R9.5: a card its template worded in the op's place says so
		}}}
		if f.err != nil || !reflect.DeepEqual(f.outs, want) {
			t.Errorf("a stalled op gave %s, %v\nwant its template's card, marked: %s", show(f.outs), f.err, show(want))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("Feed hadn't returned 3 s after the op's 200 ms deadline, with the API stalled")
	}
}

// kindTemplate is a test template named as a signal's kind: one board line,
// "<name> at <level>".
type kindTemplate struct{}

func (kindTemplate) Type() string { return kit.CardBoard }
func (kindTemplate) Render(c kit.Candidate, _ kit.State) ([]string, error) {
	return []string{fmt.Sprintf("%v at %v", c.Facts["name"], c.Facts["level"])}, nil
}

// TestUntakenSourceWithNoTemplateFeedsOps (S1-4, 17.0e; lane goldens' note
// on 15.11): a source no processor takes, whose kind has no template either,
// only feeds the ops that read the store (the example's hourly forecast,
// which the brief uses). Its signal makes no card and is no error: there's
// nothing to word it with, so the board is as it would be, without serve
// logging a failure for every signal.
func TestUntakenSourceWithNoTemplateFeedsOps(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := pipeline.App{Registry: registry()}
	p, err := pipeline.New(app, newClock(t0))
	if err != nil {
		t.Fatal(err)
	}
	hourly := kit.Signal{
		ID: "h1", Source: "hourly", Kind: "test.hourly", Key: "test:hourly:h1",
		At: t0, Expires: t0.Add(time.Hour), Sensitivity: kit.Public,
		Facts: map[string]any{"temp": 12},
	}
	outs, err := p.Feed(context.Background(), signalEvent(hourly))
	if err != nil || len(outs) != 0 {
		t.Errorf("a signal with no processor and no template gave %s, %v; want nothing, and no error", show(outs), err)
	}
}

func TestBoardNeverEmptyWhileSignalsLive(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	reg := registry()
	reg.AddTemplate("test.level", kindTemplate{})
	app := pipeline.App{
		Registry: reg,
		// Source plain has no processor, as the example app's hourly source
		// hasn't.
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	plain := kit.Signal{
		ID: "p1", Source: "plain", Kind: "test.level", Key: "test:level:p1",
		At: t0, Expires: t0.Add(2 * time.Minute), Sensitivity: kit.Public,
		Facts: map[string]any{"name": "Level", "level": 3},
	}
	b := board{}
	// live is how many signals are live at each step, by the test's count.
	for _, step := range []struct {
		name string
		at   time.Duration
		e    pipeline.Event
		live int
	}{
		{"plain's signal", 0, signalEvent(plain), 1},
		{"src's signal", 0, signalEvent(thing("src", "1", 7, t0, t0.Add(time.Minute))), 2},
		{"a tick as src's expires", time.Minute, tick(), 1},
		{"a tick before plain's expires", 119 * time.Second, tick(), 1},
		{"a tick as plain's expires", 2 * time.Minute, tick(), 0},
	} {
		clk.set(t0.Add(step.at))
		b.apply(feed(t, p, step.e))
		if step.live > 0 && len(b) == 0 {
			t.Errorf("after %s, with %d signals live, the board is empty", step.name, step.live)
		}
		if step.live == 0 && len(b) != 0 {
			t.Errorf("after %s, with no signal live, the board still has %v", step.name, b)
		}
	}
	if t.Failed() {
		return
	}
	// plain's card was worded by the template named as its kind.
	b = board{}
	clk.set(t0.Add(3 * time.Minute))
	plain.At, plain.Expires = clk.now, clk.now.Add(time.Minute)
	b.apply(feed(t, p, signalEvent(plain)))
	if cd := b["test:level:p1"]; !reflect.DeepEqual(cd.Lines, []string{"Level at 3"}) || cd.Class != kit.Show {
		t.Errorf("plain's signal gave the board %v; want card test:level:p1, show, with line \"Level at 3\"", b)
	}
}

// sessionApp is a fresh app for the recorded session: processors may keep
// state, so each run gets its own.
func sessionApp(t *testing.T, client llm.Client) pipeline.App {
	t.Helper()
	reg := registry()
	reg.AddTemplate("test.level", kindTemplate{})
	quiet, err := router.ParseWindow("", "22:30-06:45")
	if err != nil {
		t.Fatal(err)
	}
	return pipeline.App{
		Registry: reg,
		Processors: []pipeline.Processor{
			{From: "arrivals", Processor: follower{passThrough{template: "test.line"}}},
			{From: "notices", Processor: passThrough{template: "test.line", op: "triage"}},
		},
		Expire:          map[string]time.Duration{"default": 15 * time.Minute, "arrivals": 60 * time.Second},
		Policy:          map[kit.Class][]string{kit.Interrupt: {arrivalsInterrupt, `c.op.affects_me && c.op.severity == "severe"`}},
		Windows:         commute(t),
		Location:        london(t),
		Ceilings:        map[string]kit.Class{"notices": kit.Show},
		Ops:             map[string]pipeline.Op{"triage": modelOp{"triage", client}},
		QuietHours:      quiet,
		MaxTonesPerHour: 4,
	}
}

func TestReplayIsByteIdentical(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	ctx := context.Background()
	start := time.Date(2026, 11, 2, 7, 40, 0, 0, london(t)) // a Monday, in the commute window
	clk := newClock(start)
	p, err := pipeline.New(sessionApp(t, script(t, severeScript)), clk)
	if err != nil {
		t.Fatal(err)
	}
	var rec bytes.Buffer
	p.Record(&rec)

	// The scripted session: each step at its offset from the start.
	arrival := func(id string, leaveNow bool) kit.Signal {
		return kit.Signal{
			ID: id, Source: "arrivals", Kind: "test.arrival", Key: "test:arr:" + id, At: clk.now,
			Facts: map[string]any{"name": "Route 1", "due": 5, "leave_now": leaveNow, "unreliable": false},
		}
	}
	steps := []struct {
		at     time.Duration
		events func() []pipeline.Event
	}{
		{0, func() []pipeline.Event {
			return []pipeline.Event{signalEvent(arrival("a1", true)), signalEvent(notice("notices", "n1", clk.now))}
		}},
		{5 * time.Second, func() []pipeline.Event {
			return []pipeline.Event{signalEvent(kit.Signal{
				ID: "p1", Source: "plain", Kind: "test.level", Key: "test:level:p1", At: clk.now,
				Facts: map[string]any{"name": "Level", "level": 3},
			})}
		}},
		{10 * time.Second, func() []pipeline.Event {
			return []pipeline.Event{verbEvent(kit.Verb{Verb: kit.VerbAct, Card: "test:arr:a1", Action: "going"})}
		}},
		{30 * time.Second, func() []pipeline.Event { return []pipeline.Event{health("notices", false)} }},
		{50 * time.Second, func() []pipeline.Event { return []pipeline.Event{health("notices", true)} }},
		{95 * time.Second, func() []pipeline.Event { return []pipeline.Event{signalEvent(arrival("a2", false))} }},
	}
	var live []pipeline.Out
	for at := time.Duration(0); at <= 2*time.Minute; at += 5 * time.Second {
		clk.set(start.Add(at))
		for _, s := range steps {
			if s.at == at {
				live = append(live, feed(t, p, s.events()...)...)
			}
		}
		live = append(live, feed(t, p, tick())...)
	}
	var want bytes.Buffer
	if err := pipeline.WriteStream(&want, live); err != nil {
		t.Fatal(err)
	}
	if strings.Count(want.String(), "\n") < 8 || !strings.Contains(want.String(), `"t":"clear"`) {
		t.Fatalf("the session's card stream is too thin to test replay:\n%s", want.String())
	}
	t.Logf("the session's card stream:\n%s", want.String())

	var replays [2]bytes.Buffer
	for i := range replays {
		if err := pipeline.Replay(ctx, bytes.NewReader(rec.Bytes()), sessionApp(t, script(t, severeScript)), &replays[i]); err != nil {
			t.Fatalf("replay %d: %v", i+1, err)
		}
	}
	if !bytes.Equal(replays[0].Bytes(), replays[1].Bytes()) {
		t.Errorf("two replays of one recording differ:\n--- first\n%s--- second\n%s", replays[0].String(), replays[1].String())
	}
	if !bytes.Equal(replays[0].Bytes(), want.Bytes()) {
		t.Errorf("the replay's card stream isn't the session's:\n--- replay\n%s--- session\n%s", replays[0].String(), want.String())
	}
}

// TestAckClearsAndKeepsTheCardOff (S1-4, R4.8, ADR 0020's decision 2, task
// 17.4f): an arrival's card is shown, and ack names it. A clear for it goes
// out, and the next two polls' candidates for that key send nothing. The
// source's signals live 60 s (arrivals' expiry), so the dismissed card's
// expiry was 60 s: once no candidate with that key has come for 60 s, the
// vehicle out of the feed, a candidate with the key shows again.
func TestAckClearsAndKeepsTheCardOff(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	p, err := pipeline.New(pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "arrivals", Processor: passThrough{template: "test.line"}}},
		Expire:     map[string]time.Duration{"arrivals": 60 * time.Second, "default": 15 * time.Minute},
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	poll := func(at time.Duration) []pipeline.Out {
		clk.set(t0.Add(at))
		return feed(t, p, signalEvent(thing("arrivals", "1", 7, t0.Add(at), time.Time{})))
	}
	if got := poll(0); len(got) != 1 || got[0].Card == nil {
		t.Fatalf("the first poll gave %s; want its card", show(got))
	}
	clk.set(t0.Add(5 * time.Second))
	want := []pipeline.Out{{Clear: "test:thing:1"}}
	if got := feed(t, p, verbEvent(kit.Verb{Verb: kit.VerbAck, Card: "test:thing:1"})); !reflect.DeepEqual(got, want) {
		t.Errorf("ack gave %s; want %s", show(got), show(want))
	}
	for _, at := range []time.Duration{30 * time.Second, 60 * time.Second} {
		if got := poll(at); len(got) != 0 {
			t.Errorf("the poll at %v, after ack, gave %s; want nothing", at, show(got))
		}
	}
	// Out of the feed from 60 s: ticks clear nothing more, and at 120 s,
	// 60 s since the last candidate, the key shows again.
	clk.set(t0.Add(90 * time.Second))
	if got := feed(t, p, tick()); len(got) != 0 {
		t.Errorf("a tick at 90 s gave %s; want nothing", show(got))
	}
	if got := poll(120 * time.Second); len(got) != 1 || got[0].Card == nil || got[0].Card.ID != "test:thing:1" {
		t.Errorf("the poll at 120 s gave %s; want the card again, 60 s after the last candidate", show(got))
	}
}

// TestSnoozeSilencesTones (S1-4, R4.9, ADR 0020's decision 3, task 17.4f):
// snooze 30 at t silences tones for 30 minutes from the latest snooze, and
// hides nothing: an interrupt at t + 10 min still goes out as an interrupt,
// with no tone, and one at t + 31 min has its tone. Each is a new thing, so
// its tone isn't held back as a resend's.
func TestSnoozeSilencesTones(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	p, err := pipeline.New(pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
		Policy:     alwaysInterrupt,
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	feed(t, p, verbEvent(kit.Verb{Verb: kit.VerbSnooze, Mins: 30}))
	for _, tc := range []struct {
		id    string
		after time.Duration
		tone  string
	}{
		{"1", 10 * time.Minute, ""},
		{"2", 31 * time.Minute, router.ToneInterrupt},
	} {
		cd := cardOf(t, p, clk, t0.Add(tc.after), thing("src", tc.id, 7, time.Time{}, time.Time{}))
		if cd.Class != kit.Interrupt || cd.Tone != tc.tone {
			t.Errorf("an interrupt %v after snooze 30 went out as %v with tone %q; want interrupt with tone %q", tc.after, cd.Class, cd.Tone, tc.tone)
		}
	}
}

// TestAckOnANoticeUntilItsTextChanges (S1-4, R4.8, ADR 0020's decision 2,
// task 17.4f): a notice's key is its content key, so a dismissed notice
// stays off at the next poll, and a changed text, which is a new key, shows.
// The notices live 10 min (notice's Expires), so the dismissal lasts while
// the same notice keeps coming within 10 min of the last.
func TestAckOnANoticeUntilItsTextChanges(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	p, err := pipeline.New(pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "disruptions", Processor: passThrough{template: "test.line"}}},
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	if got := feed(t, p, signalEvent(notice("disruptions", "a1b2", t0))); len(got) != 1 || got[0].Card == nil {
		t.Fatalf("the notice gave %s; want its card", show(got))
	}
	clk.set(t0.Add(time.Minute))
	if got := feed(t, p, verbEvent(kit.Verb{Verb: kit.VerbAck, Card: "test:notice:a1b2"})); len(got) != 1 || got[0].Clear != "test:notice:a1b2" {
		t.Errorf("ack gave %s; want its clear", show(got))
	}
	clk.set(t0.Add(5 * time.Minute))
	if got := feed(t, p, signalEvent(notice("disruptions", "a1b2", t0.Add(5*time.Minute)))); len(got) != 0 {
		t.Errorf("the same notice at the next poll gave %s; want nothing, dismissed", show(got))
	}
	changed := notice("disruptions", "c3d4", t0.Add(5*time.Minute)) // its text changed: a new content key
	changed.Text = "Route 1 is diverted at the market until Friday."
	if got := feed(t, p, signalEvent(changed)); len(got) != 1 || got[0].Card == nil || got[0].Card.ID != "test:notice:c3d4" {
		t.Errorf("the changed notice gave %s; want its card", show(got))
	}
}

// TestAnewIsntHeldOffByAnAck (S1-4, R4.8, R7.1, task 18.1's review, C1):
// the owner's ack keeps the same thing off when it comes again, but a signal
// fed as new under the same key, as an answer to a new question is, shows,
// in its card's place. The same thing coming again after it is held off as
// before.
func TestAnewIsntHeldOffByAnAck(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(t0)
	p, err := pipeline.New(pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "disruptions", Processor: passThrough{template: "test.line"}}},
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	if got := feed(t, p, signalEvent(notice("disruptions", "a1b2", t0))); len(got) != 1 || got[0].Card == nil {
		t.Fatalf("the first answer gave %s; want its card", show(got))
	}
	clk.set(t0.Add(time.Minute))
	if got := feed(t, p, verbEvent(kit.Verb{Verb: kit.VerbAck, Card: "test:notice:a1b2"})); len(got) != 1 || got[0].Clear != "test:notice:a1b2" {
		t.Errorf("ack gave %s; want its clear", show(got))
	}
	clk.set(t0.Add(2 * time.Minute))
	next := notice("disruptions", "a1b2", t0.Add(2*time.Minute))
	next.Text = "Another answer."
	if got := feed(t, p, pipeline.Event{Signal: &next, Anew: true}); len(got) != 1 || got[0].Card == nil || got[0].Card.ID != "test:notice:a1b2" {
		t.Errorf("a new answer under the dismissed key gave %s; want its card", show(got))
	}
	clk.set(t0.Add(3 * time.Minute))
	if got := feed(t, p, verbEvent(kit.Verb{Verb: kit.VerbAck, Card: "test:notice:a1b2"})); len(got) != 1 || got[0].Clear != "test:notice:a1b2" {
		t.Errorf("the second ack gave %s; want its clear", show(got))
	}
	clk.set(t0.Add(4 * time.Minute))
	if got := feed(t, p, signalEvent(notice("disruptions", "a1b2", t0.Add(4*time.Minute)))); len(got) != 0 {
		t.Errorf("the same thing again, not new, gave %s; want nothing, dismissed", show(got))
	}
}

// TestStreamHoldsOnlyWhatThePagerGets (S1-4, task 18.1's review, C2): the
// card stream is the lines the pager would get, so a card below show, such
// as triage's "doesn't affect me" logged card (R5.3), isn't in it, as serve
// logs it and never sends it. Writing the stream doesn't fail on one.
func TestStreamHoldsOnlyWhatThePagerGets(t *testing.T) {
	expires := t0.Add(15 * time.Minute)
	outs := []pipeline.Out{
		{Card: &kit.Card{ID: "test:logged:1", Type: kit.CardBoard, Class: kit.Log, Lines: []string{"Not mine"}, Expires: expires}},
		{Card: &kit.Card{ID: "test:shown:1", Type: kit.CardBoard, Class: kit.Show, Lines: []string{"Thing 1 due 17"}, Expires: expires}},
		{Clear: "test:old:1"},
	}
	var w bytes.Buffer
	if err := pipeline.WriteStream(&w, outs); err != nil {
		t.Fatalf("WriteStream with a logged card: %v; want the stream without it", err)
	}
	lines := strings.Split(strings.TrimSpace(w.String()), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"test:shown:1"`) || !strings.Contains(lines[1], `"test:old:1"`) {
		t.Errorf("the stream is %q; want the shown card's line, then the clear", lines)
	}
}
