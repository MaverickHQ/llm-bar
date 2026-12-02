package kit

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// A Source turns the world into signals. The runtime runs one for each of
// the app's [sources.<name>] tables, built from the pack's SourceDef.
type Source interface {
	Name() string
	// Run emits signals until ctx is done.
	Run(ctx context.Context, emit func(Signal)) error
}

// A Poll is what a pack knows about one of its poll sources: what to fetch
// and how to read it. The runtime's poll kind does the timing: every, the
// response's Cache-Control max-age, and 429 with Retry-After (R2.3, R2.4).
type Poll interface {
	// Request is the next fetch, a GET against the source's base URL, or
	// ErrNoFetch when there's nothing to fetch now.
	Request(ctx context.Context) (*http.Request, error)
	// Decode turns a 200 response's body, fetched at at, into signals.
	Decode(body []byte, at time.Time) ([]Signal, error)
}

// ErrNoFetch is a Poll's Request when it has nothing to fetch now, such as
// a poll of the vehicles being followed while none is (ADR 0021's decision
// 10). The runtime makes no request, and counts the turn a success, as
// nothing is failing. It asks again at the source's next turn, or sooner if
// the Poll is a Waker.
var ErrNoFetch = errors.New("kit: nothing to fetch now")

// A Fanout is a Poll whose fetch is several GETs, such as one for each of a
// profile's places, where the API answers a list of them in one GET with 404
// (checkpoint 11.2's F9). The runtime calls Requests, not Request: it makes
// each in turn, and the fetch succeeds only if each answers 200. Then
// DecodeAll takes their bodies, in Requests' order.
type Fanout interface {
	Poll
	// Requests are the fetch's GETs, or ErrNoFetch, as Request's.
	Requests(ctx context.Context) ([]*http.Request, error)
	// DecodeAll turns the bodies, fetched at at, into signals.
	DecodeAll(bodies [][]byte, at time.Time) ([]Signal, error)
}

// A Waker is a Poll that asks for a fetch before its source's next turn when
// what it fetches changes, such as when the owner follows a vehicle.
type Waker interface {
	// Wake is a channel that's closed, and replaced, when the Poll has
	// something new to fetch.
	Wake() <-chan struct{}
}

// A Processor is a deterministic rule over signals: it derives what code can
// know, and answers verbs (design D2).
type Processor interface {
	Name() string
	// Process takes one signal, and gives the signals it derives and the
	// candidates it proposes.
	Process(ctx context.Context, s Signal, st State) ([]Signal, []Candidate, error)
	// OnVerb takes a verb from the pager, and gives the candidates it
	// proposes, such as a follow card after act going (R3.5).
	OnVerb(ctx context.Context, v Verb, st State) ([]Candidate, error)
}

// State is what processors and templates may read of the runtime: its clock
// and its live signals. It's read-only.
type State interface {
	// Now is the runtime's clock, which tests fake.
	Now() time.Time
	// Get is the live signal with key.
	Get(key string) (Signal, bool)
	// Signals are the live signals of one source, by the app's name for it,
	// in key order. Source "" means every source.
	Signals(source string) []Signal
}

// A Session is the app's session as packs and the pipeline see it (phase 2's
// R1, design D15): whether one is running, until when, and whether the owner
// has muted its tones. core/session holds and changes it; this view is
// read-only. While it's off, nothing polls, no op calls the LLM and no tone
// plays (phase 2's R1.1).
type Session interface {
	// On is whether a session is running now.
	On() bool
	// Ends is when the running session ends: zero while it's off.
	Ends() time.Time
	// Muted is whether the running session's tones are muted (phase 2's
	// R3.2). It's false while off: Mute ends with its session.
	Muted() bool
}

// A Template is the deterministic wording for a candidate: its card's lines
// when there's no op, and when an op's output fails a guard (R8).
type Template interface {
	// Type is the card type it makes: board, brief, notice or answer.
	Type() string
	Render(c Candidate, st State) ([]string, error)
}

// A Tool is a read-only tool that ask may call (R7.1, R7.4): a GET against
// its pack's API, or a read of the signal store.
type Tool interface {
	// Name is the name the model sees, such as "arrivals".
	Name() string
	// Schema is the JSON schema of the tool's input.
	Schema() json.RawMessage
	Call(ctx context.Context, in json.RawMessage) (json.RawMessage, error)
}
