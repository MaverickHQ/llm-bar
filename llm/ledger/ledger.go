// Package ledger keeps the LLM's accounts (R5.2, R8.4, R8.5, D5, D10): the
// response cache keyed on (op, model, content key), and the calls, tokens
// and dollars of each op against the budget.
//
// A nil *Ledger is valid: it caches nothing, counts nothing and allows
// every call.
package ledger

import (
	"errors"
	"math"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/kit/llm"
)

// Config is how a ledger is made.
type Config struct {
	// Now is the runtime's clock, which tests fake.
	Now func() time.Time
	// Location is the profile's timezone, whose midnight ends a day. Nil
	// means UTC.
	Location *time.Location
	// Prices are the app's [prices], by model (D10).
	Prices map[string]Price
	// DailyUSD is budget.daily_usd (R8.4); 0 means no cap.
	DailyUSD float64
	// PerHour is each op's ops.<op>.per_hour, by name (R8.5); an op not
	// in it has no hourly cap.
	PerHour map[string]int
}

// A Price is one model's, in USD per million tokens (D10).
type Price struct {
	Input, Output, CacheRead, CacheWrite float64
}

// A Report is the ledger's accounts, for status (N5, R8.4).
type Report struct {
	// LLM is "ok", or "paused-budget" while the day's spend is at the cap.
	LLM string `json:"llm"`
	// Ops are each op's accounts today, since local midnight, by name.
	Ops map[string]OpReport `json:"ops"`
}

// An OpReport is one op's calls, tokens and dollars.
type OpReport struct {
	Calls            int     `json:"calls"`
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	USD              float64 `json:"usd"`
}

// ErrPaused is a call refused because the day's spend has reached
// budget.daily_usd (R8.4). It lasts until local midnight.
var ErrPaused = errors.New("ledger: paused until midnight: the day's spend is at budget.daily_usd")

// A Ledger is safe for concurrent use.
type Ledger struct {
	cfg Config

	mu    sync.Mutex
	cache map[cacheKey]entry
	ops   map[string]*opAccount
	day   string // the local date the spend is for
	spent int64  // the day's spend, in nano-dollars
	hours map[string][]time.Time
	off   map[string]bool // SetOff's ops
}

// opAccount is an op's accounts, its dollars in nano-dollars so that sums
// don't drift.
type opAccount struct {
	calls       int
	input, outp int64
	read, write int64
	nanos       int64
}

type cacheKey struct{ op, model, key string }

type entry struct {
	v       any
	expires time.Time // zero: never
}

// New makes a ledger.
func New(cfg Config) *Ledger {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Location == nil {
		cfg.Location = time.UTC
	}
	return &Ledger{cfg: cfg, cache: map[cacheKey]entry{}, ops: map[string]*opAccount{}, hours: map[string][]time.Time{}}
}

// ErrHourly is a call refused because its op has made ops.<op>.per_hour
// calls in the past hour (R8.5).
var ErrHourly = errors.New("ledger: the op's calls in the past hour are at its per_hour")

// ErrOff is a call refused because its op is off: it has no provider to
// call, as with No AI (phase 3's D43). Like ErrPaused, it's refused before
// any call, so the op's template stands in.
var ErrOff = errors.New("ledger: the op is off: it calls no provider")

// SetOff makes ops the ops that are off, in place of those set before: Allow
// refuses each of them with ErrOff. serve sets them each time it builds the
// app's ops, so a reload that changes the provider applies at once.
func (l *Ledger) SetOff(ops ...string) {
	if l == nil {
		return
	}
	off := map[string]bool{}
	for _, op := range ops {
		off[op] = true
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.off = off
}

// Allow is whether op may call the model now: ErrOff while op is off,
// ErrPaused while the day's spend is at the cap, and ErrHourly while op's
// past hour is full. An allowed call counts towards op's hour: one run of
// the op, however many model calls it makes.
func (l *Ledger) Allow(op string) error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.off[op] {
		return ErrOff
	}
	l.roll()
	if l.paused() {
		return ErrPaused
	}
	limit := l.cfg.PerHour[op]
	if limit <= 0 {
		return nil // no hourly cap, so no hour to keep
	}
	now := l.cfg.Now()
	hour := l.hours[op]
	for len(hour) > 0 && !hour[0].After(now.Add(-time.Hour)) {
		hour = hour[1:] // an hour old: out of the window
	}
	if len(hour) >= limit {
		l.hours[op] = hour
		return ErrHourly
	}
	l.hours[op] = append(hour, now)
	return nil
}

// Spendable is whether the day's spend leaves room for another call:
// ErrPaused at the cap. A run's later calls check it, its first Allow, so
// the run counts once in its op's hour (18.1's review, L4).
func (l *Ledger) Spendable() error {
	if l == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll()
	if l.paused() {
		return ErrPaused
	}
	return nil
}

// Record adds one call of op on model, which used u, at the model's price.
// A failed call is recorded too, with what it used, often nothing.
func (l *Ledger) Record(op, model string, u llm.Usage) {
	if l == nil {
		return
	}
	nanos := int64(math.Round(l.cfg.Prices[model].cost(u) * 1e9))
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll()
	l.spent += nanos
	a := l.ops[op]
	if a == nil {
		a = &opAccount{}
		l.ops[op] = a
	}
	a.calls++
	a.input += u.InputTokens
	a.outp += u.OutputTokens
	a.read += u.CacheReadTokens
	a.write += u.CacheWriteTokens
	a.nanos += nanos
}

// cost is what u cost at p, in USD. Input tokens are the uncached ones, as
// the Messages API counts them. A cache price the config doesn't give
// overstates, never understates, the spend against the budget: a read is
// charged at the input price, and a write at twice it, the API's price for
// an hour's cache (18.1's review, L8).
func (p Price) cost(u llm.Usage) float64 {
	read, write := p.CacheRead, p.CacheWrite
	if read == 0 {
		read = p.Input
	}
	if write == 0 {
		write = 2 * p.Input
	}
	return (float64(u.InputTokens)*p.Input + float64(u.OutputTokens)*p.Output +
		float64(u.CacheReadTokens)*read + float64(u.CacheWriteTokens)*write) / 1e6
}

// Report is the ledger's accounts now.
func (l *Ledger) Report() Report {
	if l == nil {
		return Report{LLM: "ok", Ops: map[string]OpReport{}}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.roll()
	r := Report{LLM: "ok", Ops: map[string]OpReport{}}
	if l.paused() {
		r.LLM = "paused-budget"
	}
	for op, a := range l.ops {
		r.Ops[op] = OpReport{
			Calls: a.calls, InputTokens: a.input, OutputTokens: a.outp,
			CacheReadTokens: a.read, CacheWriteTokens: a.write,
			USD: float64(a.nanos) / 1e9,
		}
	}
	return r
}

// roll starts a new day's spend, and each op's accounts, at local midnight:
// status shows them as today's (the phase 4 code review's C7). l.mu is
// held.
func (l *Ledger) roll() {
	if day := l.cfg.Now().In(l.cfg.Location).Format(time.DateOnly); day != l.day {
		l.day, l.spent = day, 0
		clear(l.ops)
	}
}

// paused is whether the day's spend is at the cap. l.mu is held.
func (l *Ledger) paused() bool {
	return l.cfg.DailyUSD > 0 && l.spent >= int64(math.Round(l.cfg.DailyUSD*1e9))
}

// Cached is the result cached for (op, model, key), if it hasn't expired
// (R5.2).
func (l *Ledger) Cached(op, model, key string) (any, bool) {
	if l == nil {
		return nil, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.cache[cacheKey{op, model, key}]
	if !ok || e.expired(l.cfg.Now()) {
		return nil, false
	}
	return e.v, true
}

// Cache keeps v as the result for (op, model, key) until expires; a zero
// expires keeps it as long as the ledger. Expired results are dropped.
func (l *Ledger) Cache(op, model, key string, v any, expires time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.cfg.Now()
	for k, e := range l.cache {
		if e.expired(now) {
			delete(l.cache, k)
		}
	}
	l.cache[cacheKey{op, model, key}] = entry{v, expires}
}

// Extend keeps the live result for (op, model, key) until expires, if that's
// later than it was to expire (F15). A zero expires keeps it as long as the
// ledger. It never revives an expired result, nor shortens a live one.
func (l *Ledger) Extend(op, model, key string, expires time.Time) {
	if l == nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	k := cacheKey{op, model, key}
	e, ok := l.cache[k]
	if !ok || e.expired(l.cfg.Now()) || e.expires.IsZero() {
		return
	}
	if expires.IsZero() || expires.After(e.expires) {
		e.expires = expires
		l.cache[k] = e
	}
}

func (e entry) expired(now time.Time) bool {
	return !e.expires.IsZero() && !now.Before(e.expires)
}
