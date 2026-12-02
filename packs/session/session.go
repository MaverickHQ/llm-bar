// Package session is the kit's session controls (phase 2's R3, design
// §Architecture): the cards a session needs, each with labelled actions, and
// the verbs that answer them. Any app with a [session] has them; the app
// configures only its session's lengths and its button map (R3.5).
//
// Its cards are made in code. No source text or op output reaches a label,
// an action or a cell's style (R8.5, design §Threat notes).
package session

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// A Session is the app's session as the controls change it: core/session's
// Session, which serve passes in. Packs import only kit, whose Session is
// read-only.
type Session interface {
	kit.Session
	// Start starts a session of length d from now, in place of any that's
	// running. It refuses one longer than the app's session.max.
	Start(d time.Duration) error
	// Span is when the running session started and when it ends, both zero
	// while it's off.
	Span() (started, ends time.Time)
	// Extend adds the app's session.step to the running session, but never
	// past session.max from its start.
	Extend() error
	// SetMuted mutes or unmutes the running session's tones until it ends.
	SetMuted(muted bool) error
	// End ends the running session now, if there is one.
	End()
	// WarnOK is the owner's OK on the ends-soon warning: none is due again
	// before the running session's end.
	WarnOK()
	// Next is the start of the next planned session after now, and whether
	// one is planned in the coming week.
	Next(now time.Time) (time.Time, bool)
}

// Controls are an app's session controls.
type Controls struct {
	// App is the app's [app] name, as the off card says it.
	App string
	// Choices are the lengths the off card offers: the app's
	// session.choices (R3.1).
	Choices []time.Duration
	// Default is the length a BOOT hold starts: the app's session.default
	// (R3.1).
	Default time.Duration
	// Step is what +15 adds: the app's session.step (R1.6).
	Step time.Duration
	// Location is the profile's timezone, which the strip's times are in
	// (nil is UTC).
	Location *time.Location
	Session  Session

	// asked is the start of the session End has asked about, while the
	// owner hasn't answered, and zero otherwise (R3.2, D18). Another
	// session, such as one started after this one ran out, isn't asked
	// about.
	asked time.Time
}

// The IDs of the cards the controls show while a session runs.
const (
	StripID   = "session:strip"
	ConfirmID = "session:confirm"
)

// WarnID is the ends-soon warning's ID: the session's own card, which the
// pipeline sends, offering the controls' +15, OK and End now (R1.5).
const WarnID = "session:warn"

// Keep gives c what the owner asked of old, the controls it takes over from
// at a reload (phase 2's R12.9, ADR 0021's decision 8): an End not yet
// answered still asks.
func (c *Controls) Keep(old *Controls) { c.asked = old.asked }

// Cards are the controls' cards at now while a session runs: the session
// strip (R3.2, R9.4), and, once End has asked, the confirm card over it
// (D18). The strip stays while End asks, as the bar counts a session as
// running while it holds the strip (ADR 0021's decision 7). They're none
// while it's off, when the off card is shown instead.
//
// Controls aren't safe for concurrent use: the pipeline, which calls Cards
// and Verb, owns them.
func (c *Controls) Cards(now time.Time) []kit.Card {
	started, ends := c.Session.Span()
	if started.IsZero() {
		return nil
	}
	now = now.Truncate(time.Minute)
	cards := []kit.Card{c.strip(now, started, ends)}
	if c.asked.Equal(started) {
		cards = append(cards, c.confirm(now, started, ends))
	}
	return cards
}

// maxMarks is how many marks a track may hold (R8.6).
const maxMarks = 12

// strip is the session strip at now, for the session from started until
// ends (R9.4, design §Cells and tracks): "on until HH:MM" and the clock, in
// small type; the session's track; and +15, Mute (Sound while muted) and
// End. It's made from now to the minute, so it changes once a minute, and
// it's live until the session ends.
func (c *Controls) strip(now, started, ends time.Time) kit.Card {
	until := ends.In(c.location()).Format("15:04")
	mute := "Mute"
	if c.Session.Muted() {
		mute = "Sound"
	}
	return kit.Card{
		ID: StripID, Type: kit.CardBoard, Class: kit.Show, Slot: "strip",
		Lines: []string{"On until " + until},
		Rows: []kit.Row{
			{Cells: []kit.Cell{{Style: "text", Text: "on until " + until, Size: "small"}, {Style: "clock", Size: "small", Tone: "dim"}}},
			{Cells: []kit.Cell{{Style: "track", Track: c.track(now, started, ends, "")}}},
		},
		Actions: []kit.Action{
			{ID: "extend", Verb: kit.VerbAct, Label: fmt.Sprintf("+%d", c.Step/time.Minute)},
			{ID: "mute", Verb: kit.VerbAct, Label: mute},
			{ID: "end", Verb: kit.VerbAct, Label: "End"},
		},
		Expires: ends,
	}
}

// confirm is the card End gives over the strip (R3.2, D18, ADR 0021's
// decision 7), the approved mockup's confirm screen
// (testdata/screens/confirm.ndjson): an interrupt with no tone, so it holds
// the screen, asking whether to end the app now, over the session's track,
// which says how long is left. Its Yes, confirm:end, ends the session, and
// its No, cancel, clears it.
func (c *Controls) confirm(now, started, ends time.Time) kit.Card {
	ask := "End " + c.App + " now?"
	left := (ends.Sub(now) + time.Minute - 1) / time.Minute
	until := ends.In(c.location()).Format("15:04")
	return kit.Card{
		ID: ConfirmID, Type: kit.CardNotice, Class: kit.Interrupt,
		Lines: []string{fmt.Sprintf("%s %d min left; it would end at %s", ask, left, until)},
		Rows: []kit.Row{
			{Cells: []kit.Cell{{Style: "text", Text: ask}}},
			{Cells: []kit.Cell{{Style: "track", Track: c.track(now, started, ends, fmt.Sprintf("%d min left · it would end at %s", left, until))}}},
		},
		Actions: []kit.Action{
			{ID: "cancel", Verb: kit.VerbAct, Label: "No"},
			{ID: "confirm:end", Verb: kit.VerbAct, Label: "Yes, end"},
		},
		Expires: ends,
	}
}

// track is the session's track at now, from its start to its end (R9.4):
// its ends; a tick every Step; a ring at now; and a dim segment up to now,
// then an accent one, labelled left, to the end.
func (c *Controls) track(now, started, ends time.Time, left string) *kit.Track {
	at := func(t time.Time) kit.Frac { return frac(t.Sub(started), ends.Sub(started)) }
	marks := []kit.Mark{{At: 0, Kind: "end"}}
	// Room is kept for the far end and the ring.
	for t := started.Add(c.Step); c.Step > 0 && t.Before(ends) && len(marks) < maxMarks-2; t = t.Add(c.Step) {
		marks = append(marks, kit.Mark{At: at(t), Kind: "tick"})
	}
	ring := at(now)
	return &kit.Track{
		Segs:  []kit.Seg{{To: ring, Tone: "dim"}, {To: 1, Tone: "accent", Label: left}},
		Marks: append(marks, kit.Mark{At: 1, Kind: "end"}, kit.Mark{At: ring, Kind: "ring"}),
	}
}

// frac is d as a fraction of span, held to 0–1 and rounded to 4 places, as
// a track writes it.
func frac(d, span time.Duration) kit.Frac {
	if span <= 0 {
		return 0
	}
	f := min(max(float64(d)/float64(span), 0), 1)
	return kit.Frac(math.Round(f*1e4) / 1e4)
}

// next is the next planned session's start after now, if c has a session
// with one planned in the coming week.
func (c *Controls) next(now time.Time) (time.Time, bool) {
	if c.Session == nil {
		return time.Time{}, false
	}
	return c.Session.Next(now)
}

// location is c's Location, or UTC.
func (c *Controls) location() *time.Location {
	if c.Location == nil {
		return time.UTC
	}
	return c.Location
}

// OffID is the off card's ID.
const OffID = "session:off"

// offLife is how long an off card is live on the pager: the pipeline makes it
// again well before then, for as long as the app stays off.
const offLife = 24 * time.Hour

// startPrefix begins the ID of an off card's action that starts a session,
// as in "start:1h" (design §Protocol (the controls)).
const startPrefix = "start:"

// OffCard is the app's off card, made at now (R1.1, R3.1, R7.8, design
// §Protocol (the controls)): a notice that the app is off, with the clock,
// large, and the next planned session, if one is planned in the coming week,
// offering each of Choices as a labelled act, start:<length>, that starts a
// session of that length. Its title and rows are the approved mockup's off
// screen (testdata/screens/off.ndjson).
//
// It's an interrupt with no tone, so it holds the bar's screen while the app
// is off (R7.9, design §Screens, ADR 0011). The pipeline sends it as it is,
// not through the router, so quiet hours, which lower a routed interrupt to
// show, leave it so.
func (c *Controls) OffCard(now time.Time) kit.Card {
	actions := make([]kit.Action, len(c.Choices))
	for i, d := range c.Choices {
		actions[i] = kit.Action{ID: startPrefix + short(d), Verb: kit.VerbAct, Label: Label(d)}
	}
	off := c.App + " is off"
	rows := []kit.Row{{Cells: []kit.Cell{{Style: "clock", Size: "huge"}, {Style: "text", Text: off}}}}
	if next, ok := c.next(now); ok {
		next = next.In(c.location())
		day := strings.ToLower(next.Weekday().String()[:3])
		rows = append(rows, kit.Row{Cells: []kit.Cell{{Style: "text", Text: "next: " + day + " " + next.Format("15:04"), Tone: "dim", Size: "small"}}})
	}
	rows = append(rows, kit.Row{Cells: []kit.Cell{{Style: "text", Text: "tap to start", Tone: "dim", Size: "small"}}})
	return kit.Card{
		ID: OffID, Type: kit.CardNotice, Class: kit.Interrupt,
		Lines:   []string{off},
		Title:   "start " + c.App + " for",
		Rows:    rows,
		Actions: actions,
		Expires: now.Add(offLife),
	}
}

// Verb answers v if it's one of the controls', and says whether it was:
//   - ack on the off card starts a session of Default: a BOOT hold, which
//     travel-bar's map sends as ack, while the off card holds the screen
//     (R3.1, ADR 0012);
//   - act end, on any card but the confirm card, asks before ending the
//     running session: the strip's End and the warning's, and a PWR hold,
//     which the button map sends on the card the bar has selected (R3.2,
//     D18);
//   - ack on the ends-soon warning, its OK and a BOOT hold, clears it until
//     the session's end, which an extension moves (ADR 0021's decision 6);
//
// and on the session's own cards, whose IDs begin "session:":
//   - an off card's start:<length> starts a session of that length, if
//     it's one of Choices (R3.1): a verb can't start a length the card
//     doesn't offer;
//   - extend, the strip's +15 and the warning's, adds Step (R1.6);
//   - the strip's mute mutes the session's tones, or, while they're muted
//     and it reads Sound, unmutes them (R3.2);
//   - the confirm card's confirm:end ends the session, and its cancel
//     clears the question, the strip still held; with the buttons alone,
//     a PWR hold on it (act end) is Yes and a BOOT hold (ack) is No (R2.5).
func (c *Controls) Verb(v kit.Verb) (bool, error) {
	ours := v.Verb == kit.VerbAck && (v.Card == OffID || v.Card == WarnID || v.Card == ConfirmID) ||
		v.Verb == kit.VerbAct && (v.Action == "end" || strings.HasPrefix(v.Card, "session:"))
	if !ours {
		return false, nil
	}
	if c.Session == nil {
		return true, errors.New("session: the app has no session")
	}
	switch {
	case v.Verb == kit.VerbAck && v.Card == WarnID:
		c.Session.WarnOK()
		return true, nil
	case v.Verb == kit.VerbAck && v.Card == ConfirmID:
		// A BOOT hold on the question, with the buttons alone, is No (R2.5).
		c.asked = time.Time{}
		return true, nil
	case v.Verb == kit.VerbAck:
		return true, c.Session.Start(c.Default)
	case v.Card == ConfirmID && (v.Action == "confirm:end" || v.Action == "end"):
		// Yes, or a second PWR hold on the question (R2.5, R3.4).
		c.asked = time.Time{}
		c.Session.End()
		return true, nil
	case v.Action == "end":
		c.asked, _ = c.Session.Span()
		return true, nil
	case v.Card == ConfirmID && v.Action == "cancel":
		c.asked = time.Time{}
		return true, nil
	case v.Card == OffID && strings.HasPrefix(v.Action, startPrefix):
		d, err := time.ParseDuration(strings.TrimPrefix(v.Action, startPrefix))
		if err != nil || !slices.Contains(c.Choices, d) {
			return true, fmt.Errorf("session: %q isn't a length the off card offers", v.Action)
		}
		return true, c.Session.Start(d)
	case v.Action == "extend":
		return true, c.Session.Extend()
	case v.Card == StripID && v.Action == "mute":
		return true, c.Session.SetMuted(!c.Session.Muted())
	}
	return false, nil
}

// short is d as an action's ID writes it: whole hours as "2h", and whole
// minutes as "90m".
func short(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return fmt.Sprintf("%dh", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%dm", d/time.Minute)
	}
	return d.String()
}

// Label is d as a button reads it: whole hours as "2 h", and whole minutes
// as "90 min" (design §Protocol (the controls)).
func Label(d time.Duration) string {
	switch {
	case d%time.Hour == 0:
		return fmt.Sprintf("%d h", d/time.Hour)
	case d%time.Minute == 0:
		return fmt.Sprintf("%d min", d/time.Minute)
	}
	return d.String()
}
