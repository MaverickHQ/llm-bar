package kit

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"time"
)

// SourceKind is how a source gets its signals (R2.3).
type SourceKind string

const (
	KindPoll     SourceKind = "poll"
	KindPush     SourceKind = "push"
	KindSchedule SourceKind = "schedule"
)

// LLMAccess is whether a source's text may go to the LLM API (R2.8, R10.3).
type LLMAccess string

const (
	LLMAllow LLMAccess = "allow"
	LLMDeny  LLMAccess = "deny"
)

// A SourceDef is what a pack registers for one of its sources. The app's
// config may override its defaults.
type SourceDef struct {
	Kind SourceKind
	// Ceiling is the highest class its cards may reach (R4.2). Set it: Drop,
	// the zero Class, would drop every card.
	Ceiling     Class
	Sensitivity Sensitivity
	LLM         LLMAccess
	// Poll makes a poll source from its config entry. It's nil for push and
	// schedule sources, which the runtime makes itself.
	Poll PollFactory
}

// A PollFactory makes a pack's poll source from its config entry. secrets is
// the pack's table in ~/.config/llm-bar/secrets.toml, empty if there's none
// (D14); nothing may log or print it.
type PollFactory func(p Params, secrets map[string]string) (Poll, error)

// A ProcessorFactory makes a processor from one [[processors]] entry.
type ProcessorFactory func(p Params) (Processor, error)

// A Registry holds what packs and the core register, by name: "pack.name"
// for a pack's (such as "agents.notify"), and a bare name for the core's
// processors (such as "digest"). The zero Registry is empty and ready to use.
//
// A pack registers everything in one Register(*kit.Registry) call (R10.4).
// Registering a name twice is a programming error, and panics.
type Registry struct {
	sources    map[string]SourceDef
	processors map[string]ProcessorFactory
	templates  map[string]Template
	tools      map[string]Tool
	credits    map[string]string
}

func add[V any](m *map[string]V, what, name string, v V) {
	if name == "" {
		panic("kit: registering a " + what + " with no name")
	}
	if *m == nil {
		*m = map[string]V{}
	}
	if _, ok := (*m)[name]; ok {
		panic(fmt.Sprintf("kit: %s %q registered twice", what, name))
	}
	(*m)[name] = v
}

func (r *Registry) AddSource(name string, d SourceDef) {
	add(&r.sources, "source", name, d)
}

func (r *Registry) AddProcessor(name string, f ProcessorFactory) {
	add(&r.processors, "processor", name, f)
}

func (r *Registry) AddTemplate(name string, t Template) {
	add(&r.templates, "template", name, t)
}

func (r *Registry) AddTool(name string, t Tool) {
	add(&r.tools, "tool", name, t)
}

// AddCredit records the credit a pack's data provider requires wherever its
// data is shown (R9.10).
func (r *Registry) AddCredit(pack, credit string) { add(&r.credits, "credit for pack", pack, credit) }

func (r *Registry) Source(name string) (SourceDef, bool) {
	d, ok := r.sources[name]
	return d, ok
}

func (r *Registry) Processor(name string) (ProcessorFactory, bool) {
	f, ok := r.processors[name]
	return f, ok
}

func (r *Registry) Template(name string) (Template, bool) {
	t, ok := r.templates[name]
	return t, ok
}

func (r *Registry) Tool(name string) (Tool, bool) {
	t, ok := r.tools[name]
	return t, ok
}

// Credit is pack's credit.
func (r *Registry) Credit(pack string) (string, bool) {
	c, ok := r.credits[pack]
	return c, ok
}

// The names registered, each sorted. Credits are named by pack.
func (r *Registry) Sources() []string    { return slices.Sorted(maps.Keys(r.sources)) }
func (r *Registry) Processors() []string { return slices.Sorted(maps.Keys(r.processors)) }
func (r *Registry) Templates() []string  { return slices.Sorted(maps.Keys(r.templates)) }
func (r *Registry) Tools() []string      { return slices.Sorted(maps.Keys(r.tools)) }
func (r *Registry) Credits() []string    { return slices.Sorted(maps.Keys(r.credits)) }

// Params are one config entry's settings, with ${…} references resolved: a
// [sources.<name>] table or one [[processors]] entry. Values are as TOML
// decodes them: string, int64, float64, bool, []any and map[string]any.
//
// The getters' errors are *FieldError, so the config loader can name the
// field's line (R2.1).
type Params map[string]any

// A FieldError is a problem with one field of a config entry.
type FieldError struct {
	Field string
	Err   error
}

func (e *FieldError) Error() string { return e.Field + ": " + e.Err.Error() }
func (e *FieldError) Unwrap() error { return e.Err }

// ErrMissing is a required field that isn't set.
var ErrMissing = errors.New("missing")

// Has is whether field is set.
func (p Params) Has(field string) bool {
	_, ok := p[field]
	return ok
}

func get[V any](p Params, field, want string) (V, error) {
	var zero V
	v, ok := p[field]
	if !ok {
		return zero, &FieldError{field, ErrMissing}
	}
	if t, ok := v.(V); ok {
		return t, nil
	}
	return zero, &FieldError{field, fmt.Errorf("want %s, got %T", want, v)}
}

// String is a string field.
func (p Params) String(field string) (string, error) { return get[string](p, field, "a string") }

// Bool is a boolean field.
func (p Params) Bool(field string) (bool, error) { return get[bool](p, field, "a boolean") }

// Int is an integer field.
func (p Params) Int(field string) (int64, error) { return get[int64](p, field, "an integer") }

// Float is a number field; an integer is read as a float. TOML's nan, inf
// and -inf aren't numbers here: NaN passes every comparison a check makes
// (a price of nan made the day's spend stay 0, so the cap never paused the
// LLM: the phase 4 code review's C34), and no setting wants an infinity.
func (p Params) Float(field string) (float64, error) {
	if i, ok := p[field].(int64); ok {
		return float64(i), nil
	}
	v, err := get[float64](p, field, "a number")
	if err == nil && (math.IsNaN(v) || math.IsInf(v, 0)) {
		return 0, &FieldError{field, fmt.Errorf("want a finite number, got %v", v)}
	}
	return v, err
}

// Duration is a duration field, written as Go writes durations: "30s", "4m".
func (p Params) Duration(field string) (time.Duration, error) {
	s, err := p.String(field)
	if err != nil {
		return 0, err
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0, &FieldError{field, fmt.Errorf("want a duration such as \"30s\": %q", s)}
	}
	return d, nil
}

// Strings is a list of strings.
func (p Params) Strings(field string) ([]string, error) {
	switch v := p[field].(type) {
	case []string:
		return v, nil
	case []any:
		out := make([]string, len(v))
		for i, e := range v {
			s, ok := e.(string)
			if !ok {
				return nil, &FieldError{field, fmt.Errorf("want a list of strings, got %T at %d", e, i)}
			}
			out[i] = s
		}
		return out, nil
	}
	return get[[]string](p, field, "a list of strings")
}
