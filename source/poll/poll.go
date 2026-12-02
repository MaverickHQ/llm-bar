// Package poll is the poll source kind (R2.3): it runs a pack's kit.Poll on
// a timer, and emits what each fetch decodes to.
package poll

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// Clock is the time a poll source runs on: the real one in serve, a fake in
// tests.
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

// Config is one poll source.
type Config struct {
	// Name is the app's name for the source, its [sources.<name>] table.
	Name string
	Poll kit.Poll
	// Every is how often it fetches.
	Every time.Duration
	Clock Clock
	// Client does the fetches; nil is a client with a 30 s timeout.
	Client *http.Client
	// Report, if set, gets the source's health after every fetch.
	Report func(Health)
	// Gate, if set, holds the fetches to the app's sessions (phase 2's R1.1).
	Gate Gate
}

// A Gate is what a poll source asks before it fetches: the app's session
// (core/session). While it's shut the source doesn't fetch.
type Gate interface {
	// State is whether the source may fetch now, and a channel that's
	// closed when that changes.
	State() (open bool, changed <-chan struct{})
}

// Health is a poll source's state after a fetch (R2.6).
type Health struct {
	// Source is the app's name for the source.
	Source string
	// OK is whether the fetch succeeded. At is when it was made.
	OK bool
	At time.Time
	// LastSuccess is the time of the last fetch that succeeded, zero if none
	// has.
	LastSuccess time.Time
	// Err is why the fetch failed, nil when OK.
	Err error
}

type source struct {
	c      Config
	client *http.Client
}

// New makes a poll source.
func New(c Config) kit.Source {
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &source{c, client}
}

func (s *source) Name() string { return s.c.Name }

// FetchOnce does a poll's fetch once, as a running source does it, on the
// real clock and a client with a 30 s timeout: a request, or a kit.Fanout's
// requests, each 200, then the decoded signals. check --live uses it, so
// there's one way to fetch a poll.
func FetchOnce(ctx context.Context, name string, p kit.Poll) ([]kit.Signal, error) {
	s := New(Config{Name: name, Poll: p}).(*source)
	sigs, _, err := s.fetch(ctx, time.Now())
	return sigs, err
}

// firstRetry is how soon a failed fetch is tried again; each failure after
// doubles it, up to the source's Every (R2.11, ADR 0020's decision 9).
const firstRetry = 30 * time.Second

// checkEvery is the longest the source waits on its clock before it looks at
// the wall time again: Go's timers count only time awake, so after the Mac
// sleeps, an overdue fetch runs within checkEvery of the wake (R2.11).
const checkEvery = time.Second

// Run fetches at once, then every Every, or less often when a response
// asks (R2.4), until ctx is done. After a failure it tries again sooner:
// after firstRetry, doubling up to Every, but never sooner than the response
// asks. A fetch is due by the wall clock, so one the Mac slept through runs
// once, within checkEvery of its wake. While its gate is shut, it waits; when
// the gate changes, it fetches at once if it's open (phase 2's R1.3).
//
// A Poll with nothing to fetch (kit.ErrNoFetch) makes no request, and the
// turn counts as a success, as nothing is failing. It's asked again after
// Every, or at once when it wakes, if it's a kit.Waker (ADR 0021's decision
// 10).
func (s *source) Run(ctx context.Context, emit func(kit.Signal)) error {
	var lastSuccess time.Time
	retry := time.Duration(0)
	for {
		changed, ok := s.waitOpen(ctx)
		if !ok {
			return nil
		}
		wake := s.wake() // before the fetch, so a wake during it isn't missed
		at := s.c.Clock.Now()
		sigs, wait, err := s.fetch(ctx, at)
		if ctx.Err() != nil {
			return nil
		}
		if errors.Is(err, kit.ErrNoFetch) {
			sigs, err = nil, nil // nothing to fetch, and nothing failing
		}
		if err == nil {
			lastSuccess = at
			for _, sig := range sigs {
				sig.Source = s.c.Name
				emit(sig)
			}
		}
		if s.c.Report != nil {
			s.c.Report(Health{Source: s.c.Name, OK: err == nil, At: at, LastSuccess: lastSuccess, Err: err})
		}
		gap := s.c.Every
		if err != nil {
			retry = min(max(2*retry, firstRetry), s.c.Every)
			gap = retry
		} else {
			retry = 0
		}
		// Compared by the wall clock: Round(0) drops the monotonic reading,
		// which Go would compare by, and which stops while the Mac sleeps.
		due := at.Round(0).Add(max(gap, wait))
	sleep:
		for {
			now := s.c.Clock.Now().Round(0)
			if !now.Before(due) {
				break
			}
			select {
			case <-ctx.Done():
				return nil
			case <-s.c.Clock.After(min(due.Sub(now), checkEvery)):
			case <-changed:
				break sleep
			case <-wake:
				break sleep
			}
		}
	}
}

// wake is the channel that's closed when the source's Poll has something
// new to fetch, if it's a kit.Waker, and nil, which never is, if not.
func (s *source) wake() <-chan struct{} {
	if w, ok := s.c.Poll.(kit.Waker); ok {
		return w.Wake()
	}
	return nil
}

// waitOpen waits until the source's gate is open, if it has one, and gives
// the channel that's closed when the gate next changes: nil, which never
// is, without a gate. It's false if ctx ends first.
func (s *source) waitOpen(ctx context.Context) (<-chan struct{}, bool) {
	if s.c.Gate == nil {
		return nil, true
	}
	for {
		open, changed := s.c.Gate.State()
		if open {
			return changed, true
		}
		select {
		case <-ctx.Done():
			return nil, false
		case <-changed:
		}
	}
}

// maxBody is the most of a response body a poll reads (F11). The largest
// recorded fixture in testdata/ is under 25 KB.
const maxBody = 2 << 20

// maxWait is the longest a response's max-age or Retry-After can put off
// the next fetch (F11): a source's own every can be longer.
const maxWait = 10 * time.Minute

// fetch does the Poll's request at time at, or a kit.Fanout's requests in
// turn, and decodes the bodies once each has answered 200. wait is the least
// time the responses ask before the next fetch: the longest Cache-Control
// max-age or Retry-After.
//
// Its errors never hold a request's URL, whose query may carry a pack's key
// (R2.10).
func (s *source) fetch(ctx context.Context, at time.Time) (sigs []kit.Signal, wait time.Duration, err error) {
	fan, isFan := s.c.Poll.(kit.Fanout)
	var reqs []*http.Request
	if isFan {
		reqs, err = fan.Requests(ctx)
	} else {
		var req *http.Request
		req, err = s.c.Poll.Request(ctx)
		reqs = []*http.Request{req}
	}
	if err != nil {
		return nil, 0, fmt.Errorf("%s: making the request: %w", s.c.Name, noURL(err))
	}
	bodies := make([][]byte, 0, len(reqs))
	for _, req := range reqs {
		body, w, err := s.get(req, at)
		wait = max(wait, w)
		if err != nil {
			return nil, wait, err
		}
		bodies = append(bodies, body)
	}
	if isFan {
		sigs, err = fan.DecodeAll(bodies, at)
	} else {
		sigs, err = s.c.Poll.Decode(bodies[0], at)
	}
	if err != nil {
		return nil, wait, fmt.Errorf("%s: decoding: %w", s.c.Name, err)
	}
	return sigs, wait, nil
}

// get does req at time at, and gives a 200's body, and the wait its response
// asks.
func (s *source) get(req *http.Request, at time.Time) (body []byte, wait time.Duration, err error) {
	req.Header.Set("User-Agent", kit.UserAgent())
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: fetching: %w", s.c.Name, noURL(err))
	}
	defer resp.Body.Close()
	wait = min(max(maxAge(resp.Header), retryAfter(resp.Header, at)), maxWait)
	if resp.StatusCode != http.StatusOK {
		return nil, wait, fmt.Errorf("%s: HTTP %d", s.c.Name, resp.StatusCode)
	}
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, wait, fmt.Errorf("%s: reading the body: %w", s.c.Name, noURL(err))
	}
	if len(body) > maxBody {
		return nil, wait, fmt.Errorf("%s: the body is too large: over %d bytes", s.c.Name, maxBody)
	}
	return body, wait, nil
}

// noURL is err without the URL a *url.Error carries.
func noURL(err error) error {
	if ue, ok := err.(*url.Error); ok {
		return ue.Err
	}
	return err
}

// maxAge is Cache-Control's max-age, or 0 if there's none.
func maxAge(h http.Header) time.Duration {
	for _, v := range h.Values("Cache-Control") {
		for _, dir := range strings.Split(v, ",") {
			name, val, ok := strings.Cut(strings.TrimSpace(dir), "=")
			if !ok || !strings.EqualFold(name, "max-age") {
				continue
			}
			if n, err := strconv.Atoi(strings.Trim(val, `"`)); err == nil && n > 0 {
				return time.Duration(n) * time.Second
			}
		}
	}
	return 0
}

// retryAfter is Retry-After as a wait from now: seconds, or an HTTP date. It's
// 0 if there's none.
func retryAfter(h http.Header, now time.Time) time.Duration {
	v := strings.TrimSpace(h.Get("Retry-After"))
	if v == "" {
		return 0
	}
	if n, err := strconv.Atoi(v); err == nil {
		return time.Duration(max(n, 0)) * time.Second
	}
	if t, err := http.ParseTime(v); err == nil {
		return max(t.Sub(now), 0)
	}
	return 0
}
