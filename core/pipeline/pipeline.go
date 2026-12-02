// Package pipeline wires the core (design §Architecture): signals and verbs
// in, through processors, templates and the router, and cards out.
//
// A Pipeline is deterministic: its only inputs are the events it's fed and
// its clock, so a recorded session replays to the same cards (R4.7).
package pipeline

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"time"

	"github.com/MaverickHQ/llm-bar/core/card"
	"github.com/MaverickHQ/llm-bar/core/router"
	"github.com/MaverickHQ/llm-bar/core/signal"
	"github.com/MaverickHQ/llm-bar/kit"
)

// A Clock is the pipeline's time. Tests fake it.
type Clock interface{ Now() time.Time }

// An App is what the pipeline runs, built from the app's config (lane e2e
// builds it from core/config's App).
type App struct {
	// Registry names the templates.
	Registry   *kit.Registry
	Processors []Processor
	// Expire is policy.expire: how long a signal whose pack left its
	// Expires zero stays live, by source, and "default" for the others.
	Expire map[string]time.Duration
	// Policy is the app's CEL policy: by class, the expressions that give a
	// candidate that class. The lower classes are tried first, and a
	// candidate none matches is show (R4.1).
	Policy map[kit.Class][]string
	// Windows are the profile's named windows, which in_window reads, and
	// Location its timezone (nil is UTC).
	Windows  map[string]router.Window
	Location *time.Location
	// Ceilings are policy.ceilings over the packs' defaults: by source, the
	// highest class its cards may reach (R4.2). A source with none has no
	// ceiling.
	Ceilings map[string]kit.Class
	// Ops are the ops a candidate may name in its Op, by name ("triage").
	Ops map[string]Op
	// OpTimeouts are how long each op, by name, may take before its card
	// goes out worded by its template (F9). An op with none has
	// DefaultOpTimeout.
	OpTimeouts map[string]time.Duration
	// LLM is, by the app's name for each of its sources, what of its text
	// may go to the LLM API (R2.8, R5.1). A candidate from a source that may
	// not give its text to the op it names runs no op: its template words
	// its card, marked as one (R8.6), as when an op fails (the security
	// review's S2). A source not in it, such as an op's own schedule, may.
	LLM map[string]SourceLLM
	// QuietHours is the profile's quiet_hours, read in Location: no tone,
	// and interrupts go out as show (R4.3). The zero Window is never open.
	QuietHours router.Window
	// MaxTonesPerHour is tones.max_per_hour: once a rolling hour holds that
	// many tones, further interrupts go out without one (R4.4). 0 is no cap.
	MaxTonesPerHour int
	// Session is the app's session (phase 2's R1, design D15), or nil for an
	// app without a [session], which is always on. While it's off, every
	// signal is dropped, so no processor, op or tone runs on one, and the
	// card OffCard makes is current (R1.1).
	Session kit.Session
	// OffCard makes the off card at a time. Set it with Session.
	OffCard func(now time.Time) kit.Card
	// Warning, if set, gives the ends-soon warning due at a time, if one is
	// (R1.5). It's sent once, made again if the session's end moves, and
	// cleared once it isn't due.
	Warning func(now time.Time) (kit.Card, bool)
	// SessionVerb, if set, answers a verb on the session's own cards (phase
	// 2's R3, packs/session) before the processors see it, and says whether
	// it was one. A verb it answers goes no further, and the session's change
	// shows at once: the off card goes when a session starts. Its error, a
	// verb it refused, is Feed's.
	SessionVerb func(v kit.Verb) (bool, error)
	// SessionCards, if set, gives the session's own cards at a time while
	// it runs, such as the session strip (phase 2's R3.2, R9.4).
	SessionCards func(now time.Time) []kit.Card
}

// A SourceLLM is what of a source's text may go to the LLM API.
type SourceLLM struct {
	// Deny is llm = "deny": its text goes to no op.
	Deny bool
	// Triage is triage = true: its text may go to the triage op.
	Triage bool
}

// ErrNoCard is an op's error for "no card yet": the candidate sends
// nothing, not even its template's card, and a later one asks again, such
// as a brief waiting for data (R6.6).
var ErrNoCard = errors.New("pipeline: no card yet")

// DefaultOpTimeout is how long an op with no timeout of its own in
// App.OpTimeouts may take. An op is given a ctx that ends then, and must
// return when it ends; its card then goes out worded by its template (F9).
const DefaultOpTimeout = 10 * time.Second

// An Op is one LLM operation the pipeline runs on a candidate that names it
// (R5–R7), with the client it was made with. Lane llm's ops, which apply the
// guards (R8), are its implementations. expires is when the candidate's card
// will expire, so a result the op keeps lasts as long (F31).
type Op interface {
	Run(ctx context.Context, c kit.Candidate, st kit.State, expires time.Time) (OpResult, error)
}

// An OpResult is what an op gave for a candidate: its output, which the
// policy sees as c.op (for triage: affects_me, severity, line), and the
// card's lines. An op that fails gives no lines, so its template words the
// card; but it may still give an output, the judgement it kept when only
// its wording was refused (triage's, ADR 0017's decision 4).
type OpResult struct {
	Out   map[string]any
	Lines []string
	// Model is the model that wrote the output, as the op asked for it,
	// which the card's note names (phase 2's R9.5).
	Model string
}

// A Processor is one [[processors]] entry: a processor and the source it
// takes signals from, by the app's name for the source.
type Processor struct {
	From string
	kit.Processor
}

// An Event is one thing fed to the pipeline, with only one of its fields
// set: a source's signal; a verb from the pager; a tick of the clock, on
// which what has expired is cleared; or a change in a source's health.
//
// The runtime ticks often enough that an expired card is cleared within 5 s
// (R4.6): every second, say.
type Event struct {
	Signal *kit.Signal `json:"signal,omitempty"`
	// Anew says Signal is a new thing under its key, as the answer to a new
	// question is (R7.1): the owner's ack on the key's earlier card doesn't
	// hold it off, as it does the same thing coming again (R4.8).
	Anew   bool      `json:"anew,omitempty"`
	Verb   *kit.Verb `json:"verb,omitempty"`
	Tick   bool      `json:"tick,omitempty"`
	Health *Health   `json:"health,omitempty"`
}

// Health is a source's health, as its runtime reports it: OK, or failing.
// While a source fails, its signals are kept until they expire and its cards
// are marked stale (R2.6).
type Health struct {
	Source string `json:"source"`
	OK     bool   `json:"ok"`
}

// An Out is one item of the card stream: a card to send, or the ID of a card
// to clear.
type Out struct {
	Card  *kit.Card
	Clear string
}

// A Pipeline turns events into the card stream. It isn't safe for concurrent
// use.
type Pipeline struct {
	app    App
	clock  Clock
	store  *signal.Store
	router *router.Router
	// rec is the recording's encoder, or nil when not recording.
	rec *json.Encoder
	// offCard is the off card last sent, while it's current, and warnCard
	// the ends-soon warning; each's Expires is zero when none is. wasOn is
	// whether a session ran at the last event.
	offCard, warnCard kit.Card
	wasOn             bool
	// sessCards are the session's own cards last sent, by ID, while they're
	// current (App.SessionCards).
	sessCards map[string]kit.Card
	// built is when they were last made: the minute, and the session's end
	// then (sessionCardsAt). ok is false when they must be made again.
	built struct {
		ok           bool
		minute, ends time.Time
	}
	// ends are, by the key of a signal that ends a poll (kit.Signal.PollEnd),
	// the IDs of the cards sent at its last end and not cleared since (ADR
	// 0021's decision 4).
	ends map[string][]string
}

// New is a pipeline that runs app on clock. Its ops hold their own clients.
func New(app App, clock Clock) (*Pipeline, error) {
	r, err := newRouter(app, clock)
	if err != nil {
		return nil, err
	}
	return &Pipeline{
		app:    app,
		clock:  clock,
		store:  signal.New(clock.Now),
		router: r,
	}, nil
}

func newRouter(app App, clock Clock) (*router.Router, error) {
	return router.New(router.Config{
		Policy:          app.Policy,
		Windows:         app.Windows,
		Location:        app.Location,
		Ceilings:        app.Ceilings,
		QuietHours:      app.QuietHours,
		MaxTonesPerHour: app.MaxTonesPerHour,
	}, clock.Now)
}

// Reload makes app the pipeline's app, as serve does when the owner's
// profile changes (phase 2's R12.9, D32). It gives a clear for every card
// the old app's router sent, and forgets the signals, so the cards that
// follow are the new app's alone. The session's own cards, the off card and
// the warning, stay. An app whose policy won't compile is refused, and the
// old one runs on.
//
// The new router starts a fresh rolling hour for the tone cap (R4.4):
// core/router keeps the hour's tones to itself. It keeps the owner's
// dismissals and snooze (phase 1's R4.8, R4.9).
func (p *Pipeline) Reload(app App) ([]Out, error) {
	r, err := newRouter(app, p.clock)
	if err != nil {
		return nil, err
	}
	out := p.reset()
	r.KeepPresses(p.router) // the owner's dismissals and snooze (R4.8, R4.9)
	p.app, p.router = app, r
	p.built.ok = false // the new app's session cards
	if app.Warning == nil {
		// The new app has no warning, so one showing has no one to answer it.
		out = append(out, clearCard(&p.warnCard)...)
	}
	if p.off() {
		// The new app's plan or lengths may differ from the old off card's.
		p.offCard = cutCard(app.OffCard(p.clock.Now()))
		cd := p.offCard
		out = append(out, Out{Card: &cd})
	}
	return out, nil
}

// reset gives a clear for every card the router has sent, and forgets the
// signals, so that what follows starts clean: a session's end (R1.4) and a
// reload (R12.9). The pipeline's own cards, the off card and the warning,
// aren't the router's, so they stay.
func (p *Pipeline) reset() []Out {
	var out []Out
	for _, id := range p.router.Expire(forever) {
		out = append(out, Out{Clear: id})
	}
	p.store = signal.New(p.clock.Now)
	p.ends = nil
	return out
}

// Feed takes events in order, and gives the cards and clears they cause.
func (p *Pipeline) Feed(ctx context.Context, events ...Event) ([]Out, error) {
	var out []Out
	for _, e := range events {
		o, err := p.event(ctx, e)
		p.forget(o)
		out = append(out, o...)
		if err != nil {
			return out, err
		}
	}
	return out, nil
}

// event takes one event, and gives the cards and clears it causes.
func (p *Pipeline) event(ctx context.Context, e Event) ([]Out, error) {
	if err := p.record(e); err != nil {
		return nil, err
	}
	out := p.session()
	if e.Signal != nil && p.off() {
		return out, nil
	}
	if e.Signal != nil {
		if e.Anew {
			p.router.Undismiss(e.Signal.Key)
		}
		o, err := p.signal(ctx, *e.Signal)
		if err != nil {
			return out, err
		}
		out = append(out, o...)
	}
	if e.Verb != nil {
		o, err := p.verb(ctx, *e.Verb)
		out = append(out, o...)
		if err != nil {
			return out, err
		}
	}
	if e.Tick {
		out = append(out, p.tick()...)
	}
	if e.Health != nil {
		out = append(out, p.health(*e.Health)...)
	}
	return out, nil
}

// off is whether the app has a session and none is running.
func (p *Pipeline) off() bool { return p.app.Session != nil && !p.app.Session.On() }

// offRenew is how long before the off card expires it's made again, so that
// the pager shows it for as long as the app is off.
const offRenew = time.Hour

// forever is after every card's expiry.
var forever = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// session follows the app's session. When a session ends, its cards are
// cleared and its signals forgotten (R1.4). While the app is off, it gives
// the off card whenever the pager hasn't a current one (R1.1), and once a
// session runs, it clears it.
func (p *Pipeline) session() []Out {
	now := p.clock.Now()
	var out []Out
	if !p.off() {
		p.wasOn = p.app.Session != nil
		out = append(out, clearCard(&p.offCard)...)
		if p.app.Warning != nil {
			w, due := p.app.Warning(now)
			w = cutCard(w)
			switch {
			case !due:
				out = append(out, clearCard(&p.warnCard)...)
			case !w.Expires.Equal(p.warnCard.Expires):
				p.warnCard = w
				out = append(out, Out{Card: &w})
			}
		}
		if p.app.SessionCards != nil {
			out = append(out, p.sessionCardsAt(now)...)
		}
		return out
	}
	if p.wasOn {
		p.wasOn = false
		out = append(out, clearCard(&p.warnCard)...)
		p.built.ok = false
		out = append(out, p.sessionCards(nil)...)
		out = append(out, p.reset()...)
	}
	if !p.offCard.Expires.IsZero() && now.Before(p.offCard.Expires.Add(-offRenew)) {
		return out
	}
	p.offCard = cutCard(p.app.OffCard(now))
	cd := p.offCard
	return append(out, Out{Card: &cd})
}

// sessionCardsAt follows the session's cards at now. They change once a
// minute, or when the session does: its end moves, or the controls answer a
// verb (verb). So they're made only then, not at every event (ADR 0021's
// decision 18, the code review's C16).
func (p *Pipeline) sessionCardsAt(now time.Time) []Out {
	minute := now.Truncate(time.Minute)
	var ends time.Time
	if p.app.Session != nil {
		ends = p.app.Session.Ends()
	}
	if p.built.ok && minute.Equal(p.built.minute) && ends.Equal(p.built.ends) {
		return nil
	}
	p.built.ok, p.built.minute, p.built.ends = true, minute, ends
	return p.sessionCards(cutCards(p.app.SessionCards(now)))
}

// sessionCards makes cards the session's current cards: it clears each one
// sent before that isn't among them, then sends each that's new or has
// changed since it was sent. So the strip goes out again only when it
// changes, once a minute (phase 2's R9.4).
func (p *Pipeline) sessionCards(cards []kit.Card) []Out {
	var out []Out
	for _, id := range slices.Sorted(maps.Keys(p.sessCards)) {
		if !slices.ContainsFunc(cards, func(cd kit.Card) bool { return cd.ID == id }) {
			delete(p.sessCards, id)
			out = append(out, Out{Clear: id})
		}
	}
	for _, cd := range cards {
		if last, sent := p.sessCards[cd.ID]; sent && sameCard(last, cd) {
			continue
		}
		if p.sessCards == nil {
			p.sessCards = map[string]kit.Card{}
		}
		p.sessCards[cd.ID] = cd
		out = append(out, Out{Card: &cd})
	}
	return out
}

// sameCard is whether a and b are the same card, field for field.
func sameCard(a, b kit.Card) bool {
	if !a.Expires.Equal(b.Expires) {
		return false
	}
	a.Expires, b.Expires = time.Time{}, time.Time{}
	return reflect.DeepEqual(a, b)
}

// clearCard clears *cd, one of the pipeline's own cards, if it's current.
func clearCard(cd *kit.Card) []Out {
	if cd.Expires.IsZero() {
		return nil
	}
	cd.Expires = time.Time{}
	return []Out{{Clear: cd.ID}}
}

// health records h. When it changes the source's health, it gives the
// source's live cards again, marked stale or no longer stale (R2.6).
func (p *Pipeline) health(h Health) []Out {
	if !p.store.SetFailing(h.Source, !h.OK) {
		return nil
	}
	var out []Out
	for _, cd := range p.router.MarkStale(h.Source, !h.OK) {
		out = append(out, Out{Card: &cd})
	}
	return out
}

// SnoozedUntil is when the owner's latest snooze ends, or the zero time if
// none is in force (R4.9), for status.
func (p *Pipeline) SnoozedUntil() time.Time { return p.router.SnoozedUntil() }

// tick drops the expired signals and clears the expired cards.
func (p *Pipeline) tick() []Out {
	now := p.clock.Now()
	p.store.Expire(now)
	var out []Out
	for _, id := range p.router.Expire(now) {
		out = append(out, Out{Clear: id})
	}
	return out
}

// retire follows the poll that s ends (kit.Signal.PollEnd, ADR 0021's
// decision 4), given the IDs of the cards sent at this poll's end. Each card
// sent at the last end under s's key, and not cleared since, that no card
// sent now has the ID of is cleared now, not at its expiry. One processor's
// card may take the place of another's, as a follow card takes a board row's,
// so a card stays while any processor sends it. A candidate that sent no card,
// such as one for a vehicle the owner dismissed, holds no place: the card
// that was in its row is stale.
//
// The router keeps the live cards, and forgets one only at its expiry, so a
// retired card is recorded as expiring now, and the router expires it, as a
// tick would.
func (p *Pipeline) retire(s kit.Signal, sent []string) []Out {
	now := p.clock.Now()
	var keep []string
	retired := false
	for _, id := range p.ends[s.Key] {
		if slices.Contains(sent, id) {
			keep = append(keep, id)
			continue
		}
		p.router.Send(kit.Card{ID: id, Expires: now}, s.Source, "")
		retired = true
	}
	for _, id := range sent {
		if !slices.Contains(keep, id) {
			keep = append(keep, id)
		}
	}
	if p.ends == nil {
		p.ends = map[string][]string{}
	}
	p.ends[s.Key] = keep
	if !retired {
		return nil
	}
	var out []Out
	for _, id := range p.router.Expire(now) {
		out = append(out, Out{Clear: id})
	}
	return out
}

// forget drops from the polls' cards (retire) each one outs, an event's,
// clears and doesn't send again after, as by its expiry or the owner's
// dismissal: it's no longer on the bar, so a later poll doesn't clear it
// again.
func (p *Pipeline) forget(outs []Out) {
	gone := map[string]bool{}
	for _, o := range outs {
		if o.Card != nil {
			delete(gone, o.Card.ID)
		} else if o.Clear != "" {
			gone[o.Clear] = true
		}
	}
	for key, ids := range p.ends {
		p.ends[key] = slices.DeleteFunc(ids, func(id string) bool { return gone[id] })
	}
}

// expireAfter is when something of source with no expiry of its own stops
// being live: from, plus policy.expire for the source or else the default.
// When that expire is zero it's the zero time, which is never.
func (p *Pipeline) expireAfter(source string, from time.Time) time.Time {
	d, ok := p.app.Expire[source]
	if !ok {
		d = p.app.Expire["default"]
	}
	if d == 0 {
		return time.Time{}
	}
	return from.Add(d)
}

// expiry is when s stops being live: its own Expires, or else the expire
// for its source after it was observed (now, if its At is zero).
func (p *Pipeline) expiry(s kit.Signal) time.Time {
	if !s.Expires.IsZero() {
		return s.Expires
	}
	from := s.At
	if from.IsZero() {
		from = p.clock.Now()
	}
	return p.expireAfter(s.Source, from)
}

// maxDerived is how deep signals derived from derived signals may nest: a
// processor that derives a signal from each signal it's given, including its
// own, would otherwise never stop.
const maxDerived = 4

// signal stores s and runs the processors that take its source. Their
// candidates' cards expire with s. A signal that has expired already, such
// as a late repeat, is dropped, so a cleared card never comes back (R4.6).
//
// A signal a processor derives is a signal of its own: it's stored, and the
// processors of its source get it, at once, before that processor's
// candidates are sent (task 15.15). So a processor later in the list reads
// it from the store for the same signal, and one earlier in the list, such
// as leave_by given ghost's mark, gets it to act on.
func (p *Pipeline) signal(ctx context.Context, s kit.Signal) ([]Out, error) {
	return p.signalAt(ctx, s, 0)
}

// signalAt is signal for a signal derived depth times over.
func (p *Pipeline) signalAt(ctx context.Context, s kit.Signal, depth int) ([]Out, error) {
	s.Expires = p.expiry(s)
	if !s.Expires.IsZero() && !p.clock.Now().Before(s.Expires) {
		return nil, nil
	}
	p.store.Put(s)
	var out []Out
	// The IDs of the cards sent for s's candidates, for a poll's end (retire).
	var sent []string
	taken := false
	for _, proc := range p.app.Processors {
		if proc.From != s.Source {
			continue
		}
		taken = true
		derived, cands, err := proc.Process(ctx, s, p.store)
		if err != nil {
			return out, fmt.Errorf("pipeline: %s on %s: %w", proc.Name(), s.Key, err)
		}
		for _, d := range derived {
			if depth == maxDerived {
				return out, fmt.Errorf("pipeline: %s on %s: derived signals nest more than %d deep", proc.Name(), s.Key, maxDerived)
			}
			o, err := p.signalAt(ctx, d, depth+1)
			if err != nil {
				return out, err
			}
			out = append(out, o...)
		}
		for _, c := range cands {
			expires := s.Expires
			if !c.Expires.IsZero() {
				expires = c.Expires // its own, such as a brief's window (R6.5)
			}
			o, err := p.send(ctx, c, expires)
			if err != nil {
				return out, err
			}
			out = append(out, o...)
			for _, x := range o {
				if x.Card != nil {
					sent = append(sent, x.Card.ID)
				}
			}
		}
	}
	if s.PollEnd && taken {
		out = append(out, p.retire(s, sent)...)
	}
	if !taken {
		// A source no processor takes still shows its signals (R8.7): each
		// is a candidate worded by the template named as its kind. With no
		// such template, the source only feeds the ops that read the store,
		// as an hourly forecast feeds the brief: no card, and no error.
		if _, ok := p.app.Registry.Template(s.Kind); !ok {
			return nil, nil
		}
		c := kit.Candidate{Key: s.Key, Source: s.Source, Template: s.Kind, Facts: s.Facts, Text: s.Text}
		return p.send(ctx, c, s.Expires)
	}
	return out, nil
}

// verb gives v to the session's controls, and if they don't answer it, to
// every processor, in order. A candidate proposed in answer has no signal to
// expire with, so its card expires by the expire for its source, from now.
func (p *Pipeline) verb(ctx context.Context, v kit.Verb) ([]Out, error) {
	if p.app.SessionVerb != nil {
		if ours, err := p.app.SessionVerb(v); ours {
			p.built.ok = false // the controls' cards may have changed
			out := p.session()
			if err != nil {
				return out, fmt.Errorf("pipeline: session verb %s %s on %s: %w", v.Verb, v.Action, v.Card, err)
			}
			return out, nil
		}
	}
	var out []Out
	if v.Verb == kit.VerbAck && p.router.Dismiss(v.Card) {
		out = append(out, Out{Clear: v.Card}) // and kept off (R4.8)
	}
	if v.Verb == kit.VerbSnooze && v.Mins > 0 {
		p.router.Snooze(time.Duration(v.Mins) * time.Minute) // no tones (R4.9)
	}
	for _, proc := range p.app.Processors {
		cands, err := proc.OnVerb(ctx, v, p.store)
		if err != nil {
			return out, fmt.Errorf("pipeline: %s on verb %s %s: %w", proc.Name(), v.Verb, v.Card, err)
		}
		for _, c := range cands {
			o, err := p.send(ctx, c, p.expireAfter(c.Source, p.clock.Now()))
			if err != nil {
				return out, err
			}
			out = append(out, o...)
		}
	}
	return out, nil
}

// send runs c's op, if it names one, routes it, and makes and sends its
// card, live until expires. When the op fails, which includes its guards
// rejecting the output (R8), or c's source may not give it its text
// (App.LLM), the template words the card in its place, and the card is
// marked as a template (R8.6).
//
// While the app is off, c is dropped: no op runs and no card goes out
// (phase 2's R1.1).
func (p *Pipeline) send(ctx context.Context, c kit.Candidate, expires time.Time) ([]Out, error) {
	if p.off() {
		return nil, nil
	}
	if p.router.Dismissed(cmp.Or(c.Subject, c.Key)) {
		return nil, nil // the owner dismissed it: no card, and no op's call (R4.8)
	}
	t, ok := p.app.Registry.Template(c.Template)
	if !ok {
		return nil, fmt.Errorf("pipeline: %s: no template %q", c.Key, c.Template)
	}
	var lines []string
	var model string
	fallback := false
	if c.Op != "" && !p.mayGive(c) {
		fallback = true // its text stays off the LLM API: the template words it (S2)
	} else if c.Op != "" {
		op, ok := p.app.Ops[c.Op]
		if !ok {
			return nil, fmt.Errorf("pipeline: %s: no op %q", c.Key, c.Op)
		}
		timeout, ok := p.app.OpTimeouts[c.Op]
		if !ok {
			timeout = DefaultOpTimeout
		}
		octx, cancel := context.WithTimeout(ctx, timeout)
		res, err := op.Run(octx, c, p.store, expires)
		cancel()
		if errors.Is(err, ErrNoCard) {
			return nil, nil // not yet: the op will be asked again (R6.6)
		}
		if err != nil {
			fallback = true
			c.OpOut = res.Out // a judgement kept without its wording, or nil
		} else {
			c.OpOut, lines, model = res.Out, res.Lines, res.Model
		}
	}
	cd, err := card.Build(c, t, lines, p.store, kit.Show, expires)
	if err != nil {
		return nil, err
	}
	if cd, err = p.look(cd, c, t); err != nil {
		return nil, err
	}
	// Routed once worded, so an unchanged resend of a live interrupt spends
	// no tone (R4.4).
	cd.Class, cd.Tone = p.router.RouteCard(c, cd)
	if p.app.Session != nil && p.app.Session.Muted() {
		// Muted, no tone plays (phase 2's R3.2). The router has counted it
		// towards the tone cap, which only makes the cap the stricter.
		cd.Tone = ""
	}
	cd.Template = fallback
	if c.Op != "" {
		cd.Note = cutNote(opNote(c.Op, model, fallback))
	}
	// A card routed below show isn't sent to the pagers (R5.3), so one they
	// have under its ID is cleared (the code review's C27).
	demoted := cd.Class < kit.Show && p.router.Shown(cd.ID)
	cd = p.router.Send(cd, c.Source, c.Subject)
	if demoted {
		return []Out{{Card: &cd}, {Clear: cd.ID}}, nil
	}
	return []Out{{Card: &cd}}, nil
}

// mayGive is whether c's source may give its text to the op c names
// (App.LLM): not one with llm = "deny", and to triage only one with
// triage = true.
func (p *Pipeline) mayGive(c kit.Candidate) bool {
	acc, ok := p.app.LLM[c.Source]
	switch {
	case !ok:
		return true
	case acc.Deny:
		return false
	case c.Op == "triage":
		return acc.Triage
	}
	return true
}

// opNote is an op card's note, naming who wrote it (phase 2's R9.5):
// "template" when a guard or the budget fell back, and otherwise the op and
// its model, "triaged by <model>" or "brief by <model>". An op that doesn't
// say its model gives no note.
func opNote(op, model string, fallback bool) string {
	switch {
	case fallback:
		return "template"
	case model == "":
		return ""
	case op == "triage":
		return "triaged by " + model
	}
	return op + " by " + model
}
