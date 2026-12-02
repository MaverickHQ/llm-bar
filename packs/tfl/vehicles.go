package tfl

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// vehicles is the tfl.vehicles poll source (ADR 0021's decision 10; phase
// 2's R11.2, D37): the arrivals of each vehicle being followed, from
// /Vehicle/{ids}/Arrivals, as signals. Follow counts a vehicle's stops away
// from its signal, so it makes no request of its own, and replay, which runs
// no source, stays offline.
//
// While no vehicle is followed it has nothing to fetch (kit.ErrNoFetch).
// Following one wakes it (kit.Waker), so its first fetch is at once.
type vehicles struct {
	fs        *followState
	base, key string

	mu    sync.Mutex
	asked []string // the vehicles the last request asked for
}

// vehiclePrefix is the key prefix of a vehicle's signal, tfl:veh:<vehicleId>.
const vehiclePrefix = "tfl:veh:"

// newVehicles makes the vehicles source for the vehicles follow follows in
// fs, the registry's.
func newVehicles(fs *followState) kit.PollFactory {
	return func(p kit.Params, secrets map[string]string) (kit.Poll, error) {
		base, err := baseURL(p)
		if err != nil {
			return nil, err
		}
		return &vehicles{fs: fs, base: base, key: appKey(secrets)}, nil
	}
}

func (v *vehicles) Request(ctx context.Context) (*http.Request, error) {
	ids := v.fs.followedVehicles()
	v.mu.Lock()
	v.asked = ids
	v.mu.Unlock()
	if len(ids) == 0 {
		return nil, kit.ErrNoFetch
	}
	return http.NewRequestWithContext(ctx, http.MethodGet, keyed(v.base+"/Vehicle/"+linePath(ids)+"/Arrivals", v.key), nil)
}

// Wake is closed when a vehicle is next followed.
func (v *vehicles) Wake() <-chan struct{} { return v.fs.woken() }

// Decode gives a signal for each vehicle the request asked for: its stops,
// the naptanIds of its predictions, soonest first. A vehicle the answer
// leaves out has none, so its follow card shows the due time only (R11.3).
func (v *vehicles) Decode(body []byte, at time.Time) ([]kit.Signal, error) {
	var ps []prediction
	if err := json.Unmarshal(body, &ps); err != nil {
		return nil, fmt.Errorf("tfl.vehicles: %w", err)
	}
	slices.SortStableFunc(ps, func(a, b prediction) int { return cmp.Compare(a.TimeToStation, b.TimeToStation) })
	v.mu.Lock()
	asked := v.asked
	v.mu.Unlock()
	sigs := make([]kit.Signal, 0, len(asked))
	for _, id := range asked {
		stops := []string{}
		for _, p := range ps {
			if p.VehicleID == id {
				stops = append(stops, p.NaptanID)
			}
		}
		sigs = append(sigs, kit.Signal{
			Kind: "tfl.vehicle", Key: vehiclePrefix + id, At: at, Sensitivity: kit.Public,
			Facts: map[string]any{"vehicleId": id, "stops": stops},
		})
	}
	return sigs, nil
}
