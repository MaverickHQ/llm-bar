package kit

import "github.com/MaverickHQ/llm-bar/kit/protocol"

// Wire is c as it goes on the wire: what the surface sends a pager and what
// a replay writes (F31: one function where serve and replay each had their
// own). It carries phase 2's labels, title, note, screen, slot, order and
// rows; the surface flattens the rows for a device without cells (R8.4).
//
// It lives here, not in kit/protocol, because kit's Row and Cell are
// protocol's (phase 2), so protocol can't import kit.
func (c Card) Wire() protocol.Card {
	actions := make([]protocol.Action, len(c.Actions))
	for i, a := range c.Actions {
		actions[i] = protocol.Action{ID: a.ID, Verb: a.Verb, Label: a.Label}
	}
	return protocol.Card{
		ID: c.ID, Type: c.Type, Class: c.Class.String(), Lines: c.Lines,
		Tone: c.Tone, Stale: c.Stale, Template: c.Template,
		Expires: c.Expires.Unix(), Actions: actions,
		Title: c.Title, Note: c.Note, Screen: c.Screen, Slot: c.Slot, Order: c.Order, Rows: c.Rows,
	}
}
