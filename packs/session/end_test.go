package session_test

import (
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/session"
)

// TestEndQuestionKeepsTheStrip (S1-3, through the pipeline, R3.2, ADR
// 0021's decision 7, the code review's C3): the bar counts a session as
// running while it holds the strip, so the End question doesn't take the
// strip's place. In a session from 07:15 to 08:45, End at 07:42 sends the
// question and clears nothing; the strip stays held. No clears the
// question only. Asked again, Yes clears both, and the session ends.
func TestEndQuestionKeepsTheStrip(t *testing.T) {
	clk := &clock{}
	sess, c := onAt(t, clk, at(7, 15), 90*time.Minute)
	p := controlled(t, clk, sess, c)
	act := func(card, action string) pipeline.Event {
		return pipeline.Event{Verb: &kit.Verb{Verb: kit.VerbAct, Card: card, Action: action}}
	}

	if got := feedAt(t, p, clk, 7, 40, 0, pipeline.Event{Tick: true}); !sends(got, session.StripID) {
		t.Fatalf("at 07:40, a tick gave %+v; want the strip", got)
	}
	got := feedAt(t, p, clk, 7, 42, 0, act(session.StripID, "end"))
	if !sends(got, session.ConfirmID) || clears(got, session.StripID) {
		t.Errorf("End at 07:42 gave %+v; want the question, and the strip kept", got)
	}
	if got := feedAt(t, p, clk, 7, 43, 0, pipeline.Event{Tick: true}); clears(got, session.StripID) || clears(got, session.ConfirmID) {
		t.Errorf("while the question asks, a tick at 07:43 gave %+v; want both kept", got)
	}
	got = feedAt(t, p, clk, 7, 44, 0, act(session.ConfirmID, "cancel"))
	if !clears(got, session.ConfirmID) || clears(got, session.StripID) {
		t.Errorf("No at 07:44 gave %+v; want the question cleared, and the strip kept", got)
	}
	if !sess.On() {
		t.Fatal("after No, the session has ended; want it running")
	}

	if got := feedAt(t, p, clk, 7, 45, 0, act(session.StripID, "end")); !sends(got, session.ConfirmID) || clears(got, session.StripID) {
		t.Errorf("End again at 07:45 gave %+v; want the question, and the strip kept", got)
	}
	got = feedAt(t, p, clk, 7, 46, 0, act(session.ConfirmID, "confirm:end"))
	if !clears(got, session.ConfirmID) || !clears(got, session.StripID) || sess.On() {
		t.Errorf("Yes at 07:46 gave %+v, the session on %v; want both cleared, and the session ended", got, sess.On())
	}
}

// TestEndQuestionAnsweredWithButtons (S1-3, through the pipeline; R2.5,
// R3.2, R3.4; lane review's A2): the buttons alone answer the End question,
// which holds the screen as an interrupt, so the bar's map sends its verbs
// on it. travel-bar's map sends ack for a BOOT hold and act end for a PWR
// hold. In a session from 07:15 to 08:45: a PWR hold on a row at 07:42 asks;
// a BOOT hold on the question at 07:43 is No, which clears it and keeps the
// session; a PWR hold at 07:44 asks again, and a second PWR hold on the
// question at 07:45 is Yes, which clears both and ends the session.
func TestEndQuestionAnsweredWithButtons(t *testing.T) {
	clk := &clock{}
	sess, c := onAt(t, clk, at(7, 15), 90*time.Minute)
	p := controlled(t, clk, sess, c)
	verb := func(v, card, action string) pipeline.Event {
		return pipeline.Event{Verb: &kit.Verb{Verb: v, Card: card, Action: action}}
	}

	feedAt(t, p, clk, 7, 40, 0, pipeline.Event{Tick: true})
	if got := feedAt(t, p, clk, 7, 42, 0, verb(kit.VerbAct, "tfl:row:1", "end")); !sends(got, session.ConfirmID) || clears(got, session.StripID) {
		t.Fatalf("a PWR hold on a row at 07:42 gave %+v; want the question, and the strip kept", got)
	}
	got := feedAt(t, p, clk, 7, 43, 0, verb(kit.VerbAck, session.ConfirmID, ""))
	if !clears(got, session.ConfirmID) || clears(got, session.StripID) || !sess.On() {
		t.Errorf("a BOOT hold on the question at 07:43 gave %+v, the session on %v; want the question cleared, the strip kept, the session on", got, sess.On())
	}
	if got := feedAt(t, p, clk, 7, 44, 0, verb(kit.VerbAct, "tfl:row:1", "end")); !sends(got, session.ConfirmID) {
		t.Fatalf("a PWR hold on a row at 07:44 gave %+v; want the question again", got)
	}
	got = feedAt(t, p, clk, 7, 45, 0, verb(kit.VerbAct, session.ConfirmID, "end"))
	if !clears(got, session.ConfirmID) || !clears(got, session.StripID) || sess.On() {
		t.Errorf("a PWR hold on the question at 07:45 gave %+v, the session on %v; want both cleared, and the session ended", got, sess.On())
	}
}
