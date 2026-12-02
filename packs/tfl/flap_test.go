package tfl_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/pipeline"
	"github.com/MaverickHQ/llm-bar/core/proc"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/agents"
	"github.com/MaverickHQ/llm-bar/packs/tfl"
	"github.com/MaverickHQ/llm-bar/packs/weather"
)

// fixedClock is the pipeline's clock, set by the test.
type fixedClock struct{ now time.Time }

func (c *fixedClock) Now() time.Time { return c.now }

// TestOneToneForABusThatFlaps (S1-4, through the pipeline and its router,
// with the real leave_by; R3.2, R4.4, ADR 0020's decision 4, task 17.4d):
// the bus of TestLeaveNowOncePerBus, its prediction flapping, gives one
// interrupt with a tone, and then no other tone for that vehicle. The
// policy, windows, quiet hours and tone cap are the example app's
// (apps/travel-bar/llm-bar.toml): an arrival with leave_now, not
// unreliable, inside the commute window (Mon–Fri 07:30–09:00, London) is an
// interrupt. The polls are at 08:00 on Monday 2 November, inside it and
// outside the quiet hours, with W 5 min and M 1 min:
//   - T − now 7:10, leave in 1: show;
//   - 5:10, leave now: an interrupt, with the tone;
//   - 6:50 and 7:40, still leave now, due 6 and due 7: interrupts, with no
//     tone, though their lines change;
//   - 4:50, missed: show.
func TestOneToneForABusThatFlaps(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	reg := &kit.Registry{}
	for _, register := range []func(*kit.Registry){proc.Register, tfl.Register, weather.Register, agents.Register} {
		register(reg)
	}
	a, problems := config.Load("../../apps/travel-bar/llm-bar.toml", "", "", config.WithRegistry(reg))
	if len(problems) > 0 {
		t.Fatalf("the example app: %v", problems)
	}
	leaveBy := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "5m", "margin": "1m"})
	start := clock(t, "08:00:00")
	clk := &fixedClock{now: start}
	p, err := pipeline.New(pipeline.App{
		Registry:        reg,
		Processors:      []pipeline.Processor{{From: "arrivals", Processor: leaveBy}},
		Policy:          a.Policy,
		Windows:         a.Profile.Windows,
		Location:        a.Profile.Location,
		QuietHours:      a.Profile.QuietHours,
		MaxTonesPerHour: a.MaxTonesPerHour,
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	for i, tc := range []struct {
		ahead time.Duration // T − now
		class kit.Class
		tone  bool
	}{
		{7*time.Minute + 10*time.Second, kit.Show, false},
		{5*time.Minute + 10*time.Second, kit.Interrupt, true},
		{6*time.Minute + 50*time.Second, kit.Interrupt, false},
		{7*time.Minute + 40*time.Second, kit.Interrupt, false},
		{4*time.Minute + 50*time.Second, kit.Show, false},
	} {
		clk.now = start.Add(time.Duration(i) * 30 * time.Second)
		s := arrival(t, "LTZ1294", clk.now.Add(tc.ahead).Format(time.TimeOnly), int64(tc.ahead/time.Second))
		s.At = clk.now
		outs, err := p.Feed(context.Background(), pipeline.Event{Signal: &s})
		if err != nil {
			t.Fatal(err)
		}
		var card *kit.Card
		for _, o := range outs {
			if o.Card != nil && o.Card.ID == s.Key {
				card = o.Card
			}
		}
		if card == nil {
			t.Fatalf("poll %d, T − now %v: no card for %s in %+v", i+1, tc.ahead, s.Key, outs)
		}
		if card.Class != tc.class || (card.Tone != "") != tc.tone {
			t.Errorf("poll %d, T − now %v: %q went out as %v with tone %q; want %v, tone %v", i+1, tc.ahead, card.Lines, card.Class, card.Tone, tc.class, tc.tone)
		}
	}
}

// TestNoToneForAReappearingGhost (S1-4, through the pipeline with the
// example app's own processors, in the app's order; R3.3, task 18.1's review,
// P1): a bus that leaves the feed for a poll and comes back at leave in 0 is
// a ghost, so it raises no leave now and no tone, though ghost marks it at
// the very poll it comes back. The app's walk is 4 min and its margin 1 min;
// the polls are at 08:00 on Monday 2 November, inside the commute window:
//   - 08:00:00, T − now 6:10, leave in 1: show;
//   - 08:00:30, a poll without it (another 453, 20 min off);
//   - 08:01:00, back, T − now 5:50, leave in 0: ghost marks it, so show,
//     with no tone.
func TestNoToneForAReappearingGhost(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	reg := &kit.Registry{}
	for _, register := range []func(*kit.Registry){proc.Register, tfl.Register, weather.Register, agents.Register} {
		register(reg)
	}
	a, problems := config.Load("../../apps/travel-bar/llm-bar.toml", "", "", config.WithRegistry(reg))
	if len(problems) > 0 {
		t.Fatalf("the example app: %v", problems)
	}
	var procs []pipeline.Processor
	for _, pr := range a.Processors {
		f, ok := reg.Processor(pr.Use)
		if !ok {
			t.Fatalf("the app's processor %s isn't registered", pr.Use)
		}
		made, err := f(pr.Params)
		if err != nil {
			t.Fatalf("%s: %v", pr.Use, err)
		}
		from, _ := pr.Params.String("from")
		procs = append(procs, pipeline.Processor{From: from, Processor: made})
	}
	start := clock(t, "08:00:00")
	clk := &fixedClock{now: start}
	p, err := pipeline.New(pipeline.App{
		Registry: reg, Processors: procs, Policy: a.Policy, Windows: a.Profile.Windows,
		Location: a.Profile.Location, QuietHours: a.Profile.QuietHours, MaxTonesPerHour: a.MaxTonesPerHour,
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	feed := func(s kit.Signal) []pipeline.Out {
		t.Helper()
		s.At = clk.now
		outs, err := p.Feed(context.Background(), pipeline.Event{Signal: &s})
		if err != nil {
			t.Fatal(err)
		}
		return outs
	}
	// The example app has places (phase 2's R10), so its board's rows go out
	// at each poll's end, its tfl.poll signal, keyed by their place on the
	// board (ADR 0012): the 453's is tfl:row:1.
	polled := kit.Signal{Source: "arrivals", Kind: "tfl.poll", Key: "tfl:poll:" + stop, Sensitivity: kit.Public}
	other := arrival(t, "LTZ9999", "08:20:00", 1200)
	var outs []pipeline.Out
	outs = append(outs, feed(arrival(t, "LTZ1294", "08:06:10", 370))...)
	outs = append(outs, feed(other)...)
	outs = append(outs, feed(polled)...)
	clk.now = start.Add(30 * time.Second)
	other.Facts["timeToStation"] = int64(1170)
	outs = append(outs, feed(other)...)
	outs = append(outs, feed(polled)...)
	clk.now = start.Add(time.Minute)
	back := feed(arrival(t, "LTZ1294", "08:06:50", 350))
	back = append(back, feed(polled)...)
	outs = append(outs, back...)
	for _, o := range outs {
		if o.Card != nil && o.Card.Tone != "" {
			t.Errorf("%s went out as %v with tone %q (%q); want no tone for a ghost", o.Card.ID, o.Card.Class, o.Card.Tone, o.Card.Lines)
		}
	}
	shown := false
	for _, o := range back {
		shown = shown || (o.Card != nil && o.Card.ID == "tfl:row:1" && strings.HasSuffix(o.Card.Lines[0], "due 5") && o.Card.Class == kit.Show)
	}
	if !shown {
		t.Errorf("the bus back at 08:01 gave %+v; want its card, as show", back)
	}
}
