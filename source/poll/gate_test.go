package poll_test

import (
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/source/poll"
	"github.com/MaverickHQ/llm-bar/source/sourcetest"
)

// TestPollFetchesAtOnceWhenSessionStarts (S1-2, phase 2's R1.1, R1.3): a
// poll source gated by the app's session, with every = 5m on a fake clock,
// doesn't fetch while it's off, even once the clock has passed its every. It
// fetches at once when a session starts, and when that session ends and
// another starts before the 5 minutes are up, it fetches again at once.
func TestPollFetchesAtOnceWhenSessionStarts(t *testing.T) {
	srv := serveFeed(t)
	clk := sourcetest.NewClock(start)
	sess := session.New(session.Config{Default: time.Hour, Max: 2 * time.Hour}, clk.Now)
	run(t, poll.New(poll.Config{Name: "feed", Poll: feed{srv.URL}, Every: 5 * time.Minute, Clock: clk, Gate: sess}), &emitted{})

	clk.Advance(10 * time.Minute)
	time.Sleep(200 * time.Millisecond)
	if n := len(srv.Requests()); n != 0 {
		t.Fatalf("off, the source fetched %d times; want none", n)
	}
	if err := sess.Start(0); err != nil {
		t.Fatal(err)
	}
	clk.Wait(t)
	if n := len(srv.Requests()); n != 1 {
		t.Fatalf("when the session started, the source fetched %d times; want 1", n)
	}
	sess.End()
	if err := sess.Start(0); err != nil {
		t.Fatal(err)
	}
	clk.Wait(t)
	if n := len(srv.Requests()); n != 2 {
		t.Fatalf("when a second session started before every was up, the source fetched %d times in all; want 2", n)
	}
}
