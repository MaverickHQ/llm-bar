package devsim

import (
	"errors"
	"testing"
)

// TestPhase1RefusesWhatItsCodecRefuses (S1-8's devsim; the pre-board review's
// P6): Phase1's limits hold a line to phase 1's firmware's codec, as git show
// phase-1-done:device/main/app/codec.c has it (raw_ok): nesting deeper than
// 4 (a card's action, in the card's actions, in the card, in the line), a null
// anywhere, and a number with a fraction or an exponent. Strings may hold an
// n, a dot or an e. The lines are worked by hand.
func TestPhase1RefusesWhatItsCodecRefuses(t *testing.T) {
	for _, tc := range []struct {
		name, line string
		refused    bool
	}{
		{"a card at depth 4", `{"t":"card","card":{"id":"a","actions":[{"id":"x","verb":"act"}]}}`, false},
		{"n, dot and e in strings", `{"t":"card","card":{"id":"nine.e1","lines":["none 1.5e3 \"null\""],"actions":[]}}`, false},
		{"a whole number", `{"t":"time","unix":1793470310}`, false},
		{"depth 5", `{"t":"card","card":{"id":"a","actions":[{"id":"x","verb":"act","extra":{"k":1}}]}}`, true},
		{"a null", `{"t":"card","card":{"id":"a","note":null,"actions":[]}}`, true},
		{"a fraction", `{"t":"time","unix":1793470310.5}`, true},
		{"an exponent", `{"t":"time","unix":1e9}`, true},
		{"a capital exponent", `{"t":"time","unix":1E9}`, true},
		{"three actions", `{"t":"card","card":{"id":"a","actions":[{},{},{}]}}`, true},
	} {
		err := Phase1.check(tc.line)
		if tc.refused != errors.Is(err, ErrRefused) {
			t.Errorf("%s: %s: error %v; want refused %v", tc.name, tc.line, err, tc.refused)
		}
	}
}
