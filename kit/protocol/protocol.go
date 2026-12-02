// Package protocol is the NDJSON protocol between the host and the pager
// (design §Protocol): one JSON object per line, at most MaxLine bytes, over
// the SSH link. Each object's "t" names its type.
//
// This file holds the message types; codec.go holds Encode and Decode. The
// rules every reader checks, here and in the firmware, are in
// testdata/protocol/README.md, with a valid and an invalid example of each
// message.
package protocol

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
)

// MaxLine is the longest line, in bytes, without its newline.
const MaxLine = 4096

// A Message is one line's object. Type is its "t".
type Message interface {
	Type() string
}

// Message types, host to device.
const (
	TypeSetup = "setup"
	TypeTime  = "time"
	TypeCard  = "card"
	TypeClear = "clear"
	TypePong  = "pong"
)

// Message types, device to host.
const (
	TypeHello  = "hello"
	TypeVerb   = "verb"
	TypeStatus = "status"
	TypePing   = "ping"
)

// Setup is what the host sends after hello: the app's screens, button map,
// offline fetch and credits (R9.2, R9.10, design D6). The device stores it.
type Setup struct {
	Screens []string `json:"screens"`
	// Buttons maps a button and press, such as "BOOT.short", to a verb, with
	// its action or minutes after a colon: "act:going", "snooze:30".
	Buttons map[string]string `json:"buttons"`
	Offline *Offline          `json:"offline,omitempty"`
	Credits []string          `json:"credits"`
	// Display is the look (phase 2's R6, design D30); nil for phase 1's.
	Display *Display `json:"display,omitempty"`
}

// Display is the theme to draw in and the backlight's percent while on and
// while dimmed (phase 2's R6.4, R6.6). A device draws a theme it doesn't
// know as platform.
type Display struct {
	Theme  string `json:"theme"`
	Bright int    `json:"bright"`
	Dim    int    `json:"dim"`
}

// Offline is what the device fetches itself after the link has been down for
// 60 s (R9.6).
type Offline struct {
	URL    string `json:"url"`
	Format string `json:"format"` // which of the firmware's parsers reads it
	EveryS int    `json:"every_s"`
}

// Time is the host's clock, sent on connect, every 10 min, and as the app's
// timezone changes its offset (the code review's C2).
type Time struct {
	Unix int64 `json:"unix"`
	// UTCOffset is the app's timezone's offset from UTC at Unix, in
	// seconds, whole minutes within ±MaxUTCOffset: a clock reads Unix +
	// UTCOffset. Left out when 0, which a reader takes it as.
	UTCOffset int `json:"utc_offset_s,omitempty"`
}

// CardMsg carries one card to show.
type CardMsg struct {
	Card Card `json:"card"`
}

// Card is a card on the wire.
type Card struct {
	ID       string   `json:"id"`
	Type     string   `json:"type"`  // board, brief, notice or answer
	Class    string   `json:"class"` // show or interrupt; the router doesn't send the others
	Lines    []string `json:"lines"`
	Tone     string   `json:"tone"`
	Stale    bool     `json:"stale"`
	Template bool     `json:"template"`
	Expires  int64    `json:"expires"` // Unix seconds, host time
	Actions  []Action `json:"actions"`

	// The look (phase 2's R8.3, design D24, D35), all optional. Title is
	// the title row's; Note says who wrote the card; Screen is the screen it
	// shows on, by setup's name for it ("" for its type's); Slot is "strip"
	// for the session strip.
	Title  string `json:"title,omitempty"`
	Note   string `json:"note,omitempty"`
	Screen string `json:"screen,omitempty"`
	Slot   string `json:"slot,omitempty"`
	// Order is where a board row goes among the board's rows, 1 to
	// MaxOrder, or 0 for none: the device keeps them sorted by it, a card
	// without one after those with one, ties in arrival order (ADR 0021's
	// decision 3).
	Order int `json:"order,omitempty"`
	// Rows are what the card shows, as cells; Lines stays its text, for a
	// device without Caps.Cells and for logs (R8.4).
	Rows []Row `json:"rows,omitempty"`
}

// A Row is one row of cells, laid out left to right (phase 2's R8.1).
type Row struct {
	Cells []Cell `json:"cells"`
}

// A Cell is one thing a row shows. Its style, tone, size, colour, icon and
// track come only from packs' code; source text and op output may fill only
// its Text (phase 2's R8.5).
type Cell struct {
	Style string `json:"style"`           // text, badge, icon, time, chip, track or clock
	Text  string `json:"text,omitempty"`  // at most MaxText characters
	Icon  string `json:"icon,omitempty"`  // a name; a device draws one it doesn't know as nothing
	Tone  string `json:"tone,omitempty"`  // fg, dim, hi, accent, warn, live or bad
	Size  string `json:"size,omitempty"`  // small, big or huge
	Color string `json:"color,omitempty"` // #rrggbb, for a badge or a chip
	Dash  bool   `json:"dash,omitempty"`
	Blink bool   `json:"blink,omitempty"`
	Track *Track `json:"track,omitempty"` // at most one cell in a row has one
}

// A Track is a line drawn by fractions of its width (phase 2's R8.2), such
// as a session's time from start to end, or the stops of a journey.
type Track struct {
	Segs  []Seg  `json:"segs,omitempty"`
	Marks []Mark `json:"marks,omitempty"`
}

// A Seg is one segment of a track, from the previous segment's To (or 0)
// to its own. Its label is drawn under its middle.
type Seg struct {
	To    Frac   `json:"to"`
	Kind  string `json:"kind,omitempty"` // solid (the default), dash or dots
	W     int    `json:"w,omitempty"`    // dots, 1 to 3; 0 for the default, 2
	Tone  string `json:"tone,omitempty"`
	Color string `json:"color,omitempty"`
	Label string `json:"label,omitempty"`
}

// A Mark is a point on a track. Its label is drawn over it.
type Mark struct {
	At    Frac   `json:"at"`
	Kind  string `json:"kind"` // tick, end, ring or icon
	Icon  string `json:"icon,omitempty"`
	Label string `json:"label,omitempty"`
}

// A Frac is a fraction of a track's width, 0 to 1. It's the protocol's one
// number with a fraction, and it's written without an exponent, which the
// firmware's reader refuses.
type Frac float64

// MarshalJSON writes f in its shortest form, without an exponent.
func (f Frac) MarshalJSON() ([]byte, error) {
	return strconv.AppendFloat(nil, float64(f), 'f', -1, 64), nil
}

// UnmarshalJSON reads a number without an exponent.
func (f *Frac) UnmarshalJSON(b []byte) error {
	if bytes.ContainsAny(b, "eE") {
		return fmt.Errorf("the fraction %s has an exponent", b)
	}
	var v float64
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*f = Frac(v)
	return nil
}

// Each object below has fields that must be there; the rest of its fields
// are optional.

func (r *Row) UnmarshalJSON(b []byte) error {
	type plain Row
	return required(b, "card: row", (*plain)(r), "cells")
}

func (c *Cell) UnmarshalJSON(b []byte) error {
	type plain Cell
	return required(b, "card: cell", (*plain)(c), "style")
}

func (s *Seg) UnmarshalJSON(b []byte) error {
	type plain Seg
	return required(b, "card: segment", (*plain)(s), "to")
}

func (m *Mark) UnmarshalJSON(b []byte) error {
	type plain Mark
	return required(b, "card: mark", (*plain)(m), "at", "kind")
}

func (d *Display) UnmarshalJSON(b []byte) error {
	type plain Display
	return required(b, "setup: display", (*plain)(d), "theme", "bright", "dim")
}

// required reads b, a JSON object with every one of names, into v.
func required(b []byte, what string, v any, names ...string) error {
	if err := has(b, what, names...); err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Action is what a card offers a button. A labelled action is also drawn as
// a touch button with its label (phase 2's R2.1); an unlabelled one is
// reached only through the button map. Labels come from packs' code, never
// from source text or op output.
type Action struct {
	ID    string `json:"id"`
	Verb  string `json:"verb"`
	Label string `json:"label,omitempty"` // optional: 1 to MaxLabel characters
}

// Clear removes a card for good (R4.6).
type Clear struct {
	ID string `json:"id"`
}

// Hello is the device's first line: its firmware version and caps (R9.1).
type Hello struct {
	FW   string `json:"fw"`
	Caps Caps   `json:"caps"`
}

// Caps is what a surface can do. Chars is how many characters each line
// holds, measured from the device's fonts by their widest glyph. WidthPx
// and Advances, optional but together (ADR 0020's decision 1), are each
// line's width in pixels and the body font's whole-pixel advance of each
// printable ASCII character, 0x20 to 0x7E in turn (NAdvances of them),
// without kerning, so a host can measure a line by its real width.
type Caps struct {
	Lines    int      `json:"lines"`
	Chars    []int    `json:"chars"`
	WidthPx  []int    `json:"width_px,omitempty"`
	Advances []int    `json:"advances,omitempty"`
	Buttons  []string `json:"buttons"`
	Audio    string   `json:"audio"`
	Mic      bool     `json:"mic"`
	// Cells is whether the device draws a card's rows (phase 2's R8.4);
	// Themes are the themes it draws in.
	Cells  bool     `json:"cells,omitempty"`
	Themes []string `json:"themes,omitempty"`
}

// Clone gives c with its own copies of its lists.
func (c Caps) Clone() Caps {
	c.Chars, c.WidthPx, c.Advances = slices.Clone(c.Chars), slices.Clone(c.WidthPx), slices.Clone(c.Advances)
	c.Buttons, c.Themes = slices.Clone(c.Buttons), slices.Clone(c.Themes)
	return c
}

// Verb is an action the owner took: act and ack name the card (and act its
// action), and snooze has its minutes.
type Verb struct {
	Verb   string `json:"verb"`
	Card   string `json:"card,omitempty"`
	Action string `json:"action,omitempty"`
	Mins   int    `json:"mins,omitempty"`
}

// Status is the device's health, every 60 s.
type Status struct {
	Heap    int  `json:"heap"`
	RSSI    int  `json:"rssi"`
	Offline bool `json:"offline"`
}

// Ping is the device's SSH link's keepalive, every 60 s. The link drops a
// session that has been silent for 150 s, so the host answers each ping
// with a Pong carrying its ID (task 15.12).
type Ping struct {
	ID uint32 `json:"id"`
}

// Pong answers the Ping with its ID. The device ignores it: its bytes only
// keep the link's silence check from firing.
type Pong struct {
	ID uint32 `json:"id"`
}

func (Setup) Type() string   { return TypeSetup }
func (Time) Type() string    { return TypeTime }
func (CardMsg) Type() string { return TypeCard }
func (Clear) Type() string   { return TypeClear }
func (Hello) Type() string   { return TypeHello }
func (Verb) Type() string    { return TypeVerb }
func (Status) Type() string  { return TypeStatus }
func (Ping) Type() string    { return TypePing }
func (Pong) Type() string    { return TypePong }
