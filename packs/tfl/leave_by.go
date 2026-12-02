package tfl

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// leaveBy is tfl.leave_by (R3.2): for each arrival, the whole minutes left
// before the owner must leave to catch it, given the walk and a margin. With
// lines, the profile's, only those lines' arrivals get a card (R3.1, R4.1).
//
// It also publishes its walk and margin for the stop, once a poll, as a
// derived signal (walkKey), so follow counts down with the same ones: the
// example app configures them once, here.
//
// With places, the profile's (phase 2's R10, D36), each arrival's walk is
// that of the place whose stop it's at, only each place's routes count, and
// the board holds one row per route (rows): the arrival with the soonest
// leave that can still be caught (a leave-in of 0 or more), from whichever
// place gives it. It holds the three routes with the soonest leave, or two
// with the tube row (tube_on_board, and a tube line's status live; R9.2),
// weighed once a poll, at its end (board).
//
// Leave now is on once per bus (ADR 0020's decision 4, leaveNow), and a
// followed vehicle has follow's card in its arrival's place: on the board,
// in its row (decision 5).
type leaveBy struct {
	walk, margin time.Duration
	// lines are the lines whose arrivals get a card, the profile's (R3.1,
	// R4.1); nil is every line at the stop.
	lines []string
	// places are the profile's places by stop; nil without places.
	places map[string]place
	// routes are the places' routes in the profile's order, the places' by
	// name and each place's in its order, a route that two places share
	// once: the order of the board's nothing-due rows (R13.2, D66).
	routes []string
	// tubeOnBoard is the profile's [display] tube_on_board.
	tubeOnBoard bool

	mu        sync.Mutex
	published map[string]time.Time // the poll each stop's walk was last published at
	// leaving is each vehicle's leave now, by its arrival's key (ADR 0020's
	// decision 4): on from the first poll where leave-in is 0 or less and
	// the bus isn't missed, off for good once it's missed. A key goes when
	// its arrival leaves the feed.
	leaving map[string]latch
	// follows is the pack's follow state: a followed vehicle has follow's card
	// in its arrival's place, so leave_by proposes none for it (ADR 0020's
	// decision 5).
	follows *followState
}

// latch is a vehicle's leave now: on, or done once the bus was missed.
type latch int

const (
	latchOn latch = iota + 1
	latchDone
)

// walkTo is the walk to stop: its place's, with places.
func (l *leaveBy) walkTo(stop string) time.Duration {
	if pl, ok := l.places[stop]; ok {
		return pl.walk
	}
	return l.walk
}

// boardRows is how many bus rows the board holds (R7.1, R10.3): three, or
// two beside the tube row.
const boardRows = 3

// rows are the arrivals the board shows, with places, soonest leave first,
// from source's poll at at (its arrivals with that At) at st's now: for each
// route of a place, its arrival at that place's stop with the least
// leave-in that can still be caught, the one expected first, then the
// lesser key, on a tie; and of those, the boardRows routes with the least,
// or one fewer with the tube row.
//
// A bus can still be caught until it's missed, due sooner than the walk
// alone (ADR 0020's decision 4; phase 2 first said a leave-in of 0 or
// more). A followed vehicle keeps its route's row whatever its leave-in, so
// follow's card holds the row (decision 5): its route is chosen first, and
// the rest by leave-in, and the chosen rows are in leave-in order.
//
// After them come the routes with no prediction in the poll at any place
// that has them, none, each a row saying nothing is due, in the profile's
// route order, within the same boardRows (R13.1, R13.2, D66). A route whose
// predictions are all missed has a prediction, so it has neither row.
func (l *leaveBy) rows(st kit.State, source string, at time.Time) (arrs []kit.Signal, none []string) {
	best := map[string]boardRow{} // by route
	// predicted is the routes with a prediction in the poll, upper-cased.
	predicted := map[string]bool{}
	now := st.Now()
	for _, s := range st.Signals(source) {
		if s.Kind != "tfl.arrivals" || !s.At.Equal(at) {
			continue
		}
		pl, ok := l.places[stopOf(s.Key)]
		route := fmt.Sprint(s.Facts["lineName"])
		i := slices.IndexFunc(pl.routes, func(r string) bool { return strings.EqualFold(r, route) })
		if !ok || i < 0 {
			continue // not one of the place's routes, in any case (18.1, P4)
		}
		route = pl.routes[i]
		predicted[strings.ToUpper(route)] = true
		t, err := expected(s)
		if err != nil {
			continue
		}
		r := boardRow{arr: s, in: floorMinutes(t.Sub(now) - pl.walk - l.margin), t: t, followed: l.follows.followed(s.Key, now)}
		if !r.followed && t.Sub(now) < pl.walk {
			// Missed, so not a row, and its leave now is done: a revised
			// prediction that brings the row back can't raise it again.
			l.missed(s.Key)
			continue
		}
		if b, ok := best[route]; !ok || r.compare(b) < 0 {
			best[route] = r
		}
	}
	order := slices.SortedFunc(maps.Values(best), boardRow.compare)
	n := boardRows
	if l.tubeOnBoard && slices.ContainsFunc(st.Signals(""), func(s kit.Signal) bool { return s.Kind == "tfl.status" }) {
		n--
	}
	// A followed route has its row first, so follow's countdown keeps its
	// place (decision 5); the rest fill by leave-in. The chosen rows are
	// then in leave-in order, as ever.
	var chosen []boardRow
	for _, followed := range []bool{true, false} {
		for _, r := range order {
			if r.followed == followed && len(chosen) < n {
				chosen = append(chosen, r)
			}
		}
	}
	slices.SortFunc(chosen, boardRow.compare)
	for _, r := range chosen {
		arrs = append(arrs, r.arr)
	}
	for _, route := range l.routes {
		if len(arrs)+len(none) >= n {
			break
		}
		if !predicted[strings.ToUpper(route)] {
			none = append(none, route)
		}
	}
	return arrs, none
}

// dueNone is the fact due of a row whose route has nothing due (R13.1,
// D66), on its candidate and its row's signal; tfl.board words it
// "<route> · nothing due".
const dueNone = "none"

// nothingDuePrefix is the key prefix of a nothing-due row's subject,
// tfl:nothing-due:<route>: the owner's dismissal of the row keeps that
// route's nothing-due row off, not the row's place (R4.8).
const nothingDuePrefix = "tfl:nothing-due:"

// A boardRow is a route's row as rows weighs it: its arrival, its leave-in,
// when its bus is expected, and whether the vehicle is followed.
type boardRow struct {
	arr      kit.Signal
	in       int64
	t        time.Time
	followed bool
}

// compare orders rows soonest first: the lesser leave-in, then the bus
// expected first, then the lesser key. Within a route, a followed vehicle
// comes first.
func (a boardRow) compare(b boardRow) int {
	if a.followed != b.followed && fmt.Sprint(a.arr.Facts["lineName"]) == fmt.Sprint(b.arr.Facts["lineName"]) {
		if a.followed {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(a.in, b.in), a.t.Compare(b.t), strings.Compare(a.arr.Key, b.arr.Key))
}

// walkKey is the key of leave_by's walk and margin for stop,
// tfl:walk:<stop>.
func walkKey(stop string) string { return "tfl:walk:" + stop }

// stopOf is the stop in an arrival's key, tfl:arr:<stop>:<vehicleId>.
func stopOf(key string) string {
	rest := strings.TrimPrefix(key, arrivalPrefix)
	if i := strings.LastIndex(rest, ":"); i >= 0 {
		return rest[:i]
	}
	return rest
}

func newLeaveBy(fs *followState) kit.ProcessorFactory {
	return func(p kit.Params) (kit.Processor, error) { return makeLeaveBy(p, fs) }
}

func makeLeaveBy(p kit.Params, fs *followState) (kit.Processor, error) {
	margin, err := p.Duration("margin")
	if err != nil {
		return nil, err
	}
	l := &leaveBy{margin: margin, published: map[string]time.Time{}, leaving: map[string]latch{}, follows: fs}
	if p.Has("places") {
		fs.onRows() // follow's card takes its vehicle's row (ADR 0020's decision 5)
		places, err := placesOf(p)
		if err != nil {
			return nil, err
		}
		l.places = map[string]place{}
		for _, pl := range places {
			l.places[pl.stop] = pl
			for _, r := range pl.routes {
				if !slices.ContainsFunc(l.routes, func(have string) bool { return strings.EqualFold(have, r) }) {
					l.routes = append(l.routes, r)
				}
			}
		}
		if p.Has("tube_on_board") {
			if l.tubeOnBoard, err = p.Bool("tube_on_board"); err != nil {
				return nil, err
			}
		}
		return l, nil
	}
	if l.walk, err = p.Duration("walk"); err != nil {
		return nil, err
	}
	if p.Has("lines") {
		if l.lines, err = p.Strings("lines"); err != nil {
			return nil, err
		}
	}
	return l, nil
}

func (*leaveBy) Name() string { return "tfl.leave_by" }

// Process proposes the arrival's board candidate, with due (whole minutes
// until the bus, floored), leave_in (whole minutes, floored), leave_now,
// missed, unreliable (ghost's mark, R3.3) and walk (the walk to its stop, in
// whole minutes, for leave now's track). missed is T − now < W, the walk
// alone. leave_now is on from the first poll where leave_in is 0 or less and
// the bus isn't missed, and stays on for that vehicle until it's missed,
// even if the prediction moves later, so a small jump in TfL's prediction
// can't skip it and a flap can't raise it twice (R3.2, ADR 0020's decision
// 4). It's never on while ghost has marked the vehicle.
//
// Given ghost's mark itself, it proposes the marked arrival's candidate
// again, so a mark made after leave_by saw the arrival still takes effect.
//
// With places, it proposes the board's rows once a poll instead (board).
func (l *leaveBy) Process(_ context.Context, s kit.Signal, st kit.State) ([]kit.Signal, []kit.Candidate, error) {
	if l.places != nil {
		return l.board(s, st)
	}
	var derived []kit.Signal
	switch s.Kind {
	case "tfl.arrivals":
		derived = l.publish(s)
	case "tfl.ghost":
		arr, ok := st.Get(arrivalKey(s.Key))
		if !ok {
			return nil, nil, nil
		}
		s = arr
	default:
		return nil, nil, nil
	}
	name := fmt.Sprint(s.Facts["lineName"])
	if l.lines != nil && !slices.ContainsFunc(l.lines, func(line string) bool { return strings.EqualFold(line, name) }) {
		return derived, nil, nil // not one of the owner's lines, in any case (18.1, P4): no card (task 15.16)
	}
	if l.follows.followed(s.Key, st.Now()) {
		return derived, nil, nil // follow's card is in its place (ADR 0020's decision 5)
	}
	c, err := l.candidate(s, st)
	if err != nil {
		return nil, nil, err
	}
	return derived, []kit.Candidate{c}, nil
}

// board is Process with places (phase 2's R10.3). Each arrival publishes its
// stop's walk, and nothing more: the pipeline gives a poll's signals one at
// a time, so a row weighed before the poll's last arrival could be wrong.
// At the poll's end, its tfl.poll signal, it proposes the board's rows,
// weighed over the whole poll. Ghost's marks on the poll's arrivals are in
// the store by then, so a mark needs no candidate of its own.
//
// Each row is keyed by its place on the board, soonest first, tfl:row:1 to
// tfl:row:3 (rowKey, ADR 0012), so each poll's rows replace the last's: a
// row whose bus is missed, or that drops out of the soonest three, goes,
// and a leave-now row stops being one. The fact arrival names the row's
// arrival, and a derived signal keyed as the row holds it, which follow
// reads for I'm going. With fewer rows than the last poll's, the pipeline
// clears the rows no processor proposes again at this poll's end, its
// tfl.poll signal being the poll's end (ADR 0021's decision 4).
//
// After the timed rows come the nothing-due rows (rows; R13.1, D66): each
// with its route and due "none" in its facts and its signal's, and no
// arrival, leave-in or leave now, so it's never an interrupt. When its
// route gets a time, the timed row is proposed instead, and a nothing-due
// row no longer proposed is retired by the same rule.
//
// A row's subject is its arrival, so the owner's dismissal keeps the
// vehicle off, not the row (R4.8, ADR 0020's decision 2); a nothing-due
// row's is its route's, tfl:nothing-due:<route>. A followed
// vehicle's row gets its derived signal and no candidate: follow proposes
// its card there, at the same poll's end (decision 5).
func (l *leaveBy) board(s kit.Signal, st kit.State) ([]kit.Signal, []kit.Candidate, error) {
	switch s.Kind {
	case "tfl.arrivals":
		return l.publish(s), nil, nil
	case "tfl.poll":
	default:
		return nil, nil, nil
	}
	var derived []kit.Signal
	var cands []kit.Candidate
	arrs, none := l.rows(st, s.Source, s.At)
	for i, arr := range arrs {
		c, err := l.candidate(arr, st)
		if err != nil {
			return nil, nil, err
		}
		c.Key, c.Subject = rowKey(i+1), arr.Key
		c.Facts["arrival"] = arr.Key
		derived = append(derived, kit.Signal{
			Source: s.Source, Kind: "tfl.row", Key: c.Key, At: s.At, Sensitivity: kit.Public,
			Facts: map[string]any{"arrival": arr.Key},
		})
		if l.follows.followed(arr.Key, st.Now()) {
			continue
		}
		cands = append(cands, c)
	}
	// A nothing-due row's signal names no arrival, so I'm going on it
	// follows nothing, where the row's last arrival would otherwise be.
	for i, route := range none {
		key := rowKey(len(arrs) + i + 1)
		derived = append(derived, kit.Signal{
			Source: s.Source, Kind: "tfl.row", Key: key, At: s.At, Sensitivity: kit.Public,
			Facts: map[string]any{"lineName": route, "due": dueNone},
		})
		cands = append(cands, kit.Candidate{
			Key: key, Subject: nothingDuePrefix + route, Source: s.Source, Template: "tfl.board", Class: kit.Show,
			Facts: map[string]any{"lineName": route, "due": dueNone},
		})
	}
	return derived, cands, nil
}

// rowKey is the key of the board's row n with places, tfl:row:<n>: its
// candidate's, and so its card's, and that of the signal naming its
// arrival.
func rowKey(n int) string { return fmt.Sprintf("%s%d", rowPrefix, n) }

// rowPrefix is the key prefix of a board row with places.
const rowPrefix = "tfl:row:"

// rowOrder is the order of the card keyed key on the board (ADR 0021's
// decision 3): n for row n, tfl:row:<n>, its place on the board, so the bar
// keeps the rows in place when one is cleared and comes back; 0, none, for
// any other key, such as an arrival's own without places.
func rowOrder(key string) int {
	n, err := strconv.Atoi(strings.TrimPrefix(key, rowPrefix))
	if !strings.HasPrefix(key, rowPrefix) || err != nil || n < 1 || n > boardRows {
		return 0
	}
	return n
}

// tubeOrder is the board's tube row's order: after every bus row, so it
// stays last (R9.2, ADR 0021's decision 3).
const tubeOrder = 9

// candidate is arrival s's board candidate at st's now, with leave_by's
// facts (Process).
func (l *leaveBy) candidate(s kit.Signal, st kit.State) (kit.Candidate, error) {
	t, err := expected(s)
	if err != nil {
		return kit.Candidate{}, err
	}
	walk := l.walkTo(stopOf(s.Key))
	in := floorMinutes(t.Sub(st.Now()) - walk - l.margin)
	mark, _ := st.Get(ghostKey(s.Key))
	unreliable := mark.Facts["unreliable"] == true
	missed := t.Sub(st.Now()) < walk
	facts := maps.Clone(s.Facts)
	facts["walk"] = floorMinutes(walk)
	facts["due"] = floorMinutes(t.Sub(st.Now()))
	facts["leave_in"] = in
	facts["leave_now"] = l.leaveNow(s.Key, in, missed, unreliable, st)
	facts["missed"] = missed
	facts["unreliable"] = unreliable
	return kit.Candidate{Key: s.Key, Source: s.Source, Template: "tfl.board", Class: kit.Show, Facts: facts}, nil
}

// leaveNow is whether vehicle key's bus has leave now at this poll, keeping
// its latch. Vehicles whose arrival has left the feed lose theirs.
func (l *leaveBy) leaveNow(key string, in int64, missed, unreliable bool, st kit.State) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for k := range l.leaving {
		if _, live := st.Get(k); !live && k != key {
			delete(l.leaving, k)
		}
	}
	switch {
	case missed:
		l.leaving[key] = latchDone
	case l.leaving[key] == 0 && in <= 0 && !unreliable:
		l.leaving[key] = latchOn
	}
	return l.leaving[key] == latchOn && !unreliable
}

// missed latches vehicle key's leave now done: its bus was missed (rows),
// so it's never on again (ADR 0020's decision 4).
func (l *leaveBy) missed(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.leaving[key] = latchDone
}

// publish is the walk signal for arrival s's stop, if this poll hasn't had
// it yet.
func (l *leaveBy) publish(s kit.Signal) []kit.Signal {
	stop := stopOf(s.Key)
	l.mu.Lock()
	defer l.mu.Unlock()
	if last, ok := l.published[stop]; ok && !s.At.After(last) {
		return nil
	}
	l.published[stop] = s.At
	return []kit.Signal{{
		Source: s.Source, Kind: "tfl.walk", Key: walkKey(stop), At: s.At, Sensitivity: kit.Public,
		Facts: map[string]any{"walk_s": int64(l.walkTo(stop) / time.Second), "margin_s": int64(l.margin / time.Second)},
	}}
}

func (*leaveBy) OnVerb(context.Context, kit.Verb, kit.State) ([]kit.Candidate, error) {
	return nil, nil
}

// expected is an arrival's expectedArrival.
func expected(s kit.Signal) (time.Time, error) {
	v, _ := s.Facts["expectedArrival"].(string)
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s: expectedArrival %q: %w", s.Key, v, err)
	}
	return t, nil
}

// floorMinutes is ⌊d / 1 min⌋, rounding down below zero too.
func floorMinutes(d time.Duration) int64 {
	m := int64(d / time.Minute)
	if d%time.Minute < 0 {
		m--
	}
	return m
}
