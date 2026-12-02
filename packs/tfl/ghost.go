package tfl

import (
	"context"
	"strings"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// ghost is tfl.ghost (R3.3): it marks a vehicle's prediction unreliable when
// its expectedArrival slides later by at least 80% of the time that passed,
// over 3 consecutive polls, or when the vehicle leaves the feed and comes
// back. A poll is the signals with one At; a vehicle has left the feed when a
// poll came and went without it.
//
// A mark is a derived signal of its own, keyed tfl:ghost:<stop>:<vehicleId>,
// emitted at every poll while the vehicle is marked, so it stays live in the
// store and leave_by can read it with State.Get. A mark clears once the
// vehicle's last three polls are steady, and that poll derives it once more
// with unreliable false, so the store's mark clears too; it goes when ghost
// forgets the
// vehicle, an hour after it was last seen (F30). A vehicle back after it was
// due has made its trip, and isn't marked for coming back.
type ghost struct {
	mu       sync.Mutex
	polls    []time.Time          // the polls seen in the last hour, oldest first
	vehicles map[string]*sighting // by arrival key
}

// memory is how long ghost remembers polls and vehicles.
const memory = time.Hour

// The key prefixes of an arrival, tfl:arr:<stop>:<vehicleId>, and of ghost's
// mark on it, tfl:ghost:<stop>:<vehicleId>.
const (
	arrivalPrefix = "tfl:arr:"
	ghostPrefix   = "tfl:ghost:"
)

// ghostKey is the key of ghost's mark on the arrival with key k.
func ghostKey(k string) string { return ghostPrefix + strings.TrimPrefix(k, arrivalPrefix) }

// arrivalKey is the key of the arrival that ghost's mark k is on.
func arrivalKey(k string) string { return arrivalPrefix + strings.TrimPrefix(k, ghostPrefix) }

// A sighting is what ghost remembers of one vehicle: its last consecutive
// polls, newest last, and whether it's marked.
type sighting struct {
	seen       []observation
	unreliable bool
}

type observation struct {
	at, expected time.Time
}

func newGhost(kit.Params) (kit.Processor, error) {
	return &ghost{vehicles: map[string]*sighting{}}, nil
}

func (*ghost) Name() string { return "tfl.ghost" }

func (g *ghost) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	rest, ok := strings.CutPrefix(s.Key, arrivalPrefix)
	if s.Kind != "tfl.arrivals" || !ok {
		return nil, nil, nil
	}
	t, err := expected(s)
	if err != nil {
		return nil, nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.poll(s.At)
	v := g.vehicles[s.Key]
	if v == nil {
		v = &sighting{}
		g.vehicles[s.Key] = v
	}
	wasMarked := v.unreliable
	if n := len(v.seen); n == 0 || s.At.After(v.seen[n-1].at) {
		if n > 0 && g.missed(v.seen[n-1].at, s.At) {
			// Back after a poll without it. If it was due by now, it reached the stop and this is
			// its next trip, not a ghost (F30); if not, it vanished before it came.
			v.unreliable = v.seen[n-1].expected.After(s.At)
			v.seen = nil
		}
		v.seen = append(v.seen, observation{s.At, t})
		if len(v.seen) > 3 {
			v.seen = v.seen[1:]
		}
	}
	if sliding(v.seen) {
		v.unreliable = true
	} else if steady(v.seen) {
		v.unreliable = false // three steady polls clear a mark (F30)
	}
	if !v.unreliable && !wasMarked {
		return nil, nil, nil
	}
	// A mark just cleared is derived once more, unreliable false, so the
	// store's last mark doesn't stay live until it expires (review C31).
	return []kit.Signal{{
		Source: s.Source, Kind: "tfl.ghost", Key: ghostPrefix + rest, At: s.At,
		Sensitivity: kit.Public,
		Facts:       map[string]any{"vehicleId": s.Facts["vehicleId"], "unreliable": v.unreliable},
	}}, nil, nil
}

// poll records a poll at at, and forgets polls and vehicles from more than
// memory before it.
func (g *ghost) poll(at time.Time) {
	if n := len(g.polls); n > 0 && !at.After(g.polls[n-1]) {
		return
	}
	g.polls = append(g.polls, at)
	cut := at.Add(-memory)
	for len(g.polls) > 0 && g.polls[0].Before(cut) {
		g.polls = g.polls[1:]
	}
	for k, v := range g.vehicles {
		if v.seen[len(v.seen)-1].at.Before(cut) {
			delete(g.vehicles, k)
		}
	}
}

// missed is whether a poll came strictly between last and now.
func (g *ghost) missed(last, now time.Time) bool {
	for _, p := range g.polls {
		if p.After(last) && p.Before(now) {
			return true
		}
	}
	return false
}

// steady is whether, over three polls, no step moved the prediction later by
// as much as 80% of the time between the polls (F30).
func steady(seen []observation) bool {
	if len(seen) < 3 {
		return false
	}
	for i := 1; i < len(seen); i++ {
		elapsed := seen[i].at.Sub(seen[i-1].at)
		slid := seen[i].expected.Sub(seen[i-1].expected)
		if elapsed <= 0 || 5*slid >= 4*elapsed {
			return false
		}
	}
	return true
}

// sliding is whether, over three polls, each step moved the prediction later
// by at least 80% of the time between the polls.
func sliding(seen []observation) bool {
	if len(seen) < 3 {
		return false
	}
	for i := 1; i < len(seen); i++ {
		elapsed := seen[i].at.Sub(seen[i-1].at)
		slid := seen[i].expected.Sub(seen[i-1].expected)
		if elapsed <= 0 || 5*slid < 4*elapsed {
			return false
		}
	}
	return true
}

func (*ghost) OnVerb(context.Context, kit.Verb, kit.State) ([]kit.Candidate, error) {
	return nil, nil
}
