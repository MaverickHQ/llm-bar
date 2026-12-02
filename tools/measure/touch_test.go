package measure

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Phase 2's touch on the board (task 10.1, N5 and N11, seam S1-11). The owner
// taps the bar; the check reads, from the test build's serial log, what each
// tap began and lifted on, the verb it sent and the row it selected. The
// session's output never reaches the owner, so each prompt is appended, one
// line at a time, to OutDir/touch-prompts.txt, which the owner watches with
// `tail -f` at the bar.

const (
	touchWait  = 90 * time.Second // each step waits this long for its tap; then it's missing, and the check stops
	touchLift  = 30 * time.Second // ... and this long for the finger to lift
	touchIn    = 10               // px: N5's "10 px in from each edge"
	touchRows  = 20               // N11's 20 taps on the board's rows
	touchTries = 3                // a tap that only woke the dimmed bar (R2.4) is asked for again, this often
)

// RequireTouch skips t unless LLMBAR_TOUCH=1 as well as LLMBAR_BOARD=1: the
// owner is at the bar to tap. Without it an unattended run, such as 13.1's
// phase gate, would wait touchWait for the first tap, report it missing and
// fail (the owner's choice after 10.1's run, 2026-11-22).
func RequireTouch(t testing.TB) {
	t.Helper()
	Require(t)
	if os.Getenv("LLMBAR_TOUCH") != "1" {
		t.Skip("the touch check needs the owner at the bar to tap: set LLMBAR_TOUCH=1 as well as LLMBAR_BOARD=1")
	}
}

// A touchButton is a button N5 taps: its action's id, as design §Protocol
// (the controls) gives the session pack's, and whether it's on the start
// screen (the off card) or in the board's session strip. Its label is read
// from what the bar drew (R3.1's choices, R3.2's +15, Mute and End).
type touchButton struct {
	action string
	start  bool
}

var (
	offButtons   = []touchButton{{"start:30m", true}, {"start:1h", true}, {"start:90m", true}, {"start:2h", true}}
	stripButtons = []touchButton{{"extend", false}, {"mute", false}, {"end", false}}
	touchSpots   = []string{"centre", "left", "right", "top", "bottom"}
)

// where names b's screen and place for the owner, by what the bar shows. The
// first run's prompts said "the off screen" and "the session strip", which
// the owner read as off the glass and as the ON UNTIL timeline (task 10.1's
// first two runs, in runlog/board.md).
func (b touchButton) where(label string) string {
	if b.start {
		return fmt.Sprintf("on the start screen (travel-bar is off), the %s box along the bottom", label)
	}
	return fmt.Sprintf("on the board, the boxed %s button at the bottom right (not the ON UNTIL timeline)", label)
}

// screen names b's screen in the check's log.
func (b touchButton) screen() string {
	if b.start {
		return "the start screen"
	}
	return "the session strip"
}

// A touchTarget is one of a frame's touch targets, as the test build logs
// them (testhooks.h): a row, the title or an action's button, in panel px.
type touchTarget struct {
	kind          string // row, title or action
	index         int    // the render model's row or strip button
	x, y, w, h    int
	action, label string // a button's
}

// spot is where a tap at spot aims on t: its centre, or touchIn px in from
// an edge.
func (t touchTarget) spot(spot string) (x, y int) {
	cx, cy := t.x+t.w/2, t.y+t.h/2
	switch spot {
	case "left":
		return t.x + touchIn, cy
	case "right":
		return t.x + t.w - 1 - touchIn, cy
	case "top":
		return cx, t.y + touchIn
	case "bottom":
		return cx, t.y + t.h - 1 - touchIn
	}
	return cx, cy
}

// A touchFrame is a frame the test build drew, with its touch targets.
type touchFrame struct {
	screen   string
	selected int  // the render model's selected row
	rowStrip bool // the strip shows a tapped row's actions (R7.3), not the strip card's
	dimmed   bool
	targets  []touchTarget
}

func (f touchFrame) action(id string) (touchTarget, bool) {
	for _, t := range f.targets {
		if t.kind == "action" && t.action == id {
			return t, true
		}
	}
	return touchTarget{}, false
}

func (f touchFrame) has(id string) bool {
	_, ok := f.action(id)
	return ok
}

// rows are the frame's row targets, top to bottom.
func (f touchFrame) rows() []touchTarget {
	var rows []touchTarget
	for _, t := range f.targets {
		if t.kind == "row" {
			rows = append(rows, t)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].y < rows[j].y })
	return rows
}

// name is what the owner sees at the hit as the core logged it.
func (f touchFrame) name(hit string) string {
	kind, index, _ := strings.Cut(hit, " ")
	i, _ := strconv.Atoi(index)
	switch kind {
	case "action":
		for _, t := range f.targets {
			if t.kind == "action" && t.index == i {
				return fmt.Sprintf("the %s button", t.label)
			}
		}
	case "row":
		for place, t := range f.rows() {
			if t.index == i {
				return "the " + rowPlace(place) + " row"
			}
		}
	case "title":
		return "the title"
	}
	return "nothing (" + hit + ")"
}

var (
	drawnLine  = regexp.MustCompile(`@L \d+ drawn (\S+) selected (\d+) strip (card|row) dimmed ([01]) targets (\d+)$`)
	targetLine = regexp.MustCompile(`@L \d+ target (row|title|action) (\d+) (-?\d+) (-?\d+) (\d+) (\d+)(?: (\S+) (.+))?$`)
	touchLine  = regexp.MustCompile(`@L \d+ touch (down|up) (-?\d+) (-?\d+) (none|title|row \d+|action \d+)$`)
	verbLine   = regexp.MustCompile(`@L \d+ send verb (\S+)(?: (\S+))?$`)
)

// touchPrompts is the owner's prompt file, OutDir/touch-prompts.txt,
// appended to a line at a time, so `tail -f` shows each as it's written.
type touchPrompts struct {
	t *testing.T
	f *os.File
}

func openTouchPrompts(t *testing.T) *touchPrompts {
	t.Helper()
	f, err := os.OpenFile(filepath.Join(OutDir(t), "touch-prompts.txt"), os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	return &touchPrompts{t: t, f: f}
}

func (p *touchPrompts) say(format string, a ...any) {
	line := fmt.Sprintf(format, a...)
	fmt.Fprintln(p.f, line)
	p.t.Logf("prompt: %s", line)
}

// A touchTap is one tap as the core took it.
type touchTap struct {
	down, up     string     // what it began and lifted on: "action 1", "row 0", "title" or "none"
	x, y         int        // where it began, in panel px
	ux, uy       int        // where it lifted
	seen         touchFrame // the frame the finger saw as it began
	woke         bool       // it began on a dimmed screen, so it only brightened it (R2.4)
	verb, action string     // the verb it sent, if any
	after        touchFrame // the frame once the core had acted
}

// A touchResult is one step's outcome, and why, if it missed.
type touchResult struct {
	n          int
	what, spot string
	target     touchTarget
	tap        touchTap
	hit        bool
	why        string
}

// A touchRig reads the test build's frames, touches and verbs, and prompts
// the owner.
type touchRig struct {
	t      *testing.T
	s      *Serial
	r      *Rig
	p      *touchPrompts
	cur    touchFrame // the last frame drawn
	frames int
	total  int
	also   string // more of the hooks' lines read takes, as "|backlight|link": the dimming check's (10.2)
}

// read takes the hooks' next frame, touch or verb line within d, or one of
// also's, reading a frame's target lines with it.
func (k *touchRig) read(d time.Duration) (Line, bool) {
	k.t.Helper()
	l, ok := k.s.WaitFor(`@L \d+ (drawn|touch|send verb`+k.also+`) `, d)
	if !ok {
		return l, false
	}
	m := drawnLine.FindStringSubmatch(l.Text)
	if m == nil {
		return l, true
	}
	f := touchFrame{screen: m[1], rowStrip: m[3] == "row", dimmed: m[4] == "1"}
	f.selected, _ = strconv.Atoi(m[2])
	n, _ := strconv.Atoi(m[5])
	for i := 0; i < n; i++ {
		tl := k.s.Wait(`@L \d+ target `, 2*time.Second)
		tm := targetLine.FindStringSubmatch(tl.Text)
		if tm == nil {
			k.t.Fatalf("a target line the check can't read: %q (the serial log is %s)", tl.Text, k.s.LogPath())
		}
		var v [5]int
		for j := range v {
			v[j], _ = strconv.Atoi(tm[2+j])
		}
		f.targets = append(f.targets, touchTarget{kind: tm[1], index: v[0], x: v[1], y: v[2], w: v[3], h: v[4], action: tm[7], label: tm[8]})
	}
	k.cur = f
	k.frames++
	return l, true
}

// waitFrame reads until the frame drawn last satisfies ok, for up to d.
func (k *touchRig) waitFrame(d time.Duration, ok func(touchFrame) bool) bool {
	k.t.Helper()
	deadline := time.Now().Add(d)
	for k.frames == 0 || !ok(k.cur) {
		if time.Now().After(deadline) {
			return false
		}
		if _, more := k.read(time.Until(deadline)); !more {
			return false
		}
	}
	return true
}

// settle reads, dropping touches, for d, and gives how many touches began.
func (k *touchRig) settle(d time.Duration) (touches int) {
	k.t.Helper()
	for deadline := time.Now().Add(d); time.Now().Before(deadline); {
		l, ok := k.read(time.Until(deadline))
		if !ok {
			return touches
		}
		if m := touchLine.FindStringSubmatch(l.Text); m != nil && m[1] == "down" {
			touches++
		}
	}
	return touches
}

// ready readies the screen with prepare, until for a whole second no touch
// began and ok holds: a stray touch before a prompt (a bounce, or a second
// tap) can start a session or select a row, and then the screen is readied
// again. The second run stopped on one (step 38's 30 min went before its
// prompt).
func (k *touchRig) ready(step string, prepare func(), ok func(touchFrame) bool) {
	k.t.Helper()
	for try := 0; try < 5; try++ {
		prepare()
		if k.settle(time.Second) == 0 && ok(k.cur) {
			return
		}
	}
	k.fail("step %s: the screen didn't stay ready for its prompt (touches kept coming)", step)
}

func has(id string) func(touchFrame) bool {
	return func(f touchFrame) bool { return f.has(id) && !f.dimmed }
}

// offScreen readies the off screen, with the off card's choices (R1.1, R3.1).
func (k *touchRig) offScreen(id string) {
	k.t.Helper()
	if k.frames > 0 && has(id)(k.cur) {
		return
	}
	k.r.Session("off")
	if !k.waitFrame(20*time.Second, has(id)) {
		k.fail("after llm-bar off, the off screen with %s didn't show within 20 s", id)
	}
}

// stripScreen readies the board in a session, the session strip's buttons
// showing (R3.2), not a tapped row's.
func (k *touchRig) stripScreen(id string) {
	k.t.Helper()
	ok := func(f touchFrame) bool { return has(id)(f) && !f.rowStrip }
	if k.frames > 0 && ok(k.cur) {
		return
	}
	if k.cur.rowStrip && k.waitFrame(12*time.Second, ok) { // a row's actions give way after 8 s (R7.3)
		return
	}
	k.p.say("   (the bar is being reset: wait for the next prompt)")
	k.r.Session("off")
	k.waitFrame(20*time.Second, has(offButtons[0].action))
	k.r.Session("on", "--for", "1h")
	if !k.waitFrame(30*time.Second, ok) {
		k.fail("after llm-bar on, the session strip with %s didn't show within 30 s", id)
	}
}

// boardRows readies the board in a session, with its rows.
func (k *touchRig) boardRows() {
	k.t.Helper()
	ok := func(f touchFrame) bool { return f.screen == "board" && !f.dimmed && len(f.rows()) > 0 }
	if k.frames > 0 && ok(k.cur) {
		return
	}
	k.stripScreen(stripButtons[0].action)
	if !k.waitFrame(30*time.Second, ok) {
		k.fail("in a session, the board showed no rows within 30 s")
	}
}

func (k *touchRig) fail(format string, a ...any) {
	k.t.Helper()
	msg := fmt.Sprintf(format, a...)
	k.p.say("The check stopped: %s.", msg)
	k.t.Fatalf("%s (the serial log is %s)", msg, k.s.LogPath())
}

// awaitTap waits up to touchWait for a touch to begin, then for its lift,
// then up to 2 s for done to say the core has acted.
func (k *touchRig) awaitTap(step string, done func(touchTap) bool) touchTap {
	k.t.Helper()
	var tp touchTap
	deadline := time.Now().Add(touchWait)
	for tp.down == "" {
		l, ok := k.read(time.Until(deadline))
		if !ok || time.Now().After(deadline) {
			k.p.say("%s: no tap came within %v, so it's missing. The check stops here.", step, touchWait)
			k.t.Fatalf("step %s: no tap within %v: missing, not a miss, and the check stops (the serial log is %s)", step, touchWait, k.s.LogPath())
		}
		if m := touchLine.FindStringSubmatch(l.Text); m != nil && m[1] == "down" {
			tp.down, tp.seen, tp.woke = m[4], k.cur, k.cur.dimmed
			tp.x, _ = strconv.Atoi(m[2])
			tp.y, _ = strconv.Atoi(m[3])
		}
	}
	lift := time.Now().Add(touchLift)
	for tp.up == "" && time.Now().Before(lift) {
		l, ok := k.read(time.Until(lift))
		if !ok {
			break
		}
		if m := touchLine.FindStringSubmatch(l.Text); m != nil && m[1] == "up" {
			tp.up = m[4]
			tp.ux, _ = strconv.Atoi(m[2])
			tp.uy, _ = strconv.Atoi(m[3])
		}
	}
	for acted := time.Now().Add(2 * time.Second); time.Now().Before(acted); {
		tp.after = k.cur
		if done(tp) {
			break
		}
		l, ok := k.read(time.Until(acted))
		if !ok {
			break
		}
		if m := verbLine.FindStringSubmatch(l.Text); m != nil && tp.verb == "" {
			tp.verb, tp.action = m[1], m[2]
		}
	}
	tp.after = k.cur
	return tp
}

func rowPlace(i int) string {
	if names := []string{"top", "second", "third"}; i < len(names) {
		return names[i]
	}
	return fmt.Sprintf("%dth", i+1)
}

func spotWords(spot string) string {
	if spot == "centre" {
		return "at its centre"
	}
	return fmt.Sprintf("near its %s edge, about %d px in", spot, touchIn)
}

// buttonStep prompts a tap on b at spot and judges it: a hit began and
// lifted on b, and sent b's act (R2.2).
func (k *touchRig) buttonStep(n int, b touchButton, spot string) touchResult {
	k.t.Helper()
	step := fmt.Sprintf("%d/%d", n, k.total)
	for try := 1; ; try++ {
		prepare, ok := func() { k.stripScreen(b.action) }, func(f touchFrame) bool { return has(b.action)(f) && !f.rowStrip }
		if b.start {
			prepare, ok = func() { k.offScreen(b.action) }, has(b.action)
		}
		k.ready(step, prepare, ok) // a touch before the prompt isn't its tap
		tg, _ := k.cur.action(b.action)
		k.p.say("%s: %s: tap %s", step, b.where(tg.label), spotWords(spot))
		tp := k.awaitTap(step, func(tp touchTap) bool { return tp.verb != "" })
		res := touchResult{n: n, what: tg.label + " on " + b.screen(), spot: spot, target: tg, tap: tp}
		if seen, ok := tp.seen.action(b.action); ok {
			res.target = seen
		}
		want := fmt.Sprintf("action %d", res.target.index)
		switch {
		case tp.woke && try < touchTries:
			k.p.say("   that tap woke the bar, which had dimmed, and did nothing else (R2.4): the same again")
			continue
		case !tp.seen.has(b.action):
			res.why = fmt.Sprintf("%s wasn't on the screen as the tap began", tg.label)
		case tp.down != want:
			res.why = "it began on " + tp.seen.name(tp.down)
		case tp.up != want:
			res.why = "it lifted on " + tp.seen.name(tp.up)
		case tp.verb != "act" || tp.action != b.action:
			res.why = fmt.Sprintf("it sent %q %q, not act %s", tp.verb, tp.action, b.action)
		default:
			res.hit = true
		}
		k.report(res)
		switch {
		case tp.verb == "act" && strings.HasPrefix(tp.action, "start:"): // the session starts: the off card goes
			k.waitFrame(15*time.Second, func(f touchFrame) bool { return !f.has(tp.action) })
			k.settle(time.Second) // a bounce lands on the board, not on the next prompt's start screen
		case tp.verb == "act" && tp.action == "end": // End asks first (R3.2)
			k.waitFrame(10*time.Second, has("confirm:end"))
		default:
			k.settle(1500 * time.Millisecond)
		}
		return res
	}
}

// rowStep prompts a tap at the centre of the board's row at place and judges
// it: a hit began and lifted on the row, and selected it, its actions taking
// the strip (R2.3, R7.3).
func (k *touchRig) rowStep(n, place int) touchResult {
	k.t.Helper()
	step := fmt.Sprintf("%d/%d", n, k.total)
	// The tap must change the selection, so it shows: a row already selected, its actions in the strip,
	// waits them out (R7.3's 8 s).
	fresh := func(f touchFrame) bool {
		rows := f.rows()
		return f.screen == "board" && !f.dimmed && len(rows) > 0 && !(f.rowStrip && f.selected == rows[place%len(rows)].index)
	}
	k.ready(step, func() {
		k.boardRows()
		if !fresh(k.cur) {
			k.waitFrame(12*time.Second, func(f touchFrame) bool { return !f.rowStrip })
		}
	}, fresh)
	rows := k.cur.rows()
	place %= len(rows)
	tg := rows[place]
	k.p.say("%s: on the board, the %s bus row: tap its middle", step, rowPlace(place))
	tp := k.awaitTap(step, func(tp touchTap) bool {
		return tp.up != "" && tp.after.rowStrip && fmt.Sprintf("row %d", tp.after.selected) == tp.down
	})
	res := touchResult{n: n, what: "the board's " + rowPlace(place) + " row", spot: "centre", target: tg, tap: tp}
	if seen := tp.seen.rows(); place < len(seen) {
		res.target = seen[place]
	}
	hit := fmt.Sprintf("row %d", res.target.index)
	switch {
	case tp.woke:
		res.why = "it woke the bar, which had dimmed in a session"
	case tp.down != hit:
		res.why = "it began on " + tp.seen.name(tp.down)
	case tp.up != hit:
		res.why = "it lifted on " + tp.seen.name(tp.up)
	case !tp.after.rowStrip || tp.after.selected != res.target.index:
		res.why = fmt.Sprintf("the row wasn't selected: the frame after has row %d selected, its actions in the strip %v", tp.after.selected, tp.after.rowStrip)
	default:
		res.hit = true
	}
	k.report(res)
	return res
}

// report tells the owner the outcome, and logs where the tap fell on its
// target: px in from its left, right, top and bottom edges.
func (k *touchRig) report(res touchResult) {
	if res.hit {
		k.p.say("   hit")
	} else {
		k.p.say("   missed: %s", res.why)
	}
	t, tp := res.target, res.tap
	ax, ay := t.spot(res.spot)
	k.t.Logf("%d/%d %s, %s: aimed (%d,%d), tapped (%d,%d), lifted (%d,%d); in from left %d, right %d, top %d, bottom %d px; %s; %s",
		res.n, k.total, res.what, res.spot, ax, ay, tp.x, tp.y, tp.ux, tp.uy,
		tp.x-t.x, t.x+t.w-1-tp.x, tp.y-t.y, t.y+t.h-1-tp.y, map[bool]string{true: "hit", false: "missed: " + res.why}[res.hit],
		fmt.Sprintf("target %s %d at (%d,%d) %dx%d", t.kind, t.index, t.x, t.y, t.w, t.h))
}

// TestBoardTouchAccuracy is task 10.1 (N5, N11; R2.1, R7.5). The test build
// is paired with the fixed serve, whose clock starts at fixtureTime, a
// Saturday night with no session (R1.1), so the bar shows the off screen.
// The owner, at the bar, is prompted to tap:
//   - each board row at its centre, 20 taps over the rows, in a session
//     the check starts with `llm-bar on` (N11);
//   - each of the session strip's +15, Mute and End, at its centre and
//     10 px in from each edge (N5);
//   - each of the off card's 30 min, 1 h, 90 min and 2 h, the same (N5).
//
// A button's tap is a hit when it began and lifted on that button and sent
// its act (R2.2); a row's when it began and lifted on that row and selected
// it, its actions taking the strip (R2.3, R7.3). Every tap must hit: 35 of
// 35 for buttons, 20 of 20 for rows. Between steps the check puts the
// screen back with `llm-bar off` and `llm-bar on`, as a tap on a choice
// starts a session and End asks Yes or No.
func TestBoardTouchAccuracy(t *testing.T) {
	RequireTouch(t)
	p := openTouchPrompts(t)
	p.say("")
	p.say("== The touch check (task 10.1), %s. Building and flashing the test build, then pairing: about 5 minutes.", time.Now().Format("2006-01-02 15:04"))
	p.say("== Then tap what each line asks, on the bar; each waits up to %v. The bar starts and ends its own sessions between taps.", touchWait)
	p.say("== The start screen: travel-bar is off, with four boxes along the bottom: 30 min, 1 h, 90 min and 2 h.")
	p.say("== The board: bus rows at the top; along the bottom, the ON UNTIL timeline on the left (not a button) and the boxed +15, MUTE and END buttons on the right.")
	p.say("== Tap with one finger, and hold the bar by its frame: a thumb or palm resting on the glass is a second touch, and the bar reads only the first.")
	p.say("== Wait for each prompt; a tap before it, or while the bar is being reset, isn't counted.")
	t.Cleanup(func() {
		if t.Failed() {
			p.say("== The touch check failed or stopped (%s).", time.Now().Format("15:04"))
		}
	})
	s, r := PairAndServe(t, "touch_accuracy", fixtureTime, nil)
	k := &touchRig{t: t, s: s, r: r, p: p, total: touchRows + 5*len(stripButtons) + 5*len(offButtons)}
	if !k.waitFrame(60*time.Second, has(offButtons[0].action)) {
		k.fail("with no session, the off screen's choices didn't show within 60 s (R1.1, R3.1)")
	}
	p.say("== Paired. %d taps: the board's bus rows, then its +15, MUTE and END buttons, then the start screen's boxes.", k.total)

	var buttons, rows []touchResult
	n := 0
	for i := 0; i < touchRows; i++ {
		n++
		rows = append(rows, k.rowStep(n, i))
	}
	for _, group := range [][]touchButton{stripButtons, offButtons} {
		for _, b := range group {
			for _, spot := range touchSpots {
				n++
				buttons = append(buttons, k.buttonStep(n, b, spot))
			}
		}
	}

	score := func(rs []touchResult) (hits int) {
		for _, r := range rs {
			if r.hit {
				hits++
			} else {
				t.Errorf("step %d/%d, %s, %s: missed: %s", r.n, k.total, r.what, r.spot, r.why)
			}
		}
		return hits
	}
	bh, rh := score(buttons), score(rows)
	p.say("== Done: buttons %d of %d hit (N5), rows %d of %d (N11).", bh, len(buttons), rh, len(rows))
	t.Logf("buttons %d of %d hit (N5), rows %d of %d (N11); the serial log is %s", bh, len(buttons), rh, len(rows), s.LogPath())
}
