package demo

import (
	"bufio"
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"time"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// The tour (R15.2): `llm-bar demo --tour` steps through the morning's
// screens on its own, Every apart, looping, until a tap hands the bar over
// to the demo morning. Its screens are the scenes' (testdata/screens/), in
// the order O-28 gives: start, board, follow, leave now, tube, notice, brief,
// answer, and the board in the two other themes.

// Every is how far apart the tour's screens come, on the demo's clock:
// about 30 s a loop.
const Every = 2500 * time.Millisecond

// First is when the tour's first screen comes after the demo starts: once
// the credits, which show for 3 s after the demo's setup, have gone.
const First = 3 * time.Second

// A Step is one of the tour's screens.
type Step struct {
	Name string
	// Screen is the setup's name for the screen the bar shows, and Theme
	// the theme it's drawn in, "" for the demo's own.
	Screen, Theme string
	// Cards are the cards on the bar, all of them: the step before's that
	// aren't here are cleared.
	Cards []protocol.Card
}

// tourFile is the tour: first its cards, each named, then its steps, in
// order, each naming its cards.
//
//go:embed tour.ndjson
var tourFile []byte

// Tour is the tour's steps, in order.
func Tour() ([]Step, error) {
	cards := map[string]protocol.Card{}
	var steps []Step
	sc := bufio.NewScanner(bytes.NewReader(tourFile))
	sc.Buffer(nil, protocol.MaxLine+1024)
	for n := 1; sc.Scan(); n++ {
		var l struct {
			Name   string          `json:"name"`
			Card   json.RawMessage `json:"card"`
			Step   string          `json:"step"`
			Screen string          `json:"screen"`
			Theme  string          `json:"theme"`
			Cards  []string        `json:"cards"`
		}
		if err := json.Unmarshal(sc.Bytes(), &l); err != nil {
			return nil, fmt.Errorf("demo: the tour's line %d: %w", n, err)
		}
		if l.Card != nil {
			m, err := protocol.Decode(append([]byte(`{"t":"card","card":`), append(l.Card, '}')...))
			if err != nil {
				return nil, fmt.Errorf("demo: the tour's card %q: %w", l.Name, err)
			}
			cards[l.Name] = m.(protocol.CardMsg).Card
			continue
		}
		st := Step{Name: l.Step, Screen: l.Screen, Theme: l.Theme}
		for _, name := range l.Cards {
			c, ok := cards[name]
			if !ok {
				return nil, fmt.Errorf("demo: the tour's step %q: no card %q", l.Step, name)
			}
			st.Cards = append(st.Cards, c)
		}
		steps = append(steps, st)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("demo: the tour: %w", err)
	}
	return steps, nil
}
