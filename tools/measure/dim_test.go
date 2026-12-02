package measure

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Phase 2's dimming on the board (task 10.2, R5.1 and R6.6, seam S1-11).
// The test build logs each backlight level the core sets, with the level
// the kit then reads back (testhooks.h's "backlight").

const (
	dimAfter = 60 * time.Second // R5.1: off, with no input, this long
	// dimEarly and dimLate bound the dim, on the device's clock, from the
	// first frame of the start screen: the core starts the 60 s as it takes
	// the line that ends the session, a few ms before that frame is drawn,
	// and the dim waits for the core's deadline and a batch.
	dimEarly = 250 * time.Millisecond
	dimLate  = 1500 * time.Millisecond
	// The profile's [display] levels, not travel-bar's 80 and 8 (docs/llm-bar.md
	// §The look), so a level can only have come from the profile (R6.6).
	dimBright = 60
	dimDim    = 13
)

var (
	backlightLine = regexp.MustCompile(`@L (\d+) backlight (\d+) (\d+)$`)
	drawnAt       = regexp.MustCompile(`@L (\d+) drawn `)
)

// dimProfile is the rig's profile with dimBright and dimDim.
var dimProfile = testProfile + fmt.Sprintf("\n[display]\nbright = %d\ndim    = %d\n", dimBright, dimDim)

// TestBoardDimsWhileOff is task 10.2's first slice (R5.1, R6.6). The test
// build is paired with the fixed serve, its profile's [display] bright 60
// and dim 13. The check starts a session with `llm-bar on`, so the bar is
// bright, ends it with `llm-bar off`, and then, with nobody touching the
// bar, the backlight must drop to the profile's dim 60 s after the start
// screen came back, on the device's clock, and the kit must read that
// level back; the screen is then drawn dimmed. The link must stay up
// throughout (R5.2).
func TestBoardDimsWhileOff(t *testing.T) {
	Require(t)
	p := openTouchPrompts(t)
	p.say("")
	p.say("== The dimming check (task 10.2), %s: please don't touch the bar or its buttons until it says it's done (about 7 minutes).", time.Now().Format("2006-01-02 15:04"))
	t.Cleanup(func() {
		if t.Failed() {
			p.say("== The dimming check failed or stopped (%s).", time.Now().Format("15:04"))
		}
	})
	s, r := PairAndServe(t, "dims_while_off", fixtureTime, func(r *Rig) {
		r.Profile = r.WriteFile("profile.toml", dimProfile)
	})
	k := &touchRig{t: t, s: s, r: r, p: p, also: "|backlight|link"}
	level := -1 // the level the kit read back last
	var touches int
	next := func(d time.Duration) (Line, bool) {
		t.Helper()
		l, ok := k.read(d)
		if !ok {
			return l, false
		}
		if m := backlightLine.FindStringSubmatch(l.Text); m != nil {
			asked, _ := strconv.Atoi(m[2])
			got, _ := strconv.Atoi(m[3])
			if got != asked {
				k.fail("the core set the backlight to %d, and the kit read back %d", asked, got)
			}
			level = got
		}
		if strings.HasSuffix(l.Text, " link down") {
			k.fail("the link went down")
		}
		if m := touchLine.FindStringSubmatch(l.Text); m != nil && m[1] == "down" {
			touches++
		}
		return l, true
	}

	r.Session("on", "--for", "1h")
	for deadline := time.Now().Add(30 * time.Second); !(k.frames > 0 && k.cur.has("extend") && !k.cur.dimmed); {
		if _, ok := next(time.Until(deadline)); !ok {
			k.fail("after llm-bar on, the session strip didn't show within 30 s")
		}
	}
	if level != dimBright {
		k.fail("in a session the backlight is at %d; want the profile's bright, %d (R6.6)", level, dimBright)
	}

	r.Session("off")
	off := int64(-1)
	for deadline := time.Now().Add(20 * time.Second); off < 0; {
		l, ok := next(time.Until(deadline))
		if !ok {
			k.fail("after llm-bar off, the start screen didn't show within 20 s")
		}
		if m := drawnAt.FindStringSubmatch(l.Text); m != nil && k.cur.has(offButtons[0].action) && !k.cur.has("extend") {
			off, _ = strconv.ParseInt(m[1], 10, 64)
		}
	}
	touches = 0
	dimAt := int64(-1)
	for deadline := time.Now().Add(dimAfter + 15*time.Second); dimAt < 0; {
		l, ok := next(time.Until(deadline))
		if !ok {
			k.fail("the backlight didn't change within %v of the start screen: it stayed at %d", dimAfter+15*time.Second, level)
		}
		if m := backlightLine.FindStringSubmatch(l.Text); m != nil {
			dimAt, _ = strconv.ParseInt(m[1], 10, 64)
		}
	}
	after := time.Duration(dimAt-off) * time.Millisecond
	t.Logf("the start screen at %d ms, the backlight to %d at %d ms: %v later (the serial log is %s)", off, level, dimAt, after, s.LogPath())
	if touches > 0 {
		k.fail("%d touches came while the check waited for the dim: it can't tell when the 60 s started", touches)
	}
	if level != dimDim {
		k.fail("off, the backlight went to %d; want the profile's dim, %d (R5.1, R6.6)", level, dimDim)
	}
	if after < dimAfter-dimEarly || after > dimAfter+dimLate {
		k.fail("the backlight dimmed %v after the start screen came back; want %v (R5.1)", after, dimAfter)
	}
	if !k.waitFrame(5*time.Second, func(f touchFrame) bool { return f.dimmed }) {
		k.fail("the backlight dimmed, but no frame was drawn dimmed within 5 s")
	}
	p.say("== The dimming check is done (%s): the backlight went from %d to %d, %.1f s after the start screen came back.", time.Now().Format("15:04"), dimBright, dimDim, after.Seconds())
}
