package ledger_test

import (
	"context"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/llm/ledger"
)

// TestOpAccountsAreTodays (the phase 4 code review's C7): status shows each
// op's calls and dollars as today's (ctl.OpSpend), so they start again at
// local midnight, as the day's spend does. One triage at 23:30 in London
// (2026-10-24, BST: 22:30 UTC) is $0.010; at local midnight (23:00 UTC)
// the report shows no triage, and one more after it shows one call and
// $0.010 again.
func TestOpAccountsAreTodays(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	c := &clock{time.Date(2026, 10, 24, 22, 30, 0, 0, time.UTC)}
	led := ledger.New(ledger.Config{Now: c.Now, Location: london(t), Prices: prices})
	fake := script(t, triaged)
	op := triageOn(fake, led)

	if _, fb := op.Run(context.Background(), notice("k1", c.now)); fb != nil {
		t.Fatalf("triage: fell back: %v", fb)
	}
	if r := led.Report().Ops["triage"]; r.Calls != 1 || r.USD < 0.0099 || r.USD > 0.0101 {
		t.Fatalf("before midnight: %+v; want 1 call, $0.010", r)
	}

	c.now = time.Date(2026, 10, 24, 23, 0, 0, 0, time.UTC) // 00:00 on the 25th in London
	if r := led.Report().Ops["triage"]; r.Calls != 0 || r.InputTokens != 0 || r.OutputTokens != 0 || r.USD != 0 {
		t.Errorf("at local midnight, triage's accounts are %+v; want none: they're today's", r)
	}
	if _, fb := op.Run(context.Background(), notice("k2", c.now)); fb != nil {
		t.Fatalf("triage after midnight: fell back: %v", fb)
	}
	if r := led.Report().Ops["triage"]; r.Calls != 1 || r.USD < 0.0099 || r.USD > 0.0101 {
		t.Errorf("after midnight, one triage: %+v; want 1 call, $0.010", r)
	}
}
