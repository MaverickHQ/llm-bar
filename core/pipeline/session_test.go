package pipeline_test

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/kit"
	controls "github.com/MaverickHQ/llm-bar/packs/session"
)

// The session's tests (S1-4, phase 2's R1) run the real core/session on the
// fake clock: the mockup's morning, a session from 07:15 to 08:45 on Monday
// 2 November 2026, in London (UTC in November).
var (
	sessionStart = time.Date(2026, 11, 2, 7, 15, 0, 0, time.UTC)
	sessionEnds  = time.Date(2026, 11, 2, 8, 45, 0, 0, time.UTC)
)

// sessionConfig is design §App config additions' [session].
var sessionConfig = session.Config{Default: 90 * time.Minute, Max: 2 * time.Hour, Step: 15 * time.Minute, Choices: session.DefaultChoices}

// controlsFor are the session controls (packs/session) for sess, by the app
// name "app", as serve's gateApp makes them: the tests' off card is the one
// serve sends (ADR 0021's decision 18, the code review's C14).
func controlsFor(sess *session.Session) *controls.Controls {
	return &controls.Controls{
		App: "app", Choices: sessionConfig.Choices, Default: sessionConfig.Default, Step: sessionConfig.Step,
		Location: time.UTC, Session: sess,
	}
}

// sessionPipeline is a pipeline of passThrough on source src, with an app
// session on clk, started at sessionStart for 90 minutes.
func sessionPipeline(t *testing.T, clk *fakeClock) (*pipeline.Pipeline, *session.Session) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	clk.set(sessionStart)
	sess := session.New(sessionConfig, clk.Now)
	loc := london(t)
	app := pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
		Location:   loc,
		Session:    sess,
		OffCard:    controlsFor(sess).OffCard,
		Warning:    func(now time.Time) (kit.Card, bool) { return sess.Warning(now, loc) },
	}
	p, err := pipeline.New(app, clk)
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Start(0); err != nil {
		t.Fatal(err)
	}
	return p, sess
}

// has is whether outs hold a card with id, or with clear, a clear of it.
func has(outs []pipeline.Out, id string, clear bool) bool {
	return slices.ContainsFunc(outs, func(o pipeline.Out) bool {
		if clear {
			return o.Clear == id
		}
		return o.Card != nil && o.Card.ID == id
	})
}

// TestSessionEndsOnTime (S1-4, R1.4): a session from 07:15 to 08:45 holds a
// card that would live until 09:00. Ticking each second, as serve does, the
// session ends within 5 s of 08:45: the card is cleared and the off card is
// shown. A second before 08:45, neither happens.
func TestSessionEndsOnTime(t *testing.T) {
	clk := newClock(time.Time{})
	p, _ := sessionPipeline(t, clk)
	got := feed(t, p, signalEvent(kit.Signal{
		ID: "s1", Source: "src", Kind: "test.thing", Key: "test:thing:1",
		At: sessionStart, Expires: sessionStart.Add(105 * time.Minute), Sensitivity: kit.Public,
		Facts: map[string]any{"name": "Alpha", "due": 7},
	}))
	if !has(got, "test:thing:1", false) {
		t.Fatalf("in the session, the signal gave %s; want its card", show(got))
	}

	clk.set(sessionEnds.Add(-time.Second))
	if got := feed(t, p, tick()); has(got, "test:thing:1", true) || has(got, controls.OffID, false) {
		t.Errorf("at 08:44:59, a tick gave %s; want the session still on", show(got))
	}
	var ended []pipeline.Out
	for at := sessionEnds; at.Before(sessionEnds.Add(5*time.Second)) && !has(ended, controls.OffID, false); at = at.Add(time.Second) {
		clk.set(at)
		ended = append(ended, feed(t, p, tick())...)
	}
	if !has(ended, "test:thing:1", true) || !has(ended, controls.OffID, false) {
		t.Errorf("from 08:45:00 to 08:45:04, the ticks gave %s; want the card cleared and the off card", show(ended))
	}
}

// cardIn is the card with id in outs.
func cardIn(outs []pipeline.Out, id string) (kit.Card, bool) {
	for _, o := range outs {
		if o.Card != nil && o.Card.ID == id {
			return *o.Card, true
		}
	}
	return kit.Card{}, false
}

// TestEndsSoonWarning (S1-4, R1.5): with 10 minutes or less of the session
// left, the board says when it ends. The card is the warn scene's
// (testdata/screens/warn.ndjson, from the approved mockup): at 08:35, an
// interrupt notice reading "Ending at 08:45" (ADR 0021's decision 6 drops
// the mockup's "10 min left"), live until the session's end, offering +15,
// OK and End now. At 10m01s left there's none, and once the session ends,
// it's cleared.
func TestEndsSoonWarning(t *testing.T) {
	clk := newClock(time.Time{})
	p, _ := sessionPipeline(t, clk)
	clk.set(sessionEnds.Add(-10*time.Minute - time.Second))
	if got := feed(t, p, tick()); has(got, "session:warn", false) {
		t.Errorf("at 08:34:59, a tick gave %s; want no warning yet", show(got))
	}
	clk.set(sessionEnds.Add(-10 * time.Minute))
	warn, ok := cardIn(feed(t, p, tick()), "session:warn")
	if !ok {
		t.Fatal("at 08:35, a tick gave no session:warn card")
	}
	want := kit.Card{
		ID: "session:warn", Type: kit.CardNotice, Class: kit.Interrupt,
		Lines:   []string{"Ending at 08:45"},
		Expires: sessionEnds,
		Actions: []kit.Action{{ID: "extend", Verb: "act", Label: "+15"}, {ID: "ok", Verb: "ack", Label: "OK"}, {ID: "end", Verb: "act", Label: "End now"}},
	}
	if warn.Type != want.Type || warn.Class != want.Class || !slices.Equal(warn.Lines, want.Lines) || !warn.Expires.Equal(want.Expires) || !slices.Equal(warn.Actions, want.Actions) {
		t.Errorf("at 08:35, the warning is\n  %+v\nwant\n  %+v", warn, want)
	}
	clk.set(sessionEnds.Add(-5 * time.Minute))
	if got := feed(t, p, tick()); has(got, "session:warn", false) {
		t.Errorf("at 08:40, a tick gave %s; want the warning sent once", show(got))
	}
	clk.set(sessionEnds)
	if got := feed(t, p, tick()); !has(got, "session:warn", true) {
		t.Errorf("at 08:45, a tick gave %s; want the warning cleared with the session", show(got))
	}
}

// TestSessionCardsBuiltOncePerMinute (S1-4, phase 2's R9.4, ADR 0021's
// decision 18, the code review's C16): the session's cards change once a
// minute, or when the session does, so over a poll's 50 signals from
// 08:00:00 to 08:00:49 they're built once, not once a signal. They're
// counted at the seam, App.SessionCards: the controls' Cards, counting. At
// 08:01 they're built again, and the strip goes out with the new minute.
func TestSessionCardsBuiltOncePerMinute(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(sessionStart)
	sess := session.New(sessionConfig, clk.Now)
	c := controlsFor(sess)
	built := 0
	p, err := pipeline.New(pipeline.App{
		Registry:     registry(),
		Processors:   []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
		Session:      sess,
		OffCard:      c.OffCard,
		SessionVerb:  c.Verb,
		SessionCards: func(now time.Time) []kit.Card { built++; return c.Cards(now) },
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Start(0); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	for i := range 50 {
		clk.set(at.Add(time.Duration(i) * time.Second))
		feed(t, p, signalEvent(thing("src", fmt.Sprint(i), 7, time.Time{}, time.Time{})))
	}
	if built != 1 {
		t.Errorf("over 50 signals from 08:00:00 to 08:00:49, the session's cards were built %d times; want once", built)
	}
	clk.set(at.Add(time.Minute))
	got := feed(t, p, tick())
	if built != 2 || !has(got, controls.StripID, false) {
		t.Errorf("at 08:01, a tick built the session's cards %d times in all and gave %s; want twice, and the strip", built, show(got))
	}
}

// TestEndsSoonWarningText (S1-4, R1.5, ADR 0021's decision 6, the code
// review's C10): the warning is sent once, so it says only what stays true
// until the end: for the 07:15–08:45 session, extended at 08:00 to 09:00,
// the warning at 08:50 reads "Ending at 09:00", with no count of the
// minutes left.
func TestEndsSoonWarningText(t *testing.T) {
	clk := newClock(time.Time{})
	p, sess := sessionPipeline(t, clk)
	clk.set(time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC))
	if err := sess.Extend(); err != nil { // 08:45 to 09:00
		t.Fatal(err)
	}
	clk.set(time.Date(2026, 11, 2, 8, 50, 0, 0, time.UTC))
	warn, ok := cardIn(feed(t, p, tick()), session.WarnID)
	if want := []string{"Ending at 09:00"}; !ok || !slices.Equal(warn.Lines, want) {
		t.Errorf("at 08:50, the warning reads %q (sent %v); want %q", warn.Lines, ok, want)
	}
}

// TestExtendCapsAtMax (S1-4, R1.6): each extension of the 07:15–08:45
// session adds session.step, 15 minutes, but never past session.max, 2 h,
// from its start: at 08:00, three extensions end it at 09:00, then 09:15,
// then still 09:15 (07:15 + 2 h). The session is on at 09:14:59, and ends at
// 09:15.
func TestExtendCapsAtMax(t *testing.T) {
	clk := newClock(time.Time{})
	p, sess := sessionPipeline(t, clk)
	clk.set(time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC))
	for i, want := range []string{"09:00", "09:15", "09:15"} {
		if err := sess.Extend(); err != nil {
			t.Fatalf("extension %d: %v", i+1, err)
		}
		if got := sess.Ends().Format("15:04"); got != want {
			t.Errorf("after extension %d, the session ends at %s; want %s", i+1, got, want)
		}
	}
	capped := sessionStart.Add(2 * time.Hour)
	clk.set(capped.Add(-time.Second))
	if got := feed(t, p, tick()); has(got, controls.OffID, false) {
		t.Errorf("at 09:14:59, a tick gave %s; want the session still on", show(got))
	}
	clk.set(capped)
	if got := feed(t, p, tick()); !has(got, controls.OffID, false) {
		t.Errorf("at 09:15, a tick gave %s; want the session ended and the off card", show(got))
	}
}

// TestMutedSessionPlaysNoTone (S1-4, R3.2): in a session at 08:00, outside
// quiet hours, with a policy that makes every candidate an interrupt, an
// interrupt plays its tone. Muted, the next is still an interrupt, with no
// tone; unmuted, the one after plays it again.
func TestMutedSessionPlaysNoTone(t *testing.T) {
	clk := newClock(time.Time{})
	t.Setenv("HOME", t.TempDir())
	clk.set(sessionStart)
	sess := session.New(sessionConfig, clk.Now)
	p, err := pipeline.New(pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
		Policy:     alwaysInterrupt,
		Session:    sess,
		OffCard:    controlsFor(sess).OffCard,
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	if err := sess.Start(0); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	for i, tc := range []struct {
		muted bool
		tone  string
	}{{false, "interrupt"}, {true, ""}, {false, "interrupt"}} {
		if err := sess.SetMuted(tc.muted); err != nil {
			t.Fatal(err)
		}
		cd := cardOf(t, p, clk, at.Add(time.Duration(i)*time.Minute), thing("src", fmt.Sprint(i), 7, time.Time{}, time.Time{}))
		if cd.Class != kit.Interrupt || cd.Tone != tc.tone {
			t.Errorf("muted %v, an interrupt went out as %v with tone %q; want interrupt with tone %q", tc.muted, cd.Class, cd.Tone, tc.tone)
		}
	}
}

// opOnVerb is a test processor: act going proposes a candidate for the op
// "model", worded by test.line.
type opOnVerb struct{ passThrough }

func (opOnVerb) OnVerb(_ context.Context, v kit.Verb, _ kit.State) ([]kit.Candidate, error) {
	return []kit.Candidate{{Key: "test:op:" + v.Card, Source: "src", Template: "test.line", Op: "model", Text: "what now?"}}, nil
}

// TestOffRunsNoOp (S1-4, R1.1): while no session runs, a verb whose
// processor proposes a candidate for an op makes no call to the LLM and no
// card; the off card is the only one.
func TestOffRunsNoOp(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	clk := newClock(sessionStart)
	fake := script(t, "") // no LLM: phase 1's ops hold their own clients
	sess := session.New(sessionConfig, clk.Now)
	p, err := pipeline.New(pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: opOnVerb{}}},
		Ops:        map[string]pipeline.Op{"model": modelOp{"model", fake}},
		Session:    sess,
		OffCard:    controlsFor(sess).OffCard,
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	got := feed(t, p, verbEvent(kit.Verb{Verb: kit.VerbAct, Card: "test:thing:1", Action: "going"}))
	if n := len(fake.Calls()); n != 0 {
		t.Errorf("off, the verb's candidate called the LLM %d times; want none", n)
	}
	if len(got) != 1 || !has(got, controls.OffID, false) {
		t.Errorf("off, the verb gave %s; want the off card only", show(got))
	}
}

// scheduledPipeline is a pipeline of passThrough on source src, with an app
// session on clk whose profile has the [[sessions]] entry slot, in London.
func scheduledPipeline(t *testing.T, clk *fakeClock, slot kit.Params) (*pipeline.Pipeline, *session.Session) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	s, err := session.ParseSlot(slot)
	if err != nil {
		t.Fatal(err)
	}
	cfg := sessionConfig
	cfg.Schedule, cfg.Location = []session.Slot{s}, london(t)
	sess := session.New(cfg, clk.Now)
	p, err := pipeline.New(pipeline.App{
		Registry:   registry(),
		Processors: []pipeline.Processor{{From: "src", Processor: passThrough{template: "test.line"}}},
		Location:   cfg.Location,
		Session:    sess,
		OffCard:    controlsFor(sess).OffCard,
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	return p, sess
}

// tuesday is the [[sessions]] entry of design §Profile additions, on
// Tuesdays only.
var tuesday = kit.Params{"days": "Tue", "at": "07:30", "for": "90m"}

// TestScheduledSessionStarts (S1-4, R1.7): with [[sessions]] days = "Tue",
// at = "07:30", for = "90m", ticking as serve does, the app is off at 07:30
// on Monday 2 November and at 07:29:59 on Tuesday 3 November. At 07:30 on
// Tuesday a session starts, as if on had run: the off card is cleared, a
// signal makes its card, and the session ends at 09:00.
func TestScheduledSessionStarts(t *testing.T) {
	clk := newClock(time.Date(2026, 11, 2, 7, 30, 0, 0, time.UTC))
	p, sess := scheduledPipeline(t, clk, tuesday)
	if got := feed(t, p, tick()); !has(got, controls.OffID, false) {
		t.Errorf("at 07:30 on Monday, a tick gave %s; want the off card", show(got))
	}
	clk.set(time.Date(2026, 11, 3, 7, 29, 59, 0, time.UTC))
	feed(t, p, tick())
	if sess.On() {
		t.Errorf("at 07:29:59 on Tuesday, the session is on; want off")
	}
	tue := time.Date(2026, 11, 3, 7, 30, 0, 0, time.UTC)
	clk.set(tue)
	if got := feed(t, p, tick()); !has(got, controls.OffID, true) {
		t.Errorf("at 07:30 on Tuesday, a tick gave %s; want the off card cleared", show(got))
	}
	if cd := cardOf(t, p, clk, tue, thing("src", "1", 7, time.Time{}, time.Time{})); cd.ID != "test:thing:1" {
		t.Errorf("in the scheduled session, the signal gave card %s; want test:thing:1", cd.ID)
	}
	if want := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC); !sess.Ends().Equal(want) {
		t.Errorf("the scheduled session ends at %v; want 09:00", sess.Ends())
	}
}

// TestScheduleExtendsRunningSession (S1-4, R1.7): on Tuesday, a session
// started with on at 07:15 for 30 minutes is running at 07:30, when the
// scheduled one is due. It's extended, not started again: it still started
// at 07:15, now ends at 09:00 (the slot's end, inside 07:15 + 2 h), and its
// card is still live.
func TestScheduleExtendsRunningSession(t *testing.T) {
	clk := newClock(time.Date(2026, 11, 3, 7, 15, 0, 0, time.UTC))
	p, sess := scheduledPipeline(t, clk, tuesday)
	if err := sess.Start(30 * time.Minute); err != nil {
		t.Fatal(err)
	}
	if got := feed(t, p, signalEvent(thing("src", "1", 7, clk.now, clk.now.Add(time.Hour)))); !has(got, "test:thing:1", false) {
		t.Fatalf("at 07:15, the signal gave %s; want its card", show(got))
	}
	clk.set(time.Date(2026, 11, 3, 7, 30, 0, 0, time.UTC))
	if got := feed(t, p, tick()); has(got, "test:thing:1", true) || has(got, controls.OffID, false) {
		t.Errorf("at 07:30, a tick gave %s; want the session running on", show(got))
	}
	started, ends := sess.Span()
	if want := time.Date(2026, 11, 3, 7, 15, 0, 0, time.UTC); !started.Equal(want) {
		t.Errorf("the session started at %v; want still 07:15", started)
	}
	if want := time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC); !ends.Equal(want) {
		t.Errorf("the session ends at %v; want 09:00, the slot's end", ends)
	}
}

// TestExtendMovesTheWarning (S1-4, R1.5, R1.6): the 07:15–08:45 session
// warns at 08:35. Extended then, to 09:00, it has 25 minutes left, so the
// warning is cleared; at 08:50 it warns again, "Ending at 09:00". Extended
// at 08:55 to 09:15, its max, with 20 minutes left, the warning is cleared
// again.
func TestExtendMovesTheWarning(t *testing.T) {
	clk := newClock(time.Time{})
	p, sess := sessionPipeline(t, clk)
	clk.set(sessionEnds.Add(-10 * time.Minute))
	if got := feed(t, p, tick()); !has(got, session.WarnID, false) {
		t.Fatalf("at 08:35, a tick gave %s; want the warning", show(got))
	}
	if err := sess.Extend(); err != nil {
		t.Fatal(err)
	}
	if got := feed(t, p, tick()); !has(got, session.WarnID, true) {
		t.Errorf("extended at 08:35 to 09:00, a tick gave %s; want the warning cleared", show(got))
	}
	clk.set(time.Date(2026, 11, 2, 8, 50, 0, 0, time.UTC))
	warn, ok := cardIn(feed(t, p, tick()), session.WarnID)
	if want := []string{"Ending at 09:00"}; !ok || !slices.Equal(warn.Lines, want) {
		t.Errorf("at 08:50, the warning is %q (sent %v); want %q", warn.Lines, ok, want)
	}
	clk.set(time.Date(2026, 11, 2, 8, 55, 0, 0, time.UTC))
	if err := sess.Extend(); err != nil {
		t.Fatal(err)
	}
	if got := feed(t, p, tick()); !has(got, session.WarnID, true) {
		t.Errorf("extended at 08:55 to 09:15, a tick gave %s; want the warning cleared", show(got))
	}
}
