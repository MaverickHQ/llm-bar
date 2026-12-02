package main

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/kit"
	controls "github.com/MaverickHQ/llm-bar/packs/session"
)

// appSession is the app's session, if its config has a [session] (phase 2's
// R1.8), or nil: an app without one is always on, as in phase 1. Its
// schedule, the profile's [[sessions]], is read in loc, the profile's
// timezone. It's made in serve, not buildApp, so replay runs a recording as
// it was fed.
func appSession(a config.App, loc *time.Location, clk *serveClock) *session.Session {
	cfg, ok := sessionConfig(a, loc)
	if !ok {
		return nil
	}
	return session.New(cfg, clk.Now)
}

// sessionConfig is a's [session], its schedule, the profile's [[sessions]],
// read in loc, the profile's timezone; false if a has none.
func sessionConfig(a config.App, loc *time.Location) (session.Config, bool) {
	if a.Session == nil {
		return session.Config{}, false
	}
	cfg := *a.Session
	cfg.Location = loc
	return cfg, true
}

// takeSession hands the app's session to g, a reload's generation, from old,
// the one it replaces, once the pipeline runs g's app (phase 2's R12.9, ADR
// 0021's decision 8): the session takes g's lengths, schedule and timezone,
// and a running one runs on; g's controls keep an End the owner hasn't
// answered. A refused reload hands over nothing.
func (g *generation) takeSession(old *generation, sess *session.Session) {
	if sess == nil {
		return
	}
	if cfg, ok := sessionConfig(g.b.a, g.pa.Location); ok {
		sess.SetConfig(cfg)
	}
	if g.ctls != nil && old.ctls != nil {
		g.ctls.Keep(old.ctls)
	}
}

// keepSession keeps sess in session.json beside the control socket,
// ~/.local/state/llm-bar/session.json, so a restart of serve resumes a
// running session (R1.4). A failed save is logged.
func keepSession(sess *session.Session, log *slog.Logger) error {
	sock, err := ctl.Path()
	if err != nil {
		return err
	}
	return sess.Keep(filepath.Join(filepath.Dir(sock), "session.json"), func(err error) {
		log.Warn("serve: session not saved", "err", err)
	})
}

// gateApp holds pa to sess (R1.1): the pipeline drops signals and shows the
// app's off card while no session runs. Unless the profile says warn =
// false, it warns when a session is about to end (R1.5, R12.5), in the
// profile's timezone.
//
// The off card is the session controls' (packs/session, phase 2's R3), by
// the app's [app] name, and the controls answer the verbs on their cards
// before the processors see them. They're a's: its session's lengths, which
// a reload hands to sess (takeSession). gateApp gives them.
func gateApp(pa *pipeline.App, sess *session.Session, a config.App) *controls.Controls {
	loc := pa.Location
	cfg, ok := sessionConfig(a, loc)
	if !ok {
		cfg = sess.Config() // an app reloaded without its [session] keeps the session's
	}
	ctls := &controls.Controls{
		App: a.Name, Choices: cfg.Choices, Default: cfg.Default, Step: cfg.Step,
		Location: loc, Session: sess,
	}
	pa.Session = sess
	pa.OffCard = ctls.OffCard
	pa.SessionVerb = ctls.Verb
	pa.SessionCards = ctls.Cards
	if a.Profile.Session.Warn {
		pa.Warning = func(now time.Time) (kit.Card, bool) { return sess.Warning(now, loc) }
	}
	return ctls
}

// sessionStatus is sess for status (R1.2): nil without a session, and the
// running session's start and end while one runs.
func sessionStatus(sess *session.Session) *ctl.SessionStatus {
	if sess == nil {
		return nil
	}
	started, ends := sess.Span()
	if started.IsZero() {
		return &ctl.SessionStatus{}
	}
	return &ctl.SessionStatus{On: true, Started: &started, Ends: &ends}
}

// sessionHandlers are the control socket's on and off for sess (R1.2). A
// change goes to the pipeline as a tick, through put, so the pager sees it
// at once.
func sessionHandlers(handlers map[string]ctl.Handler, sess *session.Session, put func(pipeline.Event)) {
	handlers[ctl.TypeOn] = func(_ context.Context, req ctl.Request) ctl.Reply {
		var d time.Duration
		if req.For != "" {
			var err error
			if d, err = time.ParseDuration(req.For); err != nil || d <= 0 {
				return ctl.Reply{Error: fmt.Sprintf("--for: want a duration such as \"90m\": %q", req.For)}
			}
		}
		if err := sess.Start(d); err != nil {
			return ctl.Reply{Error: err.Error()}
		}
		put(pipeline.Event{Tick: true})
		return ctl.Reply{OK: true}
	}
	handlers[ctl.TypeOff] = func(context.Context, ctl.Request) ctl.Reply {
		sess.End()
		put(pipeline.Event{Tick: true})
		return ctl.Reply{OK: true}
	}
}
