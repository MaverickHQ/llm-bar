package tfl

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// board is tfl.board: an arrival's board line from leave_by's facts, such
// as "453 Marylebone  leave in 2  due 7" (task 5.6), "… leave now …" at
// leave-in 0 and "… missed …" below it; or, for a route with nothing due
// (due "none"), "88 · nothing due" (R13.1, D66).
type board struct{}

func (board) Type() string { return kit.CardBoard }

// Card is the arrival's board card (phase 2's R9.1, design §Cells and
// tracks): its lines, as Render's, and a row of cells: the route's badge in
// bus red, the destination (TfL's comma tidied, ADR 0020's decision 10), the
// walk icon with the minutes to leave, and
// when it's due, "8 min", in tone live. It offers I'm going. A row's card,
// leave now's too, has its place on the board as its order (rowOrder).
//
// A leave-in of 1 or less, a missed bus's too, reads "go" in tone warn; a
// bus due now reads "due". An unreliable time (ghost's mark, R3.3) has no
// walk icon, and starts with "~" in tone dim; its destination is dim too, as
// the approved mockup's board draws a ghost.
func (b board) Card(c kit.Candidate, st kit.State) (kit.Card, error) {
	lines, err := b.Render(c, st)
	if err != nil {
		return kit.Card{}, err
	}
	f := c.Facts
	if f["due"] == dueNone {
		return nothingDueCard(f, lines, rowOrder(c.Key)), nil
	}
	if f["leave_now"] == true {
		cd := leaveNowCard(f, lines)
		cd.Order = rowOrder(c.Key)
		return cd, nil
	}
	due := fmt.Sprintf("%v min", f["due"])
	if n, _ := f["due"].(int64); n <= 0 {
		due = "due"
	}
	walk := kit.Cell{Style: "icon", Icon: "walk", Text: fmt.Sprint(f["leave_in"]), Tone: "hi"}
	if n, _ := f["leave_in"].(int64); n <= 1 {
		walk.Text, walk.Tone = "go", "warn"
	}
	cells := []kit.Cell{{Style: "badge", Text: fmt.Sprint(f["lineName"]), Color: BusColour}}
	if f["unreliable"] == true {
		cells = append(cells,
			kit.Cell{Style: "text", Text: destination(f), Tone: "dim"},
			kit.Cell{Style: "time", Text: "~" + due, Tone: "dim"})
	} else {
		cells = append(cells,
			kit.Cell{Style: "text", Text: destination(f)},
			walk,
			kit.Cell{Style: "time", Text: due, Tone: "live"})
	}
	return kit.Card{
		Type: kit.CardBoard, Lines: lines,
		Rows:    []kit.Row{{Cells: cells}},
		Actions: []kit.Action{{ID: "going", Verb: kit.VerbAct, Label: "I'm going"}},
		Order:   rowOrder(c.Key),
	}, nil
}

// nothingDueCard is the board's row for a route with nothing due (R13.1,
// D66): the route's badge in bus red and "nothing due", left-aligned as a
// timed row's badge and destination, with no walk icon, no time and no
// tone. It offers nothing: there's no bus to go for.
func nothingDueCard(f map[string]any, lines []string, order int) kit.Card {
	return kit.Card{
		Type: kit.CardBoard, Lines: lines,
		Rows: []kit.Row{{Cells: []kit.Cell{
			{Style: "badge", Text: fmt.Sprint(f["lineName"]), Color: BusColour},
			{Style: "text", Text: "nothing due"},
		}}},
		Order: order,
	}
}

// leaveNowCard is an arrival's board card at leave now, the leave-now
// interrupt's look (phase 2's R11.1, design §Cells and tracks): "GO", huge,
// warn and blinking (R7.7), with the badge and destination; then a track of
// the walk in, a dotted segment labelled "walk N min" up to the stop, a
// ring labelled with its letter, and the bus coming in, a segment in bus
// red labelled "due N min" ending in the bus icon. It offers I'm going and
// Dismiss, an ack, as phase 1 dismisses a card.
func leaveNowCard(f map[string]any, lines []string) kit.Card {
	walk, _ := f["walk"].(int64)
	due, _ := f["due"].(int64)
	at := ringAt(walk, due)
	stop := kit.Mark{At: at, Kind: "ring"}
	if letter, _ := f["platformName"].(string); letter != "" {
		stop.Label = "stop " + strings.ToLower(letter)
	}
	track := &kit.Track{
		Segs: []kit.Seg{
			{To: at, Kind: "dots", Tone: "hi", Label: fmt.Sprintf("walk %d min", walk)},
			{To: 1, Color: BusColour, Label: dueMin(due)},
		},
		Marks: []kit.Mark{{At: 0, Kind: "icon", Icon: "walk"}, stop, {At: 1, Kind: "icon", Icon: "bus"}},
	}
	return kit.Card{
		Type: kit.CardBoard, Lines: lines,
		Rows: []kit.Row{
			{Cells: []kit.Cell{
				{Style: "text", Text: "GO", Size: "huge", Tone: "warn", Blink: true},
				{Style: "badge", Text: fmt.Sprint(f["lineName"]), Color: BusColour},
				{Style: "text", Text: destination(f)},
			}},
			{Cells: []kit.Cell{{Style: "track", Track: track}}},
		},
		Actions: []kit.Action{
			{ID: "going", Verb: kit.VerbAct, Label: "I'm going"},
			{ID: "dismiss", Verb: kit.VerbAck, Label: "Dismiss"},
		},
	}
}

// ringAt is where the stop's ring sits on leave now's track (R11.1): walk ÷
// (walk + due), to four places, held between 0.3 and 0.7.
func ringAt(walk, due int64) kit.Frac {
	if walk+due <= 0 {
		return 0.5
	}
	return min(max(round4(float64(walk)/float64(walk+due)), 0.3), 0.7)
}

func (board) Render(c kit.Candidate, _ kit.State) ([]string, error) {
	f := c.Facts
	if f["due"] == dueNone {
		return []string{fmt.Sprintf("%v · nothing due", f["lineName"])}, nil
	}
	what := fmt.Sprintf("leave in %v", f["leave_in"])
	switch {
	case f["leave_now"] == true:
		what = "leave now"
	case f["missed"] == true:
		what = "missed"
	}
	return []string{fmt.Sprintf("%v %s  %s  %s", f["lineName"], destination(f), what, due(f["due"]))}, nil
}

// destination is an arrival's destination as a template words it: TfL's
// destinationName with ", " as " ", so "Victoria, Bus Station" reads
// "Victoria Bus Station" (ADR 0020's decision 10).
func destination(f map[string]any) string {
	return strings.ReplaceAll(fmt.Sprint(f["destinationName"]), ", ", " ")
}

// dueMin words an arrival's minutes for a cell or a track's label: "due 7
// min", or "due now" at 0 or less, as due does (ADR 0020's decision 4).
func dueMin(minutes any) string {
	if n, ok := minutes.(int64); ok && n <= 0 {
		return "due now"
	}
	return fmt.Sprintf("due %v min", minutes)
}

// due words an arrival's minutes: "due 7", or "due now" at 0 or less, so a
// bus past its expected time never reads "due -1" (ADR 0020's decision 4).
func due(minutes any) string {
	if n, ok := minutes.(int64); ok && n <= 0 {
		return "due now"
	}
	return fmt.Sprintf("due %v", minutes)
}

// disruptionNotice is tfl.disruption: a disruption's notice when triage can't word
// it, "453: disruption", then the place TfL's text names before its first
// colon, if it has one. Nothing else of the untrusted text is shown.
type disruptionNotice struct{}

func (disruptionNotice) Type() string { return kit.CardNotice }

func (disruptionNotice) Render(c kit.Candidate, _ kit.State) ([]string, error) {
	lines := []string{fmt.Sprintf("%v: disruption", c.Facts["line"])}
	if place, _, ok := strings.Cut(c.Text, ":"); ok && strings.TrimSpace(place) != "" {
		lines = append(lines, strings.TrimSpace(place))
	}
	return lines, nil
}

// statusLine is tfl.status, a line's status as the tfl.status source gives
// it: "453: Special Service" (17.0e). TfL's reason is untrusted text, so
// it isn't on the card; triage can word it if the app asks.
type statusLine struct{}

func (statusLine) Type() string { return kit.CardNotice }

func (statusLine) Render(c kit.Candidate, _ kit.State) ([]string, error) {
	return []string{fmt.Sprintf("%v: %v", c.Facts["line"], c.Facts["status"])}, nil
}

// briefSummary is tfl.brief, the template brief (R6.3), from the live tfl
// signals: "453 due 1, 12 due 5, 139 due 8", the next bus of each line still
// to come, soonest first, at most three; then "4 disruptions: 453/88", with
// the lines they're tagged with (as affects tags them).
type briefSummary struct{}

// briefBuses is how many lines the brief's first line names at most.
const briefBuses = 3

func (briefSummary) Type() string { return kit.CardBrief }

func (briefSummary) Render(_ kit.Candidate, st kit.State) ([]string, error) {
	now := st.Now()
	next := map[string]time.Time{} // by lineName
	var n int
	var queried []string
	isTagged := map[string]bool{}
	for _, s := range st.Signals("") {
		switch s.Kind {
		case "tfl.arrivals":
			t, err := expected(s)
			if err != nil {
				return nil, err
			}
			line, _ := s.Facts["lineName"].(string)
			if cur, ok := next[line]; !t.Before(now) && (!ok || t.Before(cur)) {
				next[line] = t
			}
		case "tfl.disruptions":
			n++
			queried, _ = s.Facts["queried"].([]string)
			for _, l := range tag(s) {
				isTagged[l] = true
			}
		}
	}
	// The lines tagged, in query order.
	var tagged []string
	for _, l := range queried {
		if isTagged[l] {
			tagged = append(tagged, l)
		}
	}

	buses := "No buses due"
	if len(next) > 0 {
		order := slices.SortedFunc(maps.Keys(next), func(a, b string) int {
			if c := next[a].Compare(next[b]); c != 0 {
				return c
			}
			return strings.Compare(a, b)
		})
		var parts []string
		for _, line := range order[:min(len(order), briefBuses)] {
			parts = append(parts, line+" "+due(floorMinutes(next[line].Sub(now))))
		}
		buses = strings.Join(parts, ", ")
	}

	disrupted := "No disruptions"
	switch {
	case n == 1:
		disrupted = "1 disruption: " + strings.Join(tagged, "/")
	case n > 1:
		disrupted = fmt.Sprintf("%d disruptions: %s", n, strings.Join(tagged, "/"))
	}
	return []string{buses, disrupted}, nil
}

// followLine is tfl.follow: follow's board line, "453 Marylebone  walk  due 7",
// "… hurry …", or "453 Marylebone  missed" once the bus is due.
type followLine struct{}

func (followLine) Type() string { return kit.CardBoard }

// followTicks is how many stops a follow card's track draws at most: a
// track holds 12 marks (R8.6), and the bus and your stop take two.
const followTicks = 10

// Card is the follow card (phase 2's R11.2): with the stops away, a row of
// the badge, "N stops away" and "due N min" (live), as the approved
// mockup's follow screen, and the route as a track: the stops between as
// ticks, the 10 nearest yours at most, the bus half a stop before the first
// (or at 0, when more stops are between than are drawn), and your stop as a
// ring at 1, labelled "your stop", the segment to it in bus red. Without
// the stops away it's phase 1's card, its lines alone (R11.3). In a board
// row's place, it keeps that row's order (rowOrder).
func (r followLine) Card(c kit.Candidate, st kit.State) (kit.Card, error) {
	lines, err := r.Render(c, st)
	if err != nil {
		return kit.Card{}, err
	}
	if c.Facts["leave_now"] == true { // leave now's GO, as leave_by's row gives it (checkpoint 11.2's F5)
		cd := leaveNowCard(c.Facts, lines)
		cd.Order = rowOrder(c.Key)
		return cd, nil
	}
	cd := kit.Card{Type: kit.CardBoard, Lines: lines, Order: rowOrder(c.Key)}
	away, ok := c.Facts["stops_away"].(int64)
	if !ok {
		return cd, nil
	}
	n := min(away, followTicks)
	step := 1 / float64(n+1)
	var marks []kit.Mark
	for i := int64(1); i <= n; i++ {
		marks = append(marks, kit.Mark{At: round4(float64(i) * step), Kind: "tick"})
	}
	var bus kit.Frac
	if away <= followTicks {
		bus = round4(step / 2)
	}
	// "your stop" labels the ring: the red segment's middle is mid-line when
	// the bus is far off (checkpoint 11.2's F4).
	marks = append(marks, kit.Mark{At: bus, Kind: "icon", Icon: "bus"}, kit.Mark{At: 1, Kind: "ring", Label: "your stop"})
	var segs []kit.Seg
	if bus > 0 {
		segs = append(segs, kit.Seg{To: bus, Tone: "dim", Label: "following"})
	}
	segs = append(segs, kit.Seg{To: 1, Color: BusColour})
	cd.Rows = []kit.Row{
		{Cells: []kit.Cell{
			{Style: "badge", Text: fmt.Sprint(c.Facts["lineName"]), Color: BusColour},
			{Style: "text", Text: fmt.Sprintf("%d stops away", away)},
			{Style: "time", Text: dueMin(c.Facts["due"]), Tone: "live"},
		}},
		{Cells: []kit.Cell{{Style: "track", Track: &kit.Track{Segs: segs, Marks: marks}}}},
	}
	return cd, nil
}

// round4 is x to four places, as a track's fraction.
func round4(x float64) kit.Frac { return kit.Frac(math.Round(x*1e4) / 1e4) }

func (followLine) Render(c kit.Candidate, _ kit.State) ([]string, error) {
	f := c.Facts
	if f["phase"] == "missed" {
		return []string{fmt.Sprintf("%v %s  missed", f["lineName"], destination(f))}, nil
	}
	phase := f["phase"]
	if f["leave_now"] == true {
		phase = "leave now"
	}
	return []string{fmt.Sprintf("%v %s  %v  %s", f["lineName"], destination(f), phase, due(f["due"]))}, nil
}
