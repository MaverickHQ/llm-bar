package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/sshserver"
	"github.com/MaverickHQ/llm-bar/internal/surface"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
	"github.com/MaverickHQ/llm-bar/source/poll"
	"github.com/MaverickHQ/llm-bar/source/push"
)

// serve is lane e2e's (group 14).
var serveCmd = command{"serve", []string{
	"serve -c <app.toml> [--profile <file>] [--record <dir> [--record-private]] [--clock <RFC3339>]",
	"Run the app: its sources, processors, ops and router, and the pagers over SSH on :2278.",
}, runServe}

// serveSynopsis is serve's usage, after "llm-bar ".
const serveSynopsis = "serve -c <app.toml> [--profile <file>] [--record <dir> [--record-private]] [--clock <RFC3339>] [--llm-script <file>]…"

// defaultListen is serve's SSH listener when the app's [server] doesn't set
// one: :2278, beside pager-bridge's :2277 (D11).
const defaultListen = "0.0.0.0:2278"

// tickEvery is how often the pipeline's clock ticks, so an expired card is
// cleared within 5 s (R4.6).
const tickEvery = time.Second

// maxSpeed is the fastest --speed: it leaves tickEvery at least 1 ms of
// real time, so the pipeline's ticker has a span to run at.
const maxSpeed = float64(tickEvery / time.Millisecond)

// runServe runs the app until it's interrupted: it exits 0 then, 1 if the
// app won't load or serve can't start, and 2 on a usage error.
func runServe(c *cli, args []string) int {
	return runServeUntil(context.Background(), c, args)
}

// runServeUntil is runServe, which also stops, exiting 0, when done ends: a
// test runs serve in process with it.
func runServeUntil(done context.Context, c *cli, args []string) int {
	privateStreams(c) // before serve's first line, a usage error's too (O-58)
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(c.stderr)
	appPath := fs.String("c", "", "the app's TOML `file`; the share folder's travel-bar if not given and there is one")
	profile := fs.String("profile", "", "the owner's profile `file`, overriding the app's [profile]; ~/.config/llm-bar/<the app's name>.toml if it's there and this isn't given")
	clockAt := fs.String("clock", "", "start the clock at this RFC 3339 `time`, for tests and demos")
	speed := fs.Float64("speed", 1, "run the clock this many `times` the real rate, for tests and demos")
	var o serveOpts
	fs.Func("llm-script", "answer the ops from this fake LLM `script` (JSONL), not the API, for tests and demos; again for each later turn of a conversation", func(s string) error {
		o.llmScripts = append(o.llmScripts, s)
		return nil
	})
	fs.StringVar(&o.record, "record", "", "record every signal, verb and tick to this `dir` (mode 0700), for llm-bar replay")
	fs.BoolVar(&o.recordPrivate, "record-private", false, "record private sources' text too, which is otherwise [redacted]")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	*appPath = appOrShare(*appPath) // phase 3's D47
	if *appPath == "" || fs.NArg() > 0 {
		fmt.Fprintln(c.stderr, "usage: llm-bar "+serveSynopsis)
		return 2
	}
	var at time.Time
	if *clockAt != "" {
		var err error
		if at, err = time.Parse(time.RFC3339, *clockAt); err != nil {
			fmt.Fprintf(c.stderr, "llm-bar serve: --clock: %v\n", err)
			return 2
		}
	}
	// NaN fails both comparisons, and Inf the second (the phase 4 code
	// review's C16).
	if !(*speed > 0 && *speed <= maxSpeed) {
		fmt.Fprintf(c.stderr, "llm-bar serve: --speed: want a number above 0 and at most %g\n", float64(maxSpeed))
		return 2
	}
	clk := newServeClock(at, *speed)
	if o.record != "" {
		if err := newOrEmptyDir(o.record); err != nil {
			fmt.Fprintf(c.stderr, "llm-bar serve: --record: %v\n", err)
			return 2
		}
	}
	if *profile == "" {
		o.findProfile = true
		*profile = profileToRun(*appPath) // phase 4's D64
	}
	fmt.Fprintln(c.stderr, profileLine(*appPath, *profile))
	ctx, stop := signal.NotifyContext(done, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := serve(ctx, c, *appPath, *profile, clk, o); err != nil {
		fmt.Fprintf(c.stderr, "llm-bar serve: %v\n", err)
		return 1
	}
	return 0
}

// serve loads the app and runs it until ctx ends: its sources feed the
// pipeline, which one goroutine owns, and its cards go to the pagers. A
// reload over the control socket loads the app and the profile again, and
// runs them in place of the old, keeping the session, the LLM client and
// the ledger (phase 2's R12.9).
func serve(ctx context.Context, c *cli, appPath, profile string, clk *serveClock, o serveOpts) error {
	var srv *surface.Server            // set before anything runs
	var cur atomic.Pointer[generation] // the running generation, set before anything runs
	ctlPath, err := ctl.Path()
	if err != nil {
		return err
	}
	known := loadCaps(filepath.Join(filepath.Dir(ctlPath), capsFile))
	// device is the pager whose caps the guards fit to: the running
	// generation's [surface] device.
	device := func() string {
		if g := cur.Load(); g != nil {
			return g.device
		}
		return ""
	}
	// The guards fit lines to the app's pager, by its latest hello, or else
	// by the caps of its last hello in an earlier run (R8.2).
	caps := func() protocol.Caps {
		dev := device()
		if caps, hello := srv.Caps(dev); hello {
			return caps
		}
		return known.get(dev)
	}
	b, _, err := buildApp(c.stderr, appPath, profile, secretsPath(), o.llmScripts, clk, caps)
	if err != nil {
		return err
	}
	log := b.log
	// An app with a [session] is off until one starts (phase 2's R1): its
	// poll sources wait at the session, and the pipeline drops signals and
	// shows the off card while it's off. A reload keeps it.
	sess := appSession(b.a, b.pa.Location, clk)
	gate := newDemoGate(nil) // shut while the demo has the bar (R15.1)
	if sess != nil {
		if err := keepSession(sess, log); err != nil {
			return err
		}
		gate.app = sess
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	dir := configDir(home)
	hostKey, err := surface.HostKey(dir)
	if err != nil {
		return err
	}
	devs := &sshserver.DevicesFile{Path: filepath.Join(dir, devices.File), Log: log}
	// The bar's link runs on the app's clock, or the demo's while the demo
	// has the bar (R15.1).
	barClk := &barClock{app: clk}
	// Every paired pager gets the cards, but the ops fit lines to this one's
	// caps: say so when it isn't paired (18.1's review, K2).
	unfitted := "serve: surface.device isn't a paired pager, so the ops fit lines to no pager's caps; pair it with --name, or name your pager in the app"
	if !slices.ContainsFunc(devs.Devices(), func(d devices.Device) bool { return d.Name == b.a.Surface.Device }) {
		log.Warn(unfitted, "device", b.a.Surface.Device)
	}
	srv = surface.New(surface.Config{
		HostKey: hostKey,
		Devices: devs.Devices,
		Clock:   barClk,
		Log:     log,
		OnHello: func(dev string, caps protocol.Caps) {
			if err := known.set(dev, caps); err != nil {
				log.Warn("serve: the pager's caps not kept", "device", dev, "err", err)
			}
			if want := device(); dev != want {
				log.Warn(unfitted, "device", want, "hello_from", dev)
			}
		},
		// The profile's timezone, which a reload may change: the bar's
		// clocks read local time (the code review's C2).
		Location: func() *time.Location {
			if g := cur.Load(); g != nil {
				return g.pa.Location
			}
			return b.pa.Location
		},
	})

	health := &healths{m: map[string]poll.Health{}}
	snooze := &snoozed{}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make(chan event, 256)
	put := func(e event) {
		select {
		case events <- e:
		case <-ctx.Done():
		}
	}
	// anyGen feeds the pipeline an event that isn't a source's.
	anyGen := func(e pipeline.Event) { put(event{Event: e}) }
	newGen := func(n int, b *builtApp) (*generation, error) {
		return newGeneration(n, b, sess, gate, clk, health, log, func(e pipeline.Event) { put(event{gen: n, Event: e}) })
	}
	g, err := newGen(1, b)
	if err != nil {
		return err
	}
	cur.Store(g)

	p, err := pipeline.New(g.pa, clk)
	if err != nil {
		return err
	}
	if o.record != "" {
		rec, err := startRecording(o.record, appPath, profile, o.llmScripts, b.a, o.recordPrivate)
		if err != nil {
			return err
		}
		defer rec.Close()
		p.Record(rec)
	}
	if err := srv.Setup(g.setup); err != nil {
		return err
	}
	listen := b.a.Listen
	if listen == "" {
		listen = defaultListen
	}
	l, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}
	served := make(chan error, 1)
	go func() { served <- srv.Serve(ctx, l) }()

	applies := make(chan apply)
	rl := &reloader{
		build: func() (*builtApp, error) {
			p := profile
			if o.findProfile { // setup may have written the owner's since (phase 4's D64)
				p = profileToRun(appPath)
				fmt.Fprintln(c.stderr, profileLine(appPath, p))
			}
			b, _, err := rebuildApp(c.stderr, appPath, p, secretsPath(), clk, caps, cur.Load().b)
			return b, err
		},
		apply: applies,
		now:   clk.Now,
	}
	var demoOn atomic.Bool // the demo has the bar, for status; serve's loop sets it
	handlers := map[string]ctl.Handler{
		ctl.TypeStatus: func(context.Context, ctl.Request) ctl.Reply {
			g := cur.Load()
			st := status(g.b.a, g.b.reg, health, g.b.led, devs, srv, clk, snooze)
			st.Session = sessionStatus(sess)
			st.Reload = rl.status()
			st.Demo = demoOn.Load()
			return ctl.Reply{OK: true, Status: st}
		},
		// notify posts to the app's push sources, by name (R2.5, R11.5).
		ctl.TypeNotify: func(ctx context.Context, req ctl.Request) ctl.Reply {
			return push.Notify(cur.Load().pushes...)(ctx, req)
		},
		ctl.TypeReload: rl.handle,
	}
	// demo asks serve's loop to put the demo morning on the bar (R15). The
	// loop may be busy, in an op, for a while: a start whose llm-bar demo
	// has given up by then is refused, and one it gives up on as it starts
	// is ended, so the demo never has the bar with nothing waiting on it.
	demos := make(chan demoAsk)
	handlers[ctl.TypeDemo] = func(ctx context.Context, req ctl.Request) ctl.Reply {
		gone := ctl.HungUp(ctx)
		ask := func(what string, tour bool) error {
			var quit <-chan struct{} // a start's client gone: an end is still done
			if what == ctl.DemoStart {
				quit = gone
			}
			done := make(chan error, 1)
			select {
			case demos <- demoAsk{what, tour, gone, done}:
			case <-quit:
				return errAskerGone
			case <-ctx.Done():
				return ctx.Err()
			}
			select {
			case err := <-done:
				return err
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		err := ask(req.Demo, req.Tour)
		if err == nil && req.Demo == ctl.DemoStart && closed(gone) {
			err = ask(ctl.DemoEnd, false)
		}
		if err != nil {
			return ctl.Reply{Error: err.Error()}
		}
		return ctl.Reply{OK: true}
	}
	if sess != nil {
		sessionHandlers(handlers, sess, anyGen)
	}
	if b.ask != nil {
		handlers[ctl.TypeAsk] = func(ctx context.Context, req ctl.Request) ctl.Reply {
			op := cur.Load().b.ask
			if op == nil {
				return ctl.Reply{Error: "the app has no [ops.ask]"}
			}
			if demoOn.Load() {
				return ctl.Reply{Error: errDemoHasBar.Error()}
			}
			return asker{
				op: op, caps: caps, now: clk.Now, log: log,
				show: func(lines []string, fellBack bool) {
					facts := map[string]any{"lines": lines}
					if fellBack {
						facts[answerFellBack] = true
					}
					// Each answer is new: an ack on the last one doesn't hold it off (18.1, C1).
					anyGen(pipeline.Event{Anew: true, Signal: &kit.Signal{
						Source: askSource, Kind: answerKind, Key: "ask", At: clk.Now(),
						Sensitivity: kit.Public, Facts: facts,
					}})
				},
			}.handle(ctx, req)
		}
	}
	cs, err := ctl.Listen(ctlPath, handlers)
	if err != nil {
		return err
	}
	ctlDone := make(chan error, 1)
	go func() { ctlDone <- cs.Serve(ctx) }()
	// cancel first: the socket's Serve returns only once ctx ends, so any
	// return from here on would otherwise wait for ever (lane e2e's bug 1).
	defer func() { cancel(); <-ctlDone }()
	// "listening" only now, with the control socket open as well as the
	// pager's port: a script or test that runs `llm-bar on` the moment it
	// reads the line would otherwise find no socket and be told serve isn't
	// running (lane preboard's check, 2026-11-16, under load).
	fmt.Fprintf(c.stderr, "llm-bar serve: listening on %s\n", l.Addr())

	// stopGen stops the running generation's sources; ctx's end stops them
	// all.
	var stopGen context.CancelFunc
	runGen := func(g *generation) {
		var genCtx context.Context
		genCtx, stopGen = context.WithCancel(ctx)
		g.run(genCtx, log)
	}
	runGen(g)
	go func() {
		for {
			select {
			case v := <-srv.Verbs():
				anyGen(pipeline.Event{Verb: &v})
			case <-ctx.Done():
				return
			}
		}
	}()
	// toBar sends a pipeline's cards and clears to the bar; a card below
	// show goes to log instead (send).
	toBar := func(log *slog.Logger, outs []pipeline.Out) {
		for _, out := range outs {
			if out.Card != nil {
				send(srv, log, *out.Card)
			}
			if out.Clear != "" { // an expired card, cleared for good (R4.6)
				if err := srv.Clear(out.Clear); err != nil {
					log.Warn("serve: clear not sent", "err", err)
				}
			}
		}
	}
	// dm is the demo while it has the bar (R15), nil otherwise. The app's
	// cards are kept in appShown always, and go to the bar only while
	// there's no demo; the demo's go to the bar. While the demo has the bar
	// the app is paused (R15.1): its poll sources wait at gate, and its
	// signals wait in held, for its pipeline when the demo ends.
	var dm *demoRun
	var appShown shownCards
	var held []event
	var givenBack time.Time // when the demo last gave the bar back, in real time
	defer func() {
		if dm != nil {
			dm.close()
		}
	}()
	emit := func(outs []pipeline.Out) {
		appShown.take(outs)
		if dm == nil {
			toBar(log, outs)
		}
	}
	// The demo logs nothing of its own, its sources', ops' or cards', as it
	// writes nothing (N8): run at login, serve's log is a file under HOME
	// (6a.4's review).
	quiet := slog.New(slog.DiscardHandler)
	// feedDemo feeds e to the demo's pipeline, and its cards to the bar,
	// unless the tour has it: the tour holds the demo morning's cards, as the
	// demo holds the app's.
	feedDemo := func(e pipeline.Event) {
		outs, err := dm.p.Feed(ctx, e)
		if err != nil {
			quiet.Warn("serve: the demo's pipeline", "err", err)
		}
		dm.shown.take(outs)
		if dm.tour == nil {
			toBar(quiet, outs)
		}
	}
	clearAll := func(ids []string) {
		for _, id := range ids {
			if err := srv.Clear(id); err != nil {
				log.Warn("serve: clear not sent", "err", err)
			}
		}
	}
	// takeBar starts the demo (R15.1), with its tour if asked (R15.2): the
	// app's cards come off the bar, then it gets the demo's setup at the
	// demo's time, in the app's look.
	takeBar := func(tour bool) error {
		switch {
		case dm != nil:
			return errDemoRunning
		case len(devs.Devices()) == 0:
			return errNoBar // a paired bar that isn't linked gets the demo when it links
		}
		d, err := startDemo(ctx, appPath, clk.rate(), caps, quiet)
		if err == nil && tour {
			if err = d.startTour(); err != nil {
				d.close()
			}
		}
		if err != nil {
			return err
		}
		dm = d
		demoOn.Store(true)
		gate.hold(true)
		dm.setLook(cur.Load().setup.Display)
		var ids []string
		for _, c := range appShown {
			ids = append(ids, c.ID)
		}
		clearAll(ids)
		barClk.demo.Store(dm.clk)
		if err := srv.Setup(dm.g.setup); err != nil {
			log.Warn("serve: the demo's setup not sent", "err", err)
		}
		return nil
	}
	// giveBack ends the demo (R15.3): its cards come off the bar, which gets
	// the app's setup at the app's time, then the app's cards, as its
	// pipeline has them now: its session, snoozes and follows as they were.
	// Without their tones, as a hello gets them. resume follows it.
	giveBack := func() {
		clearAll(dm.onBar())
		dm.close()
		dm = nil
		demoOn.Store(false)
		barClk.demo.Store(nil)
		if err := srv.Setup(cur.Load().setup); err != nil {
			log.Warn("serve: setup not sent", "err", err)
		}
		for _, c := range appShown {
			c.Tone = ""
			send(srv, log, c)
		}
	}
	// resume runs the app again after giveBack: its poll sources fetch at
	// once, and its pipeline takes, in order, what was held while it was
	// paused, a reload's generation or not: each was taken while its
	// generation ran. An op may run for each, so it comes after the demo's
	// end is answered. The bar's taps are the demo's for demoTapGrace after
	// it (6a.4's review).
	resume := func() {
		gate.hold(false)
		for _, e := range held {
			outs, err := p.Feed(ctx, e.Event)
			if err != nil {
				log.Warn("serve: pipeline", "err", err)
			}
			emit(outs)
		}
		held = nil
		givenBack = time.Now()
	}
	tick := time.NewTicker(clk.realSpan(tickEvery))
	defer tick.Stop()
	for {
		var e event
		toDemo := false // e is the demo's to feed
		select {
		case <-ctx.Done():
			stopGen()
			return <-served
		case err := <-served: // the SSH server stopped by itself: exit, so launchd starts serve again (18.1, C5)
			return fmt.Errorf("the SSH server stopped: %v", err)
		case err := <-ctlDone:
			ctlDone <- err // for the deferred wait
			return fmt.Errorf("the control socket stopped: %v", err)
		case e = <-events:
			if e.gen != 0 && e.gen != cur.Load().n {
				continue // an old generation's, given as a reload stopped it
			}
			if dm != nil && e.Verb != nil { // the bar's taps are the demo's while it has the bar
				dm.tapped = dm.clk.Now()
				if dm.tour != nil {
					dm.handOver(srv, quiet) // a tap ends the tour, and does nothing else
					continue
				}
				toDemo = true
			}
			if dm == nil && e.Verb != nil && !givenBack.IsZero() && time.Since(givenBack) < demoTapGrace {
				log.Info("serve: a tap dropped: the demo's, as it gave the bar back", "verb", e.Verb.Verb, "card", e.Verb.Card, "action", e.Verb.Action)
				continue
			}
			if dm != nil && (e.Signal != nil || e.Health != nil) { // the app is paused: its sources' news waits for the demo's end, in order
				if e.Signal != nil && sess != nil && !sess.On() {
					continue // the app is off: its pipeline would drop it (phase 2's R1.1)
				}
				if len(held) == demoHeld {
					log.Warn("serve: the app's news dropped while the demo has the bar", "source", heldSource(held[0]))
					held = held[1:]
				}
				held = append(held, e)
				continue
			}
		case de := <-demoEvents(dm):
			e, toDemo = event{Event: de}, true
		case <-tourTimer(dm):
			dm.step(srv, quiet)
			continue
		case ask := <-demos:
			switch ask.what {
			case ctl.DemoStart:
				if closed(ask.gone) { // llm-bar demo gave up while the loop was busy
					ask.done <- errAskerGone
					continue
				}
				err := takeBar(ask.tour)
				ask.done <- err
				if err != nil {
					continue
				}
				// A tick gives the demo's session, and the cards its sources
				// bring.
				e, toDemo = event{Event: pipeline.Event{Tick: true}}, true
			case ctl.DemoEnd:
				if dm == nil {
					ask.done <- errNoDemo
					continue
				}
				giveBack()
				ask.done <- nil
				resume()
				e = event{Event: pipeline.Event{Tick: true}} // the app's cards as they are now
			default:
				ask.done <- fmt.Errorf("demo: want %q or %q, not %q", ctl.DemoStart, ctl.DemoEnd, ask.what)
				continue
			}
		case <-tick.C:
			e = event{Event: pipeline.Event{Tick: true}}
			if dm != nil && dm.idle() { // 10 minutes with no tap (R15.3)
				giveBack()
				resume()
			}
			if dm != nil {
				feedDemo(e.Event) // and the app's pipeline takes it too, below
			}
		case a := <-applies:
			// A reload (phase 2's R12.9, D32): the old generation's
			// sources stop and its cards are cleared; the session takes
			// the new config, running on, and the new controls keep an
			// unanswered End; the pagers get the new setup, then the time
			// and the current cards; the new sources fetch at once, and a
			// tick gives the session's cards.
			ng, err := newGen(cur.Load().n+1, a.b)
			var outs []pipeline.Out
			if err == nil {
				outs, err = p.Reload(ng.pa)
			}
			if err != nil {
				a.done <- err
				continue
			}
			ng.takeSession(cur.Load(), sess)
			stopGen()
			cur.Store(ng)
			emit(outs)
			switch {
			case dm == nil:
				if err := srv.Setup(ng.setup); err != nil {
					log.Warn("serve: setup not sent", "err", err)
				}
			default: // the demo has the bar: it takes the app's look, and the app's setup waits for the demo's end
				dm.setLook(ng.setup.Display)
				if dm.tour == nil { // the tour's next screen has it
					if err := srv.Setup(dm.g.setup); err != nil {
						log.Warn("serve: the demo's setup not sent", "err", err)
					}
				}
			}
			runGen(ng)
			a.done <- nil
			e = event{Event: pipeline.Event{Tick: true}}
		}
		if toDemo {
			feedDemo(e.Event)
			continue
		}
		outs, err := p.Feed(ctx, e.Event)
		if err != nil {
			log.Warn("serve: pipeline", "err", err)
		}
		if e.Verb != nil {
			snooze.set(p.SnoozedUntil())
		}
		emit(outs)
	}
}

// send gives a card to the pagers if its class is show or above. A card
// below, such as one that triage says doesn't affect the owner (R5.3), is
// logged instead: the pager shows only show and interrupt.
func send(srv *surface.Server, log *slog.Logger, cd kit.Card) {
	if cd.Class < kit.Show {
		log.Info("card logged", "id", cd.ID, "class", cd.Class.String(), "lines", cd.Lines)
		return
	}
	if err := srv.Send(cd); err != nil {
		log.Warn("serve: card not sent", "err", err)
	}
}

// newSource makes the runtime for one of the app's sources, or nil for a
// kind serve doesn't run yet. A poll source fetches only while gate, if
// there is one, is open, and its health after each fetch goes to report. A
// push source is a *push.Source, which notify posts to.
func newSource(s config.Source, a config.App, reg *kit.Registry, clk *serveClock, gate poll.Gate, report func(poll.Health)) (kit.Source, error) {
	def, _ := reg.Source(s.Pack)
	switch def.Kind {
	case kit.KindPush:
		return push.New(push.Config{Name: s.Name, Kind: s.Pack, Sensitivity: s.Sensitivity, Clock: clk}), nil
	case kit.KindPoll:
		pl, err := def.Poll(s.Params, a.Secrets[packOf(s.Pack)])
		if err != nil {
			return nil, fmt.Errorf("sources.%s: %w", s.Name, err)
		}
		if _, err := s.Params.Duration("every"); s.Params.Has("every") && err != nil {
			return nil, fmt.Errorf("sources.%s: %w", s.Name, err)
		}
		every := pollEvery(s)
		return poll.New(poll.Config{Name: s.Name, Poll: pl, Every: every, Clock: clk, Report: report, Gate: gate}), nil
	}
	return nil, nil
}

// serveOpts are serve's flags beyond the app, the profile and the clock.
type serveOpts struct {
	llmScripts []string
	// record is --record's directory, "" when not recording (R11.1), and
	// recordPrivate is --record-private (R11.6).
	record        string
	recordPrivate bool
	// findProfile is set when --profile isn't given: each reload looks
	// again for the owner's profile where setup writes it (phase 4's D64).
	findProfile bool
}

// An appClock is the time an app runs on, for buildApp: serve's
// serveClock, or replay's replayClock. Its After is what the poll and
// schedule sources wait on.
type appClock interface {
	Now() time.Time
	After(time.Duration) <-chan time.Time
}

// A serveClock is serve's time: the wall clock, or with --clock one that
// starts at a given time and runs at the real rate from there.
//
// With a speed, it runs that many times the real rate from its start, and
// its timers fire as soon, so an hour of traffic plays in a minute at 60
// (N4).
//
// Its readings are wall time with no monotonic reading, because the
// monotonic clock stops while the Mac sleeps (F7). Its timers do count only
// time awake, so the sources that wait on them wake often and read Now.
type serveClock struct {
	start, real time.Time // its start, and the wall time then; zero is the wall clock
	speed       float64   // 0 is 1
}

// newServeClock is the wall clock when at is zero and speed is 1, and
// otherwise a clock that starts at at (or now) and runs at speed.
func newServeClock(at time.Time, speed float64) *serveClock {
	if at.IsZero() && speed == 1 {
		return &serveClock{}
	}
	now := wallNow()
	if at.IsZero() {
		at = now
	}
	c := &serveClock{start: at.Round(0), real: now}
	if speed != 1 {
		c.speed = speed
	}
	return c
}

// wallNow is the wall time now, with no monotonic reading.
func wallNow() time.Time { return time.Now().Round(0) }

func (c *serveClock) Now() time.Time {
	if c.start.IsZero() {
		return wallNow()
	}
	return c.start.Add(c.scaled(wallNow().Sub(c.real)))
}

// scaled is a span of real time on the clock.
func (c *serveClock) scaled(d time.Duration) time.Duration {
	if c.speed == 0 {
		return d
	}
	return time.Duration(float64(d) * c.speed)
}

// rate is how many times the real rate the clock runs.
func (c *serveClock) rate() float64 {
	if c.speed == 0 {
		return 1
	}
	return c.speed
}

// realSpan is a span of the clock's time in real time.
func (c *serveClock) realSpan(d time.Duration) time.Duration {
	if c.speed == 0 {
		return d
	}
	return time.Duration(float64(d) / c.speed)
}

func (c *serveClock) After(d time.Duration) <-chan time.Time { return time.After(c.realSpan(d)) }
