package proc_test

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/proc"
	"github.com/MaverickHQ/llm-bar/core/signal"
	"github.com/MaverickHQ/llm-bar/kit"
)

var t0 = time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)

// build makes the core processor name from params, as the config loader
// does: through the registry.
func build(t *testing.T, name string, params kit.Params) kit.Processor {
	t.Helper()
	r := &kit.Registry{}
	proc.Register(r)
	f, ok := r.Processor(name)
	if !ok {
		t.Fatalf("%s isn't registered; the registry has %v", name, r.Processors())
	}
	p, err := f(params)
	if err != nil {
		t.Fatalf("%s from %v: %v", name, params, err)
	}
	return p
}

// sig is a signal of source src, kind test.reading, with key test:r:<id>.
func sig(id string, at time.Time, facts map[string]any) kit.Signal {
	return kit.Signal{
		ID: id, Source: "src", Kind: "test.reading", Key: "test:r:" + id,
		At: at, Expires: at.Add(15 * time.Minute), Sensitivity: kit.Public,
		Facts: facts, Text: "text " + id,
	}
}

// cand is the candidate a core processor makes of s, worded by template.
func cand(s kit.Signal, template string) kit.Candidate {
	return kit.Candidate{Key: s.Key, Source: s.Source, Template: template, Facts: s.Facts, Text: s.Text}
}

func process(t *testing.T, p kit.Processor, s kit.Signal) []kit.Candidate {
	t.Helper()
	st := signal.New(func() time.Time { return s.At })
	st.Put(s)
	_, cands, err := p.Process(context.Background(), s, st)
	if err != nil {
		t.Fatalf("%s on %s: %v", p.Name(), s.Key, err)
	}
	return cands
}

func showCands(cs []kit.Candidate) string {
	if len(cs) == 0 {
		return "nothing"
	}
	var b strings.Builder
	for _, c := range cs {
		fmt.Fprintf(&b, "\n  %+v", c)
	}
	return b.String()
}

func TestMatchFilters(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := build(t, "match", kit.Params{"field": "route", "values": []any{"12", "30"}})
	for _, tc := range []struct {
		name  string
		facts map[string]any
		pass  bool
	}{
		{"a listed string", map[string]any{"route": "12"}, true},
		{"the other listed string", map[string]any{"route": "30"}, true},
		{"a listed number", map[string]any{"route": int64(30)}, true},
		{"an unlisted value", map[string]any{"route": "7"}, false},
		{"a value that only contains a listed one", map[string]any{"route": "120"}, false},
		{"no such fact", map[string]any{"other": "12"}, false},
	} {
		s := sig("1", t0, tc.facts)
		var want []kit.Candidate
		if tc.pass {
			want = []kit.Candidate{cand(s, "test.reading")}
		}
		if got := process(t, p, s); !reflect.DeepEqual(got, want) {
			t.Errorf("%s (%v) gave %s\nwant %s", tc.name, tc.facts, showCands(got), showCands(want))
		}
	}

	p = build(t, "match", kit.Params{"field": "route", "values": []any{"12"}, "template": "test.other"})
	s := sig("2", t0, map[string]any{"route": "12"})
	if got, want := process(t, p, s), []kit.Candidate{cand(s, "test.other")}; !reflect.DeepEqual(got, want) {
		t.Errorf("with template test.other, a match gave %s\nwant %s", showCands(got), showCands(want))
	}
}

// reading is one value of fact v for key id, and whether the processor
// should propose a candidate for it.
type reading struct {
	id   string
	v    any
	fire bool
}

// series feeds readings to p a minute apart, and checks each.
func series(t *testing.T, p kit.Processor, rs []reading) {
	t.Helper()
	for i, r := range rs {
		s := sig(r.id, t0.Add(time.Duration(i)*time.Minute), map[string]any{"v": r.v})
		var want []kit.Candidate
		if r.fire {
			want = []kit.Candidate{cand(s, "test.reading")}
		}
		if got := process(t, p, s); !reflect.DeepEqual(got, want) {
			t.Errorf("reading %d, %s = %v, gave %s\nwant %s", i, r.id, r.v, showCands(got), showCands(want))
		}
	}
}

func TestThresholdFiresOnCrossing(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Run("above", func(t *testing.T) {
		series(t, build(t, "threshold", kit.Params{"field": "v", "above": int64(50)}), []reading{
			{"a", int64(40), false},
			{"a", int64(50), false},  // at the line isn't above it
			{"a", float64(51), true}, // crosses
			{"a", int64(70), false},  // still above
			{"b", int64(80), true},   // another key's first reading, above
			{"a", int64(45), false},  // back below
			{"a", int64(55), true},   // crosses again
			{"a", "not a number", false},
		})
	})
	t.Run("below", func(t *testing.T) {
		series(t, build(t, "threshold", kit.Params{"field": "v", "below": 2.5}), []reading{
			{"a", 3.0, false},
			{"a", 2.4, true},
			{"a", 1.0, false},
			{"a", int64(3), false},
			{"a", int64(2), true},
		})
	})
}

func TestDedupeKeepsNewer(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := build(t, "dedupe", kit.Params{})
	for i, tc := range []struct {
		id   string
		at   time.Duration // after t0
		keep bool
	}{
		{"a", 0, true},
		{"a", 0, false}, // the same observation again
		{"a", time.Minute, true},
		{"a", 30 * time.Second, false}, // older than the one kept, arriving late
		{"b", 0, true},                 // another key
		{"a", 2 * time.Minute, true},
	} {
		s := sig(tc.id, t0.Add(tc.at), map[string]any{"v": i})
		var want []kit.Candidate
		if tc.keep {
			want = []kit.Candidate{cand(s, "test.reading")}
		}
		if got := process(t, p, s); !reflect.DeepEqual(got, want) {
			t.Errorf("signal %d, %s at t0+%v, gave %s\nwant %s", i, tc.id, tc.at, showCands(got), showCands(want))
		}
	}
}

func TestDigestFoldsN(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := build(t, "digest", kit.Params{"window": "2m"})
	// one digests s, the nth signal of its window, and gives its candidate.
	one := func(s kit.Signal, n int64) kit.Candidate {
		t.Helper()
		got := process(t, p, s)
		if len(got) != 1 {
			t.Fatalf("%s gave %s; want one candidate", s.Key, showCands(got))
		}
		c := got[0]
		if c.Source != "src" || c.Template != "test.reading" || c.Text != s.Text || c.Facts["n"] != n {
			t.Errorf("%s gave %+v\nwant source src, template test.reading, text %q, facts n = %d", s.Key, c, s.Text, n)
		}
		return c
	}

	// 3 signals inside 2 min, each with its own key: one candidate, with n = 3.
	first := one(sig("1", t0, nil), 1)
	for i, at := range []time.Duration{50 * time.Second, 110 * time.Second} {
		if c := one(sig(fmt.Sprint(i+2), t0.Add(at), nil), int64(i+2)); c.Key != first.Key {
			t.Errorf("signal %d of the window has key %q; want the window's one key, %q", i+2, c.Key, first.Key)
		}
	}
	// The 4th, after the window, starts another digest.
	if c := one(sig("4", t0.Add(130*time.Second), nil), 1); c.Key == first.Key {
		t.Errorf("a signal after the window has the old window's key, %q; want a new digest", c.Key)
	}
}

func TestDeltaOnlyOnChange(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	series(t, build(t, "delta", kit.Params{"field": "v"}), []reading{
		{"a", "green", true}, // the key's first value
		{"a", "green", false},
		{"a", "amber", true},
		{"b", "amber", true}, // another key's first value
		{"a", "amber", false},
		{"a", int64(5), true},
		{"a", float64(5), false}, // the same number
		{"a", "green", true},
	})
}
