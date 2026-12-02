// Package router gives every candidate its class (R4), and keeps the cards
// it has sent until they expire and are cleared (R4.6).
package router

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"cel.dev/cel-go/cel"

	"github.com/MaverickHQ/llm-bar/kit"
)

// A Config is the router's part of the app.
type Config struct {
	// Policy is the app's CEL policy: by class, the expressions that give a
	// candidate that class (design D3).
	Policy map[kit.Class][]string
	// Windows are the profile's named windows, which in_window reads.
	Windows map[string]Window
	// Location is the profile's timezone, which windows are read in. Nil is
	// UTC.
	Location *time.Location
	// Ceilings are, by source, the highest class its cards may reach. A
	// source with none has no ceiling.
	Ceilings map[string]kit.Class
	// QuietHours is when no tone plays and interrupts go out as show (R4.3).
	// The zero Window is never open.
	QuietHours Window
	// MaxTonesPerHour is tones.max_per_hour: once a rolling hour holds that
	// many tones, further interrupts go out without one (R4.4). 0 is no cap.
	MaxTonesPerHour int
}

// ToneInterrupt is the tone an interrupt plays.
const ToneInterrupt = "interrupt"

// A Router classes candidates and keeps the live cards. It isn't safe for
// concurrent use: the pipeline owns it.
type Router struct {
	cfg   Config
	now   func() time.Time
	rules []rule
	live  map[string]live
	// tones are when the tones of the last hour played, oldest first.
	tones []time.Time
	// dismissed are the keys the owner dismissed (R4.8), each kept off
	// until no candidate for it has come for its card's whole expiry.
	dismissed map[string]dismissal
	// snoozed is when the latest snooze ends: no tone before it (R4.9).
	snoozed time.Time
}

// dismissal is a dismissed key's: its card's whole expiry, and when its
// last candidate came.
type dismissal struct {
	span time.Duration
	last time.Time
}

// rule is one compiled policy expression.
type rule struct {
	class kit.Class
	expr  string
	prg   cel.Program
}

// live is a card that was sent and hasn't been cleared, and its source.
type live struct {
	card   kit.Card
	source string
	sent   time.Time
	// subject is the candidate's Subject: what a dismissal keeps off ("" is
	// the card's ID).
	subject string
}

// New is a router for cfg on the clock now, with no live cards. Its policy
// expressions must compile in kit.PolicyEnv to booleans.
func New(cfg Config, now func() time.Time) (*Router, error) {
	if cfg.Location == nil {
		cfg.Location = time.UTC
	}
	r := &Router{cfg: cfg, now: now, live: map[string]live{}, dismissed: map[string]dismissal{}}
	base, err := kit.PolicyEnv()
	if err != nil {
		return nil, err
	}
	env, err := base.Extend(kit.InWindow(r.inWindow))
	if err != nil {
		return nil, err
	}
	// Lower classes first: a rule that holds a card back beats one that
	// raises it.
	for class := kit.Drop; class <= kit.Interrupt; class++ {
		for _, expr := range cfg.Policy[class] {
			ast, iss := env.Compile(expr)
			if iss.Err() != nil {
				return nil, fmt.Errorf("router: policy %s %q: %w", class, expr, iss.Err())
			}
			if ast.OutputType() != cel.BoolType {
				return nil, fmt.Errorf("router: policy %s %q: gives %s, not a boolean", class, expr, ast.OutputType())
			}
			prg, err := env.Program(ast)
			if err != nil {
				return nil, fmt.Errorf("router: policy %s %q: %w", class, expr, err)
			}
			r.rules = append(r.rules, rule{class, expr, prg})
		}
	}
	return r, nil
}

// inWindow is in_window: whether the profile's window name is open now.
func (r *Router) inWindow(name string) bool {
	w, ok := r.cfg.Windows[name]
	return ok && w.Open(r.now().In(r.cfg.Location))
}

// RouteCard gives c's class, and the tone cd, the card c makes, plays. An
// interrupt plays ToneInterrupt, except:
//   - in quiet hours, when it goes out as show with no tone (R4.3);
//   - once the rolling hour holds MaxTonesPerHour tones, when it goes out
//     with no tone (R4.4).
//
// The card is sent, so a tone given counts towards the cap. One tone per interrupt:
// a card sent again while the live one with its ID is still an interrupt
// plays no tone and spends none of the cap, even if its lines changed, such
// as a leave now's "due 5" becoming "due 6": its tone sounded when it
// became an interrupt (R4.4; lane goldens' note on 15.13, where each poll's
// unchanged "leave now" spent one; ADR 0020's decision 4, where each
// minute's did).
func (r *Router) RouteCard(c kit.Candidate, cd kit.Card) (kit.Class, string) {
	class := r.Class(c)
	if class != kit.Interrupt {
		return class, ""
	}
	now := r.now()
	if r.cfg.QuietHours.Open(now.In(r.cfg.Location)) {
		return kit.Show, ""
	}
	if l, ok := r.live[cd.ID]; ok && l.card.Class == kit.Interrupt {
		return kit.Interrupt, ""
	}
	if now.Before(r.snoozed) {
		return kit.Interrupt, "" // snoozed: it still goes out, with no tone (R4.9)
	}
	for len(r.tones) > 0 && !r.tones[0].After(now.Add(-time.Hour)) {
		r.tones = r.tones[1:]
	}
	if r.cfg.MaxTonesPerHour > 0 && len(r.tones) >= r.cfg.MaxTonesPerHour {
		return kit.Interrupt, ""
	}
	r.tones = append(r.tones, now)
	return kit.Interrupt, ToneInterrupt
}

// Class is c's class: that of the first policy expression that holds for
// it, from the lowest class up, lowered to its source's ceiling (R4.2). A
// candidate no expression matches is show (R4.1). An expression that can't
// be evaluated on c, such as one reading a fact c doesn't have, doesn't
// match it.
func (r *Router) Class(c kit.Candidate) kit.Class {
	class := r.policy(c)
	if ceiling, ok := r.cfg.Ceilings[c.Source]; ok && class > ceiling {
		class = ceiling
	}
	return class
}

// policy is c's class by the policy alone.
func (r *Router) policy(c kit.Candidate) kit.Class {
	vars := kit.PolicyVars(c)
	for _, ru := range r.rules {
		out, _, err := ru.prg.Eval(vars)
		if err != nil {
			continue
		}
		if b, _ := out.Value().(bool); b {
			return ru.class
		}
	}
	return kit.Show
}

// Send records cd, from source, as live, replacing the card with its ID, and
// gives it back to send. subject is its candidate's Subject: what the
// owner's dismissal of it keeps off, "" for its ID (R4.8).
func (r *Router) Send(cd kit.Card, source, subject string) kit.Card {
	r.live[cd.ID] = live{cd, source, r.now(), subject}
	return cd
}

// Shown is whether the live card with id went out at show or above, so is
// on the pagers.
func (r *Router) Shown(id string) bool {
	l, ok := r.live[id]
	return ok && l.card.Class >= kit.Show
}

// Snooze is the owner's snooze for d (R4.9, ADR 0020's decision 3): no
// tone for d from now, the latest snooze's end replacing any earlier one.
// Interrupts still go out, without their tones, and spend none of the cap.
func (r *Router) Snooze(d time.Duration) { r.snoozed = r.now().Add(d) }

// SnoozedUntil is when the latest snooze ends, or the zero time if it has
// ended or there was none.
func (r *Router) SnoozedUntil() time.Time {
	if !r.now().Before(r.snoozed) {
		return time.Time{}
	}
	return r.snoozed
}

// Dismiss is the owner's ack on card id (R4.8, ADR 0020's decision 2): it
// forgets the live card, to clear, and keeps its key off until no candidate
// for it has come for one whole expiry of that card, the span from when it
// was last sent to when it would have expired. A card sent with a subject
// keeps its subject off, not its ID (Send). It's false, and does nothing,
// if id isn't live.
func (r *Router) Dismiss(id string) bool {
	l, ok := r.live[id]
	if !ok {
		return false
	}
	delete(r.live, id)
	span := time.Duration(0)
	if !l.card.Expires.IsZero() {
		span = l.card.Expires.Sub(l.sent)
	}
	key := id
	if l.subject != "" {
		key = l.subject
	}
	r.dismissed[key] = dismissal{span: span, last: r.now()}
	return true
}

// Dismissed is whether a candidate with key, coming now, is held off by the
// owner's dismissal. One that does keeps it held off for another span; one
// that comes a whole span after the last is shown, and the dismissal ends.
// A card that would never have expired stays off for good.
func (r *Router) Dismissed(key string) bool {
	d, ok := r.dismissed[key]
	if !ok {
		return false
	}
	now := r.now()
	if d.span > 0 && now.Sub(d.last) >= d.span {
		delete(r.dismissed, key)
		return false
	}
	d.last = now
	r.dismissed[key] = d
	return true
}

// KeepPresses gives r what the owner pressed on old: its dismissals (R4.8)
// and its snooze (R4.9), so a reload of the app (phase 2's R12.9), which
// makes a new router, keeps them.
func (r *Router) KeepPresses(old *Router) {
	for k, d := range old.dismissed {
		r.dismissed[k] = d
	}
	r.snoozed = old.snoozed
}

// Undismiss ends the owner's dismissal of key, for a new thing under it,
// such as the answer to a new question (R7.1).
func (r *Router) Undismiss(key string) { delete(r.dismissed, key) }

// MarkStale sets Stale to stale on source's live cards, and gives the ones
// that changed, by ID, to send again (R2.6).
func (r *Router) MarkStale(source string, stale bool) []kit.Card {
	var out []kit.Card
	for _, id := range slices.Sorted(maps.Keys(r.live)) {
		l := r.live[id]
		if l.source != source || l.card.Stale == stale {
			continue
		}
		l.card.Stale = stale
		r.live[id] = l
		again := l.card
		again.Tone = "" // its tone was spent when it went: a resend never sounds (18.1's review, C4)
		out = append(out, again)
	}
	return out
}

// Expire forgets the live cards whose expiry is at or before now, and gives
// their IDs, sorted, to clear.
func (r *Router) Expire(now time.Time) []string {
	var ids []string
	for id, l := range r.live {
		if !l.card.Expires.IsZero() && !now.Before(l.card.Expires) {
			ids = append(ids, id)
			delete(r.live, id)
		}
	}
	slices.Sort(ids)
	return ids
}
