// Package schedule is the schedule source kind (R2.7): a source that fires
// at configured local times on configured days.
package schedule

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// Clock is the time a schedule source runs on: the real one in serve, a fake
// in tests.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// Config is one schedule source.
type Config struct {
	// Name is the app's name for the source.
	Name string
	// Kind is the name its signals carry, "<pack>.<kind>".
	Kind string
	// At are the local times it fires at, "HH:MM".
	At []string
	// Days are the days it fires on: days and ranges of days, separated by
	// commas, such as "Mon-Fri" or "Sat,Sun". "" is every day.
	Days string
	// Location is the profile's timezone.
	Location *time.Location
	Clock    Clock
}

type source struct {
	c    Config
	at   []wallTime
	days [7]bool // by time.Weekday
}

// A wallTime is a local time of day. It's kept as hours and minutes, not as a
// duration after midnight, because a day with a clock change isn't 24 h.
type wallTime struct{ hour, min int }

// New makes a schedule source. Its error names the field that's wrong.
func New(c Config) (kit.Source, error) {
	s := &source{c: c}
	if len(c.At) == 0 {
		return nil, &kit.FieldError{Field: "at", Err: kit.ErrMissing}
	}
	for _, a := range c.At {
		t, err := time.Parse("15:04", a)
		if err != nil {
			return nil, &kit.FieldError{Field: "at", Err: fmt.Errorf("want a local time such as \"07:35\": %q", a)}
		}
		s.at = append(s.at, wallTime{t.Hour(), t.Minute()})
	}
	days, err := parseDays(c.Days)
	if err != nil {
		return nil, &kit.FieldError{Field: "days", Err: err}
	}
	s.days = days
	return s, nil
}

var dayNames = [7]string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"}

func parseDay(name string) (time.Weekday, error) {
	for d, n := range dayNames {
		if strings.EqualFold(strings.TrimSpace(name), n) {
			return time.Weekday(d), nil
		}
	}
	return 0, fmt.Errorf("want days such as \"Mon-Fri\" or \"Sat,Sun\": %q", name)
}

// parseDays reads days and ranges of days, such as "Mon-Fri" or "Sat,Sun". A
// range may wrap, as "Fri-Mon". "" is every day.
func parseDays(s string) ([7]bool, error) {
	var days [7]bool
	if strings.TrimSpace(s) == "" {
		return [7]bool{true, true, true, true, true, true, true}, nil
	}
	for _, part := range strings.Split(s, ",") {
		from, to, isRange := strings.Cut(part, "-")
		first, err := parseDay(from)
		if err != nil {
			return days, err
		}
		last := first
		if isRange {
			if last, err = parseDay(to); err != nil {
				return days, err
			}
		}
		for d := first; ; d = (d + 1) % 7 {
			days[d] = true
			if d == last {
				break
			}
		}
	}
	return days, nil
}

func (s *source) Name() string { return s.c.Name }

// wakeEvery is the longest a schedule waits before it reads the clock again.
// A timer counts only time awake, so a day-long one would fire late by
// however long the Mac slept; waking this often and comparing the wall clock
// fires within this long of waking (F7).
const wakeEvery = 30 * time.Second

// Run fires at each of the configured times on the configured days, until
// ctx is done.
func (s *source) Run(ctx context.Context, emit func(kit.Signal)) error {
	last := s.c.Clock.Now()
	for {
		next := s.next(last)
		if wait := next.Sub(s.c.Clock.Now()); wait > 0 {
			select {
			case <-ctx.Done():
				return nil
			case <-s.c.Clock.After(min(wait, wakeEvery)):
			}
			if s.c.Clock.Now().Before(next) {
				continue
			}
		}
		emit(kit.Signal{
			Source: s.c.Name, Kind: s.c.Kind, At: next,
			Key: s.c.Name + ":" + next.In(s.c.Location).Format("2006-01-02T15:04"),
		})
		// After a late wake (the Mac asleep), skip the times it slept through.
		last = next
		if now := s.c.Clock.Now(); now.After(last) {
			last = now
		}
	}
}

// next is the first configured time after t.
func (s *source) next(t time.Time) time.Time {
	local := t.In(s.c.Location)
	var best time.Time
	for i := 0; i <= 7; i++ {
		day := time.Date(local.Year(), local.Month(), local.Day()+i, 12, 0, 0, 0, s.c.Location)
		if !s.days[day.Weekday()] {
			continue
		}
		for _, at := range s.at {
			f := time.Date(day.Year(), day.Month(), day.Day(), at.hour, at.min, 0, 0, s.c.Location)
			if f.After(t) && (best.IsZero() || f.Before(best)) {
				best = f
			}
		}
		if !best.IsZero() {
			return best
		}
	}
	return best
}
