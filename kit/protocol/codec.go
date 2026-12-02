package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// fetchable is whether the device may fetch url offline, as its codec says
// (device/main/app/codec.c): https anywhere; plain http only from the device
// itself, 127.0.0.1, localhost or [::1], where a test serves the feed (F23).
func fetchable(url string) bool {
	if strings.HasPrefix(url, "https://") {
		return true
	}
	rest, ok := strings.CutPrefix(url, "http://")
	if !ok {
		return false
	}
	// Userinfo would put another host after what looks like the device's
	// own, as in http://127.0.0.1:1@other/ (18.1's review, D3).
	authority := rest
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		authority = rest[:i]
	}
	if strings.Contains(authority, "@") {
		return false
	}
	host := rest
	if i := strings.IndexAny(rest, ":/?#"); i >= 0 && !strings.HasPrefix(rest, "[") {
		host = rest[:i]
	} else if strings.HasPrefix(rest, "[") {
		host, _, _ = strings.Cut(rest, "]")
		host += "]"
	}
	return host == "127.0.0.1" || host == "localhost" || host == "[::1]"
}

// The protocol's limits, besides MaxLine (testdata/protocol/README.md).
const (
	MaxLines   = 3    // lines on a card, and in caps
	MaxLineLen = 128  // bytes in one card line
	MaxActions = 4    // actions on a card: phase 2's off card has four
	MaxLabel   = 12   // characters (Unicode code points) in an action's label
	MaxCredits = 8    // credits in setup
	MaxWidthPx = 1000 // pixels in one line's width_px
	NAdvances  = 95   // advances in caps: one for each of 0x20 to 0x7E
	maxID      = 64   // bytes in a card's id
	maxAction  = 32   // bytes in an action's id

	// Phase 2's look (R8.6).
	MaxRows    = 3  // rows on a card
	MaxCells   = 6  // cells in a row
	MaxText    = 40 // characters in a cell's text, a track's label, a title or a note
	MaxSegs    = 12 // segments in a track
	MaxMarks   = 12 // marks in a track
	MaxScreens = 4  // screens in setup
	MaxOrder   = 99 // a card's order, from 1 (ADR 0021's decision 3)
	maxPercent = 100

	// MaxUTCOffset is a time line's utc_offset_s at most, either way: 14 h
	// (the code review's C2).
	MaxUTCOffset = 14 * 3600
)

// ErrTooLong is a line over MaxLine bytes. A reader drops it whole and keeps
// the link (R9.1).
var ErrTooLong = errors.New("protocol: line longer than 4096 bytes")

var (
	buttonKeys  = []string{"BOOT.short", "BOOT.hold", "PWR.short", "PWR.hold"}
	cardTypes   = []string{"board", "brief", "notice", "answer"}
	cardClasses = []string{"show", "interrupt"}
	actionVerbs = []string{"act", "ack"}
	audios      = []string{"tone", "none"}
	toneName    = regexp.MustCompile(`^[a-z0-9_]{0,16}$`)
	minutes     = regexp.MustCompile(`^[1-9][0-9]{0,3}$`)

	// Phase 2: a screen's, a theme's or an icon's name, and the look's words.
	name      = regexp.MustCompile(`^[a-z]{1,12}$`)
	colour    = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	styles    = []string{"text", "badge", "icon", "time", "chip", "track", "clock"}
	tones     = []string{"fg", "dim", "hi", "accent", "warn", "live", "bad"}
	sizes     = []string{"small", "big", "huge"}
	segKinds  = []string{"solid", "dash", "dots"}
	markKinds = []string{"tick", "end", "ring", "icon"}
	slots     = []string{"strip"}
)

// Decode reads one line, with or without its \n, and checks it against the
// protocol's rules (testdata/protocol/README.md). It returns the message as
// a value: Setup, Time, CardMsg, Clear, Pong, Hello, Verb, Status or Ping.
func Decode(line []byte) (Message, error) {
	line = bytes.TrimSuffix(line, []byte("\n"))
	if len(line) > MaxLine {
		return nil, ErrTooLong
	}
	if err := noNulls(line); err != nil {
		return nil, err
	}
	fields, err := object(line)
	if err != nil {
		return nil, err
	}
	var t string
	if err := field(fields, "t", &t); err != nil {
		return nil, err
	}
	switch t {
	case TypeSetup:
		return decode[Setup](line, fields, "screens", "buttons", "credits")
	case TypeTime:
		return decode[Time](line, fields, "unix")
	case TypeCard:
		return decode[CardMsg](line, fields, "card")
	case TypeClear:
		return decode[Clear](line, fields, "id")
	case TypeHello:
		return decode[Hello](line, fields, "fw", "caps")
	case TypeVerb:
		return decode[Verb](line, fields, "verb")
	case TypeStatus:
		return decode[Status](line, fields, "heap", "rssi", "offline")
	case TypePing:
		return decode[Ping](line, fields, "id")
	case TypePong:
		return decode[Pong](line, fields, "id")
	}
	return nil, fmt.Errorf("protocol: unknown type %q", t)
}

// Encode writes m as one line, without its \n: compact JSON with "t" first
// and the fields in the order of design §Protocol. It refuses a message that
// Decode would reject, so the host never sends one.
func Encode(m Message) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(normal(m)); err != nil {
		return nil, fmt.Errorf("protocol: %s: %w", m.Type(), err)
	}
	body := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	line := []byte(`{"t":` + strconv.Quote(m.Type()))
	if len(body) > 2 {
		line = append(append(line, ','), body[1:]...)
	} else {
		line = append(line, '}')
	}
	if _, err := Decode(line); err != nil {
		return nil, err
	}
	return line, nil
}

// normal gives m's empty lists and maps as [] and {} rather than null.
func normal(m Message) Message {
	switch v := m.(type) {
	case Setup:
		v.Screens, v.Credits = nonNil(v.Screens), nonNil(v.Credits)
		if v.Buttons == nil {
			v.Buttons = map[string]string{}
		}
		return v
	case CardMsg:
		v.Card.Lines, v.Card.Actions = nonNil(v.Card.Lines), nonNil(v.Card.Actions)
		return v
	case Hello:
		v.Caps.Chars, v.Caps.Buttons = nonNil(v.Caps.Chars), nonNil(v.Caps.Buttons)
		return v
	}
	return m
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// noNulls rejects a line with a null anywhere in it, a key given twice in an
// object, in any case (Go's decoder keeps the last of two, and the firmware
// reads the first, or the other), or that isn't JSON.
func noNulls(line []byte) error {
	dec := json.NewDecoder(bytes.NewReader(line))
	// The objects being read: the keys each has had, and whether its next
	// token is a key. An array's frame is nil.
	type frame struct {
		keys    map[string]bool
		wantKey bool
	}
	var stack []*frame
	valueDone := func() {
		if n := len(stack); n > 0 && stack[n-1] != nil {
			stack[n-1].wantKey = true
		}
	}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("protocol: not JSON: %w", err)
		}
		if tok == nil {
			return errors.New("protocol: a value is null")
		}
		if n := len(stack); n > 0 && stack[n-1] != nil && stack[n-1].wantKey {
			if d, ok := tok.(json.Delim); ok && d == '}' {
				stack = stack[:n-1]
				valueDone()
				continue
			}
			// As Go's decoder matches a key to a field: without regard to
			// case, as strings.EqualFold folds it, so "Order" is "order"
			// and "ſtale" (a long s) is "stale". It keeps the last of two
			// such keys, while the firmware reads most keys exactly and
			// "order" in any ASCII case, so it reads the other (the code
			// review's C9 and C36).
			k, _ := tok.(string)
			folded := foldKey(k)
			if stack[n-1].keys[folded] {
				return fmt.Errorf("protocol: the key %q is given twice", k)
			}
			stack[n-1].keys[folded] = true
			stack[n-1].wantKey = false
			continue
		}
		d, isDelim := tok.(json.Delim)
		switch {
		case isDelim && d == '{':
			stack = append(stack, &frame{keys: map[string]bool{}, wantKey: true})
		case isDelim && d == '[':
			stack = append(stack, nil)
		case isDelim: // ] ends an array
			stack = stack[:len(stack)-1]
			valueDone()
		default:
			valueDone()
		}
	}
}

// foldKey is k folded as encoding/json folds a key to match it to a field
// (its foldName), so that foldKey(x) == foldKey(y) just when
// strings.EqualFold(x, y): each rune becomes the smallest in its fold set.
func foldKey(k string) string {
	var b strings.Builder
	for _, r := range k {
		for {
			r2 := unicode.SimpleFold(r)
			if r2 <= r {
				r = r2
				break
			}
			r = r2
		}
		b.WriteRune(r)
	}
	return b.String()
}

// object reads line as exactly one JSON object.
func object(line []byte) (map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(line))
	var fields map[string]json.RawMessage
	if err := dec.Decode(&fields); err != nil || fields == nil {
		return nil, fmt.Errorf("protocol: not a JSON object: %v", err)
	}
	if rest := bytes.TrimSpace(line[dec.InputOffset():]); len(rest) > 0 {
		return nil, errors.New("protocol: data after the object")
	}
	return fields, nil
}

// field reads the required field name into v.
func field(fields map[string]json.RawMessage, name string, v any) error {
	raw, ok := fields[name]
	if !ok {
		return fmt.Errorf("protocol: no %q", name)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("protocol: %q: %w", name, err)
	}
	return nil
}

// has checks that raw, a JSON object, has every one of names.
func has(raw json.RawMessage, what string, names ...string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return fmt.Errorf("protocol: %s: %w", what, err)
	}
	for _, n := range names {
		if _, ok := fields[n]; !ok {
			return fmt.Errorf("protocol: %s: no %q", what, n)
		}
	}
	return nil
}

// A checker is a message type's checks, beyond JSON types and required fields.
type checker[T any] interface {
	*T
	check(fields map[string]json.RawMessage) error
}

// decode checks that the line has its type's required fields, reads it as a
// T, and runs T's checks on it.
func decode[T Message, P checker[T]](line []byte, fields map[string]json.RawMessage, required ...string) (Message, error) {
	for _, n := range required {
		if _, ok := fields[n]; !ok {
			return nil, fmt.Errorf("protocol: no %q", n)
		}
	}
	var m T
	if err := json.Unmarshal(line, &m); err != nil {
		return nil, fmt.Errorf("protocol: %w", err)
	}
	if err := P(&m).check(fields); err != nil {
		return nil, err
	}
	return m, nil
}

func bytesIn(s string, lo, hi int) bool { return len(s) >= lo && len(s) <= hi }

func (m *Setup) check(fields map[string]json.RawMessage) error {
	if len(m.Screens) < 1 || len(m.Screens) > MaxScreens {
		return fmt.Errorf("protocol: setup: %d screens; want 1 to %d", len(m.Screens), MaxScreens)
	}
	for i, s := range m.Screens {
		if !name.MatchString(s) || slices.Index(m.Screens, s) != i {
			return fmt.Errorf("protocol: setup: screen %q isn't 1 to 12 of a-z, or is repeated", s)
		}
	}
	if d := m.Display; d != nil {
		if !name.MatchString(d.Theme) || d.Bright < 0 || d.Bright > maxPercent || d.Dim < 0 || d.Dim > maxPercent {
			return fmt.Errorf("protocol: setup: display %q %d %d wants a theme of 1 to 12 of a-z, and bright and dim of 0 to 100", d.Theme, d.Bright, d.Dim)
		}
	}
	for k, v := range m.Buttons {
		if !slices.Contains(buttonKeys, k) {
			return fmt.Errorf("protocol: setup: %q isn't a button", k)
		}
		if !buttonVerb(v) {
			return fmt.Errorf("protocol: setup: %s: %q isn't a verb", k, v)
		}
	}
	if raw, ok := fields["offline"]; ok {
		if err := has(raw, "setup: offline", "url", "format", "every_s"); err != nil {
			return err
		}
		o := m.Offline
		if !fetchable(o.URL) || len(o.URL) > 512 {
			return errors.New("protocol: setup: offline url isn't https, or http to the device itself, or is over 512 bytes")
		}
		if !bytesIn(o.Format, 1, 32) || o.EveryS < 1 {
			return errors.New("protocol: setup: offline wants a format of 1 to 32 bytes and every_s of at least 1")
		}
	}
	if len(m.Credits) > MaxCredits {
		return fmt.Errorf("protocol: setup: %d credits; at most %d", len(m.Credits), MaxCredits)
	}
	for _, c := range m.Credits {
		if !bytesIn(c, 1, 64) {
			return fmt.Errorf("protocol: setup: credit %q isn't 1 to 64 bytes", c)
		}
	}
	return nil
}

// buttonVerb is whether v is a button's verb in setup: next, ack,
// act:<action> or snooze:<minutes>.
func buttonVerb(v string) bool {
	verb, arg, hasArg := strings.Cut(v, ":")
	switch verb {
	case "next", "ack":
		return !hasArg
	case "act":
		return hasArg && bytesIn(arg, 1, maxAction)
	case "snooze":
		n, _ := strconv.Atoi(arg)
		return hasArg && minutes.MatchString(arg) && n <= 1440
	}
	return false
}

func (m *Time) check(map[string]json.RawMessage) error {
	if m.Unix <= 0 {
		return errors.New("protocol: time: unix isn't above 0")
	}
	if m.UTCOffset < -MaxUTCOffset || m.UTCOffset > MaxUTCOffset || m.UTCOffset%60 != 0 {
		return fmt.Errorf("protocol: time: utc_offset_s %d isn't whole minutes within %d either way", m.UTCOffset, MaxUTCOffset)
	}
	return nil
}

func (m *CardMsg) check(fields map[string]json.RawMessage) error {
	if err := has(fields["card"], "card", "id", "type", "class", "lines", "tone", "stale", "template", "expires", "actions"); err != nil {
		return err
	}
	c := m.Card
	switch {
	case !bytesIn(c.ID, 1, maxID):
		return fmt.Errorf("protocol: card: id %q isn't 1 to %d bytes", c.ID, maxID)
	case !slices.Contains(cardTypes, c.Type):
		return fmt.Errorf("protocol: card: %q isn't a card type", c.Type)
	case !slices.Contains(cardClasses, c.Class):
		return fmt.Errorf("protocol: card: class %q isn't show or interrupt", c.Class)
	case len(c.Lines) < 1 || len(c.Lines) > MaxLines:
		return fmt.Errorf("protocol: card: %d lines; want 1 to %d", len(c.Lines), MaxLines)
	case !toneName.MatchString(c.Tone):
		return fmt.Errorf("protocol: card: %q isn't a tone", c.Tone)
	case c.Expires <= 0:
		return errors.New("protocol: card: expires isn't above 0")
	case len(c.Actions) > MaxActions:
		return fmt.Errorf("protocol: card: %d actions; at most %d", len(c.Actions), MaxActions)
	}
	for _, l := range c.Lines {
		if len(l) > MaxLineLen {
			return fmt.Errorf("protocol: card: a line is over %d bytes", MaxLineLen)
		}
	}
	var raw struct {
		Actions []json.RawMessage `json:"actions"`
	}
	if err := json.Unmarshal(fields["card"], &raw); err != nil {
		return fmt.Errorf("protocol: card: %w", err)
	}
	for i, a := range c.Actions {
		if err := has(raw.Actions[i], "card: action", "id", "verb"); err != nil {
			return err
		}
		if !bytesIn(a.ID, 1, maxAction) || !slices.Contains(actionVerbs, a.Verb) {
			return fmt.Errorf("protocol: card: action %q %q wants an id of 1 to %d bytes and verb act or ack", a.ID, a.Verb, maxAction)
		}
		// A label is optional, but one that's there is never empty.
		var af map[string]json.RawMessage
		_ = json.Unmarshal(raw.Actions[i], &af) // has read it as an object
		if _, ok := af["label"]; ok {
			if n := utf8.RuneCountInString(a.Label); n < 1 || n > MaxLabel {
				return fmt.Errorf("protocol: card: action %q's label is %d characters; want 1 to %d", a.ID, n, MaxLabel)
			}
		}
	}
	// An order is optional, but one that's there is 1 to MaxOrder, whatever
	// its key's case: json reads "ORDER" into Order too.
	var cf map[string]json.RawMessage
	_ = json.Unmarshal(fields["card"], &cf) // has read it as an object
	for k := range cf {
		if strings.EqualFold(k, "order") && (c.Order < 1 || c.Order > MaxOrder) {
			return fmt.Errorf("protocol: card: order %d; want 1 to %d", c.Order, MaxOrder)
		}
	}
	return c.checkLook()
}

// checkLook checks a card's phase 2 fields (R8.3, R8.6). An optional word
// left empty is the same as one left out.
func (c *Card) checkLook() error {
	switch {
	case !textFits(c.Title) || !textFits(c.Note):
		return fmt.Errorf("protocol: card: a title or a note is over %d characters", MaxText)
	case c.Screen != "" && !name.MatchString(c.Screen):
		return fmt.Errorf("protocol: card: screen %q isn't 1 to 12 of a-z", c.Screen)
	case !optional(slots, c.Slot):
		return fmt.Errorf("protocol: card: %q isn't a slot", c.Slot)
	case len(c.Rows) > MaxRows:
		return fmt.Errorf("protocol: card: %d rows; at most %d", len(c.Rows), MaxRows)
	}
	for _, r := range c.Rows {
		if len(r.Cells) < 1 || len(r.Cells) > MaxCells {
			return fmt.Errorf("protocol: card: a row of %d cells; want 1 to %d", len(r.Cells), MaxCells)
		}
		tracks := 0
		for _, cell := range r.Cells {
			if err := cell.check(); err != nil {
				return err
			}
			if cell.Track != nil {
				tracks++
			}
		}
		if tracks > 1 {
			return fmt.Errorf("protocol: card: a row has %d tracks; a track draws across its row, so at most 1", tracks)
		}
	}
	return nil
}

func (c *Cell) check() error {
	switch {
	case !slices.Contains(styles, c.Style):
		return fmt.Errorf("protocol: card: %q isn't a style", c.Style)
	case !textFits(c.Text):
		return fmt.Errorf("protocol: card: a cell's text is over %d characters", MaxText)
	case c.Icon != "" && !name.MatchString(c.Icon):
		return fmt.Errorf("protocol: card: icon %q isn't 1 to 12 of a-z", c.Icon)
	case !optional(tones, c.Tone):
		return fmt.Errorf("protocol: card: %q isn't a tone", c.Tone)
	case !optional(sizes, c.Size):
		return fmt.Errorf("protocol: card: %q isn't a size", c.Size)
	case c.Color != "" && !colour.MatchString(c.Color):
		return fmt.Errorf("protocol: card: %q isn't a colour, #rrggbb", c.Color)
	case c.Track == nil:
		return nil
	case len(c.Track.Segs) > MaxSegs || len(c.Track.Marks) > MaxMarks:
		return fmt.Errorf("protocol: card: a track of %d segments and %d marks; at most %d of each", len(c.Track.Segs), len(c.Track.Marks), MaxSegs)
	}
	for _, s := range c.Track.Segs {
		switch {
		case !fraction(s.To):
			return fmt.Errorf("protocol: card: a segment to %v; a fraction is 0 to 1", s.To)
		case !optional(segKinds, s.Kind):
			return fmt.Errorf("protocol: card: %q isn't a segment's kind", s.Kind)
		case s.W < 0 || s.W > 3:
			return fmt.Errorf("protocol: card: a segment %d dots wide; want 1 to 3, or 0 for the default", s.W)
		case !optional(tones, s.Tone):
			return fmt.Errorf("protocol: card: %q isn't a tone", s.Tone)
		case s.Color != "" && !colour.MatchString(s.Color):
			return fmt.Errorf("protocol: card: %q isn't a colour, #rrggbb", s.Color)
		case !textFits(s.Label):
			return fmt.Errorf("protocol: card: a label is over %d characters", MaxText)
		}
	}
	for _, m := range c.Track.Marks {
		switch {
		case !fraction(m.At):
			return fmt.Errorf("protocol: card: a mark at %v; a fraction is 0 to 1", m.At)
		case !slices.Contains(markKinds, m.Kind):
			return fmt.Errorf("protocol: card: %q isn't a mark's kind", m.Kind)
		case m.Icon != "" && !name.MatchString(m.Icon):
			return fmt.Errorf("protocol: card: icon %q isn't 1 to 12 of a-z", m.Icon)
		case !textFits(m.Label):
			return fmt.Errorf("protocol: card: a label is over %d characters", MaxText)
		}
	}
	return nil
}

// textFits is whether s is at most MaxText characters.
func textFits(s string) bool { return utf8.RuneCountInString(s) <= MaxText }

// optional is whether s is empty or one of words.
func optional(words []string, s string) bool { return s == "" || slices.Contains(words, s) }

// fraction is whether f is 0 to 1.
func fraction(f Frac) bool { return f >= 0 && f <= 1 }

func (m *Clear) check(map[string]json.RawMessage) error {
	if !bytesIn(m.ID, 1, maxID) {
		return fmt.Errorf("protocol: clear: id %q isn't 1 to %d bytes", m.ID, maxID)
	}
	return nil
}

func (m *Hello) check(fields map[string]json.RawMessage) error {
	if err := has(fields["caps"], "hello: caps", "lines", "chars", "buttons", "audio", "mic"); err != nil {
		return err
	}
	c := m.Caps
	switch {
	case !bytesIn(m.FW, 1, 32):
		return fmt.Errorf("protocol: hello: fw %q isn't 1 to 32 bytes", m.FW)
	case c.Lines < 1 || c.Lines > MaxLines:
		return fmt.Errorf("protocol: hello: %d lines; want 1 to %d", c.Lines, MaxLines)
	case len(c.Chars) != c.Lines:
		return fmt.Errorf("protocol: hello: %d chars for %d lines", len(c.Chars), c.Lines)
	case len(c.Buttons) < 1 || len(c.Buttons) > 4:
		return fmt.Errorf("protocol: hello: %d buttons; want 1 to 4", len(c.Buttons))
	case !slices.Contains(audios, c.Audio):
		return fmt.Errorf("protocol: hello: audio %q isn't tone or none", c.Audio)
	}
	for _, n := range c.Chars {
		if n < 1 || n > 255 {
			return fmt.Errorf("protocol: hello: a line of %d characters; want 1 to 255", n)
		}
	}
	// width_px and advances are optional, but come together (ADR 0020).
	switch {
	case c.WidthPx == nil && c.Advances == nil:
	case c.Advances == nil:
		return fmt.Errorf("protocol: hello: width_px without advances")
	case c.WidthPx == nil:
		return fmt.Errorf("protocol: hello: advances without width_px")
	case len(c.WidthPx) != c.Lines:
		return fmt.Errorf("protocol: hello: %d width_px for %d lines", len(c.WidthPx), c.Lines)
	case len(c.Advances) != NAdvances:
		return fmt.Errorf("protocol: hello: %d advances; want %d, 0x20 to 0x7E", len(c.Advances), NAdvances)
	}
	for _, w := range c.WidthPx {
		if w < 1 || w > MaxWidthPx {
			return fmt.Errorf("protocol: hello: width_px of %d; want 1 to %d", w, MaxWidthPx)
		}
	}
	for i, a := range c.Advances {
		if a < 1 || a > 255 {
			return fmt.Errorf("protocol: hello: advances: %q is %d px; want 1 to 255", rune(0x20+i), a)
		}
	}
	for i, b := range c.Buttons {
		if !bytesIn(b, 1, 16) || slices.Index(c.Buttons, b) != i {
			return fmt.Errorf("protocol: hello: button %q is empty, too long or repeated", b)
		}
	}
	for i, t := range c.Themes {
		if !name.MatchString(t) || slices.Index(c.Themes, t) != i {
			return fmt.Errorf("protocol: hello: theme %q isn't 1 to 12 of a-z, or is repeated", t)
		}
	}
	return nil
}

func (m *Verb) check(fields map[string]json.RawMessage) error {
	// Which of card, action and mins each verb has; the others are refused.
	want := map[string][3]bool{
		"act":    {true, true, false},
		"ack":    {true, false, false},
		"next":   {false, false, false},
		"snooze": {false, false, true},
	}
	w, ok := want[m.Verb]
	if !ok {
		return fmt.Errorf("protocol: verb: %q isn't a verb", m.Verb)
	}
	for i, name := range []string{"card", "action", "mins"} {
		switch _, got := fields[name]; {
		case w[i] && !got:
			return fmt.Errorf("protocol: verb: %s needs %q", m.Verb, name)
		case !w[i] && got:
			return fmt.Errorf("protocol: verb: %s doesn't take %q", m.Verb, name)
		}
	}
	switch {
	case w[0] && !bytesIn(m.Card, 1, maxID):
		return fmt.Errorf("protocol: verb: card %q isn't 1 to %d bytes", m.Card, maxID)
	case w[1] && !bytesIn(m.Action, 1, maxAction):
		return fmt.Errorf("protocol: verb: action %q isn't 1 to %d bytes", m.Action, maxAction)
	case w[2] && (m.Mins < 1 || m.Mins > 1440):
		return fmt.Errorf("protocol: verb: snooze for %d minutes; want 1 to 1440", m.Mins)
	}
	return nil
}

// A ping's and a pong's id is a uint32, so reading it checks its range.
func (*Ping) check(map[string]json.RawMessage) error { return nil }
func (*Pong) check(map[string]json.RawMessage) error { return nil }

func (m *Status) check(map[string]json.RawMessage) error {
	if m.Heap < 0 || m.RSSI < -127 || m.RSSI > 0 {
		return fmt.Errorf("protocol: status: heap %d or rssi %d out of range", m.Heap, m.RSSI)
	}
	return nil
}
