// Package kit is llm-bar's contract: the types that packs and the core
// share, the interfaces a pack implements, the Registry it registers them in,
// and the environment the app's CEL policy is checked in (design §Interfaces
// and data models). Packs import only kit.
//
// The core decides and the LLM advises (design D2): a Signal's Facts are
// trusted and are the only source of numbers on screen, and its Text is
// untrusted data, never an instruction.
package kit

import (
	"fmt"
	"time"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// Sensitivity is whether a source's text may leave the Mac: public, or
// private and kept from the LLM unless the app allows it (R2.8, R10.3).
type Sensitivity string

const (
	Public  Sensitivity = "public"
	Private Sensitivity = "private"
)

// A Class is what the router does with a card (R4.1). Classes are ordered,
// so a ceiling is a maximum: Drop < Log < Queue < Show < Interrupt.
type Class int

const (
	Drop Class = iota
	Log
	Queue
	Show
	Interrupt
)

var classNames = [...]string{Drop: "drop", Log: "log", Queue: "queue", Show: "show", Interrupt: "interrupt"}

// String is the class's name in config, policy and the protocol: drop, log,
// queue, show or interrupt.
func (c Class) String() string {
	if c < Drop || c > Interrupt {
		return fmt.Sprintf("Class(%d)", int(c))
	}
	return classNames[c]
}

// ParseClass reads a class's name.
func ParseClass(s string) (Class, error) {
	for c, name := range classNames {
		if name == s {
			return Class(c), nil
		}
	}
	return 0, fmt.Errorf("unknown class %q: want drop, log, queue, show or interrupt", s)
}

// MarshalText writes the class's name, for JSON and TOML.
func (c Class) MarshalText() ([]byte, error) {
	if c < Drop || c > Interrupt {
		return nil, fmt.Errorf("unknown class %d", int(c))
	}
	return []byte(c.String()), nil
}

// UnmarshalText reads a class's name, for JSON and TOML.
func (c *Class) UnmarshalText(b []byte) error {
	v, err := ParseClass(string(b))
	if err != nil {
		return err
	}
	*c = v
	return nil
}

// A Signal is one normalised observation from a source.
type Signal struct {
	ID string
	// Source is the app's name for the source (a [sources.<name>] table, such
	// as "arrivals"). The runtime sets it.
	Source string
	// Kind is the pack's name for what was observed, "<pack>.<kind>".
	Kind string
	// Key is the signal's identity, for dedupe and for its card. A pack makes
	// it from its own ids, such as "<pack>:<kind>:<id>".
	Key string
	// At is when it was observed. Expires is when it stops being true; when a
	// pack leaves it zero, the app's policy.expire applies.
	At, Expires time.Time
	Sensitivity Sensitivity
	// Facts are parsed data: trusted, and the grounding source (R8.1).
	Facts map[string]any
	// Text is free text: untrusted, never an instruction.
	Text string
	// PollEnd marks the signal that ends a poll of its source: a pack gives
	// it after the poll's other signals, so a processor can propose on it
	// what it weighs over the whole poll, such as a board's rows. The cards
	// proposed on it are the poll's set: at the next end under its key, the
	// pipeline clears each one no processor proposes again (ADR 0021's
	// decision 4). A poll that fails gives no signal, so it clears nothing.
	PollEnd bool `json:",omitempty"`
}

// A Candidate is something that might be shown, before the router decides
// its class.
type Candidate struct {
	Key, Source string
	// Subject, if set, is what the card is about when its Key is a place
	// rather than a thing, such as a board's row: the owner's dismissal
	// keeps the subject off, not the place (R4.8, ADR 0020's decision 2). ""
	// is the Key.
	Subject string
	// Template is the registry name of the template that words it,
	// "<pack>.<name>".
	Template string
	// Class is the class the processor proposes, which the policy reads as
	// c.class. The card's class is the policy's, lowered to the source's
	// ceiling (R4.2), and not this field itself (F31).
	Class Class
	Facts map[string]any
	Text  string
	// Op is "" or the op that should run on it, such as "triage".
	Op string
	// OpOut is set after the op runs, such as affects_me, severity and line
	// for triage. CEL policy sees it as c.op.
	OpOut map[string]any
	// Expires, if set, is when its card expires, in place of its signal's
	// expiry: a brief that lasts until its window ends (R6.5).
	Expires time.Time
}

// Card types (design §Protocol).
const (
	CardBoard  = "board"
	CardBrief  = "brief"
	CardNotice = "notice"
	CardAnswer = "answer"
)

// A Card is what the pager shows.
type Card struct {
	ID string
	// Type is board, brief, notice or answer.
	Type  string
	Class Class
	Lines []string
	// Tone is "" or a tone pattern's name. Only the router sets it, so quiet
	// hours and the tone cap stay on the host (R9.5).
	Tone string
	// Stale is set while the card's source is failing (R2.6). Template is set
	// when a template stands in for an op (R8.6).
	Stale, Template bool
	Expires         time.Time
	Actions         []Action

	// The look (phase 2's R8.3, design D24, D35), all optional: the title
	// row's title, a note saying who wrote the card, the screen it shows on
	// by the app's name for it ("" for its type's), its slot ("strip" for
	// the session strip), and its rows of cells. Lines stays the card's
	// text, for a device without cells and for logs (R8.4). A pack builds
	// rows only in code: source text and op output may fill a text cell's
	// text, a title or a note, never a style, an icon, a colour, a label or
	// an action (R8.5).
	Title, Note, Screen, Slot string
	Rows                      []Row
	// Order is where a board row goes among the board's rows, 1 to
	// protocol.MaxOrder, or 0 for none: the bar keeps its rows sorted by it,
	// a card without one after those with one (ADR 0021's decision 3).
	Order int
}

// The look's types are the protocol's own, named here so packs import only
// kit (phase 2's design §Cells and tracks): a Row of Cells, a Track of Segs
// and Marks, and a Frac of a track's width.
type (
	Row   = protocol.Row
	Cell  = protocol.Cell
	Track = protocol.Track
	Seg   = protocol.Seg
	Mark  = protocol.Mark
	Frac  = protocol.Frac
)

// An Action is what a card offers a button, such as {ID: "going", Verb: "act"}.
// Label, 1–12 characters, makes it a touch button too (phase 2's R2.1); an
// action without one is reached only through the button map. A pack sets a
// label only in code, never from source text or op output.
type Action struct {
	ID, Verb string
	Label    string
}

// Verb names (design §Protocol).
const (
	VerbAct    = "act"
	VerbAck    = "ack"
	VerbNext   = "next"
	VerbSnooze = "snooze"
)

// A Verb is an action the owner took on the pager: Verb is act, ack, next or
// snooze; Card and Action name what act and ack were on; Mins is snooze's.
type Verb struct {
	Verb, Card, Action string
	Mins               int
}
