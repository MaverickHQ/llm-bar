package e2e

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// The tests of lane demo (phase 3's group 6a; R15, design D54): llm-bar
// demo shows the paired bar a made-up morning through the running serve,
// over its control socket, with nothing on the network, no spend and
// nothing written.

// demoMorning is the demo's clock as the bar gets it: the scenes' morning,
// Monday 2 November 2026, 07:42 GMT (testdata/screens/README.md §The
// morning).
const demoMorning = 1793605320

// The demo morning's board, as the example's tfl.leave_by template words
// its rows (the scenes' board, testdata/screens/README.md): the 453 to
// Marylebone, leave in 3, due 8 min; the 88 to Camden Town, leave in 9, due
// 14 min.
const (
	demo453 = "453 Marylebone  leave in 3  due 8"
	demo88  = "88 Camden Town  leave in 9  due 14"
)

// tripwire is a proxy that no request should reach: serve's HTTP_PROXY and
// HTTPS_PROXY. Go's transport sends every request through it but those to
// loopback, so it sees any request that would leave this Mac.
type tripwire struct {
	srv *httptest.Server
	mu  sync.Mutex
	got []string
}

// newTripwire starts a tripwire and makes it the proxy of every process the
// test starts from here on.
func newTripwire(t *testing.T) *tripwire {
	t.Helper()
	w := &tripwire{}
	w.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		w.mu.Lock()
		w.got = append(w.got, r.Method+" "+r.Host+r.URL.Path)
		w.mu.Unlock()
		http.Error(rw, "tripwire: no request leaves the Mac in the demo", http.StatusForbidden)
	}))
	t.Cleanup(w.srv.Close)
	for _, k := range []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(k, w.srv.URL)
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	return w
}

func (w *tripwire) requests() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.got)
}

// homeFiles is every path under home with what it holds: its mode, and a
// regular file's size, modification time and sha256.
func homeFiles(t *testing.T, home string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(home, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := e.Info()
		if err != nil {
			return err
		}
		what := info.Mode().String()
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(b)
			what += fmt.Sprintf(" %d %s %s", info.Size(), info.ModTime().Format(time.RFC3339Nano), hex.EncodeToString(sum[:]))
		}
		files[path] = what
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// changedFiles are the paths added, removed or changed between before and
// after.
func changedFiles(before, after map[string]string) []string {
	var changed []string
	for p, b := range before {
		if a, ok := after[p]; !ok || a != b {
			changed = append(changed, p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			changed = append(changed, p)
		}
	}
	slices.Sort(changed)
	return changed
}

// A demoRun is `llm-bar demo` running as a process, as the owner runs it
// in a terminal.
type demoRun struct {
	cmd    *exec.Cmd
	out    *syncBuffer
	exited chan struct{}
	err    error
}

// demo starts `llm-bar demo args…` in the rig's HOME. It runs until it
// exits or the test ends, when it's interrupted, as Ctrl-C does.
func (r *rig) demo(t *testing.T, args ...string) *demoRun {
	t.Helper()
	d := &demoRun{out: &syncBuffer{}, exited: make(chan struct{})}
	d.cmd = exec.Command(llmBar, append([]string{"demo"}, args...)...)
	d.cmd.Env = append(os.Environ(), "HOME="+r.home)
	d.cmd.Stdout, d.cmd.Stderr = d.out, d.out
	if err := d.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { d.err = d.cmd.Wait(); close(d.exited) }()
	t.Cleanup(func() {
		d.interrupt()
		if t.Failed() {
			t.Logf("demo's output:\n%s", d.out)
		}
	})
	return d
}

// interrupt sends the demo Ctrl-C's signal and waits for it to exit.
func (d *demoRun) interrupt() {
	select {
	case <-d.exited:
		return
	default:
	}
	d.cmd.Process.Signal(os.Interrupt)
	select {
	case <-d.exited:
	case <-time.After(waitFor):
		d.cmd.Process.Kill()
		<-d.exited
	}
}

// demoBoard reads the pager's lines until the bar has the demo morning:
// the demo's setup, with its credits and no offline fetch, a time line at
// the morning, and the board's 453 and 88 rows. It gives the lines it read.
// It fails the test if they don't come within waitFor, or if demo exits
// first.
//
// The demo's setup names no offline fetch (6a.4's review): the bar would
// fetch TfL's feed itself if the link dropped for a minute, and in the
// tour, whose setups have no credits, show it without TfL's credit.
func demoBoard(t *testing.T, d *devsim.Device, run *demoRun) []string {
	t.Helper()
	wants := map[string]func(protocol.Message) bool{
		"the demo's setup, with its credits and no offline fetch": func(m protocol.Message) bool {
			s, ok := m.(protocol.Setup)
			return ok && len(s.Credits) > 0 && s.Offline == nil
		},
		"the time at the demo morning, 07:42": func(m protocol.Message) bool {
			tm, ok := m.(protocol.Time)
			return ok && tm.Unix >= demoMorning && tm.Unix < demoMorning+5
		},
		demo453: func(m protocol.Message) bool { return isBoardRow(m, demo453) },
		demo88:  func(m protocol.Message) bool { return isBoardRow(m, demo88) },
	}
	deadline := time.Now().Add(waitFor)
	var seen []string
	for len(wants) > 0 && time.Now().Before(deadline) {
		select {
		case <-run.exited:
			t.Fatalf("demo exited (%v) before the bar had the demo morning:\n%s", run.err, run.out)
		default:
		}
		line, err := d.Recv(200 * time.Millisecond)
		if err != nil {
			continue
		}
		seen = append(seen, line)
		m, err := protocol.Decode([]byte(line))
		if err != nil {
			t.Fatalf("serve sent a line the protocol rejects: %v\n%s", err, line)
		}
		for name, ok := range wants {
			if ok(m) {
				delete(wants, name)
			}
		}
	}
	if len(wants) > 0 {
		var missing []string
		for name := range wants {
			missing = append(missing, name)
		}
		slices.Sort(missing)
		t.Fatalf("within %v the bar didn't get %q; it got:\n%s", waitFor, missing, strings.Join(seen, "\n"))
	}
	return seen
}

// linesUntil reads the pager's lines until each of wants has held for one,
// within within, and gives the lines it read. It fails the test if they
// don't.
func linesUntil(t *testing.T, d *devsim.Device, within time.Duration, wants map[string]func(protocol.Message) bool) []string {
	t.Helper()
	deadline := time.Now().Add(within)
	var seen []string
	for len(wants) > 0 && time.Now().Before(deadline) {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		seen = append(seen, line)
		m, err := protocol.Decode([]byte(line))
		if err != nil {
			t.Fatalf("serve sent a line the protocol rejects: %v\n%s", err, line)
		}
		for what, ok := range wants {
			if ok(m) {
				delete(wants, what)
			}
		}
	}
	for what := range wants {
		t.Errorf("within %v, the pager got no %s; it got:\n%s", within, what, strings.Join(seen, "\n"))
	}
	return seen
}

// isBoardRow is whether m is a board card whose line is row.
func isBoardRow(m protocol.Message, row string) bool {
	c, ok := m.(protocol.CardMsg)
	return ok && c.Card.Type == "board" && slices.Equal(c.Card.Lines, []string{row})
}

// tourSpeed is serve's --speed in the tour's tests: the tour's 2.5 s are
// 1.25 s, and tourSlack, 0.6 s on the demo's clock, is 300 ms of real time,
// for a busy Mac (6a.4's review: at 4, it was 125 ms).
const (
	tourSpeed = 2
	tourSlack = 600 * time.Millisecond
)

// tourEvery is how far apart the tour's screens come, on the demo's clock
// (R15.2).
const tourEvery = 2500 * time.Millisecond

// A tourScreen is one of the tour's screens, as the bar gets it: what marks
// its coming.
type tourScreen struct {
	name string
	is   func(protocol.Message) bool
}

// tourScreens are the tour's screens, in order (6a.2, O-28: "start, board,
// follow, leave now, tube, notice, brief, answer, the themes"), each marked
// by what only it sends, from the scenes (testdata/screens/): the off card,
// an interrupt; the board's 453 row; the 453 followed; the 453's leave now,
// an interrupt; the bar's screen chosen as tube, then notice, then brief
// (a setup that names it first); an answer; then the board in the two
// other themes, tracker and map.
var tourScreens = []tourScreen{
	{"start", func(m protocol.Message) bool { return isTourCard(m, "session:off", "interrupt", "travel-bar is off") }},
	{"board", func(m protocol.Message) bool { return isTourCard(m, "board:453", "show", "453 Marylebone 3 8 min") }},
	{"follow", func(m protocol.Message) bool {
		return isTourCard(m, "board:453", "show", "453 Marylebone: 2 stops away, due 8 min")
	}},
	{"leave now", func(m protocol.Message) bool {
		return isTourCard(m, "board:453", "interrupt", "GO: 453 Marylebone, due 6 min")
	}},
	{"tube", func(m protocol.Message) bool { return isTourSetup(m, "tube", "") }},
	{"notice", func(m protocol.Message) bool { return isTourSetup(m, "notice", "") }},
	{"brief", func(m protocol.Message) bool { return isTourSetup(m, "brief", "") }},
	{"answer", func(m protocol.Message) bool {
		c, ok := m.(protocol.CardMsg)
		return ok && c.Card.Type == "answer"
	}},
	{"theme tracker", func(m protocol.Message) bool { return isTourSetup(m, "board", "tracker") }},
	{"theme map", func(m protocol.Message) bool { return isTourSetup(m, "board", "map") }},
}

// isTourCard is whether m is the card id, of class, whose first line is
// line.
func isTourCard(m protocol.Message, id, class, line string) bool {
	c, ok := m.(protocol.CardMsg)
	return ok && c.Card.ID == id && c.Card.Class == class && len(c.Card.Lines) > 0 && c.Card.Lines[0] == line
}

// isTourSetup is whether m is a setup that puts the bar on screen, its
// first, and, if theme isn't "", draws in theme. It names no offline fetch,
// as the demo's own setup doesn't (demoBoard).
func isTourSetup(m protocol.Message, screen, theme string) bool {
	s, ok := m.(protocol.Setup)
	if !ok || len(s.Screens) == 0 || s.Screens[0] != screen || s.Offline != nil {
		return false
	}
	return theme == "" || s.Display != nil && s.Display.Theme == theme
}

// watchTour reads the pager's lines until each of screens has come, in
// order, and gives when each came. It fails the test if they don't within
// within.
func watchTour(t *testing.T, d *devsim.Device, within time.Duration, screens []tourScreen) []time.Time {
	t.Helper()
	var at []time.Time
	deadline := time.Now().Add(within)
	var seen []string
	for len(at) < len(screens) && time.Now().Before(deadline) {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		got := time.Now()
		seen = append(seen, line)
		m, err := protocol.Decode([]byte(line))
		if err != nil {
			t.Fatalf("serve sent a line the protocol rejects: %v\n%s", err, line)
		}
		if screens[len(at)].is(m) {
			at = append(at, got)
		}
	}
	if len(at) < len(screens) {
		t.Fatalf("the tour showed %d of its %d screens in order; the next, %q, didn't come within %v; the bar got:\n%s",
			len(at), len(screens), screens[len(at)].name, within, strings.Join(seen, "\n"))
	}
	return at
}

// TestDemoTourStepsThroughTheScreens (S1-13; R15.2): with serve on a fast
// clock, `llm-bar demo --tour` sends the tour's screens in order, 2.5 s
// apart on the demo's clock, and loops: after the last, the first again.
func TestDemoTourStepsThroughTheScreens(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--speed", fmt.Sprint(tourSpeed))
	d := r.pager(t)
	cardFor(t, d, "session:off") // the app's own off card: serve has answered the hello
	r.demo(t, "--tour")

	loop := append(slices.Clone(tourScreens), tourScreens[0])
	// 3 s for the credits, then 2.5 s a screen, on the demo's clock: 28 s,
	// 14 s at tourSpeed.
	at := watchTour(t, d, 2*waitFor, loop)
	for i := 1; i < len(at); i++ {
		gap := at[i].Sub(at[i-1]) * tourSpeed // on the demo's clock
		if gap < tourEvery-tourSlack || gap > tourEvery+tourSlack {
			t.Errorf("the tour's %q came %v after its %q, on the demo's clock; want %v", loop[i].name, gap, loop[i-1].name, tourEvery)
		}
	}
}

// The demo morning's session as the bar shows it: the app's session.default,
// 90 min, from the morning's 07:42, so on until 09:12; and with +15, 09:27.
var (
	demoStrip   = stripUntil(time.Date(2026, 11, 2, 9, 12, 0, 0, time.UTC))
	demoStrip15 = stripUntil(time.Date(2026, 11, 2, 9, 27, 0, 0, time.UTC))
)

// isTourLine is whether m is one of the tour's: a setup with no credits, or
// a card only the tour sends (the scenes' ids, not the demo morning's).
func isTourLine(m protocol.Message) bool {
	switch m := m.(type) {
	case protocol.Setup:
		return len(m.Credits) == 0
	case protocol.CardMsg:
		return strings.HasPrefix(m.Card.ID, "board:") || strings.HasPrefix(m.Card.ID, "tube:") || m.Card.ID == "answer"
	}
	return false
}

// TestDemoTapHandsOver (S1-13; R15.1, R15.2): a tap's verb from the bar
// ends the tour, and does nothing else: the bar gets the demo's own setup,
// with its credits, and the demo morning (its strip, on until 09:12, and
// the board's 453 row), and no more of the tour. Then the demo morning
// answers taps as the app does: a row's I'm going follows the 453; +15 adds
// 15 min; Mute makes the strip's button Sound; End asks, then ends the
// session, and the off card's 30 min starts one again. The app has no tap
// for a theme: its theme is the profile's [display] theme, and a reload
// redraws the bar in it. So it is in the demo: a reload with the theme map
// gives the bar the demo's setup in map, and the demo keeps the bar.
func TestDemoTapHandsOver(t *testing.T) {
	r := newRig(t)
	profile := r.profile(t)
	r.serve(t, "--profile", profile, "--speed", "2")
	d := r.pager(t)
	cardFor(t, d, "session:off")
	r.demo(t, "--tour")
	watchTour(t, d, waitFor, tourScreens[:1]) // the tour's start screen

	tap(t, d, "act", "session:off", "start:30m")
	untilAll(t, d, waitFor, map[string]func(protocol.Message) bool{
		"the demo's own setup, with its credits": func(m protocol.Message) bool {
			s, ok := m.(protocol.Setup)
			return ok && len(s.Credits) > 0 && len(s.Screens) > 0 && s.Screens[0] == "board"
		},
		"the demo morning's strip, on until 09:12": func(m protocol.Message) bool {
			c, ok := m.(protocol.CardMsg)
			return ok && demoStrip(c.Card)
		},
		"the demo morning's 453 row": func(m protocol.Message) bool { return isBoardRow(m, demo453) },
	})
	deadline := time.Now().Add(tourEvery) // two of the tour's steps, at --speed 2
	for time.Now().Before(deadline) {
		if m := lineMsg(t, d, time.Until(deadline)); m != nil && isTourLine(m) {
			t.Fatalf("after the tap, the tour went on: %+v", m)
		}
	}

	tap(t, d, "act", ltz1294, "going")
	if c := cardWhere(t, d, ltz1294, isFollow); !slices.Equal(c.Lines, []string{"453 Marylebone  walk  due 8"}) {
		t.Errorf("after I'm going, the 453's row is %q; want %q", c.Lines, "453 Marylebone  walk  due 8")
	}
	tap(t, d, "act", "session:strip", "extend")
	cardWhere(t, d, "session:strip", demoStrip15)
	tap(t, d, "act", "session:strip", "mute")
	cardWhere(t, d, "session:strip", stripSays("Sound"))
	confirmAfter(t, d, "session:strip")
	tap(t, d, "act", "session:confirm", "confirm:end")
	cardFor(t, d, "session:off")
	tap(t, d, "act", "session:off", "start:30m")
	untilAll(t, d, waitFor, map[string]func(protocol.Message) bool{
		"clear of the off card": isClear("session:off"),
		"the strip again":       isCard("session:strip"),
	})

	if err := os.WriteFile(profile, []byte(testProfile+"\n[display]\ntheme = \"map\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	path, err := ctl.Path()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()
	if reply, err := ctl.Call(ctx, path, ctl.Request{T: ctl.TypeReload}); err != nil || !reply.OK {
		t.Fatalf("reload: %+v, %v", reply, err)
	}
	if s := setupFor(t, d); s.Display == nil || s.Display.Theme != "map" || len(s.Credits) == 0 {
		t.Errorf("after a reload with the theme map, the bar's setup draws in %+v, with credits %q; want the demo's setup in map", s.Display, s.Credits)
	}
	// The demo's session runs, so an off card now is the app's.
	for _, line := range drain(d) {
		if strings.Contains(line, `"id":"session:off"`) {
			t.Errorf("after the reload, the app's off card came back while the demo has the bar: %s", line)
		}
	}
}

// statusSnoozed is `llm-bar status --json`'s snoozed_until, nil if it has
// none.
func statusSnoozed(t *testing.T, r *rig) *time.Time {
	t.Helper()
	stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
	if code != 0 {
		t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
	}
	var st struct {
		SnoozedUntil *time.Time `json:"snoozed_until"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("status --json printed what isn't JSON: %v\n%s", err, stdout)
	}
	return st.SnoozedUntil
}

// appClockLine is whether m is a time line on the app's clock, the
// fixtures' night, not the demo's morning, which is a day and more later.
func appClockLine(m protocol.Message) bool {
	tm, ok := m.(protocol.Time)
	return ok && tm.Unix < demoMorning-24*3600
}

// appBack reads the bar's lines as the demo ends until the app has the bar
// again: its setup, with its credits and the example's offline fetch (the
// demo's names none), then the time on its clock, its session strip, on
// until ends, and what else wants; then a second more. read are the lines
// the test has read since the demo began, which come first.
//
// The bar is the firmware's, modelled from the demo's start: a card stays
// until it's cleared or sent again, and a setup on a live link leaves the
// cards as they are (device/main/app's MSG_SETUP). So, after the app's
// setup:
//   - no line says Camden Town, where only the demo's 88 goes;
//   - every card the bar still has came after it: none of the demo's is
//     left, uncleared.
func appBack(t *testing.T, d *devsim.Device, read []string, ends time.Time, wants map[string]func(protocol.Message) bool) {
	t.Helper()
	all := map[string]func(protocol.Message) bool{
		"the time on the app's clock": appClockLine,
		"the app's strip": func(m protocol.Message) bool {
			c, ok := m.(protocol.CardMsg)
			return ok && stripUntil(ends)(c.Card)
		},
	}
	for name, ok := range wants {
		all[name] = ok
	}
	bar := map[string]string{} // the bar's cards, by id: the line that last sent each
	take := func(line string) protocol.Message {
		m, err := protocol.Decode([]byte(line))
		if err != nil {
			t.Fatalf("serve sent a line the protocol rejects: %v\n%s", err, line)
		}
		switch m := m.(type) {
		case protocol.CardMsg:
			bar[m.Card.ID] = line
		case protocol.Clear:
			delete(bar, m.ID)
		}
		return m
	}
	var after []string // the lines since the app's setup
	setup := false
	deadline := time.Now().Add(waitFor)
	for !setup || len(all) > 0 {
		var line string
		if len(read) > 0 {
			line, read = read[0], read[1:]
		} else {
			if !time.Now().Before(deadline) {
				t.Fatalf("within %v of the demo's end, the app's setup came %v, and the bar didn't get %q; since its setup it got:\n%s", waitFor, setup, slices.Collect(maps.Keys(all)), strings.Join(after, "\n"))
			}
			var err error
			if line, err = d.Recv(time.Until(deadline)); err != nil {
				continue
			}
		}
		m := take(line)
		if s, ok := m.(protocol.Setup); ok && !setup && len(s.Credits) > 0 && s.Offline != nil {
			setup = true
			continue
		}
		if !setup {
			continue // the demo's clears, as it ends
		}
		after = append(after, line)
		for name, ok := range all {
			if ok(m) {
				delete(all, name)
			}
		}
	}
	for _, line := range linesFor(d, time.Second) {
		take(line)
		after = append(after, line)
	}
	for _, line := range after {
		if strings.Contains(line, "Camden Town") {
			t.Errorf("after the demo ended, the bar got the demo morning's card: %s", line)
		}
	}
	for id, line := range bar {
		if !slices.Contains(after, line) {
			t.Errorf("after the demo ended, its card %s stayed on the bar, never cleared: %s", id, line)
		}
	}
}

// linesFor is the pager's lines for the next span, however busy it is,
// where drain waits for a quiet second.
func linesFor(d *devsim.Device, span time.Duration) []string {
	var lines []string
	deadline := time.Now().Add(span)
	for time.Now().Before(deadline) {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		lines = append(lines, line)
	}
	return lines
}

// exited waits for the demo's process to exit by itself, and fails the
// test if it doesn't within within, or exits other than 0.
func (d *demoRun) exitedWithin(t *testing.T, within time.Duration) {
	t.Helper()
	select {
	case <-d.exited:
		if d.err != nil {
			t.Errorf("demo exited %v; want 0:\n%s", d.err, d.out)
		}
	case <-time.After(within):
		t.Errorf("demo didn't exit within %v of the demo's end:\n%s", within, d.out)
	}
}

// TestDemoGivesTheBarBack (S1-1, S1-13; R15.3): the owner's app has a
// session, a snooze and a follow: the 453's row followed (I'm going), and
// snoozed for 30 min, until 23:44. Each way the demo ends gives the bar back
// as it was: the app's setup and its clock's time, its strip, on until the
// session's end, the follow card in the 453's row, and none of the demo's
// cards; status still says the session ends then and the snooze holds.
//   - `llm-bar demo --end`, from another terminal: and the `llm-bar demo`
//     that started it says so and exits 0;
//   - Ctrl-C on `llm-bar demo`: it exits 0;
//   - 10 minutes with no tap, on the demo's clock: at --speed 60, a tap 4
//     min in puts it off, so the demo ends 14 min in, 14 s, not 10, and
//     `llm-bar demo` exits 0.
func TestDemoGivesTheBarBack(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", fixtureTime)
	d := r.pagerOn(t)
	cardFor(t, d, ltz1294)
	tap(t, d, "act", ltz1294, "going")
	cardWhere(t, d, ltz1294, isFollow)
	if err := d.Send(`{"t":"verb","verb":"snooze","mins":30}`); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(waitFor)
	for statusSnoozed(t, r) == nil && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}
	snoozed := statusSnoozed(t, r)
	if snoozed == nil {
		t.Fatal("status says no snooze after the pager's snooze 30")
	}
	ends := sessionEnds(t, r)
	drain(d)
	follow := map[string]func(protocol.Message) bool{
		"the app's follow of the 453": func(m protocol.Message) bool {
			c, ok := m.(protocol.CardMsg)
			return ok && c.Card.ID == ltz1294 && isFollow(c.Card)
		},
	}
	stillAsItWas := func(how string) {
		t.Helper()
		if got := sessionEnds(t, r); !got.Equal(ends) {
			t.Errorf("after %s, status's session ends at %v; want %v, as before the demo", how, got, ends)
		}
		if got := statusSnoozed(t, r); got == nil || !got.Equal(*snoozed) {
			t.Errorf("after %s, status's snoozed_until is %v; want %v, as before the demo", how, got, *snoozed)
		}
	}

	run := r.demo(t)
	lines := demoBoard(t, d, run)
	if stdout, stderr, code := r.llmBarCLI(t, "demo", "--end"); code != 0 {
		t.Fatalf("demo --end: exit %d, stdout %q, stderr %q; want 0", code, stdout, stderr)
	}
	appBack(t, d, lines, ends, follow)
	run.exitedWithin(t, waitFor)
	stillAsItWas("demo --end")

	run = r.demo(t)
	lines = demoBoard(t, d, run)
	run.interrupt()
	if run.err != nil {
		t.Errorf("demo, interrupted, exited %v; want 0:\n%s", run.err, run.out)
	}
	appBack(t, d, lines, ends, follow)
	stillAsItWas("Ctrl-C")

	// The terminal closed: its hang-up signal ends the demo as Ctrl-C does
	// (6a.4's review), or the demo would keep the bar for 10 minutes.
	run = r.demo(t)
	lines = demoBoard(t, d, run)
	run.cmd.Process.Signal(syscall.SIGHUP)
	run.exitedWithin(t, waitFor)
	appBack(t, d, lines, ends, follow)
	stillAsItWas("the terminal's hang-up")

	fast := newRig(t)
	fast.serve(t, "--clock", fixtureTime, "--speed", "60")
	fd := fast.pagerOn(t)
	cardFor(t, fd, "session:strip")
	fastEnds := sessionEnds(t, fast)
	run = fast.demo(t)
	lines = linesUntil(t, fd, waitFor, map[string]func(protocol.Message) bool{
		"the time at the demo morning": func(m protocol.Message) bool {
			tm, ok := m.(protocol.Time)
			return ok && tm.Unix >= demoMorning && tm.Unix < demoMorning+60
		},
	})
	started := time.Now()
	lines = append(lines, linesFor(fd, 4*time.Second)...) // 4 min on the demo's clock
	tap(t, fd, "act", "session:strip", "mute")
	until := time.After(20 * time.Second)
wait:
	for {
		select {
		case <-run.exited:
			if took := time.Since(started); took < 13*time.Second {
				t.Errorf("with a tap 4 min in, the demo ended %v in, on the demo's clock; want 14 min", took*60)
			}
			break wait
		case <-until:
			t.Fatalf("the demo didn't end within 20 min of the demo's clock with no tap for 10:\n%s", run.out)
		default:
		}
		if line, err := fd.Recv(100 * time.Millisecond); err == nil {
			lines = append(lines, line)
		}
	}
	if run.err != nil {
		t.Errorf("demo exited %v at the demo's end; want 0:\n%s", run.err, run.out)
	}
	appBack(t, fd, lines, fastEnds, nil)
}

// TestDemoEndsWithServe (S1-1; R15.3; 6a.4's review): when serve stops while
// the demo has the bar, the demo ends with it, and `llm-bar demo` says so
// and exits 0. It doesn't say the bar is the app's again: with no serve, it
// isn't anyone's.
func TestDemoEndsWithServe(t *testing.T) {
	r := newRig(t)
	r.serve(t)
	d := r.pager(t)
	cardFor(t, d, "session:off")
	run := r.demo(t)
	demoBoard(t, d, run)
	r.stop()
	run.exitedWithin(t, waitFor)
	if out := run.out.String(); !strings.Contains(out, "llm-bar serve has stopped, and the demo with it") || strings.Contains(out, "the app's again") {
		t.Errorf("demo, when serve stopped, said:\n%s\nwant %q, and not that the bar is the app's again", out, "llm-bar serve has stopped, and the demo with it")
	}
}

// TestDemoNeedsServe (S1-1; R15.4): with no serve running, `llm-bar demo`
// says how to start it, `llm-bar serve`, and exits 1. With serve running and
// no bar paired, it says to run `llm-bar setup`, which pairs one, and exits
// 1. Either way it doesn't wait.
func TestDemoNeedsServe(t *testing.T) {
	r := newRig(t)
	refused := func(what, says string) {
		t.Helper()
		run := r.demo(t)
		select {
		case <-run.exited:
		case <-time.After(waitFor):
			t.Fatalf("demo with %s didn't exit within %v; want exit 1 at once:\n%s", what, waitFor, run.out)
		}
		var exit *exec.ExitError
		if !errors.As(run.err, &exit) || exit.ExitCode() != 1 || !strings.Contains(run.out.String(), says) {
			t.Errorf("demo with %s: %v, output %q; want exit 1, and %q", what, run.err, run.out, says)
		}
	}
	refused("no serve", "start it with llm-bar serve")

	if err := os.Remove(filepath.Join(r.home, ".config", "llm-bar", devices.File)); err != nil {
		t.Fatal(err)
	}
	r.serve(t)
	refused("no paired bar", "run llm-bar setup")
}

// A heldAPI is a fake Messages API on 127.0.0.1 that holds every request
// until let go, then refuses it (400, which the client doesn't retry): while
// it holds one, serve's loop is in the app's op, as in a slow brief.
type heldAPI struct {
	srv     *httptest.Server
	got     chan struct{} // closed at its first request
	once    sync.Once
	release chan struct{}
}

func newHeldAPI(t *testing.T) *heldAPI {
	t.Helper()
	a := &heldAPI{got: make(chan struct{}), release: make(chan struct{})}
	a.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.once.Do(func() { close(a.got) })
		<-a.release
		http.Error(w, `{"type":"error","error":{"type":"invalid_request_error","message":"held"}}`, http.StatusBadRequest)
	}))
	t.Cleanup(a.srv.Close)
	t.Cleanup(a.letGo)
	return a
}

// letGo lets every request go, those held and those to come.
func (a *heldAPI) letGo() {
	select {
	case <-a.release:
	default:
		close(a.release)
	}
}

// statusDemo is `llm-bar status --json`'s demo: whether the demo has the
// bar.
func statusDemo(t *testing.T, r *rig) bool {
	t.Helper()
	stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
	if code != 0 {
		t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
	}
	var st struct {
		Demo bool `json:"demo"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("status --json printed what isn't JSON: %v\n%s", err, stdout)
	}
	return st.Demo
}

// TestDemoNotShownOnceTheOwnerHasGivenUp (S1-1, S1-13; R15.1; 6a.4's
// review): serve's loop can be busy for a while in an op (a brief may take
// 20 s), and `llm-bar demo` waits for it. If the owner gives up first, with
// Ctrl-C, the demo mustn't take the bar once the loop is free, with nothing
// waiting on it to give the bar back: the bar gets no time at the demo
// morning, and status says no demo has it.
func TestDemoNotShownOnceTheOwnerHasGivenUp(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("LLMBAR_TEST_CLAUDE_KEY", "demo-tripwire-not-a-key")
	api := newHeldAPI(t)
	r := newRigShifted(t, toMonday)
	r.app = r.writeApp(t, func(app string) string {
		return replaceOnce(t, app, `key = "secret:anthropic_api_key"`,
			"base_url = \""+api.srv.URL+"\"\nkey = \"env:LLMBAR_TEST_CLAUDE_KEY\"")
	})
	profile := r.writeProfileAs(t, "claude.toml", testProfile+`
[llm]
provider = "claude"
accepted = ["claude 2026-11-29"]
`)
	oneDisruption(t, r) // which the app triages
	r.serve(t, "--profile", profile, "--clock", inCommute)
	d := r.pagerOn(t)
	select {
	case <-api.got: // serve's loop is in the app's triage, which waits on the API
	case <-time.After(waitFor):
		t.Fatalf("the app's triage didn't call the API within %v", waitFor)
	}

	run := r.demo(t)
	time.Sleep(500 * time.Millisecond) // its ask waits on serve's loop
	run.interrupt()
	api.letGo()
	for _, line := range linesFor(d, 2*time.Second) {
		if m, err := protocol.Decode([]byte(line)); err == nil {
			if tm, ok := m.(protocol.Time); ok && tm.Unix >= demoMorning && tm.Unix < demoMorning+60 { // the app's clock is at 08:16
				t.Errorf("after the owner gave up on it, the demo took the bar: %s", line)
			}
		}
	}
	if statusDemo(t, r) {
		t.Errorf("after the owner gave up on it, status says the demo has the bar")
	}
}

// TestDemoTapAtItsEndStaysTheDemos (S1-13; R15.3; 6a.4's review): the demo
// morning's cards have the app's ids (session:strip, session:confirm), so a
// tap made on the demo's screen that reaches serve just after the demo ends
// would act on the owner's app: the demo's End, say, would end the owner's
// session. A tap in the 2 s after the bar is given back is dropped: Mute
// then leaves the app's strip saying Mute. A tap after that is the app's:
// Mute makes its strip say Sound.
func TestDemoTapAtItsEndStaysTheDemos(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", fixtureTime)
	d := r.pagerOn(t)
	cardWhere(t, d, "session:strip", stripSays("Mute"))
	run := r.demo(t)
	demoBoard(t, d, run)

	if stdout, stderr, code := r.llmBarCLI(t, "demo", "--end"); code != 0 {
		t.Fatalf("demo --end: exit %d, stdout %q, stderr %q; want 0", code, stdout, stderr)
	}
	tap(t, d, "act", "session:strip", "mute") // on the demo's strip, which the bar still shows
	for _, line := range linesFor(d, 1500*time.Millisecond) {
		if m, err := protocol.Decode([]byte(line)); err == nil {
			if c, ok := m.(protocol.CardMsg); ok && stripSays("Sound")(c.Card) {
				t.Errorf("a tap on the demo's strip as the demo ended muted the app's session: %s", line)
			}
		}
	}
	time.Sleep(time.Second) // 2.5 s after the demo's end
	tap(t, d, "act", "session:strip", "mute")
	cardWhere(t, d, "session:strip", stripSays("Sound"))
}

// TestDemoPausesTheApp (S1-1, S1-13; R15.1, N8; 6a.4's review): the demo
// pauses the owner's app, not only its cards. With the owner's session on,
// at --speed 60, where the app's arrivals poll every half second: while the
// demo has the bar, fixturesrv and the fake Messages API that the app's ops
// call see no request, and `llm-bar ask` is refused, saying how to give the
// bar back. A notify while the demo runs waits: its notice isn't on the bar
// then, and comes when the demo ends. And the app's sources fetch again at
// once.
func TestDemoPausesTheApp(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("LLMBAR_TEST_CLAUDE_KEY", "demo-tripwire-not-a-key")
	api := newMessagesAPI(t)
	r := newRig(t)
	r.app = r.writeApp(t, onMessagesAPI(t, api))
	r.serve(t, "--clock", fixtureTime, "--speed", "60")
	d := r.pagerOn(t)
	cardFor(t, d, ltz1294) // the app polls: its session is on

	run := r.demo(t)
	demoBoard(t, d, run)
	time.Sleep(200 * time.Millisecond) // a fetch already under way as the demo began
	fetched, called := len(r.fx.Requests()), len(api.requests())
	if _, stderr, code := r.llmBarCLI(t, "ask", "When is the next 453 to Marylebone?"); code == 0 || !strings.Contains(stderr, "llm-bar demo --end") {
		t.Errorf("ask while the demo has the bar: exit %d, stderr %q; want it refused, saying llm-bar demo --end gives the bar back", code, stderr)
	}
	notice := "claude: llm-bar done"
	if _, stderr, code := r.llmBarCLI(t, "notify", "--source", "agents", "--key", "claude:llm-bar", notice); code != 0 {
		t.Fatalf("notify --source agents while the demo has the bar: exit %d, stderr %q; want exit 0", code, stderr)
	}
	// A reload while the demo has the bar, as the setup page's save makes:
	// the notify it took before is still the app's to show.
	path, err := ctl.Path()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()
	if reply, err := ctl.Call(ctx, path, ctl.Request{T: ctl.TypeReload}); err != nil || !reply.OK {
		t.Fatalf("reload while the demo has the bar: %+v, %v", reply, err)
	}
	for _, line := range linesFor(d, 3*time.Second) { // 3 min of the app's clock: 6 polls of its arrivals
		if strings.Contains(line, notice) {
			t.Errorf("while the demo has the bar, the app's notice came: %s", line)
		}
	}
	if q := r.fx.Requests()[fetched:]; len(q) > 0 {
		t.Errorf("while the demo has the bar, the app made %d requests to fixturesrv, the first %s %s; want none", len(q), q[0].Method, q[0].Path)
	}
	if n := len(api.requests()) - called; n > 0 {
		t.Errorf("while the demo has the bar, the app's ops called the LLM provider %d times; want none", n)
	}

	before := r.arrivalsGETs()
	if stdout, stderr, code := r.llmBarCLI(t, "demo", "--end"); code != 0 {
		t.Fatalf("demo --end: exit %d, stdout %q, stderr %q; want 0", code, stdout, stderr)
	}
	cardWhere(t, d, "", func(c protocol.Card) bool { return slices.Equal(c.Lines, []string{notice}) })
	deadline := time.Now().Add(waitFor)
	for r.arrivalsGETs() == before && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if r.arrivalsGETs() == before {
		t.Errorf("after the demo, the app's arrivals weren't fetched within %v; want at once", waitFor)
	}
}

// TestDemoSpendsNothing is lane demo's tracer bullet (S1-13; R15.1, N8):
// with serve running the example app, devsim linked and paired, a temp HOME
// and no keys in it, `llm-bar demo` puts the demo morning's board on the
// bar: the time at the morning, and the 453's and 88's rows. And:
//   - no request leaves loopback: the tripwire, every process's proxy, sees
//     none, and the fake Messages API that serve's own ops call (the rig's
//     claude, with a made-up key from the environment) sees none;
//   - the ledger records nothing: status --json's spend counts no call;
//   - no file under HOME changes.
func TestDemoSpendsNothing(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("LLMBAR_TEST_CLAUDE_KEY", "demo-tripwire-not-a-key")
	wire := newTripwire(t)
	api := newMessagesAPI(t)
	r := newRig(t)
	r.app = r.writeApp(t, onMessagesAPI(t, api))
	r.serve(t)
	d := r.pager(t)
	// The example is off until a session starts: its off card says serve has
	// answered the pager's hello, and kept its caps.
	cardFor(t, d, "session:off")
	before := homeFiles(t, r.home)
	logged := r.stderr.String()

	run := r.demo(t)
	lines := demoBoard(t, d, run)
	// The demo's ops run, on its script: the morning's Central disruption is
	// triaged, as the scenes' notice has it. It may have come with the board.
	var c protocol.Card
	if i := slices.IndexFunc(lines, func(line string) bool {
		m, err := protocol.Decode([]byte(line))
		cm, ok := m.(protocol.CardMsg)
		return err == nil && ok && isNotice(cm.Card)
	}); i >= 0 {
		m, _ := protocol.Decode([]byte(lines[i]))
		c = m.(protocol.CardMsg).Card
	} else {
		c = cardWhere(t, d, "", isNotice)
	}
	if !slices.Equal(c.Lines, []string{"Central: minor delays"}) || c.Note != "triaged by claude-opus-5-5" {
		t.Errorf("the demo morning's notice %s reads %q, noted %q; want %q, noted %q", c.ID, c.Lines, c.Note, "Central: minor delays", "triaged by claude-opus-5-5")
	}
	drain(d) // a second more of the demo

	if got := wire.requests(); len(got) > 0 {
		t.Errorf("in the demo, requests left loopback: %q; want none", got)
	}
	if got := api.requests(); len(got) > 0 {
		t.Errorf("in the demo, the LLM provider got %d requests; want none", len(got))
	}
	if n := llmCalls(t, r); n != 0 {
		t.Errorf("in the demo, status's spend counts %d LLM calls; want none", n)
	}
	if changed := changedFiles(before, homeFiles(t, r.home)); len(changed) > 0 {
		t.Errorf("in the demo, files under HOME changed: %q; want none", changed)
	}
	// Run at login, serve's log is a file under HOME (launchd's serve.log):
	// the demo writes nothing to it either.
	if got := strings.TrimPrefix(r.stderr.String(), logged); got != "" {
		t.Errorf("in the demo, serve logged:\n%s\nwant nothing", got)
	}
}
