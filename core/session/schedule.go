package session

import (
	"fmt"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/core/router"
	"github.com/MaverickHQ/llm-bar/kit"
)

// A Slot is one of the profile's [[sessions]] (R1.7): the days a session
// starts on, its local start time, and its length.
type Slot struct {
	// Days are by time.Weekday.
	Days [7]bool
	// At is the start, since local midnight.
	At  time.Duration
	For time.Duration
}

// ParseSlot reads one [[sessions]] entry: days such as "Tue,Thu" or
// "Mon-Fri" ("" or none is every day), at "HH:MM", and for, a duration such
// as "90m". Its errors are *kit.FieldError, naming the field.
func ParseSlot(p kit.Params) (Slot, error) {
	var s Slot
	days := ""
	if p.Has("days") {
		var err error
		if days, err = p.String("days"); err != nil {
			return s, err
		}
	}
	at, err := p.String("at")
	if err != nil {
		return s, err
	}
	start, err := time.Parse("15:04", strings.TrimSpace(at))
	if err != nil {
		return s, &kit.FieldError{Field: "at", Err: fmt.Errorf("want a local time such as \"07:30\": %q", at)}
	}
	if s.For, err = p.Duration("for"); err != nil {
		return s, err
	}
	if s.For <= 0 {
		return s, &kit.FieldError{Field: "for", Err: fmt.Errorf("want more than 0, got %v", s.For)}
	}
	s.At = time.Duration(start.Hour())*time.Hour + time.Duration(start.Minute())*time.Minute
	// The days are a window's, as the profile's windows write them.
	w, err := router.ParseWindow(days, "00:00-00:01")
	if err != nil {
		return s, &kit.FieldError{Field: "days", Err: err}
	}
	s.Days = w.Days
	return s, nil
}

// schedule starts a session for each scheduled start that has come since
// the last look and whose slot still runs, as if on had run then; a session
// already running is extended to the slot's end instead, but never past Max
// from its start (R1.7). s.mu is held.
func (s *Session) schedule() {
	now := s.now()
	defer func() { s.last = now }()
	if len(s.cfg.Schedule) == 0 {
		return
	}
	local := now.In(s.location())
	for back := 1; back >= 0; back-- { // yesterday's slot may run past midnight
		for _, slot := range s.cfg.Schedule {
			start := slot.startOn(local, -back)
			if !slot.Days[start.Weekday()] || !start.After(s.last) || start.After(now) || !now.Before(start.Add(slot.For)) {
				continue
			}
			s.begin(start, start.Add(slot.For))
		}
	}
}

// Next is the start of the next planned session after now, from the
// schedule, in its timezone, and whether one is planned in the coming week
// (phase 2's R7.8: the off screen shows it).
func (s *Session) Next(now time.Time) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	local := now.In(s.location())
	var next time.Time
	for ahead := 0; ahead <= 7; ahead++ {
		for _, slot := range s.cfg.Schedule {
			start := slot.startOn(local, ahead)
			if slot.Days[start.Weekday()] && start.After(now) && (next.IsZero() || start.Before(next)) {
				next = start
			}
		}
	}
	return next, !next.IsZero()
}

// location is the schedule's timezone: the profile's, or UTC. s.mu is held.
func (s *Session) location() *time.Location {
	if s.cfg.Location == nil {
		return time.UTC
	}
	return s.cfg.Location
}

// startOn is the slot's start on the day days after local's, in local's
// timezone, whether or not the slot is planned on that day. schedule and
// Next both find a start this way, so the off screen's next session is the
// one the schedule starts.
func (slot Slot) startOn(local time.Time, days int) time.Time {
	return time.Date(local.Year(), local.Month(), local.Day()+days,
		int(slot.At/time.Hour), int(slot.At%time.Hour/time.Minute), 0, 0, local.Location())
}

// begin starts a session from start until ends, or extends the running one
// to ends, never past Max from its start. s.mu is held.
func (s *Session) begin(start, ends time.Time) {
	if s.on() {
		if ends.After(s.ends) {
			s.ends = ends
		}
	} else {
		s.started, s.ends, s.muted = start, ends, false
		s.change()
	}
	if limit := s.started.Add(s.cfg.Max); s.ends.After(limit) {
		s.ends = limit
	}
	s.save()
}
