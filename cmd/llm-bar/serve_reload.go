package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
	controls "github.com/MaverickHQ/llm-bar/packs/session"
	"github.com/MaverickHQ/llm-bar/source/poll"
	"github.com/MaverickHQ/llm-bar/source/push"
)

// A generation is one load of the app and the profile: what serve built
// from the files, the setup the pagers get, and the sources it runs. serve
// starts with one, and each reload makes the next (phase 2's R12.9, D32).
type generation struct {
	n      int
	b      *builtApp
	pa     pipeline.App // b.pa, held to the session
	setup  protocol.Setup
	device string // [surface] device, the pager whose caps the guards fit to
	// sources are the app's and its ops', and pushes those notify posts to.
	sources []kit.Source
	pushes  []*push.Source
	// put feeds the pipeline an event from this generation's sources.
	put func(pipeline.Event)
	// ctls are the session's controls, nil for an app without a session.
	ctls *controls.Controls
}

// newGeneration makes generation n from b. While sess, if there is one, is
// off, the pipeline shows its off card and the poll sources wait at gate.
// Each source's health goes to health and, through put, to the pipeline.
func newGeneration(n int, b *builtApp, sess *session.Session, gate poll.Gate, clk *serveClock, health *healths, log *slog.Logger, put func(pipeline.Event)) (*generation, error) {
	g := &generation{n: n, b: b, pa: b.pa, device: b.a.Surface.Device, put: put}
	var err error
	if g.setup, err = setupOf(b.a, b.reg); err != nil {
		return nil, err
	}
	if _, err := protocol.Encode(g.setup); err != nil {
		return nil, fmt.Errorf("surface: %w", err)
	}
	if sess != nil {
		g.ctls = gateApp(&g.pa, sess, b.a)
	}
	g.sources = slices.Clone(b.sources)
	for _, s := range b.a.Sources {
		src, err := newSource(s, b.a, b.reg, clk, gate, func(h poll.Health) {
			if health.set(h) {
				if h.OK {
					log.Info("serve: source recovered", "source", h.Source)
				} else {
					log.Warn("serve: source failed", "source", h.Source, "err", h.Err)
				}
			}
			put(pipeline.Event{Health: &pipeline.Health{Source: h.Source, OK: h.OK}})
		})
		if err != nil {
			return nil, err
		}
		if src == nil {
			log.Warn("serve: source not run", "source", s.Name, "pack", s.Pack)
			continue
		}
		if p, ok := src.(*push.Source); ok {
			g.pushes = append(g.pushes, p)
		}
		g.sources = append(g.sources, src)
	}
	return g, nil
}

// run runs g's sources until ctx ends.
func (g *generation) run(ctx context.Context, log *slog.Logger) {
	for _, src := range g.sources {
		go func() {
			err := src.Run(ctx, func(sig kit.Signal) { g.put(pipeline.Event{Signal: &sig}) })
			if err != nil && ctx.Err() == nil {
				log.Error("serve: source stopped", "source", src.Name(), "err", err)
			}
		}()
	}
}

// An event is a pipeline event, and the generation whose source gave it, or
// 0 for one that any generation takes: a verb, a tick, a session's change
// or an answer. serve drops an older generation's, which a source may give
// as a reload stops it.
type event struct {
	gen int
	pipeline.Event
}

// An apply asks serve's loop to run b, a reloaded app, and to say on done
// whether it does.
type apply struct {
	b    *builtApp
	done chan error
}

// A reloader answers the control socket's reload (phase 2's R12.9, D32): it
// loads the app and the profile again and, if check passes, has serve's
// loop run them. Otherwise the running config stays, and the reply and
// status say why.
type reloader struct {
	build func() (*builtApp, error)
	apply chan<- apply
	now   func() time.Time

	mu   sync.Mutex
	last *ctl.ReloadStatus // nil until a reload is asked for
}

func (r *reloader) handle(ctx context.Context, _ ctl.Request) ctl.Reply {
	at := r.now()
	b, err := r.build()
	if err == nil {
		done := make(chan error, 1)
		select {
		case r.apply <- apply{b, done}:
			select {
			case err = <-done:
			case <-ctx.Done():
				err = ctx.Err()
			}
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	st := &ctl.ReloadStatus{OK: err == nil, At: at}
	reply := ctl.Reply{OK: err == nil}
	if err != nil {
		var problems problemsError
		if errors.As(err, &problems) {
			st.Problems = problems
		} else {
			st.Problems = []string{err.Error()}
		}
		reply.Error = fmt.Sprintf("reload: %v; the running config stays", err)
		reply.Problems = st.Problems
	}
	r.mu.Lock()
	r.last = st
	r.mu.Unlock()
	return reply
}

// status is the latest reload, for status.
func (r *reloader) status() *ctl.ReloadStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.last == nil {
		return nil
	}
	st := *r.last
	st.Problems = slices.Clone(st.Problems)
	return &st
}
