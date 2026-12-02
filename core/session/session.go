// Package session is the app's session (phase 2's R1, design D15): an app
// with a [session] is off unless a session is running, and a session ends by
// itself. While it's off, nothing polls, no op calls the LLM and no tone
// plays, and the pager shows the app's off card, the session controls'
// (packs/session).
//
// A Session is the kit.Session that the pipeline and packs see, and the gate
// its poll sources wait at. It's safe to use from any goroutine.
package session

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// Config is the app's [session] (design §App config additions).
type Config struct {
	// Default is a session's length when on doesn't give one, and Max the
	// longest a session may run, from its start.
	Default, Max time.Duration
	// Step is what an extension adds (R1.6).
	Step time.Duration
	// Choices are the lengths the off card offers (R3.1).
	Choices []time.Duration
	// Schedule is the profile's [[sessions]], read in Location (nil is
	// UTC), the profile's timezone (R1.7).
	Schedule []Slot
	Location *time.Location
}

// DefaultChoices are the lengths the off card offers when [session] gives
// no choices: 30 min, 1 h, 90 min and 2 h (R3.1).
var DefaultChoices = []time.Duration{30 * time.Minute, time.Hour, 90 * time.Minute, 2 * time.Hour}

// ParseConfig reads an app's [session] table: default, max and step, which
// it must set, and choices, which it may. Its errors are *kit.FieldError,
// naming the field.
func ParseConfig(p kit.Params) (Config, error) {
	var c Config
	var err error
	if c.Default, err = p.Duration("default"); err != nil {
		return c, err
	}
	if c.Max, err = p.Duration("max"); err != nil {
		return c, err
	}
	if c.Step, err = p.Duration("step"); err != nil {
		return c, err
	}
	if !p.Has("choices") {
		c.Choices = slices.Clone(DefaultChoices)
		return c, nil
	}
	choices, err := p.Strings("choices")
	if err != nil {
		return c, err
	}
	for i, s := range choices {
		d, err := time.ParseDuration(s)
		if err != nil || d <= 0 {
			return c, &kit.FieldError{Field: "choices", Err: fmt.Errorf("[%d]: want a duration such as \"90m\": %q", i, s)}
		}
		c.Choices = append(c.Choices, d)
	}
	return c, nil
}

// A Session holds the app's session: whether one is running, from when and
// until when, and whether it's muted.
type Session struct {
	cfg Config
	now func() time.Time

	mu            sync.Mutex
	started, ends time.Time // zero while none has run
	muted         bool
	// okEnds is the end whose warning the owner has said OK to (WarnOK).
	okEnds time.Time
	// changed is closed, and replaced, when a session starts or ends.
	changed chan struct{}
	// last is when the schedule was last looked at: zero at first, so a
	// slot already running when serve starts is started.
	last time.Time
	// path is the file the session is kept in, "" if none, and report gets
	// an error saving it (Keep).
	path   string
	report func(error)
}

var _ kit.Session = (*Session)(nil)

// New is an app's session, configured by cfg, on the clock now. It's off
// until one starts.
func New(cfg Config, now func() time.Time) *Session {
	return &Session{cfg: cfg, now: now, changed: make(chan struct{})}
}

// Config is the session's config.
func (s *Session) Config() Config {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cfg
}

// SetConfig makes cfg the session's config, as serve does when a reload
// changes the app or the profile (phase 2's R12.9, ADR 0021's decision 8).
// A running session runs on to its end. The next one starts with cfg's
// lengths, and cfg's schedule runs from the last look, in cfg's timezone.
func (s *Session) SetConfig(cfg Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
}

// Start starts a session of length d from now, or of Default if d is 0, in
// place of any that's running (R1.2). It refuses one longer than Max.
func (s *Session) Start(d time.Duration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d == 0 {
		d = s.cfg.Default
	}
	if d > s.cfg.Max {
		return fmt.Errorf("a session of %v is longer than session.max, %v", d, s.cfg.Max)
	}
	was := s.look()
	s.started = s.now()
	s.ends, s.muted, s.okEnds = s.started.Add(d), false, time.Time{}
	if !was {
		s.change()
	}
	s.save()
	return nil
}

// Extend adds Step to the running session, but never past Max from its
// start (R1.6). It's an error while no session runs.
func (s *Session) Extend() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.look() {
		return errors.New("no session is running")
	}
	s.ends = s.ends.Add(s.cfg.Step)
	if limit := s.started.Add(s.cfg.Max); s.ends.After(limit) {
		s.ends = limit
	}
	s.save()
	return nil
}

// SetMuted mutes or unmutes the running session's tones (R3.2): muted, they
// stay so until it ends. It's an error while no session runs.
func (s *Session) SetMuted(muted bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.look() {
		return errors.New("no session is running")
	}
	s.muted = muted
	s.save()
	return nil
}

// End ends the running session now, if there is one (R1.2).
func (s *Session) End() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.look() {
		return
	}
	s.ends, s.muted = s.now(), false
	s.change()
	s.save()
}

// change wakes what waits on the session's state. s.mu is held.
func (s *Session) change() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// On is whether a session is running now: one has started and its end is
// still to come.
func (s *Session) On() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.look()
}

// look runs the schedule, then says whether a session is running. Every
// method looks first, so a scheduled session starts at the first look at or
// after its time: serve's pipeline looks each second. s.mu is held.
func (s *Session) look() bool {
	s.schedule()
	return s.on()
}

func (s *Session) on() bool { return !s.ends.IsZero() && s.now().Before(s.ends) }

// Ends is when the running session ends, or zero while it's off.
func (s *Session) Ends() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.look() {
		return time.Time{}
	}
	return s.ends
}

// Span is when the running session started and when it ends, both zero
// while it's off.
func (s *Session) Span() (started, ends time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.look() {
		return time.Time{}, time.Time{}
	}
	return s.started, s.ends
}

// Muted is whether the running session's tones are muted; false while off.
func (s *Session) Muted() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.look() && s.muted
}

// State is whether a session is running now, and a channel that's closed
// when one starts or is ended (Start while off, End, a scheduled start):
// the gate a poll source waits at (R1.1, R1.3). A session that
// runs out by itself closes nothing, so a consumer that waits on the channel
// looks at State again before it acts, as the poll source does before each
// fetch (ADR 0021's decision 18, the code review's C15).
func (s *Session) State() (on bool, changed <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.look(), s.changed
}

// WarnID is the ends-soon warning's ID, and WarnBefore how long before a
// session's end it comes (R1.5).
const (
	WarnID     = "session:warn"
	WarnBefore = 10 * time.Minute
)

// WarnOK is the owner's OK on the ends-soon warning (ADR 0021's decision 6):
// no warning is due again before the running session's end. An extension
// moves the end, so it brings a new warning.
func (s *Session) WarnOK() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.look() {
		s.okEnds = s.ends
	}
}

// Warning is the ends-soon warning due at now, with the end's time in loc
// (nil is UTC), if one is: while a session runs and WarnBefore or less of it
// is left (R1.5), unless the owner has said OK to the warning for this end
// (WarnOK). It's the approved mockup's warn screen
// (testdata/screens/warn.ndjson): an interrupt notice, live until the end,
// offering +15, OK and End now.
func (s *Session) Warning(now time.Time, loc *time.Location) (kit.Card, bool) {
	s.mu.Lock()
	on, ends, okEnds, step := s.look(), s.ends, s.okEnds, s.cfg.Step
	s.mu.Unlock()
	if !on || ends.Sub(now) > WarnBefore || ends.Equal(okEnds) {
		return kit.Card{}, false
	}
	if loc == nil {
		loc = time.UTC
	}
	// It's sent once, so it says only what stays true until the end: no
	// count of the minutes left (ADR 0021's decision 6).
	return kit.Card{
		ID: WarnID, Type: kit.CardNotice, Class: kit.Interrupt,
		Lines:   []string{"Ending at " + ends.In(loc).Format("15:04")},
		Expires: ends,
		Actions: []kit.Action{
			{ID: "extend", Verb: kit.VerbAct, Label: fmt.Sprintf("+%d", step/time.Minute)},
			{ID: "ok", Verb: kit.VerbAck, Label: "OK"},
			{ID: "end", Verb: kit.VerbAct, Label: "End now"},
		},
	}, true
}
