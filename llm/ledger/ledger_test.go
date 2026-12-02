package ledger_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/kit/llm"
	"github.com/MaverickHQ/llm-bar/llm/ledger"
	"github.com/MaverickHQ/llm-bar/llm/ops"
	"github.com/MaverickHQ/llm-bar/llm/ops/ask"
	"github.com/MaverickHQ/llm-bar/llm/ops/brief"
	"github.com/MaverickHQ/llm-bar/llm/ops/triage"
)

// prices are the example app's [prices] (design §App config, D10): USD per
// million tokens.
var prices = map[string]ledger.Price{
	"claude-opus-5-5":  {Input: 4.00, Output: 20.00, CacheRead: 0.20},
	"claude-haiku-5-5": {Input: 0.10, Output: 0.50},
}

func london(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// clock is a fake clock.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time { return c.now }

func script(t *testing.T, lines string) *fakellm.Fake {
	t.Helper()
	f, err := fakellm.Parse(strings.NewReader(lines))
	if err != nil {
		t.Fatal(err)
	}
	f.Strict(t)
	return f
}

// triageOn is triage on fake, keeping its accounts in led.
func triageOn(fake *fakellm.Fake, led *ledger.Ledger) *triage.Op {
	return triage.New(triage.Config{
		Client: fake, Ledger: led, Model: "claude-opus-5-5", Effort: "low",
		Profile: ops.Profile{Timezone: "Europe/London", Lines: []string{"468"}},
	})
}

// notice is a notice to triage, with its own content key.
func notice(key string, now time.Time) triage.Input {
	return triage.Input{Key: key, Facts: map[string]any{"line": "468"}, Text: "A notice.", Now: now, Expires: now.Add(15 * time.Minute)}
}

const triaged = `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"major","line":"468 diverted"},"usage":{"input_tokens":2000,"output_tokens":100}}`

// TestLedgerDollarsFromPrices checks D10 and N5 (S1-5): after one triage of
// 2,000 input and 100 output tokens on claude-opus-5-5, the report shows
// the call, its tokens, and $0.010: 2,000 × $4.00/M is $0.008, and 100 ×
// $20.00/M is $0.002.
func TestLedgerDollarsFromPrices(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	c := &clock{time.Date(2026, 10, 31, 23, 14, 1, 0, time.UTC)}
	led := ledger.New(ledger.Config{Now: c.Now, Location: london(t), Prices: prices, DailyUSD: 1.00})
	fake := script(t, triaged)

	if _, fb := triageOn(fake, led).Run(context.Background(), notice("k1", c.now)); fb != nil {
		t.Fatalf("triage fell back: %v", fb)
	}

	r := led.Report()
	got := r.Ops["triage"]
	if got.Calls != 1 || got.InputTokens != 2000 || got.OutputTokens != 100 {
		t.Errorf("the report's triage is %+v; want 1 call, 2000 in, 100 out", got)
	}
	if s := fmt.Sprintf("$%.3f", got.USD); s != "$0.010" {
		t.Errorf("the report's triage cost %s (%v); want $0.010", s, got.USD)
	}
	if r.LLM != "ok" {
		t.Errorf("the report's llm is %q; want ok", r.LLM)
	}
}

// TestCacheWritesNeverUnderstated (S1-5, N5, task 18.1's review, L8): with
// no cache_write price, a cache write is charged at twice the input price,
// the Messages API's price for an hour's cache (a 5-minute one is 1.25
// times), so the ledger overstates the spend, never understates it. Worked
// by hand: Opus's $4.00 a million input tokens, so a million written is $8;
// Haiku's $0.10, so $0.20.
func TestCacheWritesNeverUnderstated(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	c := &clock{time.Date(2026, 10, 31, 12, 0, 0, 0, time.UTC)}
	led := ledger.New(ledger.Config{Now: c.Now, Location: london(t), Prices: prices, DailyUSD: 100})
	led.Record("triage", "claude-opus-5-5", llm.Usage{CacheWriteTokens: 1_000_000})
	led.Record("brief", "claude-haiku-5-5", llm.Usage{CacheWriteTokens: 1_000_000})
	r := led.Report()
	if s := fmt.Sprintf("$%.2f", r.Ops["triage"].USD); s != "$8.00" {
		t.Errorf("a million cache-write tokens on Opus cost %s; want $8.00", s)
	}
	if s := fmt.Sprintf("$%.2f", r.Ops["brief"].USD); s != "$0.20" {
		t.Errorf("a million cache-write tokens on Haiku cost %s; want $0.20", s)
	}
}

// TestHourlyCapUsesTemplates checks R8.5 (S1-5): once an op has made
// ops.<op>.per_hour calls in the past hour, it falls back without a call
// until the hour has room; other ops aren't held by its cap, and the
// report still reads ok. Worked by hand, with triage's per_hour at 2:
// calls at 08:00 and 08:10 fill the hour; at 08:20 and 08:59:59 there's no
// room; at 09:00 the 08:00 call is an hour old and leaves it.
func TestHourlyCapUsesTemplates(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	t0 := time.Date(2026, 10, 31, 8, 0, 0, 0, time.UTC)
	c := &clock{t0}
	led := ledger.New(ledger.Config{Now: c.Now, Location: london(t), Prices: prices, DailyUSD: 1.00, PerHour: map[string]int{"triage": 2}})
	fake := script(t, triaged)
	op := triageOn(fake, led)
	briefs := script(t, `{"op":"brief","input_sha256":"*","output":{"lines":["Nothing to report"]}}`)
	briefOp := brief.New(brief.Config{Client: briefs, Ledger: led, Model: "claude-opus-5-5", Effort: "low", Profile: ops.Profile{Timezone: "Europe/London"}})
	ctx := context.Background()

	for i, s := range []struct {
		after time.Duration
		room  bool
		calls int
	}{
		{0, true, 1},
		{10 * time.Minute, true, 2},
		{20 * time.Minute, false, 2},
		{59*time.Minute + 59*time.Second, false, 2},
		{60 * time.Minute, true, 3},
	} {
		c.now = t0.Add(s.after)
		at := c.now.Format("15:04:05")
		_, fb := op.Run(ctx, notice(fmt.Sprintf("k%d", i), c.now))
		switch {
		case s.room && fb != nil:
			t.Errorf("triage at %s: fell back: %v; want a call", at, fb)
		case !s.room && (fb == nil || fb.Reason != ops.ReasonHourly):
			t.Errorf("triage at %s: fallback %v; want an hourly fallback", at, fb)
		}
		if n := len(fake.Calls()); n != s.calls {
			t.Errorf("at %s, fakellm recorded %d triages; want %d", at, n, s.calls)
		}
		if r := led.Report(); r.LLM != "ok" {
			t.Errorf("at %s, the report's llm is %q; want ok", at, r.LLM)
		}
		if i == 2 {
			if _, fb := briefOp.Run(ctx, brief.Input{Now: c.now}); fb != nil {
				t.Errorf("brief at %s, with triage's hour full: fell back: %v; want a call", at, fb)
			}
		}
	}
}

// TestDailyCapPausesUntilMidnight checks R8.4 (S1-5): once the day's spend
// reaches budget.daily_usd, the report reads paused-budget and every op
// falls back without a call, until local midnight. Worked by hand: with a
// cap of $0.02, two triages at $0.010 reach it. The day is 2026-10-24, when
// London is on BST: 22:30 UTC is 23:30 local, and local midnight is 23:00
// UTC, an hour before UTC's.
func TestDailyCapPausesUntilMidnight(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	c := &clock{time.Date(2026, 10, 24, 22, 30, 0, 0, time.UTC)}
	led := ledger.New(ledger.Config{Now: c.Now, Location: london(t), Prices: prices, DailyUSD: 0.02})
	fake := script(t, triaged)
	op := triageOn(fake, led)
	ctx := context.Background()

	for _, key := range []string{"k1", "k2"} {
		if _, fb := op.Run(ctx, notice(key, c.now)); fb != nil {
			t.Fatalf("%s, under the cap: fell back: %v", key, fb)
		}
		c.now = c.now.Add(time.Minute)
	}
	if r := led.Report(); r.LLM != "paused-budget" {
		t.Errorf("at the cap, the report's llm is %q; want paused-budget", r.LLM)
	}

	briefs := script(t, `{"op":"brief","input_sha256":"*","output":{"lines":["Nothing to report"]}}`)
	asks := script(t, `{"op":"ask","input_sha256":"*","output":{"understood":"Here:","lines":["Nothing to report"]}}`)
	profile := ops.Profile{Timezone: "Europe/London"}
	briefOp := brief.New(brief.Config{Client: briefs, Ledger: led, Model: "claude-opus-5-5", Effort: "low", Profile: profile})
	askOp := ask.New(ask.Config{Client: asks, Ledger: led, Model: "claude-opus-5-5", Effort: "medium", Profile: profile})
	for _, when := range []time.Time{c.now, time.Date(2026, 10, 24, 22, 59, 59, 0, time.UTC)} {
		c.now = when
		at := when.Format("15:04:05")
		if _, fb := op.Run(ctx, notice("k-"+at, when)); fb == nil || fb.Reason != ops.ReasonBudget {
			t.Errorf("triage at %s, paused: fallback %v; want a budget fallback", at, fb)
		}
		if _, fb := briefOp.Run(ctx, brief.Input{Now: when}); fb == nil || fb.Reason != ops.ReasonBudget {
			t.Errorf("brief at %s, paused: fallback %v; want a budget fallback", at, fb)
		}
		if _, fb := askOp.Run(ctx, ask.Input{Question: "Anything?", Now: when}); fb == nil || fb.Reason != ops.ReasonBudget {
			t.Errorf("ask at %s, paused: fallback %v; want a budget fallback", at, fb)
		}
		if r := led.Report(); r.LLM != "paused-budget" {
			t.Errorf("at %s, the report's llm is %q; want paused-budget", at, r.LLM)
		}
	}
	if n, b, a := len(fake.Calls()), len(briefs.Calls()), len(asks.Calls()); n != 2 || b != 0 || a != 0 {
		t.Errorf("while paused, the model was called: %d triages, %d briefs, %d asks; want 2, 0, 0", n, b, a)
	}

	c.now = time.Date(2026, 10, 24, 23, 0, 0, 0, time.UTC) // 00:00 on the 25th in London
	if r := led.Report(); r.LLM != "ok" {
		t.Errorf("at local midnight, the report's llm is %q; want ok", r.LLM)
	}
	if _, fb := op.Run(ctx, notice("k5", c.now)); fb != nil {
		t.Errorf("triage at local midnight: fell back: %v", fb)
	}
	if n := len(fake.Calls()); n != 3 {
		t.Errorf("after local midnight, fakellm recorded %d triages; want 3", n)
	}
}

// TestOffOpsUseTemplates checks No AI's path (phase 3's D43, S1-5), the
// daily cap's: an op the ledger has off falls back before any call, with
// the reason off, while an op that isn't off still calls. Setting the ops
// off again, with none, turns them back on, as serve does when a reload
// chooses a provider. Being off isn't the budget: the report's llm stays ok.
// (Added by lane ai's review: serve's e2e tests see that the ledger counts
// no call, but nothing tested SetOff, ErrOff or the reason off themselves.)
func TestOffOpsUseTemplates(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	c := &clock{time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)}
	led := ledger.New(ledger.Config{Now: c.Now, Location: london(t), Prices: prices, DailyUSD: 1.00})
	fake := script(t, triaged)
	op := triageOn(fake, led)
	briefs := script(t, `{"op":"brief","input_sha256":"*","output":{"lines":["Nothing to report"]}}`)
	briefOp := brief.New(brief.Config{Client: briefs, Ledger: led, Model: "claude-opus-5-5", Effort: "low", Profile: ops.Profile{Timezone: "Europe/London"}})
	ctx := context.Background()

	led.SetOff("triage")
	if _, fb := op.Run(ctx, notice("k1", c.now)); fb == nil || fb.Reason != ops.ReasonOff {
		t.Errorf("triage, off: fallback %v; want an off fallback", fb)
	}
	if n := len(fake.Calls()); n != 0 {
		t.Errorf("triage, off: fakellm recorded %d triages; want none", n)
	}
	if _, fb := briefOp.Run(ctx, brief.Input{Now: c.now}); fb != nil {
		t.Errorf("brief, with triage alone off: fell back: %v; want a call", fb)
	}
	if r := led.Report(); r.LLM != "ok" {
		t.Errorf("with triage off, the report's llm is %q; want ok", r.LLM)
	}

	led.SetOff()
	if _, fb := op.Run(ctx, notice("k2", c.now)); fb != nil {
		t.Errorf("triage, on again: fell back: %v; want a call", fb)
	}
	if n := len(fake.Calls()); n != 1 {
		t.Errorf("triage, on again: fakellm recorded %d triages; want 1", n)
	}
}
