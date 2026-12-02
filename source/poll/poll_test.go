package poll_test

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/source/poll"
	"github.com/MaverickHQ/llm-bar/source/sourcetest"
)

// feedJSON is the test feed, written by hand: two items.
const feedJSON = `[{"id":"a1"},{"id":"b2"}]`

// start is the fake clock's first reading.
var start = time.Date(2026, 10, 31, 8, 0, 0, 0, time.UTC)

// feed is a test pack's poll: a GET of /feed.json, one signal per item.
type feed struct{ base string }

func (f feed) Request(ctx context.Context) (*http.Request, error) {
	return http.NewRequestWithContext(ctx, http.MethodGet, f.base+"/feed.json", nil)
}

func (f feed) Decode(body []byte, at time.Time) ([]kit.Signal, error) {
	var items []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &items); err != nil {
		return nil, err
	}
	var out []kit.Signal
	for _, it := range items {
		out = append(out, kit.Signal{Kind: "test.item", Key: "test:item:" + it.ID, At: at})
	}
	return out, nil
}

// serveFeed starts fixturesrv on a temp root that holds feed.json.
func serveFeed(t *testing.T) *fixturesrv.Server {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "feed.json"), []byte(feedJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	srv, err := fixturesrv.Start(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv
}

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

// run runs src until the test ends.
func run(t *testing.T, src kit.Source, e *emitted) {
	t.Helper()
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
}

// TestPollEmitsEveryInterval (S1-2, R2.3): with every = 30s on a fake clock,
// the source's three ticks, at 0 s, 30 s and 60 s, make three fetches, which
// fixturesrv counts, and each fetch's signals are emitted, stamped with the
// tick's time and the app's name for the source.
func TestPollEmitsEveryInterval(t *testing.T) {
	srv := serveFeed(t)
	clk := sourcetest.NewClock(start)
	e := &emitted{}
	src := poll.New(poll.Config{Name: "feed", Poll: feed{srv.URL}, Every: 30 * time.Second, Clock: clk})
	if src.Name() != "feed" {
		t.Errorf("Name() = %q; want feed", src.Name())
	}
	run(t, src, e)

	// Since 17.4i the source checks the wall clock every second, so this
	// counts the fetches at each tick, not one wait.
	if got, want := fetchTimes(t, srv, clk, start, 60*time.Second), map[time.Duration]int{0: 1, 30 * time.Second: 1, 60 * time.Second: 1}; !maps.Equal(got, want) {
		t.Fatalf("fetches at %v; want %v", got, want)
	}

	want := []struct {
		key string
		at  time.Time
	}{
		{"test:item:a1", start}, {"test:item:b2", start},
		{"test:item:a1", start.Add(30 * time.Second)}, {"test:item:b2", start.Add(30 * time.Second)},
		{"test:item:a1", start.Add(60 * time.Second)}, {"test:item:b2", start.Add(60 * time.Second)},
	}
	got := e.all()
	if len(got) != len(want) {
		t.Fatalf("the source emitted %d signals; want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		if got[i].Key != w.key || !got[i].At.Equal(w.at) || got[i].Source != "feed" {
			t.Errorf("signal %d is %s at %s from %q; want %s at %s from feed",
				i, got[i].Key, got[i].At.Format(time.TimeOnly), got[i].Source, w.key, w.at.Format(time.TimeOnly))
		}
	}
	for _, r := range srv.Requests() {
		if r.Method != http.MethodGet || r.Path != "/feed.json" {
			t.Errorf("fixturesrv saw %s %s; want GET /feed.json", r.Method, r.Path)
		}
	}
}

// fetchesEvery30s runs src on clk in 30 s steps, from 0 s, and checks
// fixturesrv's count of fetches after each step against want[step]. After a
// step that fires a timer, it lets the source settle until it waits again, so
// it doesn't presume how the source times its waits.
func fetchesEvery30s(t *testing.T, srv *fixturesrv.Server, clk *sourcetest.Clock, want []int) {
	t.Helper()
	clk.Wait(t) // the first fetch is done
	for step, n := range want {
		if step > 0 {
			for range clk.Advance(30 * time.Second) {
				clk.Wait(t)
			}
		}
		if got := len(srv.Requests()); got != n {
			t.Fatalf("at %d s, fixturesrv has seen %d fetches; want %d (want %v at 0 s, 30 s, …)", step*30, got, n, want)
		}
	}
}

// TestPollHonoursMaxAge (S1-2, R2.4): with every = 30s and responses that
// carry Cache-Control: max-age=60, there's one fetch every 60 s.
func TestPollHonoursMaxAge(t *testing.T) {
	srv := serveFeed(t)
	srv.Script("/feed.json", fixturesrv.Reply{File: "feed.json", Header: http.Header{"Cache-Control": {"public, max-age=60"}}})
	clk := sourcetest.NewClock(start)
	run(t, poll.New(poll.Config{Name: "feed", Poll: feed{srv.URL}, Every: 30 * time.Second, Clock: clk}), &emitted{})

	//                   0 s 30 s 60 s 90 s 120 s 150 s 180 s
	fetchesEvery30s(t, srv, clk, []int{1, 1, 2, 2, 3, 3, 4})
}

// TestPollWaitsRetryAfter (S1-2, R2.4): with every = 30s, the second fetch
// gets a 429 with Retry-After: 120, so there's no fetch for 120 s after it,
// and then fetches go on every 30 s. The 429 emits nothing.
func TestPollWaitsRetryAfter(t *testing.T) {
	srv := serveFeed(t)
	srv.Script("/feed.json",
		fixturesrv.Reply{File: "feed.json"},
		fixturesrv.Reply{Status: http.StatusTooManyRequests, RetryAfter: "120"},
		fixturesrv.Reply{File: "feed.json"})
	clk := sourcetest.NewClock(start)
	e := &emitted{}
	run(t, poll.New(poll.Config{Name: "feed", Poll: feed{srv.URL}, Every: 30 * time.Second, Clock: clk}), e)

	// The 429 is at 30 s, so the next fetch is at 150 s.
	//                   0 s 30 s 60 s 90 s 120 s 150 s 180 s
	fetchesEvery30s(t, srv, clk, []int{1, 2, 2, 2, 2, 3, 4})
	if n := len(e.all()); n != 6 {
		t.Errorf("the source emitted %d signals; want 6, two from each of the three 200s", n)
	}
}

// TestPollReportsFailureAndRecovery (S1-2, R2.6): every = 30s, and
// fixturesrv answers 200, then 500, then 200. The 500 reports the source
// failing, keeping the last success time, and emits nothing; the next 200
// reports it healthy again, with a new last success time.
func TestPollReportsFailureAndRecovery(t *testing.T) {
	srv := serveFeed(t)
	srv.Script("/feed.json",
		fixturesrv.Reply{File: "feed.json"},
		fixturesrv.Reply{Status: http.StatusInternalServerError},
		fixturesrv.Reply{File: "feed.json"})
	clk := sourcetest.NewClock(start)
	e := &emitted{}
	var mu sync.Mutex
	var reports []poll.Health
	report := func(h poll.Health) {
		mu.Lock()
		defer mu.Unlock()
		reports = append(reports, h)
	}
	run(t, poll.New(poll.Config{Name: "feed", Poll: feed{srv.URL}, Every: 30 * time.Second, Clock: clk, Report: report}), e)

	fetchesEvery30s(t, srv, clk, []int{1, 2, 3})

	mu.Lock()
	got := append([]poll.Health(nil), reports...)
	mu.Unlock()
	want := []struct {
		ok          bool
		at, success time.Time
	}{
		{true, start, start},
		{false, start.Add(30 * time.Second), start},
		{true, start.Add(60 * time.Second), start.Add(60 * time.Second)},
	}
	if len(got) != len(want) {
		t.Fatalf("the source made %d reports; want %d, one per fetch: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.Source != "feed" || g.OK != w.ok || !g.At.Equal(w.at) || !g.LastSuccess.Equal(w.success) {
			t.Errorf("report %d is %q ok=%v at %s, last success %s; want feed ok=%v at %s, last success %s",
				i, g.Source, g.OK, g.At.Format(time.TimeOnly), g.LastSuccess.Format(time.TimeOnly),
				w.ok, w.at.Format(time.TimeOnly), w.success.Format(time.TimeOnly))
		}
		if !w.ok && (g.Err == nil || !strings.Contains(g.Err.Error(), "500")) {
			t.Errorf("report %d's error is %v; want one naming the 500", i, g.Err)
		}
		if w.ok && g.Err != nil {
			t.Errorf("report %d is healthy but has error %v", i, g.Err)
		}
	}
	if n := len(e.all()); n != 4 {
		t.Errorf("the source emitted %d signals; want 4, two from each 200 and none from the 500", n)
	}
}

// reports collects a source's health reports.
type reports struct {
	mu  sync.Mutex
	got []poll.Health
}

func (r *reports) report(h poll.Health) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.got = append(r.got, h)
}

func (r *reports) all() []poll.Health {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]poll.Health(nil), r.got...)
}

// TestPollBoundsTheBody (S1-2, F11): a response body is read only up to 2
// MiB, and only after the status is checked. With every = 30s, fixturesrv
// answers a 200 whose body is valid JSON padded to 2 MiB + 1 byte, then a 503
// with the same body. The 200 is a failure that says the body is too large,
// and emits nothing; the 503 is a failure that names the 503.
func TestPollBoundsTheBody(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	big := `[{"id":"a1"}` + strings.Repeat(" ", 2<<20) + `]` // 2 MiB + 13 bytes
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "big.json"), []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	bigSrv, err := fixturesrv.Start(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(bigSrv.Close)
	bigSrv.Script("/feed.json",
		fixturesrv.Reply{File: "big.json"},
		fixturesrv.Reply{File: "big.json", Status: http.StatusServiceUnavailable})
	clk := sourcetest.NewClock(start)
	e := &emitted{}
	r := &reports{}
	run(t, poll.New(poll.Config{Name: "feed", Poll: feed{bigSrv.URL}, Every: 30 * time.Second, Clock: clk, Report: r.report}), e)

	fetchesEvery30s(t, bigSrv, clk, []int{1, 2})

	got := r.all()
	if len(got) != 2 {
		t.Fatalf("the source made %d reports; want 2: %+v", len(got), got)
	}
	if got[0].OK || got[0].Err == nil || !strings.Contains(got[0].Err.Error(), "too large") {
		t.Errorf("the oversized 200 reported ok=%v, %v; want a failure saying the body is too large", got[0].OK, got[0].Err)
	}
	if got[1].OK || got[1].Err == nil || !strings.Contains(got[1].Err.Error(), "503") {
		t.Errorf("the 503 reported ok=%v, %v; want a failure naming the 503", got[1].OK, got[1].Err)
	}
	if n := len(e.all()); n != 0 {
		t.Errorf("the source emitted %d signals; want none", n)
	}
}

// TestPollBoundsTheWait (S1-2, F11): a response can put off the next fetch by
// 10 min at most. With every = 30s, fixturesrv answers a 200 with
// Cache-Control: max-age=86400, then a 429 with Retry-After: 86400, then a
// 429 with Retry-After a day ahead as an HTTP date; after each, the source
// waits 10 min.
func TestPollBoundsTheWait(t *testing.T) {
	srv := serveFeed(t)
	srv.Script("/feed.json",
		fixturesrv.Reply{File: "feed.json", Header: http.Header{"Cache-Control": {"max-age=86400"}}},
		fixturesrv.Reply{Status: http.StatusTooManyRequests, RetryAfter: "86400"},
		fixturesrv.Reply{Status: http.StatusTooManyRequests, RetryAfter: "Sun, 01 Nov 2026 08:20:00 GMT"})
	clk := sourcetest.NewClock(start)
	run(t, poll.New(poll.Config{Name: "feed", Poll: feed{srv.URL}, Every: 30 * time.Second, Clock: clk}), &emitted{})

	// After each of max-age=86400, Retry-After: 86400 and a Retry-After a day
	// ahead, the next fetch is 10 minutes on: at 0, 600, 1,200 and 1,800 s.
	// (Since 17.4i the source checks the wall clock every second, so this
	// counts fetches, not one wait.)
	got := fetchTimes(t, srv, clk, start, 30*time.Minute)
	want := map[time.Duration]int{0: 1, 10 * time.Minute: 1, 20 * time.Minute: 1, 30 * time.Minute: 1}
	if !maps.Equal(got, want) {
		t.Errorf("fetches at %v; want %v, each wait bounded at 10 minutes", got, want)
	}
}

// TestPollSendsItsUserAgent (S1-2, 17.2a, R2.10): some APIs answer Go's
// default User-Agent with 403, so a poll's request carries llm-bar's own.
// fixturesrv records the agent of the source's first fetch: it starts
// "llm-bar/", has a version after the slash, and never names Go-http-client.
func TestPollSendsItsUserAgent(t *testing.T) {
	srv := serveFeed(t)
	clk := sourcetest.NewClock(start)
	run(t, poll.New(poll.Config{Name: "feed", Poll: feed{srv.URL}, Every: 30 * time.Second, Clock: clk}), &emitted{})
	clk.Wait(t) // the first fetch is done

	reqs := srv.Requests()
	if len(reqs) != 1 {
		t.Fatalf("fixturesrv saw %d fetches; want 1", len(reqs))
	}
	checkUserAgent(t, "a poll's fetch", reqs[0].Header.Get("User-Agent"))
}

// checkUserAgent fails t unless ua is llm-bar's own agent: "llm-bar/" and a
// version, and nothing of Go's default "Go-http-client".
func checkUserAgent(t *testing.T, what, ua string) {
	t.Helper()
	version, ok := strings.CutPrefix(ua, "llm-bar/")
	if !ok || version == "" || strings.ContainsAny(version, " \t/") || strings.Contains(ua, "Go-http-client") {
		t.Errorf("%s sent User-Agent %q; want llm-bar/<version>, never Go-http-client", what, ua)
	}
}

// fetchTimes runs the clock on a second at a time to end, letting the
// source settle after each step, and gives the offsets from start at which
// fixturesrv's count of fetches went up, by how much.
func fetchTimes(t *testing.T, srv *fixturesrv.Server, clk *sourcetest.Clock, start time.Time, end time.Duration) map[time.Duration]int {
	t.Helper()
	got := map[time.Duration]int{}
	clk.Wait(t) // the first fetch is done
	seen := len(srv.Requests())
	got[0] = seen
	for clk.Now().Sub(start) < end {
		for range clk.Advance(time.Second) {
			clk.Wait(t)
		}
		if n := len(srv.Requests()); n > seen {
			got[clk.Now().Sub(start)] = n - seen
			seen = n
		}
	}
	return got
}

// TestFailedPollRetriesSooner (S1-2, R2.11, ADR 0020's decision 9, task
// 17.4i): a source with a 1 h interval fails at 0 s, and tries again after
// 30 s, then 60, 120 and 240 s, doubling up to its interval: at 30, 90, 210
// and 450 s, by hand. The fifth fetch, at 450 s, succeeds, and the next is
// an hour after it, at 4,050 s.
func TestFailedPollRetriesSooner(t *testing.T) {
	srv := serveFeed(t)
	fail := fixturesrv.Reply{Status: http.StatusServiceUnavailable}
	srv.Script("/feed.json", fail, fail, fail, fail, fixturesrv.Reply{File: "feed.json"})
	clk := sourcetest.NewClock(start)
	src := poll.New(poll.Config{Name: "feed", Poll: feed{srv.URL}, Every: time.Hour, Clock: clk})
	run(t, src, &emitted{})

	got := fetchTimes(t, srv, clk, start, 4060*time.Second)
	want := map[time.Duration]int{0: 1, 30 * time.Second: 1, 90 * time.Second: 1, 210 * time.Second: 1, 450 * time.Second: 1, 4050 * time.Second: 1}
	if !maps.Equal(got, want) {
		t.Errorf("fetches at %v (seconds after the start: count); want %v", got, want)
	}
}

// TestPollsCatchUpAfterSleep (S1-2, R2.11, ADR 0020's decision 9, task
// 17.4i): two sources, every 30 s and every hour, poll by the wall clock.
// The Mac sleeps 10 h (sourcetest.Clock.Sleep: the wall time jumps, and
// timers, which count only time awake, move on with it). Within 1 s of the
// wake, each polls once, not once for each interval it missed.
func TestPollsCatchUpAfterSleep(t *testing.T) {
	srv := serveFeed(t)
	srv.Script("/a/feed.json", fixturesrv.Reply{File: "feed.json"})
	srv.Script("/b/feed.json", fixturesrv.Reply{File: "feed.json"})
	clk := sourcetest.NewClock(start)
	run(t, poll.New(poll.Config{Name: "often", Poll: feed{srv.URL + "/a"}, Every: 30 * time.Second, Clock: clk}), &emitted{})
	clk.Wait(t)
	run(t, poll.New(poll.Config{Name: "hourly", Poll: feed{srv.URL + "/b"}, Every: time.Hour, Clock: clk}), &emitted{})
	clk.Wait(t)
	count := func(path string) int {
		n := 0
		for _, r := range srv.Requests() {
			if r.Path == path {
				n++
			}
		}
		return n
	}
	a, b := count("/a/feed.json"), count("/b/feed.json")
	clk.Sleep(10 * time.Hour)
	for range clk.Advance(time.Second) {
		clk.Wait(t)
	}
	if da, db := count("/a/feed.json")-a, count("/b/feed.json")-b; da != 1 || db != 1 {
		t.Errorf("within 1 s of a 10 h sleep, the 30 s source polled %d times and the hourly one %d; want each once", da, db)
	}
}
