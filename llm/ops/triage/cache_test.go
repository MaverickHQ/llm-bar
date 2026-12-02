package triage_test

import (
	"context"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/llm/ledger"
	"github.com/MaverickHQ/llm-bar/llm/ops"
	"github.com/MaverickHQ/llm-bar/llm/ops/triage"
)

// TestTriageCacheKnowsTheProfile (the phase 4 code review's C4): a reload
// keeps the ledger and its cache, so a judgement cached for one profile
// mustn't stand for another, nor for the same notice with other facts. The
// same notice, under the owner's old stop and then a new one, is triaged
// twice; under the new stop again, it's a hit.
func TestTriageCacheKnowsTheProfile(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	d := recordedDisruption(t, 2)
	led := ledger.New(ledger.Config{Now: func() time.Time { return at }})
	fake := script(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"minor","line":"468 diverted"}}`)
	opAt := func(stop string) *triage.Op {
		return triage.New(triage.Config{
			Client: fake, Ledger: led, Model: "claude-opus-5-5", Effort: "low",
			Profile: ops.Profile{Timezone: "Europe/London", Lines: []string{"468"}, Stop: stop, Direction: "towards West Croydon"},
		})
	}
	run := func(op *triage.Op, in triage.Input) {
		in.Now, in.Expires = at, at.Add(15*time.Minute)
		if _, fb := op.Run(context.Background(), in); fb != nil {
			t.Fatalf("fallback %v", fb)
		}
	}

	run(opAt("Swan & Sugar Loaf"), notice(d))
	run(opAt("Victoria"), notice(d))
	if n := len(fake.Calls()); n != 2 {
		t.Errorf("the same notice under two profiles made %d calls; want 2: the first profile's judgement was reused", n)
	}
	run(opAt("Victoria"), notice(d))
	if n := len(fake.Calls()); n != 2 {
		t.Errorf("the same notice under the same profile again made %d calls in all; want 2 (a hit)", n)
	}

	other := notice(d)
	other.Facts["category"] = "PlannedWork"
	run(opAt("Victoria"), other)
	if n := len(fake.Calls()); n != 3 {
		t.Errorf("the same key with other facts made %d calls in all; want 3", n)
	}
}

// TestTouchedNoticeIsTriagedOnce (the phase 4 code review's C33): a source
// touches a standing notice (a new lastUpdate, and sometimes created)
// without changing what it says, and keeps its content key for that.
// Triage mustn't be asked again at the next poll: once for each distinct
// content key (phase 1's R5.1 and R5.2).
func TestTouchedNoticeIsTriagedOnce(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	d := recordedDisruption(t, 2)
	led := ledger.New(ledger.Config{Now: func() time.Time { return at }})
	fake := script(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"minor","line":"468 diverted"}}`)
	op := triage.New(triage.Config{
		Client: fake, Ledger: led, Model: "claude-opus-5-5", Effort: "low",
		Profile: ops.Profile{Timezone: "Europe/London", Lines: []string{"468"}, Stop: "Swan & Sugar Loaf", Direction: "towards West Croydon"},
	})
	run := func(in triage.Input) {
		in.Now, in.Expires = at, at.Add(15*time.Minute)
		if _, fb := op.Run(context.Background(), in); fb != nil {
			t.Fatalf("fallback %v", fb)
		}
	}

	run(notice(d))
	touched := notice(d)
	touched.Facts["lastUpdate"] = "2026-10-31T23:30:00Z"
	run(touched)
	if n := len(fake.Calls()); n != 1 {
		t.Errorf("the notice again with only a new lastUpdate made %d calls in all; want 1 (a hit)", n)
	}
	touched = notice(d)
	touched.Facts["lastUpdate"] = "2026-10-31T23:45:00Z"
	touched.Facts["created"] = "2026-10-31T23:44:00Z"
	run(touched)
	if n := len(fake.Calls()); n != 1 {
		t.Errorf("the notice again with a new lastUpdate and created made %d calls in all; want 1 (a hit)", n)
	}
}
