package router

import (
	"fmt"
	"strings"
	"time"
)

// A Window is a profile's named period, such as the weekday commute, or its
// quiet hours: a span of local time on some days of the week.
type Window struct {
	// Days are the days the window opens on, by time.Weekday.
	Days [7]bool
	// From and To are since local midnight. When To is before From, the
	// window runs past midnight into the next day.
	From, To time.Duration
}

var dayNames = map[string]time.Weekday{
	"sun": time.Sunday, "mon": time.Monday, "tue": time.Tuesday, "wed": time.Wednesday,
	"thu": time.Thursday, "fri": time.Friday, "sat": time.Saturday,
}

// ParseWindow reads a window as the profile writes it: days such as
// "Mon-Fri", "Sat,Sun" or "" for every day, and at such as "07:30-09:00" or
// "22:30-06:45".
func ParseWindow(days, at string) (Window, error) {
	var w Window
	if strings.TrimSpace(days) == "" {
		for d := range w.Days {
			w.Days[d] = true
		}
	}
	for item := range strings.SplitSeq(days, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		first, last, isRange := strings.Cut(item, "-")
		a, ok := dayNames[strings.ToLower(strings.TrimSpace(first))]
		b := a
		if isRange {
			var okB bool
			b, okB = dayNames[strings.ToLower(strings.TrimSpace(last))]
			ok = ok && okB
		}
		if !ok {
			return w, fmt.Errorf("days %q: %q isn't a day such as Mon or a range such as Mon-Fri", days, item)
		}
		for d := a; ; d = (d + 1) % 7 {
			w.Days[d] = true
			if d == b {
				break
			}
		}
	}

	from, to, ok := strings.Cut(at, "-")
	var err error
	if ok {
		if w.From, err = clock(from); err == nil {
			w.To, err = clock(to)
		}
	}
	if !ok || err != nil || w.From == w.To {
		return w, fmt.Errorf("at %q: want a span of local time such as 07:30-09:00", at)
	}
	return w, nil
}

// sinceMidnight is t's wall clock, in its location, as a duration: on a day
// the clocks change, not the time that has passed since midnight, which is
// an hour more or less (18.1's review, C7).
func sinceMidnight(t time.Time) time.Duration {
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute +
		time.Duration(t.Second())*time.Second + time.Duration(t.Nanosecond())
}

// clock reads "HH:MM" as the time since midnight.
func clock(s string) (time.Duration, error) {
	t, err := time.Parse("15:04", strings.TrimSpace(s))
	if err != nil {
		return 0, err
	}
	return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute, nil
}

// Open is whether the window is open at t, read in t's location.
func (w Window) Open(t time.Time) bool {
	since := sinceMidnight(t)
	day := t.Weekday()
	if w.From < w.To {
		return w.Days[day] && since >= w.From && since < w.To
	}
	return (w.Days[day] && since >= w.From) || (w.Days[(day+6)%7] && since < w.To)
}
