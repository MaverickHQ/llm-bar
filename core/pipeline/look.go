package pipeline

import (
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// A carder is a template that also makes its card's look (phase 2's R8,
// design §Cells and tracks): its rows of cells, title, screen, slot and
// labelled actions, and its order among the board's rows (ADR 0021's
// decision 3), built only in the pack's code (R8.5). kit.Template
// gives only lines, so a pack whose cards have a look makes its templates
// carders.
type carder interface {
	Card(c kit.Candidate, st kit.State) (kit.Card, error)
}

// typeActions are what a card of each type offers when its template offers
// nothing (phase 2's R3.3, the approved mockup's scenes): a notice is
// dismissed, and a brief and an answer are acknowledged, each with an ack,
// as phase 1 dismisses a card.
var typeActions = map[string][]kit.Action{
	kit.CardNotice: {{ID: "dismiss", Verb: kit.VerbAck, Label: "Dismiss"}},
	kit.CardBrief:  {{ID: "ok", Verb: kit.VerbAck, Label: "OK"}},
	kit.CardAnswer: {{ID: "ok", Verb: kit.VerbAck, Label: "OK"}},
}

// look gives cd, built from c by t, its look: t's, if it's a carder. A card
// whose template gives no actions offers its type's, and a notice, a brief
// or an answer whose template gives no rows shows its lines as text rows.
func (p *Pipeline) look(cd kit.Card, c kit.Candidate, t kit.Template) (kit.Card, error) {
	if ct, ok := t.(carder); ok {
		lk, err := ct.Card(c, p.store)
		if err != nil {
			return cd, fmt.Errorf("pipeline: template %s on %s: %w", c.Template, c.Key, err)
		}
		cd.Rows, cd.Title, cd.Screen, cd.Slot, cd.Order, cd.Actions = cutRows(lk.Rows), cut(lk.Title, protocol.MaxText), lk.Screen, lk.Slot, lk.Order, cutLabels(lk.Actions)
	}
	if len(cd.Actions) == 0 {
		// A copy, so no card shares typeActions' slices.
		cd.Actions = slices.Clone(typeActions[cd.Type])
	}
	if _, ok := typeActions[cd.Type]; ok && len(cd.Rows) == 0 {
		cd.Rows = textRows(cd.Lines)
	}
	return cd, nil
}

// textRows are lines as rows of text, one cell each, as the approved
// mockup's notice, brief and answer show them: the first line plain and the
// rest dim, at most MaxRows of them, each cut to MaxText characters with an
// ellipsis. Lines may hold untrusted text: it fills only a text cell's text
// (phase 2's R8.5).
func textRows(lines []string) []kit.Row {
	var rows []kit.Row
	for i, l := range lines[:min(len(lines), protocol.MaxRows)] {
		cell := kit.Cell{Style: "text", Text: cut(l, protocol.MaxText)}
		if i > 0 {
			cell.Tone = "dim"
		}
		rows = append(rows, kit.Row{Cells: []kit.Cell{cell}})
	}
	return rows
}

// cutCard is cd with its look cut as look cuts a carder's: its rows, its
// action labels, and its title and note to MaxText characters with an
// ellipsis. The pipeline's own cards, the session's, pass through it, as the
// app's name or a model's id in a title or note may be long. It's a copy.
func cutCard(cd kit.Card) kit.Card {
	cd.Rows, cd.Actions = cutRows(cd.Rows), cutLabels(cd.Actions)
	cd.Title, cd.Note = cut(cd.Title, protocol.MaxText), cut(cd.Note, protocol.MaxText)
	return cd
}

// cutNote is a note cut to MaxText characters with an ellipsis.
func cutNote(s string) string { return cut(s, protocol.MaxText) }

// cutCards are cards, each through cutCard.
func cutCards(cards []kit.Card) []kit.Card {
	out := make([]kit.Card, len(cards))
	for i, cd := range cards {
		out[i] = cutCard(cd)
	}
	return out
}

// cutRows are a carder's rows with every cell's text and every track's
// label cut to MaxText characters with an ellipsis (ADR 0021's decision 15):
// a pack may fill them from a source's text, such as a place's name from
// an API, and the protocol refuses a card with one over MaxText, so one long string
// would keep the whole card off the bar. They're copies: the carder's rows
// are left as they were.
func cutRows(rows []kit.Row) []kit.Row {
	if rows == nil {
		return nil
	}
	out := make([]kit.Row, len(rows))
	for i, r := range rows {
		cells := make([]kit.Cell, len(r.Cells))
		for j, c := range r.Cells {
			c.Text = cut(c.Text, protocol.MaxText)
			if c.Track != nil {
				tr := kit.Track{Segs: slices.Clone(c.Track.Segs), Marks: slices.Clone(c.Track.Marks)}
				for k := range tr.Segs {
					tr.Segs[k].Label = cut(tr.Segs[k].Label, protocol.MaxText)
				}
				for k := range tr.Marks {
					tr.Marks[k].Label = cut(tr.Marks[k].Label, protocol.MaxText)
				}
				c.Track = &tr
			}
			cells[j] = c
		}
		out[i] = kit.Row{Cells: cells}
	}
	return out
}

// cutLabels are a carder's actions with each label cut to MaxLabel
// characters with an ellipsis, as cutRows cuts its rows (decision 15): the
// protocol refuses a card with a longer one. They're copies.
func cutLabels(actions []kit.Action) []kit.Action {
	out := slices.Clone(actions)
	for i := range out {
		out[i].Label = cut(out[i].Label, protocol.MaxLabel)
	}
	return out
}

// cut is s cleaned, as core/card cleans a template's lines (the security
// review's note 3): invalid UTF-8 "?" and each control character a space,
// since a pack fills a look from a source's text. Then it's cut to n
// characters, its last an ellipsis if it was longer.
func cut(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(s, "?"))
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
