package session_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	core "github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/session"
)

// controlled is a pipeline with no processors, held to the session sess by
// the controls c, with the ends-soon warning, as serve's gateApp wires it.
func controlled(t *testing.T, clk *clock, sess *core.Session, c *session.Controls) *pipeline.Pipeline {
	t.Helper()
	p, err := pipeline.New(pipeline.App{
		Registry:     &kit.Registry{},
		Session:      sess,
		OffCard:      c.OffCard,
		SessionVerb:  c.Verb,
		SessionCards: c.Cards,
		Warning:      func(now time.Time) (kit.Card, bool) { return sess.Warning(now, time.UTC) },
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// feedAt feeds p ev at the clock's time hh:mm:ss on 3 November, and gives
// what it sends.
func feedAt(t *testing.T, p *pipeline.Pipeline, clk *clock, hh, mm, ss int, ev pipeline.Event) []pipeline.Out {
	t.Helper()
	clk.at = at(hh, mm).Add(time.Duration(ss) * time.Second)
	outs, err := p.Feed(context.Background(), ev)
	if err != nil {
		t.Fatalf("at %s: %v", clk.at.Format("15:04:05"), err)
	}
	return outs
}

// sends is whether outs send the card id, and clears whether they clear it.
func sends(outs []pipeline.Out, id string) bool {
	return slices.ContainsFunc(outs, func(o pipeline.Out) bool { return o.Card != nil && o.Card.ID == id })
}

func clears(outs []pipeline.Out, id string) bool {
	return slices.ContainsFunc(outs, func(o pipeline.Out) bool { return o.Clear == id })
}

// TestWarnOKClearsIt (S1-4 with the controls, R1.5, ADR 0021's decision 6,
// the code review's C2): in a session from 07:15 to 08:45, the warning comes
// at 08:35. The owner's OK on it, ack on session:warn, clears it at once,
// and it doesn't come back before 08:45. +15 at 08:40 moves the end to
// 09:00, and a new warning comes at 08:50, ten minutes before it, and not a
// second sooner.
func TestWarnOKClearsIt(t *testing.T) {
	clk := &clock{}
	sess, c := onAt(t, clk, at(7, 15), 90*time.Minute)
	p := controlled(t, clk, sess, c)
	tick := pipeline.Event{Tick: true}

	if got := feedAt(t, p, clk, 8, 35, 0, tick); !sends(got, core.WarnID) {
		t.Fatalf("at 08:35, a tick gave %+v; want the warning", got)
	}
	ok := pipeline.Event{Verb: &kit.Verb{Verb: kit.VerbAck, Card: core.WarnID, Action: "ok"}}
	if got := feedAt(t, p, clk, 8, 35, 20, ok); !clears(got, core.WarnID) {
		t.Errorf("OK on the warning at 08:35:20 gave %+v; want it cleared", got)
	}
	for _, mm := range []int{36, 38, 39} {
		if got := feedAt(t, p, clk, 8, mm, 0, tick); sends(got, core.WarnID) {
			t.Errorf("after OK, a tick at 08:%d gave the warning again; want it gone until 08:45", mm)
		}
	}

	extend := pipeline.Event{Verb: &kit.Verb{Verb: kit.VerbAct, Card: session.StripID, Action: "extend"}}
	if got := feedAt(t, p, clk, 8, 40, 0, extend); sends(got, core.WarnID) {
		t.Errorf("+15 at 08:40, to 09:00, gave the warning; want none with 20 minutes left")
	}
	if got := feedAt(t, p, clk, 8, 49, 59, tick); sends(got, core.WarnID) {
		t.Errorf("at 08:49:59, a tick gave the warning; want none before 08:50")
	}
	got := feedAt(t, p, clk, 8, 50, 0, tick)
	i := slices.IndexFunc(got, func(o pipeline.Out) bool { return o.Card != nil && o.Card.ID == core.WarnID })
	if i < 0 || !got[i].Card.Expires.Equal(at(9, 0)) {
		t.Errorf("at 08:50, a tick gave %+v; want a new warning, live until 09:00", got)
	}
}
