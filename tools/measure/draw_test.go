package measure

import (
	"context"
	"fmt"
	"math"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

// Phase 2's drawing time on the board (task 10.3, N7, seam S1-11). The test
// build logs, for each frame, how long the firmware took to draw it into the
// canvas (ui_render, on the app task), and how long LVGL then took to
// refresh the screen from it: to render the canvas into the kit's frame and
// flush that to the panel. The kit renders whole frames and its flush is
// synchronous, so the refresh ends once the panel has the frame. A frame's
// time is the two together.

const (
	drawFrames = 50                    // N7's 50 frames, in each theme
	drawN7     = 40 * time.Millisecond // N7's p95: logged; met at task 12.1 (30.4–36.2 ms by theme)
	// drawP95 is the p95 the check holds the bar to, the owner's choice of
	// 2026-11-22 at 11.2's stop: 75 ms, about a quarter above 10.3's
	// accurate p95 (53.7–60.3 ms by theme). The owner had accepted "90ms
	// for now" from 10.3's first figures, which counted LVGL's refresh
	// twice. N7's 40 ms goes to 12.1. So 13.1's unattended phase gate
	// passes on today's firmware, and fails if drawing gets slower.
	drawP95  = 75 * time.Millisecond
	drawFor  = 6 * time.Minute // the most one theme's frames may take
	drawStep = 3 * time.Second // frames are read for this long after each step
)

var (
	drawThemes  = []string{"platform", "tracker", "map"}
	drawLine    = regexp.MustCompile(`@L (\d+) draw (\d+) (\S+) (\S+)$`) // ms as it ended, µs, screen, theme
	refreshLine = regexp.MustCompile(`@L (\d+) refresh (\d+) (\d+)$`)    // ms as it ended, µs, and of them flushing
	partsLine   = regexp.MustCompile(`@L \d+ parts (\d+) (\d+) (\d+)$`)  // the drawing's µs laying out, painting, putting the dots
)

// A drawFrame is one frame: its drawing (the ui_render calls since LVGL's
// last refresh, usually one) and the refresh that put it on the panel.
type drawFrame struct {
	screen               string
	draw, refresh, flush time.Duration
}

func (f drawFrame) total() time.Duration { return f.draw + f.refresh }

// p95 is the 95th percentile of ds, by nearest rank.
func p95(ds []time.Duration) time.Duration {
	s := slices.Clone(ds)
	slices.Sort(s)
	return s[int(math.Ceil(0.95*float64(len(s))))-1]
}

// A framePairer pairs the draw check's lines into frames, on the device's
// clock, not in the order they're logged. A drawing's line can come after its
// own refresh's: the hook logs once it has let go of the UI lock, and the
// kit's UI task, which refreshes with it held, may take it first (task
// 10.3's runs, in runlog/board.md). The lock keeps drawing and refreshing
// apart, so a refresh is the frame of every drawing that ended by its start.
// A refresh is settled once the next one is logged: by then its drawing's
// line is in.
type framePairer struct {
	frames map[string][]drawFrame // by theme
	strays int                    // refreshes with no drawing of the firmware's before them
	draws  []drawing              // not yet in a frame
	last   *refresh               // the refresh logged last, not yet settled
}

type drawing struct {
	end           int64 // ms, on the device's clock
	took          time.Duration
	screen, theme string
}

type refresh struct {
	start       int64 // ms
	took, flush time.Duration
}

func newFramePairer() *framePairer { return &framePairer{frames: map[string][]drawFrame{}} }

// line takes one frame-time line, a drawing's (drawLine) or a refresh's
// (refreshLine), and fails on any other.
func (p *framePairer) line(text string) error {
	if m := drawLine.FindStringSubmatch(text); m != nil {
		at, _ := strconv.ParseInt(m[1], 10, 64)
		us, _ := strconv.Atoi(m[2])
		p.draws = append(p.draws, drawing{end: at, took: time.Duration(us) * time.Microsecond, screen: m[3], theme: m[4]})
		return nil
	}
	m := refreshLine.FindStringSubmatch(text)
	if m == nil {
		return fmt.Errorf("a frame-time line the check can't read: %q", text)
	}
	p.settle()
	at, _ := strconv.ParseInt(m[1], 10, 64)
	us, _ := strconv.Atoi(m[2])
	fl, _ := strconv.Atoi(m[3])
	took := time.Duration(us) * time.Microsecond
	p.last = &refresh{start: at - took.Milliseconds(), took: took, flush: time.Duration(fl) * time.Microsecond}
	return nil
}

// settle ends the last refresh's frame: the drawings that ended by its start,
// with 2 ms of slack, since each time is whole ms. The frame is the last
// drawing's screen and theme. A refresh with none is a stray.
func (p *framePairer) settle() {
	if p.last == nil {
		return
	}
	var f drawFrame
	n := 0
	for ; n < len(p.draws) && p.draws[n].end <= p.last.start+2; n++ {
		f.draw += p.draws[n].took
	}
	if n == 0 {
		p.strays++
	} else {
		f.screen, f.refresh, f.flush = p.draws[n-1].screen, p.last.took, p.last.flush
		p.frames[p.draws[n-1].theme] = append(p.frames[p.draws[n-1].theme], f)
	}
	p.draws, p.last = p.draws[n:], nil
}

// TestFramePairing is lane board's review's finding 6 (task 12.1): the
// draw check's pairing of drawings and refreshes, worked by hand, with no
// board. It's the part that went wrong in 10.3's first two runs.
func TestFramePairing(t *testing.T) {
	ms := time.Millisecond
	frames := func(p *framePairer, theme string) []time.Duration {
		var out []time.Duration
		for _, f := range p.frames[theme] {
			out = append(out, f.total())
		}
		return out
	}
	feed := func(t *testing.T, lines ...string) *framePairer {
		t.Helper()
		p := newFramePairer()
		for _, l := range lines {
			if err := p.line(l); err != nil {
				t.Fatal(err)
			}
		}
		p.settle()
		return p
	}

	t.Run("a refresh logged before its drawing", func(t *testing.T) {
		// The drawing ended at 17,025 ms, and its refresh ran 17,025 to 17,059
		// ms; the hook logs the drawing once it lets go of the lock, so the
		// refresh's line comes first (10.3's second run).
		p := feed(t,
			"I (17800) testhooks: @L 17059 refresh 34000 17000",
			"I (17801) testhooks: @L 17025 draw 23000 brief platform")
		if got, want := frames(p, "platform"), []time.Duration{57 * ms}; !slices.Equal(got, want) {
			t.Errorf("frames %v; want one of %v, the drawing and its refresh", got, want)
		}
		if f := p.frames["platform"]; len(f) == 1 && (f[0].screen != "brief" || f[0].draw != 23*ms || f[0].refresh != 34*ms || f[0].flush != 17*ms) {
			t.Errorf("the frame is %+v; want brief, drawn in 23ms, refreshed in 34ms, 17ms of it flushing", f[0])
		}
		if p.strays != 0 {
			t.Errorf("%d strays; want none", p.strays)
		}
	})

	t.Run("a drawing that ends after a refresh starts", func(t *testing.T) {
		// The first refresh starts at 1,000 ms. A drawing ending at 990 ms is
		// its; one ending at 1,003 ms, more than 2 ms after it started, waits
		// for the next refresh, which starts at 1,056 ms.
		p := feed(t,
			"@L 990 draw 20000 board tracker",
			"@L 1003 draw 21000 notice tracker",
			"@L 1034 refresh 34000 17000",
			"@L 1090 refresh 34000 17000")
		if got, want := frames(p, "tracker"), []time.Duration{54 * ms, 55 * ms}; !slices.Equal(got, want) {
			t.Errorf("frames %v; want %v: each drawing with its own refresh", got, want)
		}
		if f := p.frames["tracker"]; len(f) == 2 && (f[0].screen != "board" || f[1].screen != "notice") {
			t.Errorf("the frames' screens are %q and %q; want board, then notice", f[0].screen, f[1].screen)
		}
		if p.strays != 0 {
			t.Errorf("%d strays; want none", p.strays)
		}
	})

	t.Run("a refresh with no drawing before it", func(t *testing.T) {
		p := feed(t,
			"@L 500 refresh 33000 17000",
			"@L 600 draw 20000 board map",
			"@L 655 refresh 34000 17000")
		if p.strays != 1 {
			t.Errorf("%d strays; want 1, the refresh at 467 ms", p.strays)
		}
		if got, want := frames(p, "map"), []time.Duration{54 * ms}; !slices.Equal(got, want) {
			t.Errorf("frames %v; want %v", got, want)
		}
	})

	t.Run("a line that's neither", func(t *testing.T) {
		if err := newFramePairer().line("@L 500 draw x board map"); err == nil {
			t.Error("a drawing's line with no time was taken; want an error")
		}
	})

	t.Run("p95", func(t *testing.T) {
		var ds []time.Duration
		for i := 20; i >= 1; i-- {
			ds = append(ds, time.Duration(i)*ms)
		}
		if got := p95(ds); got != 19*ms {
			t.Errorf("p95 of 1 to 20 ms is %v; want 19ms, by nearest rank", got)
		}
	})
}

// TestBoardDrawTime is task 10.3 (N7). The test build is paired with the
// fixed serve, at fixtureTime, a Saturday night with no session. In each
// theme, set in the profile's [display] and reloaded through the control
// socket as the setup page does (R12.9), the check moves the bar between
// its scenes until 50 frames in that theme have been drawn: a session on
// (the board), three PWR presses (next: the tube screen and the screens
// after it), and the session off (the start screen), as well as the credits
// each reload shows. In each theme, the frames' time, drawing and refresh
// together, must have a p95 of at most drawP95, the owner's 75 ms for now,
// over at least two screens; N7's 40 ms is logged.
func TestBoardDrawTime(t *testing.T) {
	Require(t)
	p := openTouchPrompts(t)
	p.say("")
	p.say("== The drawing-time check (task 10.3), %s: please don't touch the bar or its buttons until it says it's done (about 20 minutes).", time.Now().Format("2006-01-02 15:04"))
	t.Cleanup(func() {
		if t.Failed() {
			p.say("== The drawing-time check failed or stopped (%s).", time.Now().Format("15:04"))
		}
	})
	s, r := PairAndServe(t, "draw_time", fixtureTime, nil)

	fp := newFramePairer()
	frames := fp.frames
	parts := map[string][][3]time.Duration{} // by theme: a drawing's laying out, painting and putting (task 12.1)
	lines, theme := 0, ""                    // frame-time lines read; the last drawing's theme
	collect := func(d time.Duration) {
		t.Helper()
		for deadline := time.Now().Add(d); ; {
			l, ok := s.WaitFor(`@L \d+ (draw|refresh|parts) \d+ `, time.Until(deadline))
			if !ok {
				return
			}
			if m := partsLine.FindStringSubmatch(l.Text); m != nil {
				var p [3]time.Duration
				for i := range p {
					us, _ := strconv.Atoi(m[i+1])
					p[i] = time.Duration(us) * time.Microsecond
				}
				parts[theme] = append(parts[theme], p)
				continue
			}
			lines++
			if m := drawLine.FindStringSubmatch(l.Text); m != nil {
				theme = m[4]
			}
			if err := fp.line(l.Text); err != nil {
				t.Fatalf("%v (the serial log is %s)", err, s.LogPath())
			}
		}
	}

	on := false
	steps := []func(){
		func() {
			if !on {
				r.Session("on", "--for", "1h")
				on = true
			}
		},
		func() { s.Send("@T press PWR 100") },
		func() { s.Send("@T press PWR 100") },
		func() { s.Send("@T press PWR 100") },
		func() {
			if on {
				r.Session("off")
				on = false
			}
		},
	}
	for _, th := range drawThemes {
		r.WriteFile(filepath.Base(r.Profile), testProfile+fmt.Sprintf("\n[display]\ntheme = %q\n", th))
		reload(t, r)
		collect(drawStep)
		deadline := time.Now().Add(drawFor)
		for n := 0; len(frames[th]) < drawFrames; n++ {
			if time.Now().After(deadline) {
				t.Fatalf("%s: %d frames in %v; want %d (the serial log is %s)", th, len(frames[th]), drawFor, drawFrames, s.LogPath())
			}
			if n == 3 && lines == 0 { // a session started, and two screens since: the bar has drawn
				t.Fatalf("no frame-time lines: the firmware logs no frame's drawing or refresh (the serial log is %s)", s.LogPath())
			}
			steps[n%len(steps)]()
			collect(drawStep)
		}
		p.say("   %s: %d frames", th, len(frames[th]))
	}
	collect(time.Second) // the last refresh's drawing
	fp.settle()

	t.Logf("%d refreshes with no drawing of the firmware's before them, not counted (the serial log is %s)", fp.strays, s.LogPath())
	for _, th := range drawThemes {
		fs := frames[th]
		var totals, draws, refreshes, flushes []time.Duration
		screens := map[string]int{}
		for _, f := range fs {
			totals, draws, refreshes, flushes = append(totals, f.total()), append(draws, f.draw), append(refreshes, f.refresh), append(flushes, f.flush)
			screens[f.screen]++
		}
		slices.Sort(totals)
		t.Logf("%s: %d frames on %v; frame time p50 %v, p95 %v, max %v; drawing p95 %v, refresh p95 %v, of it flushing p95 %v",
			th, len(fs), screens, totals[len(totals)/2], p95(totals), totals[len(totals)-1], p95(draws), p95(refreshes), p95(flushes))
		if ps := parts[th]; len(ps) > 0 {
			var layout, paint, put []time.Duration
			for _, p := range ps {
				layout, paint, put = append(layout, p[0]), append(paint, p[1]), append(put, p[2])
			}
			t.Logf("%s: the drawing's parts over %d drawings, p95: laying out %v, painting %v, putting the dots %v", th, len(ps), p95(layout), p95(paint), p95(put))
		}
		if len(screens) < 2 {
			t.Errorf("%s: every frame was on %v; want frames across the scenes", th, screens)
		}
		if got := p95(totals); got > drawP95 {
			t.Errorf("%s: the frames' p95 is %v; want at most %v, the owner's bound (N7's own is %v)", th, got, drawP95, drawN7)
		} else if got > drawN7 {
			t.Logf("%s: N7's %v isn't met yet (p95 %v): task 12.1's", th, drawN7, got)
		}
	}
	p.say("== The drawing-time check is done (%s).", time.Now().Format("15:04"))
}

// reload asks the rig's serve to load its app and profile again, through
// the control socket, as the setup page does when it saves (R12.9), and
// fails t unless serve took them.
func reload(t testing.TB, r *Rig) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	rep, err := ctl.Call(ctx, filepath.Join(r.Home, ".local", "state", "llm-bar", "ctl.sock"), ctl.Request{T: ctl.TypeReload})
	if err != nil || !rep.OK {
		t.Fatalf("reload: %v %s %v", err, rep.Error, rep.Problems)
	}
}
