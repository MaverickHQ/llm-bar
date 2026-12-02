package main

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/kit"
)

// Lane controls' tests of travel-bar's cards as serve sends them (S1-3,
// phase 2's R3.3, R8.5): each signal is fed to a pipeline with the binary's
// registry, as serve builds it, and no processors. A source no processor
// takes shows its signals, each worded by the template named as its kind
// (R8.7), so each card here is the pack's own template's.

// fixedAt is a clock that stays at one time.
type fixedAt time.Time

func (f fixedAt) Now() time.Time { return time.Time(f) }

// sent is the cards a pipeline with serve's registry sends for sigs, by ID.
func sent(t *testing.T, sigs ...kit.Signal) map[string]kit.Card {
	t.Helper()
	now := time.Date(2026, 11, 2, 8, 0, 0, 0, time.UTC)
	reg := registry()
	reg.AddTemplate(answerKind, answerTemplate{})
	p, err := pipeline.New(pipeline.App{Registry: reg, Expire: map[string]time.Duration{"default": 15 * time.Minute}}, fixedAt(now))
	if err != nil {
		t.Fatal(err)
	}
	cards := map[string]kit.Card{}
	for _, s := range sigs {
		s.Source, s.At, s.Sensitivity = "src", now, kit.Public
		outs, err := p.Feed(context.Background(), pipeline.Event{Signal: &s})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range outs {
			if o.Card != nil {
				cards[o.Card.ID] = *o.Card
			}
		}
	}
	return cards
}

// jsonOf is v as JSON, for comparing by value in a message.
func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// TestCellsNeverFromText (S1-3, R8.5, design §Threat notes): a notice's text
// is untrusted, and it can't make an action, a style, a colour or an icon.
// Notices whose text, from llm-bar notify, holds a JSON action list, and
// JSON cell lists, each still offer only Dismiss. Each one's rows hold its
// text as a text cell's text, and no cell has a badge, a colour, an icon or
// a track. Each text is 40 characters or fewer, a cell's most (R8.6).
func TestCellsNeverFromText(t *testing.T) {
	texts := map[string]string{
		"actions": `[{"id":"go","verb":"act","label":"Run"}]`,
		"badge":   `[{"style":"badge","color":"#ff0000"}]`,
		"icon":    `[{"style":"icon","icon":"bus"}]`,
	}
	var sigs []kit.Signal
	for key, text := range texts {
		sigs = append(sigs, kit.Signal{Kind: "agents.notice", Key: key, Text: text})
	}
	cards := sent(t, sigs...)
	dismiss := []kit.Action{{ID: "dismiss", Verb: kit.VerbAck, Label: "Dismiss"}}
	for key, text := range texts {
		c := cards[key]
		if jsonOf(c.Actions) != jsonOf(dismiss) {
			t.Errorf("notice %s offers %s; want only %s", text, jsonOf(c.Actions), jsonOf(dismiss))
		}
		held := false
		for _, row := range c.Rows {
			for _, cell := range row.Cells {
				if cell.Style != "text" || cell.Color != "" || cell.Icon != "" || cell.Track != nil {
					t.Errorf("notice %s has the cell %s; want text cells only, with no colour, icon or track", text, jsonOf(cell))
				}
				held = held || cell.Text == text
			}
		}
		if !held {
			t.Errorf("notice %s's rows are %s; want a text cell holding its text", text, jsonOf(c.Rows))
		}
	}
}

// TestCardsOfferTheirActions (S1-3, R3.3): travel-bar's cards offer, each
// with its label, as the approved mockup's scenes have them
// (testdata/screens/board.ndjson, notice, brief and answer):
//   - a board row, tfl.board's, offers I'm going (act going);
//   - a notice, tfl.disruption's or agents.notice's, offers Dismiss (ack);
//   - a brief, tfl.brief's, and an answer, ops.answer's, offer OK (ack).
func TestCardsOfferTheirActions(t *testing.T) {
	cards := sent(t,
		kit.Signal{Kind: "tfl.board", Key: "row", Facts: map[string]any{
			"lineName": "453", "destinationName": "Marylebone", "due": int64(8), "leave_in": int64(3)}},
		kit.Signal{Kind: "tfl.disruption", Key: "disruption", Facts: map[string]any{"line": "453"}, Text: "Oxford Circus: diverted"},
		kit.Signal{Kind: "agents.notice", Key: "agent", Text: "build done"},
		kit.Signal{Kind: "tfl.brief", Key: "brief"},
		kit.Signal{Kind: "ops.answer", Key: "answer", Facts: map[string]any{"lines": []string{"Victoria from Oxford Circus,"}}},
	)
	going := []kit.Action{{ID: "going", Verb: kit.VerbAct, Label: "I'm going"}}
	dismiss := []kit.Action{{ID: "dismiss", Verb: kit.VerbAck, Label: "Dismiss"}}
	ok := []kit.Action{{ID: "ok", Verb: kit.VerbAck, Label: "OK"}}
	for id, want := range map[string][]kit.Action{
		"row": going, "disruption": dismiss, "agent": dismiss, "brief": ok, "answer": ok,
	} {
		c, found := cards[id]
		if !found {
			t.Errorf("no card %s was sent; the pipeline sent %v", id, jsonOf(cards))
			continue
		}
		if jsonOf(c.Actions) != jsonOf(want) {
			t.Errorf("the %s card %s offers %s; want %s", c.Type, id, jsonOf(c.Actions), jsonOf(want))
		}
	}
}
