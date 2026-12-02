package protocol

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"
)

// ForCaps is c as a device with caps gets it (phase 2's R8.4). A device
// that draws cells gets c as it is. One that doesn't, such as phase 1's
// firmware, gets each row flattened into a text line in place of c's lines
// (Flatten), none of the look's fields (title, note, screen, slot, order
// and rows), and its first FlatActions actions. When no row has text, c
// keeps its own lines.
func ForCaps(c Card, caps Caps) Card {
	if caps.Cells {
		return c
	}
	if lines := Flatten(c.Rows); len(lines) > 0 && !rowsAreLines(c.Rows, c.Lines) {
		c.Lines = lines
	}
	c.Title, c.Note, c.Screen, c.Slot, c.Order, c.Rows = "", "", "", "", 0, nil
	c.Actions = c.Actions[:min(len(c.Actions), FlatActions):min(len(c.Actions), FlatActions)]
	return c
}

// FlatActions is the most actions a device without cells takes: phase 1's
// firmware refuses a card with more (git show
// main:device/main/app/codec.c:111; ADR 0021's decision 11).
const FlatActions = 2

// SetupForCaps is s as a device with caps gets it (ADR 0021's decision 11).
// A device that draws cells gets s as it is. One that doesn't, such as
// phase 1's firmware, gets only the screens it knows, the card types: phase
// 1's codec refuses a setup with another (main:device/main/app/codec.c:225),
// such as an app's tube screen. If none is left, it gets board.
func SetupForCaps(s Setup, caps Caps) Setup {
	if caps.Cells {
		return s
	}
	var screens []string
	for _, sc := range s.Screens {
		if slices.Contains(cardTypes, sc) {
			screens = append(screens, sc)
		}
	}
	if len(screens) == 0 {
		screens = []string{"board"}
	}
	s.Screens = screens
	return s
}

// TakesScreen is whether a device with caps shows a card on the screen
// named, "" being the card's type's own: a device that draws cells does, and
// one that doesn't, such as phase 1's firmware, only the card types'
// (SetupForCaps), as it would show any other card on its board.
func TakesScreen(screen string, caps Caps) bool {
	return caps.Cells || screen == "" || slices.Contains(cardTypes, screen)
}

// Flatten is rows as text lines, one a row: its cells' texts, and each
// track's labels in order along it (a segment's at its middle, a mark's at
// its point), joined by spaces and cut to MaxLineLen bytes at a whole
// character. A row with no text, such as a clock alone, gives no line.
func Flatten(rows []Row) []string {
	var lines []string
	for _, r := range rows {
		var words []string
		for _, c := range r.Cells {
			if c.Text != "" {
				words = append(words, c.Text)
			}
			if c.Track != nil {
				words = append(words, labels(c.Track)...)
			}
		}
		if line := cut(strings.Join(words, " "), MaxLineLen); line != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

// rowsAreLines is whether rows are only lines as the look makes them, so
// that a device without cells keeps the lines, which are longer than a cell's
// text may be: one row for each of the first MaxRows lines, of one plain text
// cell with the line's text, or the start of it with an ellipsis if it was cut
// to MaxText characters.
func rowsAreLines(rows []Row, lines []string) bool {
	if len(rows) == 0 || len(rows) != min(len(lines), MaxRows) {
		return false
	}
	for i, r := range rows {
		if len(r.Cells) != 1 {
			return false
		}
		c := r.Cells[0]
		if c.Style != "text" || c.Track != nil || c.Icon != "" || c.Color != "" || (c.Tone != "" && c.Tone != "dim") {
			return false
		}
		if c.Text != lines[i] && !(strings.HasSuffix(c.Text, "…") && utf8.RuneCountInString(c.Text) == MaxText &&
			strings.HasPrefix(lines[i], strings.TrimSuffix(c.Text, "…"))) {
			return false
		}
	}
	return true
}

// labels are t's labels in order along it.
func labels(t *Track) []string {
	type label struct {
		at   float64
		text string
	}
	var ls []label
	from := 0.0
	for _, s := range t.Segs {
		if s.Label != "" {
			ls = append(ls, label{(from + float64(s.To)) / 2, s.Label})
		}
		from = float64(s.To)
	}
	for _, m := range t.Marks {
		if m.Label != "" {
			ls = append(ls, label{float64(m.At), m.Label})
		}
	}
	slices.SortStableFunc(ls, func(a, b label) int { return cmp.Compare(a.at, b.at) })
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = l.text
	}
	return out
}

// cut is s cut to at most n bytes, at a whole character.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
