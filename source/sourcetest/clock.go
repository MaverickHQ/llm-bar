// Package sourcetest holds the fake at the sources' time boundary: a clock
// that moves only when a test advances it (design D8).
package sourcetest

import (
	"sync"
	"testing"
	"time"
)

// A Clock is a fake clock. Now stays put until Advance; After's channel fires
// when an Advance reaches its time. Wait lets a test see each After call, so
// it advances only once the code under test is waiting.
type Clock struct {
	mu     sync.Mutex
	now    time.Time
	timers []timer
	waits  []time.Duration // After's durations, not yet taken by Wait
	waited chan struct{}   // a token after each After call
}

type timer struct {
	at time.Time
	c  chan time.Time
}

// NewClock is a fake clock reading start.
func NewClock(start time.Time) *Clock {
	return &Clock{now: start, waited: make(chan struct{}, 1)}
}

// Now is the fake time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// After fires once the clock has been advanced by d, or at once if d <= 0.
func (c *Clock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	if d <= 0 {
		ch <- c.now
	} else {
		c.timers = append(c.timers, timer{c.now.Add(d), ch})
	}
	c.waits = append(c.waits, d)
	select {
	case c.waited <- struct{}{}:
	default:
	}
	return ch
}

// Advance moves the clock on by d, firing every timer it reaches, and says
// how many it fired.
func (c *Clock) Advance(d time.Duration) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	keep := c.timers[:0]
	fired := 0
	for _, tm := range c.timers {
		if tm.at.After(c.now) {
			keep = append(keep, tm)
			continue
		}
		tm.c <- c.now
		fired++
	}
	c.timers = keep
	return fired
}

// Sleep moves the clock on by d as a Mac's sleep does: the wall time jumps,
// but timers count only time awake, so each pending timer's deadline moves
// on by d too and none fires (F7).
func (c *Clock) Sleep(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	for i := range c.timers {
		c.timers[i].at = c.timers[i].at.Add(d)
	}
}

// Wait blocks until the code under test calls After, and gives the duration
// it asked for, oldest first. It fails the test after 5 s of real time.
func (c *Clock) Wait(t testing.TB) time.Duration {
	t.Helper()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	for {
		c.mu.Lock()
		if len(c.waits) > 0 {
			d := c.waits[0]
			c.waits = c.waits[1:]
			c.mu.Unlock()
			return d
		}
		c.mu.Unlock()
		select {
		case <-c.waited:
		case <-deadline.C:
			t.Fatal("the code under test never waited on the clock (5 s)")
			return 0
		}
	}
}
