package tfl_test

import (
	"context"
	"io"
	"maps"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/tfl"
)

// fixtures starts fixturesrv on the module's testdata/, with a temporary
// HOME for the test (R13.2).
func fixtures(t *testing.T) *fixturesrv.Server {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	srv, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv
}

// registry is a registry holding the tfl pack, as Register leaves it.
func registry(t *testing.T) *kit.Registry {
	t.Helper()
	var r kit.Registry
	tfl.Register(&r)
	return &r
}

// poll makes the registered poll source name from p and secrets, does one
// fetch, as the runtime's poll kind does, and decodes the body at at.
func poll(t *testing.T, name string, p kit.Params, secrets map[string]string, at time.Time) []kit.Signal {
	t.Helper()
	def, ok := registry(t).Source(name)
	if !ok {
		t.Fatalf("no source %s registered", name)
	}
	if def.Kind != kit.KindPoll || def.Poll == nil {
		t.Fatalf("%s: kind %q, poll factory set %v; want a poll source", name, def.Kind, def.Poll != nil)
	}
	src, err := def.Poll(p, secrets)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return fetch(t, src, at)
}

// fetch does one request of src and decodes its body at at.
func fetch(t *testing.T, src kit.Poll, at time.Time) []kit.Signal {
	t.Helper()
	req, err := src.Request(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %s", req.URL, resp.Status)
	}
	sigs, err := src.Decode(body, at)
	if err != nil {
		t.Fatal(err)
	}
	return sigs
}

// state is the kit.State a processor reads: the clock's now and the live
// signals by key. It's the contract's input, built by hand, as a Signal is.
//
// A test never puts a processor's derived signals in it: storing them, and
// giving them to the source's processors, is the pipeline's job
// (core/pipeline's TestDerivedSignalsAreProcessed, task 15.15). A signal
// that one processor derives and another reads, such as leave_by's walk or
// ghost's mark, is built by hand here (walkSignal, ghostMark), and the
// deriving processor's test checks that it derives exactly that.
type state struct {
	now  time.Time
	sigs map[string]kit.Signal
}

func newState(now time.Time, sigs ...kit.Signal) *state {
	st := &state{now: now, sigs: map[string]kit.Signal{}}
	st.put(sigs...)
	return st
}

func (st *state) put(sigs ...kit.Signal) {
	for _, s := range sigs {
		st.sigs[s.Key] = s
	}
}

func (st *state) Now() time.Time { return st.now }

func (st *state) Get(key string) (kit.Signal, bool) {
	s, ok := st.sigs[key]
	return s, ok
}

func (st *state) Signals(source string) []kit.Signal {
	var out []kit.Signal
	for _, k := range slices.Sorted(maps.Keys(st.sigs)) {
		if s := st.sigs[k]; source == "" || s.Source == source {
			out = append(out, s)
		}
	}
	return out
}

// walkSignal is leave_by's walk and margin for the example stop as the
// example app configures leave_by (W 4 m = 240 s, M 1 m = 60 s), derived at
// at: written by hand from the contract follow reads (leave_by.go's walkKey).
func walkSignal(at time.Time) kit.Signal {
	return kit.Signal{
		Source: "arrivals", Kind: "tfl.walk", Key: "tfl:walk:" + stop, At: at, Sensitivity: kit.Public,
		Facts: map[string]any{"walk_s": int64(240), "margin_s": int64(60)},
	}
}

// ghostMark is ghost's mark on vehicle at the example stop, derived at at:
// written by hand from the contract leave_by reads (ghost.go's ghostKey).
func ghostMark(vehicle string, at time.Time) kit.Signal {
	return kit.Signal{
		Source: "arrivals", Kind: "tfl.ghost", Key: "tfl:ghost:" + stop + ":" + vehicle, At: at, Sensitivity: kit.Public,
		Facts: map[string]any{"vehicleId": vehicle, "unreliable": true},
	}
}

// processor makes the registered processor name from p.
func processor(t *testing.T, name string, p kit.Params) kit.Processor {
	t.Helper()
	f, ok := registry(t).Processor(name)
	if !ok {
		t.Fatalf("no processor %s registered", name)
	}
	proc, err := f(p)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return proc
}

// clock is a time on 2026-11-02, a Monday, given as "15:04:05", in UTC,
// which is London's time that day.
func clock(t *testing.T, hms string) time.Time {
	t.Helper()
	at, err := time.Parse(time.DateTime, "2026-11-02 "+hms)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

func byKey(sigs []kit.Signal, key string) (kit.Signal, bool) {
	i := slices.IndexFunc(sigs, func(s kit.Signal) bool { return s.Key == key })
	if i < 0 {
		return kit.Signal{}, false
	}
	return sigs[i], true
}

func keysOf(sigs []kit.Signal) []string {
	keys := make([]string, len(sigs))
	for i, s := range sigs {
		keys[i] = s.Key
	}
	return keys
}
