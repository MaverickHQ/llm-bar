package tfl

import (
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// follow is tfl.follow (R3.5): after act going on an arrival's card, it
// tracks that vehicle and proposes a follow card at each poll, counting down
// "walk" (leave-in is 0 or more), "hurry" (below 0, and the bus hasn't come)
// and "missed" (the bus is due or gone).
//
// Leave-in is R3.2's, with the walk and margin that leave_by publishes for
// the stop (walkKey): the example app configures them once, on leave_by.
//
// It stops when the vehicle leaves the feed, when a poll (the arrivals with
// one At) comes and goes without it, or followFor after act going.
//
// Its card has the arrival's own key, so on the bar it takes the arrival's
// row, and while a vehicle is followed leave_by proposes nothing for it (ADR
// 0020's decision 5): the two share the pack's followState. With places,
// where leave_by keys the board's rows by their place on it (tfl:row:<n>,
// phase 2's ADR 0012), the card takes the key of the row its vehicle holds,
// at each poll's end (rowCards), and its subject is the arrival, so a
// dismissal keeps the vehicle off, not the row.
//
// Its card counts the stops away (phase 2's R11.2, D37): the vehicle's
// predictions due before the one at your stop, from the vehicle's signal,
// which the tfl.vehicles source gives (ADR 0021's decision 10). Follow makes
// no request of its own. Without that signal, or with your stop not among
// its stops, the card has the due time only, as phase 1's (R11.3).
type follow struct {
	*followState
}

// followState is which vehicles are being followed: one for each registry
// the pack registers in (Register), so one for each app as it's built, which
// follow keeps, and leave_by and the vehicles source read.
type followState struct {
	mu     sync.Mutex
	polls  []time.Time       // the polls seen since the oldest track's last sighting
	tracks map[string]*track // by arrival key
	// rows is whether leave_by keys the board's rows by their place on it,
	// as it does with places (onRows).
	rows bool
	// wake is closed, and replaced, when a vehicle is followed, so the
	// vehicles source fetches at once (woken).
	wake chan struct{}
}

func newFollowState() *followState {
	return &followState{tracks: map[string]*track{}, wake: make(chan struct{})}
}

// woken is the channel that's closed when a vehicle is next followed.
func (fs *followState) woken() <-chan struct{} {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return fs.wake
}

// start follows the vehicle of arrival key, as tr, and wakes the vehicles
// source. fs.mu is held.
func (fs *followState) start(key string, tr *track) {
	fs.tracks[key] = tr
	close(fs.wake)
	fs.wake = make(chan struct{})
}

// followedVehicles are the vehicles being followed, by vehicleId, sorted
// and once each. An id that isn't letters and digits is left out: it goes
// into a request's path (18.1's review, P8).
func (fs *followState) followedVehicles() []string {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	var ids []string
	for _, tr := range fs.tracks {
		if tr.vehicle != "" && strings.Trim(tr.vehicle, alnum) == "" && !slices.Contains(ids, tr.vehicle) {
			ids = append(ids, tr.vehicle)
		}
	}
	slices.Sort(ids)
	return ids
}

// alnum are the characters a vehicleId may have.
const alnum = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// onRows says leave_by keys the board's rows by their place (tfl:row:<n>),
// so a follow card goes in its vehicle's row.
func (fs *followState) onRows() {
	fs.mu.Lock()
	fs.rows = true
	fs.mu.Unlock()
}

// followed is whether the vehicle of arrival key is followed at now. A
// follow followFor old ends here, whichever processor asks first.
func (fs *followState) followed(key string, now time.Time) bool {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	tr, ok := fs.tracks[key]
	if ok && now.Sub(tr.started) >= followFor {
		delete(fs.tracks, key)
		ok = false
	}
	return ok
}

// A track is one vehicle being followed.
type track struct {
	started, seen time.Time // when act going came, and the vehicle's last poll
	vehicle       string    // its vehicleId
	leaving       latch     // its leave now, as leave_by's (followCard)
}

func newFollow(fs *followState) kit.ProcessorFactory {
	return func(kit.Params) (kit.Processor, error) { return &follow{fs}, nil }
}

// stopsAway is how many of vehicle's predictions are due before the one at
// stop: its place among the vehicle's stops, soonest first, in the vehicle's
// live signal (vehicles); false if there's none, or stop isn't among them.
func stopsAway(st kit.State, vehicle, stop string) (int64, bool) {
	s, ok := st.Get(vehiclePrefix + vehicle)
	if !ok {
		return 0, false
	}
	stops, _ := s.Facts["stops"].([]string)
	i := slices.Index(stops, stop)
	if i < 0 {
		return 0, false
	}
	return int64(i), true
}

func (*follow) Name() string { return "tfl.follow" }

// OnVerb starts following on act going, and proposes the first follow card.
// ack on a followed vehicle's card, the owner dismissing it, ends its follow
// (R4.8, ADR 0020's decision 2). On a board row with places (tfl:row:<n>),
// the vehicle is the one the row's signal names, the row's arrival when the
// card was made.
func (f *follow) OnVerb(ctx context.Context, v kit.Verb, st kit.State) ([]kit.Candidate, error) {
	if v.Verb == kit.VerbAck {
		key := v.Card
		if row, ok := st.Get(v.Card); ok && row.Kind == "tfl.row" {
			key, _ = row.Facts["arrival"].(string)
		}
		f.mu.Lock()
		delete(f.tracks, key)
		f.mu.Unlock()
		return nil, nil
	}
	if v.Verb != kit.VerbAct || v.Action != "going" {
		return nil, nil
	}
	arr, ok := st.Get(v.Card)
	if ok && arr.Kind == "tfl.row" {
		key, _ := arr.Facts["arrival"].(string)
		arr, ok = st.Get(key)
	}
	if !ok || arr.Kind != "tfl.arrivals" {
		return nil, nil
	}
	vehicle, _ := arr.Facts["vehicleId"].(string)
	f.mu.Lock()
	f.start(arr.Key, &track{started: st.Now(), seen: arr.At, vehicle: vehicle})
	f.mu.Unlock()
	c, err := f.card(ctx, arr, st)
	if err != nil {
		return nil, err
	}
	// In the place of the card it was asked on: the arrival's own, or its
	// row's (ADR 0020's decision 5).
	if c.Key = v.Card; c.Key != arr.Key {
		c.Subject = arr.Key
	}
	return []kit.Candidate{c}, nil
}

// Process proposes the follow card again for each arrival being followed:
// as the arrival, or, with the board's rows keyed by place, in the row the
// vehicle holds at the poll's end (rowCards).
func (f *follow) Process(ctx context.Context, s kit.Signal, st kit.State) ([]kit.Signal, []kit.Candidate, error) {
	switch s.Kind {
	case "tfl.arrivals":
	case "tfl.poll":
		cands, err := f.rowCards(ctx, s, st)
		return nil, cands, err
	default:
		return nil, nil, nil
	}
	if !f.followed(s.Key, st.Now()) {
		f.mu.Lock()
		f.poll(s.At)
		f.mu.Unlock()
		return nil, nil, nil
	}
	f.mu.Lock()
	f.poll(s.At)
	tr, ok := f.tracks[s.Key]
	if ok {
		tr.seen = s.At
	}
	rows := f.rows
	f.mu.Unlock()
	if !ok || rows {
		return nil, nil, nil // with rows, its card goes in its row at the poll's end
	}
	c, err := f.card(ctx, s, st)
	if err != nil {
		return nil, nil, err
	}
	return nil, []kit.Candidate{c}, nil
}

// rowCards are, when leave_by keys the board's rows by place, the follow
// cards for the poll that signal s ends: one for each of the poll's rows
// (leave_by's tfl.row signals, made at the same signal before follow sees
// it) whose arrival is followed, keyed as the row, with the arrival as its
// subject (ADR 0020's decisions 2 and 5).
func (f *follow) rowCards(ctx context.Context, s kit.Signal, st kit.State) ([]kit.Candidate, error) {
	f.mu.Lock()
	rows := f.rows
	f.mu.Unlock()
	if !rows {
		return nil, nil
	}
	var cands []kit.Candidate
	for _, row := range st.Signals(s.Source) {
		if row.Kind != "tfl.row" || !row.At.Equal(s.At) {
			continue
		}
		key, _ := row.Facts["arrival"].(string)
		if !f.followed(key, st.Now()) {
			continue
		}
		arr, ok := st.Get(key)
		if !ok {
			continue
		}
		c, err := f.card(ctx, arr, st)
		if err != nil {
			return nil, err
		}
		c.Key, c.Subject = row.Key, key
		cands = append(cands, c)
	}
	slices.SortFunc(cands, func(a, b kit.Candidate) int { return strings.Compare(a.Key, b.Key) })
	return cands, nil
}

// card is the follow card for arrival arr, with its stops away when the
// vehicle's signal gives them (the fact stops_away), and its leave now: on
// from the first card where leave-in is 0 or less and the bus isn't missed,
// until it's missed, never while ghost has marked it, as leave_by's
// (checkpoint 11.2's F5, ADR 0020's decision 4).
func (f *follow) card(_ context.Context, arr kit.Signal, st kit.State) (kit.Candidate, error) {
	c, err := followCard(arr, st)
	if err != nil {
		return kit.Candidate{}, err
	}
	f.mu.Lock()
	if tr, ok := f.tracks[arr.Key]; ok {
		in, _ := c.Facts["leave_in"].(int64)
		unreliable := c.Facts["unreliable"] == true
		switch {
		case c.Facts["missed"] == true:
			tr.leaving = latchDone
		case tr.leaving == 0 && in <= 0 && !unreliable:
			tr.leaving = latchOn
		}
		c.Facts["leave_now"] = tr.leaving == latchOn && !unreliable
	}
	f.mu.Unlock()
	vehicle, _ := arr.Facts["vehicleId"].(string)
	if n, ok := stopsAway(st, vehicle, stopOf(arr.Key)); ok {
		c.Facts["stops_away"] = n
	}
	return c, nil
}

// poll records a poll at at, the first time it's seen, and stops following
// each vehicle that a poll came and went without.
func (f *followState) poll(at time.Time) {
	if n := len(f.polls); n > 0 && !at.After(f.polls[n-1]) {
		return
	}
	f.polls = append(f.polls, at)
	oldest := at
	for k, tr := range f.tracks {
		for _, p := range f.polls {
			if p.After(tr.seen) && p.Before(at) {
				delete(f.tracks, k)
				break
			}
		}
		if _, ok := f.tracks[k]; ok && tr.seen.Before(oldest) {
			oldest = tr.seen
		}
	}
	for len(f.polls) > 1 && f.polls[0].Before(oldest) {
		f.polls = f.polls[1:]
	}
}

// followCard is the follow card for arrival arr at st's now.
func followCard(arr kit.Signal, st kit.State) (kit.Candidate, error) {
	t, err := expected(arr)
	if err != nil {
		return kit.Candidate{}, err
	}
	now := st.Now()
	var walk, margin time.Duration
	if w, ok := st.Get(walkKey(stopOf(arr.Key))); ok {
		walk = seconds(w.Facts["walk_s"])
		margin = seconds(w.Facts["margin_s"])
	}
	in := floorMinutes(t.Sub(now) - walk - margin)
	phase := "walk"
	switch {
	case !now.Before(t):
		phase = "missed"
	case in < 0:
		phase = "hurry"
	}
	mark, _ := st.Get(ghostKey(arr.Key))
	facts := maps.Clone(arr.Facts)
	facts["phase"] = phase
	facts["due"] = floorMinutes(t.Sub(now))
	facts["leave_in"] = in
	facts["leave_now"] = false // follow.card's, with its latch
	facts["missed"] = t.Sub(now) < walk
	facts["walk"] = floorMinutes(walk)
	facts["unreliable"] = mark.Facts["unreliable"] == true
	return kit.Candidate{
		Key: arr.Key, Source: arr.Source,
		Template: "tfl.follow", Class: kit.Show, Facts: facts,
	}, nil
}

// followFor is how long follow follows a vehicle at most (R3.5).
const followFor = 30 * time.Minute

func seconds(v any) time.Duration {
	s, _ := v.(int64)
	return time.Duration(s) * time.Second
}
