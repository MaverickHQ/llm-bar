// Package signal is the core's signal store: the live signals, by key
// (R2.6). It is the kit.State that processors and templates read.
package signal

import (
	"slices"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// A Store holds the live signals, and which sources are failing. A failing
// source's signals are kept until they expire (R2.6). It isn't safe for
// concurrent use: the pipeline owns it.
type Store struct {
	now     func() time.Time
	byKey   map[string]kit.Signal
	failing map[string]bool
}

var _ kit.State = (*Store)(nil)

// New is an empty store on the clock now.
func New(now func() time.Time) *Store {
	return &Store{now: now, byKey: map[string]kit.Signal{}, failing: map[string]bool{}}
}

// SetFailing records whether source is failing, and says whether that
// changed.
func (st *Store) SetFailing(source string, failing bool) bool {
	if st.failing[source] == failing {
		return false
	}
	if failing {
		st.failing[source] = true
	} else {
		delete(st.failing, source)
	}
	return true
}

// Put adds s, replacing the signal with its key.
func (st *Store) Put(s kit.Signal) { st.byKey[s.Key] = s }

// Expire removes the signals whose expiry is at or before now.
func (st *Store) Expire(now time.Time) {
	for k, s := range st.byKey {
		if !s.Expires.IsZero() && !now.Before(s.Expires) {
			delete(st.byKey, k)
		}
	}
}

func (st *Store) Now() time.Time { return st.now() }

func (st *Store) Get(key string) (kit.Signal, bool) {
	s, ok := st.byKey[key]
	return s, ok
}

// Signals are the live signals of source, or of every source for "", in key
// order.
func (st *Store) Signals(source string) []kit.Signal {
	var out []kit.Signal
	for _, s := range st.byKey {
		if source == "" || s.Source == source {
			out = append(out, s)
		}
	}
	slices.SortFunc(out, func(a, b kit.Signal) int { return strings.Compare(a.Key, b.Key) })
	return out
}
