// Package proc holds the core's processors (R3.1): match, threshold, delta,
// dedupe and digest. They are generic: they read facts by name and know
// nothing of any pack.
//
// Each makes candidates worded by the template its entry names in
// "template", or else by the template named as the signal's kind
// ("<pack>.<kind>"), so that a pack's template words a pack's signals.
package proc

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// Register adds the core's processors to r, by their bare names.
func Register(r *kit.Registry) {
	r.AddProcessor("match", newMatch)
	r.AddProcessor("threshold", newThreshold)
	r.AddProcessor("delta", newDelta)
	r.AddProcessor("dedupe", newDedupe)
	r.AddProcessor("digest", newDigest)
}

// base is what every core processor has: its name and its template.
type base struct {
	name, template string
}

func newBase(name string, p kit.Params) (base, error) {
	b := base{name: name}
	if p.Has("template") {
		t, err := p.String("template")
		if err != nil {
			return b, err
		}
		b.template = t
	}
	return b, nil
}

func (b base) Name() string { return b.name }

// OnVerb proposes nothing: the core's processors don't answer verbs.
func (b base) OnVerb(context.Context, kit.Verb, kit.State) ([]kit.Candidate, error) {
	return nil, nil
}

// candidate is s as a candidate, with its key, facts and text.
func (b base) candidate(s kit.Signal) kit.Candidate {
	t := b.template
	if t == "" {
		t = s.Kind
	}
	return kit.Candidate{Key: s.Key, Source: s.Source, Template: t, Facts: s.Facts, Text: s.Text}
}

// fact is the fact field of s as text, and whether s has it.
func fact(s kit.Signal, field string) (string, bool) {
	v, ok := s.Facts[field]
	if !ok {
		return "", false
	}
	return fmt.Sprint(v), true
}

// match passes the signals whose fact field is one of values:
//
//	use = "match", from = "<source>", field = "<fact>", values = ["…", …]
type match struct {
	base
	field  string
	values []string
}

func newMatch(p kit.Params) (kit.Processor, error) {
	b, err := newBase("match", p)
	if err != nil {
		return nil, err
	}
	m := &match{base: b}
	if m.field, err = p.String("field"); err != nil {
		return nil, err
	}
	if m.values, err = p.Strings("values"); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *match) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	v, ok := fact(s, m.field)
	if !ok || !slices.Contains(m.values, v) {
		return nil, nil, nil
	}
	return nil, []kit.Candidate{m.candidate(s)}, nil
}

// number is the fact field of s as a number, and whether it is one.
func number(s kit.Signal, field string) (float64, bool) {
	switch v := s.Facts[field].(type) {
	case int:
		return float64(v), true
	case int64:
		return float64(v), true
	case float64:
		return v, true
	}
	return 0, false
}

// threshold proposes a signal when its fact field crosses a line: rises
// above it, or falls below it. A key's first reading counts as coming from
// the other side. Exactly one of above and below is set:
//
//	use = "threshold", from = "<source>", field = "<fact>", above = 50
type threshold struct {
	base
	field string
	line  float64
	below bool
	// over is, by key, whether the last reading was past the line.
	over map[string]bool
}

func newThreshold(p kit.Params) (kit.Processor, error) {
	b, err := newBase("threshold", p)
	if err != nil {
		return nil, err
	}
	th := &threshold{base: b, over: map[string]bool{}}
	if th.field, err = p.String("field"); err != nil {
		return nil, err
	}
	switch {
	case p.Has("above") && p.Has("below"):
		return nil, &kit.FieldError{Field: "below", Err: fmt.Errorf("set above or below, not both")}
	case p.Has("below"):
		th.below = true
		th.line, err = p.Float("below")
	default:
		th.line, err = p.Float("above")
	}
	if err != nil {
		return nil, err
	}
	return th, nil
}

func (th *threshold) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	v, ok := number(s, th.field)
	if !ok {
		return nil, nil, nil
	}
	over := v > th.line
	if th.below {
		over = v < th.line
	}
	was := th.over[s.Key]
	th.over[s.Key] = over
	if !over || was {
		return nil, nil, nil
	}
	return nil, []kit.Candidate{th.candidate(s)}, nil
}

// delta proposes a signal when its fact field differs from the last value
// for its key, and for a key's first value. Numbers compare by value:
//
//	use = "delta", from = "<source>", field = "<fact>"
type delta struct {
	base
	field string
	// last is, by key, the last value as text.
	last map[string]string
}

func newDelta(p kit.Params) (kit.Processor, error) {
	b, err := newBase("delta", p)
	if err != nil {
		return nil, err
	}
	d := &delta{base: b, last: map[string]string{}}
	if d.field, err = p.String("field"); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *delta) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	v, ok := fact(s, d.field)
	if !ok {
		return nil, nil, nil
	}
	last, seen := d.last[s.Key]
	d.last[s.Key] = v
	if seen && last == v {
		return nil, nil, nil
	}
	return nil, []kit.Candidate{d.candidate(s)}, nil
}

// dedupe passes a signal only if it's newer, by At, than every signal with
// its key that it has passed, so a repeat or a late older one is dropped:
//
//	use = "dedupe", from = "<source>"
type dedupe struct {
	base
	// newest is, by key, the At of the newest signal passed.
	newest map[string]time.Time
}

func newDedupe(p kit.Params) (kit.Processor, error) {
	b, err := newBase("dedupe", p)
	if err != nil {
		return nil, err
	}
	return &dedupe{base: b, newest: map[string]time.Time{}}, nil
}

func (d *dedupe) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	if newest, ok := d.newest[s.Key]; ok && !s.At.After(newest) {
		return nil, nil, nil
	}
	d.newest[s.Key] = s.At
	return nil, []kit.Candidate{d.candidate(s)}, nil
}

// digest folds the signals of a window into one candidate saying how many
// there were, in fact n (R3.6). A window opens at the first signal after the
// last one closed, and lasts window:
//
//	use = "digest", from = "<source>", window = "2m"
//
// Processors see only signals, with no tick, so digest can't hold a window's
// signals back until it closes. Instead each signal re-proposes the window's
// one candidate, with its key, the latest signal's facts and text, and n so
// far. The router keeps only the newer of two candidates with one key
// (R4.5), so a lone signal shows at once and the window shows as one card.
type digest struct {
	base
	window time.Duration
	// start and n are the open window's, by source.
	start map[string]time.Time
	n     map[string]int64
}

func newDigest(p kit.Params) (kit.Processor, error) {
	b, err := newBase("digest", p)
	if err != nil {
		return nil, err
	}
	d := &digest{base: b, start: map[string]time.Time{}, n: map[string]int64{}}
	if d.window, err = p.Duration("window"); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *digest) Process(_ context.Context, s kit.Signal, st kit.State) ([]kit.Signal, []kit.Candidate, error) {
	at := s.At
	if at.IsZero() {
		at = st.Now()
	}
	start, open := d.start[s.Source]
	if !open || !at.Before(start.Add(d.window)) {
		start = at
		d.start[s.Source], d.n[s.Source] = start, 0
	}
	d.n[s.Source]++

	c := d.candidate(s)
	c.Key = fmt.Sprintf("%s:digest:%d", s.Source, start.Unix())
	c.Facts = map[string]any{}
	for k, v := range s.Facts {
		c.Facts[k] = v
	}
	c.Facts["n"] = d.n[s.Source]
	return nil, []kit.Candidate{c}, nil
}
