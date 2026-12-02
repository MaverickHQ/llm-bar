package main

import (
	"slices"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/link/sshserver"
	"github.com/MaverickHQ/llm-bar/internal/surface"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/llm/ledger"
	"github.com/MaverickHQ/llm-bar/source/poll"
)

// pollEvery is how often a poll source fetches: its every, or 30 s.
func pollEvery(s config.Source) time.Duration {
	if every, err := s.Params.Duration("every"); s.Params.Has("every") && err == nil {
		return every
	}
	return 30 * time.Second
}

// healths are the poll sources' latest health, by the app's name for each.
// The sources' goroutines set them, and status reads them.
type healths struct {
	mu sync.Mutex
	m  map[string]poll.Health
}

// set keeps x, and says whether it's news for the log: a failure after
// success (or first), another error than the last, or a recovery (F27). A
// source failing every 30 s logs once, not every time.
func (h *healths) set(x poll.Health) (news bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	was, seen := h.m[x.Source]
	h.m[x.Source] = x
	switch {
	case !x.OK:
		return !seen || was.OK || errText(was.Err) != errText(x.Err)
	default:
		return seen && !was.OK
	}
}

// errText is err's text, "" for nil.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (h *healths) get(source string) (poll.Health, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	x, ok := h.m[source]
	return x, ok
}

// status is serve's health for `llm-bar status` (R2.6, R8.4, N5, design
// §Operations):
//   - each poll source: whether its latest fetch succeeded, and how long
//     since its last success;
//   - the LLM: ok, or paused-budget at the day's cap;
//   - each paired pager, and whether it has said hello to this serve;
//   - each of the app's ops' calls, tokens and dollars.
//
// It holds no secret (R2.10).
func status(a config.App, reg *kit.Registry, h *healths, led *ledger.Ledger, devs *sshserver.DevicesFile, srv *surface.Server, clk *serveClock, snooze *snoozed) *ctl.Status {
	now := clk.Now()
	st := &ctl.Status{Sources: []ctl.SourceStatus{}, Devices: []ctl.DeviceStatus{}, Spend: []ctl.OpSpend{}}
	for _, s := range a.Sources {
		if def, _ := reg.Source(s.Pack); def.Kind != kit.KindPoll {
			continue
		}
		ss := ctl.SourceStatus{Name: s.Name}
		if x, ok := h.get(s.Name); ok {
			ss.OK, ss.LastSuccess = x.OK, x.LastSuccess
			if !x.OK {
				ss.Error = errText(x.Err) // never the URL: poll's errors leave it out (R2.10)
			}
			if !x.LastSuccess.IsZero() {
				ss.AgeS = int64(now.Sub(x.LastSuccess).Seconds())
				ss.Stale = now.Sub(x.LastSuccess) > 2*pollEvery(s)
			}
		}
		st.Sources = append(st.Sources, ss)
	}
	rep := led.Report()
	st.LLM = rep.LLM
	for _, d := range devs.Devices() {
		ds := ctl.DeviceStatus{Name: d.Name, Connected: srv.Connected(d.Name)}
		if l, ok := srv.Link(d.Name); ok { // its firmware, and its first board card (phase 3's 1.6)
			ds.FW = l.FW
			if !l.BoardSent.IsZero() {
				sent := l.BoardSent
				ds.BoardSent = &sent
			}
		}
		st.Devices = append(st.Devices, ds)
	}
	st.NeedsOwner = append([]string{}, config.NeedsOwner(a)...)
	var names []string
	for _, op := range a.Ops {
		names = append(names, op.Name)
	}
	slices.Sort(names)
	for _, op := range names {
		r := rep.Ops[op]
		st.Spend = append(st.Spend, ctl.OpSpend{Op: op, Calls: r.Calls, InputTokens: r.InputTokens, OutputTokens: r.OutputTokens, USD: r.USD})
	}
	if until := snooze.get(); now.Before(until) {
		local := until.In(a.Profile.Location)
		st.SnoozedUntil = &local
	}
	return st
}

// snoozed is when the owner's latest snooze ends, as the pipeline last said
// (R4.9): the pipeline's goroutine sets it, and status reads it.
type snoozed struct {
	mu    sync.Mutex
	until time.Time
}

func (s *snoozed) set(t time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.until = t
}

func (s *snoozed) get() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.until
}
