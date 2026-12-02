package schedule_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/source/schedule"
	"github.com/MaverickHQ/llm-bar/source/sourcetest"
)

// emitted records what a source emits.
type emitted struct {
	mu   sync.Mutex
	sigs []kit.Signal
}

func (e *emitted) emit(s kit.Signal) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.sigs = append(e.sigs, s)
}

func (e *emitted) all() []kit.Signal {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]kit.Signal(nil), e.sigs...)
}

// start makes a schedule source on clk and runs it until the test ends.
func start(t *testing.T, c schedule.Config) *emitted {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	src, err := schedule.New(c)
	if err != nil {
		t.Fatalf("schedule.New: %v", err)
	}
	if src.Name() != c.Name {
		t.Errorf("Name() = %q; want %q", src.Name(), c.Name)
	}
	e := &emitted{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- src.Run(ctx, e.emit) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Run didn't return within 5 s of its context ending")
		}
	})
	return e
}

// stepUntil advances clk 5 min at a time until it reads end. After a step
// that fires a timer, it lets the source settle until it waits again, so it
// doesn't presume how the source times its waits.
func stepUntil(t *testing.T, clk *sourcetest.Clock, end time.Time) {
	t.Helper()
	clk.Wait(t) // the source is waiting
	for clk.Now().Before(end) {
		for range clk.Advance(5 * time.Minute) {
			clk.Wait(t)
		}
	}
}

func london(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// firedAt checks that the source fired exactly at want, in order, each
// signal stamped with its time and the app's name for the source.
func firedAt(t *testing.T, e *emitted, name string, want ...time.Time) {
	t.Helper()
	got := e.all()
	var at []string
	for _, s := range got {
		at = append(at, s.At.UTC().Format(time.RFC3339))
	}
	var wantAt []string
	for _, w := range want {
		wantAt = append(wantAt, w.UTC().Format(time.RFC3339))
	}
	if len(got) != len(want) {
		t.Fatalf("the source fired at %v; want %v", at, wantAt)
	}
	for i, s := range got {
		if !s.At.Equal(want[i]) || s.Source != name {
			t.Errorf("fire %d is at %s from %q; want %s from %q", i, at[i], s.Source, wantAt[i], name)
		}
	}
}

// TestScheduleFiresOnDays (S1-2, R2.7): a Mon-Fri 07:35 schedule in
// Europe/London, run from Saturday 7 November 2026 00:00 GMT to Monday 9
// November 12:00, fires once, at 07:35 on the Monday, and not on the Saturday
// (nor the Sunday).
func TestScheduleFiresOnDays(t *testing.T) {
	clk := sourcetest.NewClock(time.Date(2026, 11, 7, 0, 0, 0, 0, time.UTC)) // Sat 00:00 GMT
	e := start(t, schedule.Config{
		Name: "morning", Kind: "test.morning", At: []string{"07:35"}, Days: "Mon-Fri",
		Location: london(t), Clock: clk,
	})

	stepUntil(t, clk, time.Date(2026, 11, 9, 12, 0, 0, 0, time.UTC)) // Mon 12:00 GMT
	firedAt(t, e, "morning", time.Date(2026, 11, 9, 7, 35, 0, 0, time.UTC))
}

// TestScheduleFiresAfterSleep (S1-2, F7): a daily 07:35 schedule in
// Europe/London, waiting at 07:00 GMT on Monday 9 November 2026, sleeps (the
// Mac's lid shut) until 07:50, so its timers count none of that time. Within
// 60 s of waking it fires the 07:35 it slept through, once, and then 07:35 on
// the Tuesday.
func TestScheduleFiresAfterSleep(t *testing.T) {
	clk := sourcetest.NewClock(time.Date(2026, 11, 9, 7, 0, 0, 0, time.UTC)) // Mon 07:00 GMT
	e := start(t, schedule.Config{
		Name: "morning", Kind: "test.morning", At: []string{"07:35"},
		Location: london(t), Clock: clk,
	})
	clk.Wait(t) // the source is waiting

	clk.Sleep(50 * time.Minute) // wakes at 07:50
	for i := 0; i < 6 && len(e.all()) == 0; i++ {
		for range clk.Advance(10 * time.Second) {
			clk.Wait(t)
		}
	}
	firedAt(t, e, "morning", time.Date(2026, 11, 9, 7, 35, 0, 0, time.UTC))

	for end := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC); clk.Now().Before(end); { // Tue 12:00 GMT
		for range clk.Advance(5 * time.Minute) {
			clk.Wait(t)
		}
	}
	firedAt(t, e, "morning",
		time.Date(2026, 11, 9, 7, 35, 0, 0, time.UTC),
		time.Date(2026, 11, 10, 7, 35, 0, 0, time.UTC))
}

// TestScheduleAcrossDST (S1-2, R2.7): a daily 07:35 schedule in
// Europe/London fires once at 07:35 local on each day either side of the
// clock change, and on the change day itself. British Summer Time (UTC+1)
// ends at 01:00 UTC on Sunday 25 October 2026, so 07:35 local is 06:35 UTC
// on Saturday the 24th, and 07:35 UTC on the 25th and on Monday the 26th.
func TestScheduleAcrossDST(t *testing.T) {
	clk := sourcetest.NewClock(time.Date(2026, 10, 23, 11, 0, 0, 0, time.UTC)) // Fri 12:00 BST
	e := start(t, schedule.Config{
		Name: "morning", Kind: "test.morning", At: []string{"07:35"}, Days: "Mon-Sun",
		Location: london(t), Clock: clk,
	})

	stepUntil(t, clk, time.Date(2026, 10, 27, 0, 0, 0, 0, time.UTC)) // Tue 00:00 GMT
	firedAt(t, e, "morning",
		time.Date(2026, 10, 24, 6, 35, 0, 0, time.UTC), // Sat 07:35 BST
		time.Date(2026, 10, 25, 7, 35, 0, 0, time.UTC), // Sun 07:35 GMT
		time.Date(2026, 10, 26, 7, 35, 0, 0, time.UTC), // Mon 07:35 GMT
	)
}
