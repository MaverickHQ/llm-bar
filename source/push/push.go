// Package push is the push source kind (R2.5): a source whose signals come
// from notify requests on the control socket (D12).
package push

import (
	"context"
	"fmt"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/kit"
)

// Clock is the time a push source stamps its signals with.
type Clock interface {
	Now() time.Time
}

// Config is one push source.
type Config struct {
	// Name is the app's name for the source, its [sources.<name>] table.
	Name string
	// Kind is the pack's name for it, such as "<pack>.notify".
	Kind        string
	Sensitivity kit.Sensitivity
	// Clock is nil for the real one.
	Clock Clock
}

// A Source is a push source.
type Source struct {
	c  Config
	in chan kit.Signal
}

// New makes a push source.
func New(c Config) *Source { return &Source{c: c, in: make(chan kit.Signal, 16)} }

func (s *Source) Name() string { return s.c.Name }

// Run emits the source's notifies until ctx is done.
func (s *Source) Run(ctx context.Context, emit func(kit.Signal)) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case sig := <-s.in:
			emit(sig)
		}
	}
}

// post makes one notify into a signal, keyed "<source>:<key>", and hands it to
// Run, waiting no longer than ctx.
func (s *Source) post(ctx context.Context, key, text string) error {
	now := time.Now()
	if s.c.Clock != nil {
		now = s.c.Clock.Now()
	}
	sig := kit.Signal{
		Source: s.c.Name, Kind: s.c.Kind, Key: s.c.Name + ":" + key,
		At: now, Sensitivity: s.c.Sensitivity, Text: text,
	}
	select {
	case s.in <- sig:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("push source %q is busy", s.c.Name)
	}
}

// Notify is the control socket's handler for notify requests: it posts each
// to the push source it names.
func Notify(sources ...*Source) ctl.Handler {
	byName := map[string]*Source{}
	for _, s := range sources {
		byName[s.c.Name] = s
	}
	return func(ctx context.Context, req ctl.Request) ctl.Reply {
		s, ok := byName[req.Source]
		if !ok {
			return ctl.Reply{Error: fmt.Sprintf("no push source %q", req.Source)}
		}
		if err := s.post(ctx, req.Key, req.Text); err != nil {
			return ctl.Reply{Error: err.Error()}
		}
		return ctl.Reply{OK: true}
	}
}
