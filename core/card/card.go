// Package card is the card builder: a candidate, worded by its op or its
// template, becomes a card (R6.3, R8).
package card

import (
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// Build makes c's card, of class class, live until expires. It's worded by
// opLines when c's op gave lines, or else by its template t, whose type the
// card takes either way. The card's ID is the candidate's key.
func Build(c kit.Candidate, t kit.Template, opLines []string, st kit.State, class kit.Class, expires time.Time) (kit.Card, error) {
	lines := opLines
	if len(lines) == 0 {
		var err error
		if lines, err = t.Render(c, st); err != nil {
			return kit.Card{}, fmt.Errorf("card: template %s on %s: %w", c.Template, c.Key, err)
		}
		// A template words untrusted text, which the guards never see (18.1's review, P6, K5).
		for i, line := range lines {
			lines[i] = wire(line)
		}
	}
	return kit.Card{ID: c.Key, Type: t.Type(), Class: class, Lines: lines, Expires: expires}, nil
}

// wire is line as the protocol takes it, so its card isn't refused: valid
// UTF-8, its control characters spaces, and cut to protocol.MaxLineLen bytes
// at a character's start.
func wire(line string) string {
	line = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(line, "?"))
	if len(line) <= protocol.MaxLineLen {
		return line
	}
	n := protocol.MaxLineLen
	for n > 0 && !utf8.RuneStart(line[n]) {
		n--
	}
	return line[:n]
}
