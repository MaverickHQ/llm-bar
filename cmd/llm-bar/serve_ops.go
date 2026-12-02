package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/core/router"
	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/llm"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
	"github.com/MaverickHQ/llm-bar/llm/client"
	"github.com/MaverickHQ/llm-bar/llm/ledger"
	"github.com/MaverickHQ/llm-bar/llm/ops"
	"github.com/MaverickHQ/llm-bar/llm/ops/ask"
	"github.com/MaverickHQ/llm-bar/llm/ops/brief"
	"github.com/MaverickHQ/llm-bar/llm/ops/triage"
	"github.com/MaverickHQ/llm-bar/source/schedule"
)

// notAffectingRule is R5.3 as a policy expression: a candidate that triage
// says doesn't affect the owner is logged, not shown. serve adds it to the
// app's log rules when it runs triage; the router tries them before any
// rule that would show the candidate.
const notAffectingRule = `c.op.affects_me == false`

// llmClient is the LLM serve's ops call: the fake LLM, for tests and
// replays (design D8), or else the Messages API, with the key in
// ANTHROPIC_API_KEY (design §Operations).
//
// The fake answers from scripts, one per turn of a conversation: a call
// with one message is turn 0, and ask's call after its tool results is turn
// 1. A turn past the last script is answered by the last.
func llmClient(scripts []string) (llm.Client, error) {
	if len(scripts) == 0 {
		return nil, nil // each op calls its provider (providerClient)
	}
	if len(scripts) == 1 && scripts[0] == noLLM {
		return unanswered{}, nil
	}
	var t turns
	for _, s := range scripts {
		f, err := fakellm.Load(s)
		if err != nil {
			return nil, err
		}
		t = append(t, f)
	}
	return t, nil
}

// providerClient is the client for provider p (R8.8, ADR 0007): its
// endpoint and key, and how it gives structured output and takes effort.
// An empty key leaves it to the SDK: ANTHROPIC_API_KEY, or ant auth's.
func providerClient(p config.Provider) llm.Client {
	return client.New(client.Config{
		BaseURL: p.BaseURL, APIKey: string(p.Key),
		Structured: p.Structured, NoEffort: !p.Effort,
	})
}

// noLLM, as buildApp's one script, is no LLM at all: every call fails, so
// every op uses its template, the same way each time. A replay of a
// recording made without the fake LLM uses it, so it never calls the real
// API, spends nothing and stays deterministic (lane e2e's bug 2).
const noLLM = "\x00no-llm"

// unanswered is the client that fails every call.
type unanswered struct{}

func (unanswered) Do(context.Context, llm.Request) (llm.Response, error) {
	return llm.Response{}, fmt.Errorf("%w: a replay without the fake LLM's scripts calls no API", llm.ErrUnavailable)
}

// noClient is an op's client with No AI (phase 3's D43), in place of a
// provider's, which isn't built, or the fake LLM. The ledger refuses the op
// before any call, as at the daily cap (addOps), so it's never asked; if it
// were, it would fail, and the template would stand in.
type noClient struct{}

func (noClient) Do(context.Context, llm.Request) (llm.Response, error) {
	return llm.Response{}, fmt.Errorf("%w: No AI: the op calls no provider", llm.ErrUnavailable)
}

// turns answers each call from the fake of its turn.
type turns []*fakellm.Fake

func (t turns) Do(ctx context.Context, req llm.Request) (llm.Response, error) {
	return t[min(len(req.Messages)/2, len(t)-1)].Do(ctx, req)
}

// answerTemplate is ops.answer, an answer card's lines: the answer that ask
// gave, in the signal's facts.
type answerTemplate struct{}

// answerKind is the kind of the signal an answer is shown by, and its
// template's name.
const answerKind = "ops.answer"

func (answerTemplate) Type() string { return kit.CardAnswer }

func (answerTemplate) Render(c kit.Candidate, _ kit.State) ([]string, error) {
	switch v := c.Facts["lines"].(type) {
	case []string:
		return v, nil
	case []any: // as a recording gives it back
		lines := make([]string, len(v))
		for i, l := range v {
			lines[i] = fmt.Sprint(l)
		}
		return lines, nil
	}
	return nil, fmt.Errorf("ops.answer: no lines")
}

// asker answers ask requests from the control socket (R7.1, R11.5).
type asker struct {
	op   *ask.Op
	caps func() protocol.Caps
	now  func() time.Time
	// show puts the answer on the pager; fellBack says it's ask's
	// "Can't answer…" in place of the model's answer.
	show func(lines []string, fellBack bool)
	log  *slog.Logger
}

// askSource is the source an answer's signal comes from, and answerFellBack
// the fact that says the answer is ask's fallback.
const (
	askSource      = "ops.ask"
	answerFellBack = "fallback"
)

// answerProc makes an answer's signal its card. An answer that's ask's
// fallback names the op fellBack, so the pipeline words it by its template
// and marks it one, as it does any card a template stands in for (R8.6).
type answerProc struct{}

func (answerProc) Name() string { return "ops.answer" }

func (answerProc) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	c := kit.Candidate{Key: s.Key, Source: s.Source, Template: answerKind, Facts: s.Facts, Text: s.Text}
	if fb, _ := s.Facts[answerFellBack].(bool); fb {
		c.Op = fellBackOp
	}
	return nil, []kit.Candidate{c}, nil
}

func (answerProc) OnVerb(context.Context, kit.Verb, kit.State) ([]kit.Candidate, error) {
	return nil, nil
}

// fellBackOp is the op an answer that's ask's fallback names: it always
// falls back, since the op it stands for already has.
const fellBackOp = "ops.answer"

type fellBack struct{}

func (fellBack) Run(context.Context, kit.Candidate, kit.State, time.Time) (pipeline.OpResult, error) {
	return pipeline.OpResult{}, errors.New("ask fell back: the template's answer stands in")
}

func (a asker) handle(ctx context.Context, req ctl.Request) ctl.Reply {
	out, fb := a.op.Run(ctx, ask.Input{Question: req.Question, Caps: a.caps(), Now: a.now()})
	if fb != nil { // out is "Can't answer that from live data" (R7.3)
		a.log.Warn("ask: answer not used", "reason", fb.Reason, "err", fb.Err, "rejected", string(fb.Rejected))
	}
	a.show(out.Lines, fb != nil)
	return ctl.Reply{OK: true, Lines: out.Lines}
}

// newLedger is the app's ledger (D10, R8.4, R8.5): its [prices], its
// budget.daily_usd and each op's per_hour, on serve's clock, with days that
// end at the profile's midnight.
func newLedger(a config.App, pa pipeline.App, clk appClock) (*ledger.Ledger, error) {
	cfg := ledger.Config{Now: clk.Now, Location: pa.Location, Prices: map[string]ledger.Price{}, PerHour: map[string]int{}}
	for model, p := range a.Prices {
		cfg.Prices[model] = ledger.Price(p)
	}
	cfg.DailyUSD = a.DailyUSD // never 0, which the ledger reads as no cap (F8)
	for _, op := range a.Ops {
		if n, err := op.Params.Int("per_hour"); err == nil {
			cfg.PerHour[op.Name] = int(n)
		}
	}
	return ledger.New(cfg), nil
}

// opsProfile is what the ops know of the owner (R5.1): the profile's
// timezone, lines and windows, and its home place's stop and direction:
// the place named home, or else the first (phase 2's places, R10).
func opsProfile(a config.App) ops.Profile {
	tz := a.Profile.Timezone
	if tz == "" {
		tz = "UTC"
	}
	var home config.Place
	if i := slices.IndexFunc(a.Profile.Places, func(p config.Place) bool { return p.Name == "home" }); i >= 0 {
		home = a.Profile.Places[i]
	} else if len(a.Profile.Places) > 0 {
		home = a.Profile.Places[0]
	}
	return ops.Profile{
		Timezone:  tz,
		Lines:     a.Profile.Lines,
		Stop:      home.Stop,
		Direction: home.Direction,
		Windows:   maps.Clone(a.Profile.WindowText),
	}
}

// addOps makes the app's [ops], against client and led, and adds them to
// pa. caps are the pager's, for the fit guard
// (R8.2), and log is where an op says why its answer wasn't used. It gives
// the sources the ops need, such as brief's schedule.
//
// ask isn't one of the pipeline's: it's answered from the control socket,
// and addOps gives it, or nil if the app has no [ops.ask].
//
// An op on config.NoAI (phase 3's D43), or on a provider whose terms the
// owner hasn't accepted (R7.5, config.NeedsOwner), gets no client, and led
// refuses it before any call, at the daily cap's place (llm/ops's Allowed),
// so its template stands in. addOps tells led which ops those are each time
// it builds them, so a reload that changes the provider, or accepts its
// terms, applies at once.
func addOps(pa *pipeline.App, a config.App, reg *kit.Registry, fake llm.Client, led *ledger.Ledger, clk appClock, caps func() protocol.Caps, log *slog.Logger) ([]kit.Source, *ask.Op, error) {
	profile := opsProfile(a)
	var sources []kit.Source
	var askOp *ask.Op
	needsOwner := config.NeedsOwner(a)
	isOff := func(op config.Op) bool {
		return op.Provider == config.NoAI || slices.Contains(needsOwner, op.Provider)
	}
	var off []string
	for _, op := range a.Ops {
		if isOff(op) {
			off = append(off, op.Name)
		}
	}
	led.SetOff(off...)
	for _, op := range a.Ops {
		model, _ := op.Params.String("model")
		effort, _ := op.Params.String("effort")
		c := fake
		switch {
		case isOff(op):
			c = noClient{}
		case c == nil:
			c = providerClient(a.Providers[op.Provider])
		}
		switch op.Name {
		case "ask":
			names, _ := op.Params.Strings("tools")
			var tools []kit.Tool
			for _, n := range names {
				t, ok := reg.Tool(n)
				if !ok {
					return nil, nil, fmt.Errorf("ops.ask: no tool %q", n)
				}
				tools = append(tools, t)
			}
			askOp = ask.New(ask.Config{Client: c, Ledger: led, Model: model, Effort: effort, Profile: profile, Tools: tools, Log: log})
			pa.Processors = append(pa.Processors, pipeline.Processor{From: askSource, Processor: answerProc{}})
			pa.Ops[fellBackOp] = fellBack{}
		case "brief":
			src, proc, added, sent, err := briefSchedule(op.Params, a, reg, pa.Location, clk)
			if err != nil {
				return nil, nil, fmt.Errorf("ops.brief: %w", err)
			}
			uses, _ := op.Params.Strings("uses")
			pa.Ops["brief"] = briefStep{
				op:    brief.New(brief.Config{Client: c, Ledger: led, Model: model, Effort: effort, Profile: profile}),
				model: model,
				uses:  uses,
				added: added,
				caps:  caps,
				sent:  sent,
			}
			if pa.OpTimeouts == nil {
				pa.OpTimeouts = map[string]time.Duration{}
			}
			pa.OpTimeouts["brief"] = briefTimeout
			pa.Processors = append(pa.Processors, proc)
			sources = append(sources, src)
		case "triage":
			pa.Ops["triage"] = triageStep{
				op:    triage.New(triage.Config{Client: c, Ledger: led, Model: model, Effort: effort, Profile: profile}),
				model: model,
				caps:  caps,
				log:   log,
			}
			pa.Policy[kit.Log] = append([]string{notAffectingRule}, pa.Policy[kit.Log]...)
		}
	}
	return sources, askOp, nil
}

// briefTimeout is how long the brief may take before its template stands in
// (F9). It's composed 3 min early, so it may take longer than triage's
// pipeline.DefaultOpTimeout, but every other card waits while it runs.
const briefTimeout = 20 * time.Second

// briefSource is the app's name for the schedule that composes the brief.
const briefSource = "ops.brief"

// briefLead is how long before its time a brief is composed, so that the
// pager already shows it when the time comes (R6.1).
const briefLead = 3 * time.Minute

// The brief with no data (R6.6, ADR 0020's decision 8): it's tried again
// every briefRetry after its first try, until briefGiveUp after its time,
// when the template brief goes out. And it lasts at least briefAtLeast
// after its time (R6.5).
const (
	briefRetry   = 5 * time.Minute
	briefGiveUp  = 30 * time.Minute
	briefAtLeast = 60 * time.Minute
)

// briefTry is one firing of the brief's schedule: the brief's time, "HH:MM",
// and whether it's the last try for it.
type briefTry struct {
	at    time.Duration // the brief's time, since local midnight
	first time.Duration // its first try, briefLead before it
	final bool
}

// briefSchedule is the schedule that composes the brief briefLead before
// each of ops.brief's at times, on its days, and tries it again every
// briefRetry until briefGiveUp after its time (R6.6); and the processor that
// makes each try a brief candidate, until one has gone out. The candidate is
// worded by the brief op, or else by the template brief of the pack of the
// first source it uses, "<pack>.brief" (R6.3). Either way, the lines of
// ops.brief.add_lines' templates follow, worded from the live signals without
// the LLM (R6.4, ADR 0019), and those templates are given back for the op's
// step, with the tries' state the step keeps.
func briefSchedule(p kit.Params, a config.App, reg *kit.Registry, loc *time.Location, clk appClock) (kit.Source, pipeline.Processor, []kit.Template, *briefSent, error) {
	fail := func(err error) (kit.Source, pipeline.Processor, []kit.Template, *briefSent, error) {
		return nil, pipeline.Processor{}, nil, nil, err
	}
	ats, err := p.Strings("at")
	if err != nil {
		at, err2 := p.String("at")
		if err2 != nil {
			return fail(err)
		}
		ats = []string{at}
	}
	tries := map[string]briefTry{} // by the firing's "HH:MM"
	var fires []string
	for _, at := range ats {
		t, err := time.Parse("15:04", at)
		if err != nil {
			return fail(fmt.Errorf("at %q: %w", at, err))
		}
		since := time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute
		first := since - briefLead
		for f := first; f < since+briefGiveUp; f += briefRetry {
			fires, tries = addTry(fires, tries, f, briefTry{since, first, false})
		}
		fires, tries = addTry(fires, tries, since+briefGiveUp, briefTry{since, first, true}) // the last
	}
	days, _ := p.String("days")
	src, err := schedule.New(schedule.Config{Name: briefSource, Kind: "ops.brief", At: fires, Days: days, Location: loc, Clock: clk})
	if err != nil {
		return fail(err)
	}
	uses, _ := p.Strings("uses")
	template := ""
uses:
	for _, u := range uses {
		for _, s := range a.Sources {
			if s.Name == u {
				template = packOf(s.Pack) + ".brief"
				break uses
			}
		}
	}
	first, ok := reg.Template(template)
	if !ok {
		return fail(fmt.Errorf("no template brief %q for the sources it uses", template))
	}
	names, _ := p.Strings("add_lines")
	var added []kit.Template
	for _, n := range names {
		t, ok := reg.Template(n)
		if !ok {
			return fail(fmt.Errorf("add_lines: no template %q", n))
		}
		added = append(added, t)
	}
	reg.AddTemplate(briefSource, briefTemplate{first: first, added: added, uses: uses})
	var until *router.Window
	if name, _ := p.String("until_window"); name != "" {
		w, ok := a.Profile.Windows[name]
		if !ok {
			return fail(fmt.Errorf("until_window: no window %q in the profile", name))
		}
		until = &w
	}
	sent := &briefSent{m: map[string]bool{}}
	proc := briefProc{template: briefSource, tries: tries, until: until, loc: loc, sent: sent}
	return src, pipeline.Processor{From: briefSource, Processor: proc}, added, sent, nil
}

// addTry adds a firing at f, since local midnight, for try.
func addTry(fires []string, tries map[string]briefTry, f time.Duration, try briefTry) ([]string, map[string]briefTry) {
	hm := hhmm(f)
	if _, ok := tries[hm]; !ok {
		fires = append(fires, hm)
	}
	tries[hm] = try
	return fires, tries
}

// hhmm is d since local midnight as "HH:MM", within the day.
func hhmm(d time.Duration) string {
	d = (d%(24*time.Hour) + 24*time.Hour) % (24 * time.Hour)
	return fmt.Sprintf("%02d:%02d", int(d/time.Hour), int(d%time.Hour/time.Minute))
}

// briefSent is which briefs have gone out, by their candidate's key, so a
// later try for the same brief proposes nothing (R6.6).
type briefSent struct {
	mu sync.Mutex
	m  map[string]bool
}

func (b *briefSent) done(key string) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.m[key]
}

func (b *briefSent) mark(key string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.m[key] = true
}

// briefTemplate words the brief when its op fails: the template brief's
// lines, then each added template's (ops.brief.add_lines, R6.4). When none of
// the sources it uses has a live signal, its first line is "No live data"
// (R6.6), in place of the template brief's.
type briefTemplate struct {
	first kit.Template
	added []kit.Template
	uses  []string
}

func (b briefTemplate) Type() string { return b.first.Type() }

func (b briefTemplate) Render(c kit.Candidate, st kit.State) ([]string, error) {
	more, err := addedLines(b.added, c, st)
	if err != nil {
		return nil, err
	}
	if !anyLive(st, b.uses) {
		return append([]string{"No live data"}, more...), nil
	}
	lines, err := b.first.Render(c, st)
	if err != nil {
		return nil, err
	}
	return append(lines, more...), nil
}

// anyLive is whether any of the sources uses has a live signal.
func anyLive(st kit.State, uses []string) bool {
	for _, u := range uses {
		if len(st.Signals(u)) > 0 {
			return true
		}
	}
	return false
}

// addedLines are the lines of each of added, in order.
func addedLines(added []kit.Template, c kit.Candidate, st kit.State) ([]string, error) {
	var lines []string
	for _, t := range added {
		l, err := t.Render(c, st)
		if err != nil {
			return nil, err
		}
		lines = append(lines, l...)
	}
	return lines, nil
}

// briefProc makes each try of the brief's schedule a brief candidate, until
// one has gone out. Every try's candidate has the key of the brief's first
// try, so the brief is one card whichever try sends it, and the try says
// whether it's the last. The card lasts until the end of until_window's span
// that holds the brief's time, or else its next span that day, and at least
// briefAtLeast after the brief's time (R6.5); with no until_window, as long
// as policy.expire says.
type briefProc struct {
	template string
	tries    map[string]briefTry
	until    *router.Window
	loc      *time.Location
	sent     *briefSent
}

func (briefProc) Name() string { return "ops.brief" }

func (b briefProc) Process(_ context.Context, s kit.Signal, _ kit.State) ([]kit.Signal, []kit.Candidate, error) {
	local := s.At.In(b.loc)
	try, ok := b.tries[local.Format("15:04")]
	if !ok {
		return nil, nil, nil
	}
	// The brief's first try: the one of the days around this try that it
	// follows by at most the tries' span, should they cross midnight. Its
	// time is the wall clock's that day, so a day the clocks change has the
	// same times (the phase 4 code review's C13).
	var first time.Time
	for _, d := range []int{0, -1, 1} {
		f := wallClock(local.Year(), local.Month(), local.Day()+d, try.first, b.loc)
		if since := local.Sub(f); since >= 0 && since <= briefLead+briefGiveUp {
			first = f
			break
		}
	}
	key := s.Source + ":" + first.Format("2006-01-02T15:04")
	if b.sent.done(key) {
		return nil, nil, nil
	}
	at := first.Add(briefLead)
	c := kit.Candidate{Key: key, Source: s.Source, Template: b.template, Class: kit.Show, Op: "brief",
		Facts: map[string]any{"final": try.final}}
	if b.until != nil {
		c.Expires = briefUntil(*b.until, at, b.loc)
	}
	return nil, []kit.Candidate{c}, nil
}

func (briefProc) OnVerb(context.Context, kit.Verb, kit.State) ([]kit.Candidate, error) {
	return nil, nil
}

// wallClock is the time on day y-m-d in loc whose wall clock reads since
// past midnight, as a clock on the wall does on the days the clocks change.
// since may be under 0 or over a day; time.Date carries it into the day
// before or after.
func wallClock(y int, m time.Month, d int, since time.Duration, loc *time.Location) time.Time {
	return time.Date(y, m, d, 0, 0, 0, int(since), loc)
}

// briefUntil is when a brief at at lasts until (R6.5, ADR 0020's decision
// 7): the end of w's span that holds at, or else the end of w's next span
// that day; and in either case at least briefAtLeast after at.
func briefUntil(w router.Window, at time.Time, loc *time.Location) time.Time {
	least := at.Add(briefAtLeast)
	local := at.In(loc)
	var end time.Time
	for _, d := range []int{-1, 0} { // the span that started yesterday, then today's
		y, m, day := local.Year(), local.Month(), local.Day()+d
		if !w.Days[time.Date(y, m, day, 12, 0, 0, 0, loc).Weekday()] {
			continue
		}
		// The window's times are the wall clock's (the phase 4 code
		// review's C13).
		from := wallClock(y, m, day, w.From, loc)
		to := wallClock(y, m, day, w.To, loc)
		if w.To <= w.From {
			to = wallClock(y, m, day+1, w.To, loc)
		}
		if !at.Before(from) && at.Before(to) {
			end = to // the span holding it
			break
		}
		if d == 0 && at.Before(from) {
			end = to // the next span that day
		}
	}
	if end.Before(least) {
		return least
	}
	return end
}

// briefStep composes the brief from the live signals of the sources it uses
// (R6.1), and then adds the lines of ops.brief.add_lines' templates, which
// the op's lines leave room for on the surface (R6.4). A fallback is an
// error, so the template brief words the card, with the same added lines.
// With no data, before the last try, it sends nothing yet
// (pipeline.ErrNoCard), so a later try composes it (R6.6): none of the
// sources it uses has a live signal, or the LLM call failed on the network.
type briefStep struct {
	op    *brief.Op
	model string // ops.brief's, which the card's note names (phase 2's R9.5)
	uses  []string
	added []kit.Template
	caps  func() protocol.Caps
	sent  *briefSent
}

func (s briefStep) Run(ctx context.Context, c kit.Candidate, st kit.State, _ time.Time) (pipeline.OpResult, error) {
	final := c.Facts["final"] == true
	if !anyLive(st, s.uses) {
		if !final {
			return pipeline.OpResult{}, fmt.Errorf("brief %s: no live data yet: %w", c.Key, pipeline.ErrNoCard)
		}
		s.sent.mark(c.Key)
		return pipeline.OpResult{}, fmt.Errorf("brief %s: no live data by its last try", c.Key)
	}
	var sigs []kit.Signal
	for _, u := range s.uses {
		sigs = append(sigs, st.Signals(u)...)
	}
	more, err := addedLines(s.added, c, st)
	if err != nil {
		return pipeline.OpResult{}, err
	}
	caps := s.caps()
	if n := len(caps.Chars); n > 0 {
		n = max(n-len(more), 1)
		caps.Chars = caps.Chars[:n]
		if len(caps.WidthPx) > n {
			caps.WidthPx = caps.WidthPx[:n]
		}
	}
	out, fb := s.op.Run(ctx, brief.Input{Signals: sigs, Caps: caps, Now: st.Now()})
	if fb != nil && errors.Is(fb.Err, llm.ErrNetwork) && !final {
		return pipeline.OpResult{}, fmt.Errorf("brief %s: %v: %w", c.Key, fb, pipeline.ErrNoCard)
	}
	s.sent.mark(c.Key)
	if fb != nil {
		return pipeline.OpResult{}, fb
	}
	lines := append(append([]string(nil), out.Lines...), more...)
	return pipeline.OpResult{Out: map[string]any{"lines": out.Lines}, Lines: lines, Model: s.model}, nil
}

// triageStep runs triage on a candidate for the pipeline (R5.1).
type triageStep struct {
	op    *triage.Op
	model string // ops.triage's, which the card's note names (phase 2's R9.5)
	caps  func() protocol.Caps
	log   *slog.Logger
}

// Run triages c. Its output is what the policy sees as c.op, and its line
// is the card's; a fallback is an error, so the template words the card.
// When a guard rejected only the line, the judgement is still what the
// policy sees, affects_me and severity, and the log says which guard (ADR
// 0017's decision 4).
func (s triageStep) Run(ctx context.Context, c kit.Candidate, st kit.State, expires time.Time) (pipeline.OpResult, error) {
	out, fb := s.op.Run(ctx, triage.Input{
		Key: c.Key, Facts: c.Facts, Text: c.Text, Caps: s.caps(), Now: st.Now(), Expires: expires,
	})
	if fb != nil {
		if !triage.Judged(fb) {
			return pipeline.OpResult{}, fb
		}
		if s.log != nil {
			s.log.Warn("triage: line not used", "id", c.Key, "reason", fb.Reason, "err", fb.Err, "rejected", string(fb.Rejected))
		}
		return pipeline.OpResult{Out: map[string]any{"affects_me": out.AffectsMe, "severity": out.Severity}}, fb
	}
	return pipeline.OpResult{
		Out:   map[string]any{"affects_me": out.AffectsMe, "severity": out.Severity, "line": out.Line},
		Lines: []string{out.Line},
		Model: s.model,
	}, nil
}
