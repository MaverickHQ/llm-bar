package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/internal/demo"
	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/internal/link/sshserver"
	"github.com/MaverickHQ/llm-bar/internal/surface"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/llm"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
	"github.com/MaverickHQ/llm-bar/llm/ledger"
	"github.com/MaverickHQ/llm-bar/source/poll"
)

// The demo morning on the bar (phase 3's R15, design D54): `llm-bar demo`
// asks the running serve, over the control socket, to swap in a demo
// pipeline, the app's example on the demo morning. The app's own pipeline
// pauses, with its memory (its session, snoozes and follows): its poll
// sources wait at a demoGate, its sources' news waits in serve's held queue
// (demoHeld), its control-socket ask is refused, and its cards are kept off
// the bar, until the demo ends and serve's loop gives the bar back.

// demoProvider is the demo's ops' provider: none is built, since they ask
// the demo's fake LLM (internal/demo's Script).
const demoProvider = "demo"

// demoIdle is how long the demo has the bar with no tap before it gives the
// bar back, on the demo's clock (R15.3).
const demoIdle = 10 * time.Minute

// A demoRun is the demo morning running in serve: the app's example on the
// demo's clock, its sources fetching from internal/demo's Server on
// loopback, its ops asking the demo's script, and its own session, ledger
// and health, none of them kept.
type demoRun struct {
	clk  *serveClock
	fx   *demo.Server
	g    *generation
	p    *pipeline.Pipeline
	sess *session.Session // nil for an app without a [session]
	// events are the demo's sources' signals and health, for serve's loop.
	events chan pipeline.Event
	stop   context.CancelFunc
	// shown are the demo morning's cards, on the bar unless the tour has
	// it.
	shown shownCards
	// tour is the tour while it runs, nil otherwise (R15.2).
	tour *tour
	// tapped is the demo's start or its latest tap, on its clock: demoIdle
	// after it, the demo ends (R15.3).
	tapped time.Time
}

// idle is whether the demo has had no tap for demoIdle.
func (d *demoRun) idle() bool { return d.clk.Now().Sub(d.tapped) >= demoIdle }

// onBar are the ids of the demo's cards on the bar: the tour's while it
// runs, else the demo morning's.
func (d *demoRun) onBar() []string {
	if d.tour != nil {
		return slices.Clone(d.tour.ids)
	}
	ids := make([]string, len(d.shown))
	for i, c := range d.shown {
		ids[i] = c.ID
	}
	return ids
}

// startDemo builds the demo morning from the app at appPath: its example,
// the app with its own [profile] and no profile file or secrets, so nothing
// of the owner's is read. Its clock starts at the morning and runs at
// speed; its poll sources fetch from a demo.Server; its ops' provider is the
// demo's script. A session of the app's default length starts, so the
// demo opens on the board. Its sources run until ctx ends or close.
func startDemo(ctx context.Context, appPath string, speed float64, caps func() protocol.Caps, log *slog.Logger) (*demoRun, error) {
	reg := registry()
	a, problems := config.Load(appPath, "", "", config.WithRegistry(reg))
	if len(problems) > 0 {
		return nil, fmt.Errorf("the app's example: %v", problems[0])
	}
	start := demo.Morning(a.Profile.Location)
	clk := newServeClock(start, speed)
	fx, err := demo.Start(start, clk.Now)
	if err != nil {
		return nil, err
	}
	d := &demoRun{clk: clk, fx: fx, tapped: clk.Now()}
	ctx, d.stop = context.WithCancel(ctx)
	fail := func(err error) (*demoRun, error) {
		d.close()
		return nil, fmt.Errorf("the demo: %w", err)
	}
	// Every poll source fetches from the demo's server, whatever its pack.
	for i, s := range a.Sources {
		if def, ok := reg.Source(s.Pack); ok && def.Kind == kit.KindPoll {
			params := maps.Clone(s.Params)
			params["base_url"] = fx.URL
			a.Sources[i].Params = params
		}
	}
	for i := range a.Ops {
		a.Ops[i].Provider = demoProvider
	}
	fake, err := fakellm.Parse(bytes.NewReader(demo.Script()))
	if err != nil {
		return fail(err)
	}
	b, err := assembleApp(a, reg, log, clk, caps, func(a config.App, pa pipeline.App) (llm.Client, *ledger.Ledger, error) {
		led, err := newLedger(a, pa, clk) // the demo's own, which status never reads
		return turns{fake}, led, err
	})
	if err != nil {
		return fail(err)
	}
	var gate poll.Gate
	if d.sess = appSession(a, b.pa.Location, clk); d.sess != nil { // never kept in session.json
		if err := d.sess.Start(0); err != nil {
			return fail(err)
		}
		gate = d.sess
	}
	d.events = make(chan pipeline.Event, 256)
	put := func(e pipeline.Event) {
		select {
		case d.events <- e:
		case <-ctx.Done():
		}
	}
	if d.g, err = newGeneration(1, b, d.sess, gate, clk, &healths{m: map[string]poll.Health{}}, log, put); err != nil {
		return fail(err)
	}
	// No offline fetch: with the link down for a minute the bar would fetch
	// TfL's feed itself, and in the tour, whose setups have no credits, show
	// it without TfL's credit (6a.4's review).
	d.g.setup.Offline = nil
	if d.p, err = pipeline.New(d.g.pa, clk); err != nil {
		return fail(err)
	}
	d.g.run(ctx, log)
	return d, nil
}

// A demoAsk is the control socket's demo request for serve's loop: what to
// do (ctl.DemoStart), whether to tour, the channel that's closed when the
// llm-bar demo that asked has hung up (ctl.HungUp), and where to say
// whether it's done.
type demoAsk struct {
	what string
	tour bool
	gone <-chan struct{}
	done chan error
}

// errAskerGone is a demo's start refused because the llm-bar demo that
// asked for it gave up before serve's loop was free to start it: nothing
// would be waiting on the demo to give the bar back.
var errAskerGone = errors.New("llm-bar demo gave up before serve could start the demo")

// closed is whether c is closed; a nil c never is.
func closed(c <-chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

// A tour is the tour while it has the bar (R15.2): the demo morning's own
// cards are held off it meanwhile, as the app's are.
type tour struct {
	steps []demo.Step
	next  int              // the next step's index
	look  tourLook         // what the bar shows now
	ids   []string         // the tour's cards on the bar
	timer <-chan time.Time // the next step's
}

// A tourLook is the screen the bar shows, by the setup's name for it, and
// the theme it's drawn in.
type tourLook struct{ screen, theme string }

// lookOf is the look setup s gives the bar: its first screen, in its theme.
func lookOf(s protocol.Setup) tourLook {
	var l tourLook
	if len(s.Screens) > 0 {
		l.screen = s.Screens[0]
	}
	if s.Display != nil {
		l.theme = s.Display.Theme
	}
	return l
}

// startTour starts the tour, its first step once the demo's credits have
// shown. It tours only the screens the app has, and themes only if its
// setup names one.
func (d *demoRun) startTour() error {
	steps, err := demo.Tour()
	if err != nil {
		return err
	}
	base := d.g.setup
	t := &tour{look: lookOf(base), timer: d.clk.After(demo.First)}
	for _, st := range steps {
		if !slices.Contains(base.Screens, st.Screen) {
			continue
		}
		if base.Display == nil {
			st.Theme = ""
		}
		t.steps = append(t.steps, st)
	}
	if len(t.steps) == 0 {
		return errors.New("the tour: none of its screens is one of the app's")
	}
	d.tour = t
	return nil
}

// tourTimer is the tour's next step's timer, or nil, which never fires, if
// there's no tour.
func tourTimer(d *demoRun) <-chan time.Time {
	if d == nil || d.tour == nil {
		return nil
	}
	return d.tour.timer
}

// step shows the tour's next step on the bar: the step before's cards it
// doesn't have are cleared; if its screen or theme isn't the bar's now, the
// bar gets the tour's setup for it (tourSetup); then its cards. The step
// after comes demo.Every later.
func (d *demoRun) step(srv *surface.Server, log *slog.Logger) {
	t := d.tour
	st := t.steps[t.next]
	t.next = (t.next + 1) % len(t.steps)
	t.timer = d.clk.After(demo.Every)
	ids := make([]string, len(st.Cards))
	for i, c := range st.Cards {
		ids[i] = c.ID
	}
	for _, id := range t.ids {
		if !slices.Contains(ids, id) {
			if err := srv.Clear(id); err != nil {
				log.Warn("serve: the tour's clear not sent", "err", err)
			}
		}
	}
	t.ids = ids
	look := tourLook{screen: st.Screen, theme: st.Theme}
	if look.theme == "" {
		look.theme = lookOf(d.g.setup).theme
	}
	if look != t.look {
		if err := srv.Setup(tourSetup(d.g.setup, look)); err != nil {
			log.Warn("serve: the tour's setup not sent", "err", err)
		}
		t.look = look
	}
	for _, w := range st.Cards {
		send(srv, log, kitCard(w))
	}
}

// handOver ends the tour, as a tap on the bar does (R15.2): the tour's cards
// come off the bar, which gets the demo's own setup, with its credits, and
// the demo morning's cards, without their tones, as a hello gets them.
func (d *demoRun) handOver(srv *surface.Server, log *slog.Logger) {
	for _, id := range d.tour.ids {
		if err := srv.Clear(id); err != nil {
			log.Warn("serve: the tour's clear not sent", "err", err)
		}
	}
	d.tour = nil
	if err := srv.Setup(d.g.setup); err != nil {
		log.Warn("serve: the demo's setup not sent", "err", err)
	}
	for _, c := range d.shown {
		c.Tone = ""
		send(srv, log, c)
	}
}

// setLook gives the demo the app's look, disp, its setup's display: the bar
// is drawn as the owner has it, and a reload that changes the theme
// redraws the demo in it, as it does the app (R15.1; phase 2's R6.4). The
// app has no tap for a theme.
func (d *demoRun) setLook(disp *protocol.Display) {
	if disp == nil {
		return
	}
	look := *disp
	d.g.setup.Display = &look
}

// tourSetup is the demo's setup base as the tour sends it for look: its
// screens with look's first, which the bar shows, as it does a setup's
// first; in look's theme; and with no credits, so it shows no credits
// screen. The bar shows the credits at the demo's start, and again when a
// tap hands it over, with the demo's own setup.
func tourSetup(base protocol.Setup, look tourLook) protocol.Setup {
	s := base
	s.Screens = append([]string{look.screen}, slices.DeleteFunc(slices.Clone(base.Screens), func(n string) bool { return n == look.screen })...)
	if base.Display != nil {
		disp := *base.Display
		disp.Theme = look.theme
		s.Display = &disp
	}
	s.Credits = []string{}
	return s
}

// kitCard is w, a card as the protocol carries it, as the surface sends
// one: Wire's inverse. A tour's card is the protocol's already, from the
// scenes.
func kitCard(w protocol.Card) kit.Card {
	class, _ := kit.ParseClass(w.Class) // the codec has checked it
	actions := make([]kit.Action, len(w.Actions))
	for i, a := range w.Actions {
		actions[i] = kit.Action{ID: a.ID, Verb: a.Verb, Label: a.Label}
	}
	return kit.Card{
		ID: w.ID, Type: w.Type, Class: class, Lines: w.Lines,
		Tone: w.Tone, Stale: w.Stale, Template: w.Template,
		Expires: time.Unix(w.Expires, 0), Actions: actions,
		Title: w.Title, Note: w.Note, Screen: w.Screen, Slot: w.Slot, Order: w.Order, Rows: w.Rows,
	}
}

// errDemoRunning is a demo asked for while one has the bar, and errNoDemo
// an end asked for while none has.
var (
	errDemoRunning = errors.New("the demo is on the bar already; llm-bar demo --end gives the bar back")
	errNoDemo      = errors.New("the demo isn't on the bar")
)

// errNoBar is a demo asked for with no bar paired (R15.4).
var errNoBar = errors.New("no bar is paired: run llm-bar setup to pair one, then llm-bar demo again")

// demoEvents is d's events, or nil, which never gives one, if there's no
// demo.
func demoEvents(d *demoRun) <-chan pipeline.Event {
	if d == nil {
		return nil
	}
	return d.events
}

// close stops the demo's sources and its server.
func (d *demoRun) close() {
	d.stop()
	d.fx.Close()
}

// A shownCards is the cards a pipeline has on the bar, as the surface has
// them, in the order each was first sent: those of class show and above
// (send), less those cleared since.
type shownCards []kit.Card

// take applies outs, a pipeline's output, to s.
func (s *shownCards) take(outs []pipeline.Out) {
	for _, o := range outs {
		if c := o.Card; c != nil && c.Class >= kit.Show {
			if i := slices.IndexFunc(*s, func(k kit.Card) bool { return k.ID == c.ID }); i >= 0 {
				(*s)[i] = *c
			} else {
				*s = append(*s, *c)
			}
		}
		if o.Clear != "" {
			*s = slices.DeleteFunc(*s, func(k kit.Card) bool { return k.ID == o.Clear })
		}
	}
}

// A demoGate is the gate the app's poll sources wait at (R15.1, D54): the
// app's session, if it has one, and shut while the demo has the bar, so the
// owner's app is paused, and fetches nothing, until the demo ends. A source
// that's open sleeps on the session's changes alone, and finds the gate shut
// when it next asks before a fetch.
type demoGate struct {
	app poll.Gate // the app's session, nil for an app without one
	mu  sync.Mutex
	// held is whether the demo has the bar, and changed is closed when it
	// gives it back.
	held    bool
	changed chan struct{}
}

func newDemoGate(app poll.Gate) *demoGate { return &demoGate{app: app, changed: make(chan struct{})} }

func (g *demoGate) State() (bool, <-chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	switch {
	case g.held:
		return false, g.changed
	case g.app == nil:
		return true, g.changed
	}
	return g.app.State()
}

// hold shuts the gate while the demo has the bar, and opens it again.
func (g *demoGate) hold(held bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.held == held {
		return
	}
	g.held = held
	close(g.changed)
	g.changed = make(chan struct{})
}

// demoTapGrace is how long, in real time, after the demo gives the bar back
// that a tap is still taken to be the demo's, and dropped (R15.3): the demo
// morning's cards have the app's ids (session:strip, session:confirm), and a
// tap made on the demo's screen as it ended must not act on the owner's app.
const demoTapGrace = 2 * time.Second

// demoHeld is the most of the app's sources' news, their signals and
// health, serve keeps while the demo has the bar (R15.1): a push, the
// brief's schedule, or a fetch that was under way when the demo began.
// They're fed to the app's pipeline, in order, when the demo ends; past
// demoHeld, the oldest is dropped.
const demoHeld = 256

// heldSource is the source of e, a held signal or health, for the log.
func heldSource(e event) string {
	if e.Signal != nil {
		return e.Signal.Source
	}
	if e.Health != nil {
		return e.Health.Source
	}
	return ""
}

// errDemoHasBar is the control socket's ask while the demo has the bar: the
// app is paused, so its ops call no LLM (R15.1).
var errDemoHasBar = errors.New("the demo has the bar, so the app is paused; llm-bar demo --end gives it back")

// A barClock is the clock the bar's link runs on: the app's, or while the
// demo has the bar, the demo's, so the bar's time is the demo morning's
// (R15.1), and its cards expire on the morning's clock.
type barClock struct {
	app  *serveClock
	demo atomic.Pointer[serveClock]
}

func (c *barClock) Now() time.Time {
	if d := c.demo.Load(); d != nil {
		return d.Now()
	}
	return c.app.Now()
}

// After waits d on the app's clock, which runs at the demo's speed. A wait
// longer than any the link asks for (surface.TimeEvery) is one worked out
// across a change of clocks, such as sshserver's next check of the paired
// keys, made on the app's clock before the demo's, weeks earlier, took
// over: it's cut to sshserver.CheckInterval, so a revoked bar's session is
// still closed within it (R15's review).
func (c *barClock) After(d time.Duration) <-chan time.Time {
	if d > surface.TimeEvery {
		d = sshserver.CheckInterval
	}
	return c.app.After(d)
}
