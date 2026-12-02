package e2e

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// Lane sessions' host end-to-end tests (S1-13, phase 2's R1): serve runs the
// example app, which has a [session] as design §App config additions gives
// it (session.default from the profile, 90m by default; max 2h; choices
// 30m, 1h, 90m and 2h; step 15m), and the tests drive it through the CLI,
// the fake clock and devsim.

// mondayEarly is 07:00 on Monday 2 November 2026, in London (UTC in
// November): the hour after it holds the example's brief, composed at 07:32
// for 07:35, and the commute window, so an app that weren't off would call
// the LLM in it as well as poll.
const mondayEarly = "2026-11-02T07:00:00Z"

// sessionScript answers every op, so that a call the session should have
// stopped would succeed, and show.
func sessionScript(t *testing.T, r *rig) string {
	t.Helper()
	return r.llmScript(t,
		`{"op":"brief","input_sha256":"*","output":{"lines":["Buses running, dry morning"]}}`,
		`{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"severe","line":"Diverted away from your stop"}}`,
	)
}

// llmCalls is the ops' calls today, from `llm-bar status --json`'s spend.
func llmCalls(t *testing.T, r *rig) int {
	t.Helper()
	stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
	if code != 0 {
		t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
	}
	var st struct {
		Spend []struct {
			Op    string `json:"op"`
			Calls int    `json:"calls"`
		} `json:"spend"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("status --json printed what isn't JSON: %v\n%s", err, stdout)
	}
	n := 0
	for _, s := range st.Spend {
		n += s.Calls
	}
	return n
}

// TestOffMeansSilent is lane sessions' tracer bullet (S1-13, R1.1, N3):
// serve, with no session for an hour on its clock (10 s at 360×), makes no
// request to fixturesrv and no call to the fake LLM, and the pager shows the
// off card, design §Protocol (the controls)'s, and nothing else. The off
// card is an interrupt notice, so it holds the bar's screen (R7.9, ADR
// 0011).
func TestOffMeansSilent(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", mondayEarly, "--speed", "360", "--llm-script", sessionScript(t, r))
	d := r.pager(t)

	off := cardFor(t, d, "session:off")
	if off.Type != "notice" || off.Class != "interrupt" || !slices.Equal(off.Lines, []string{"travel-bar is off"}) {
		t.Errorf("the off card is a %s %s with lines %q; want an interrupt notice reading %q", off.Class, off.Type, off.Lines, "travel-bar is off")
	}
	for end := time.Now().Add(11 * time.Second); time.Now().Before(end); {
		line, err := d.Recv(time.Until(end))
		if err != nil {
			continue
		}
		if m, err := protocol.Decode([]byte(line)); err == nil {
			if c, ok := m.(protocol.CardMsg); ok && c.Card.ID != "session:off" {
				t.Errorf("while off, the pager got card %s: %q", c.Card.ID, c.Card.Lines)
			}
		}
	}
	if q := r.fx.Requests(); len(q) != 0 {
		t.Errorf("while off for an hour, serve made %d requests to fixturesrv, the first %s %s; want none (N3)", len(q), q[0].Method, q[0].Path)
	}
	if n := llmCalls(t, r); n != 0 {
		t.Errorf("while off for an hour, the ops called the LLM %d times; want none (N3)", n)
	}
}

// offRig is a rig serving the example app at the fixture's time, and its
// pager, which has the off card.
func offRig(t *testing.T, args ...string) (*rig, *devsim.Device) {
	t.Helper()
	r := newRig(t)
	r.serve(t, append([]string{"--clock", fixtureTime}, args...)...)
	d := r.pager(t)
	cardFor(t, d, "session:off")
	return r, d
}

// on runs `llm-bar on args…`, and fails the test unless it exits 0.
func (r *rig) on(t *testing.T, args ...string) {
	t.Helper()
	if _, stderr, code := r.llmBarCLI(t, append([]string{"on"}, args...)...); code != 0 {
		t.Fatalf("on %s: exit %d, stderr %q; want exit 0", strings.Join(args, " "), code, stderr)
	}
}

// untilAll reads the pager's lines until each of wants has held for one,
// within within, and fails the test if they don't.
func untilAll(t *testing.T, d *devsim.Device, within time.Duration, wants map[string]func(protocol.Message) bool) {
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
}

func isCard(id string) func(protocol.Message) bool {
	return func(m protocol.Message) bool { c, ok := m.(protocol.CardMsg); return ok && c.Card.ID == id }
}

func isClear(id string) func(protocol.Message) bool {
	return func(m protocol.Message) bool { c, ok := m.(protocol.Clear); return ok && c.ID == id }
}

// TestOnStartsSessionAndFillsBoard (S1-13, R1.2, R1.3, N2): with the app off,
// `llm-bar on --for 1h` exits 0; every poll source fetches at once, the off
// card is cleared, and the board fills within one poll of arrivals (its
// every, 30 s) + 2 s.
func TestOnStartsSessionAndFillsBoard(t *testing.T) {
	r, d := offRig(t)
	begin := time.Now()
	r.on(t, "--for", "1h")
	time.Sleep(2*time.Second - time.Since(begin))
	fetched := map[string]bool{}
	for _, q := range r.fx.Requests() {
		fetched[q.Path] = true
	}
	for _, path := range []string{arrivalsURL, disruptionsURL, statusURL, "/v1/forecast"} {
		if !fetched[path] {
			t.Errorf("within 2 s of on, serve didn't fetch %s; want every poll source at once (R1.3)", path)
		}
	}
	untilAll(t, d, 32*time.Second-time.Since(begin), map[string]func(protocol.Message) bool{
		"clear of the off card":  isClear("session:off"),
		"board card for LTZ1294": isCard(ltz1294),
	})
}

// TestOnRefusesOverMax (S1-1, R1.2): `llm-bar on --for 3h`, past the app's
// session.max of 2h, exits 2 and names session.max, and no session starts:
// serve fetches nothing.
func TestOnRefusesOverMax(t *testing.T) {
	r, _ := offRig(t)
	_, stderr, code := r.llmBarCLI(t, "on", "--for", "3h")
	if code != 2 || !strings.Contains(stderr, "session.max") {
		t.Errorf("on --for 3h: exit %d, stderr %q; want exit 2, naming session.max", code, stderr)
	}
	time.Sleep(2 * time.Second)
	if q := r.fx.Requests(); len(q) != 0 {
		t.Errorf("after the refused on, serve made %d requests to fixturesrv; want none", len(q))
	}
}

// TestOffEndsSession (S1-1, R1.2): in a session, `llm-bar off` exits 0 and
// ends it: the session's board card is cleared and the off card is back
// within 5 s (R1.4's end).
func TestOffEndsSession(t *testing.T) {
	r, d := offRig(t)
	r.on(t, "--for", "1h")
	cardFor(t, d, ltz1294)
	if _, stderr, code := r.llmBarCLI(t, "off"); code != 0 {
		t.Fatalf("off: exit %d, stderr %q; want exit 0", code, stderr)
	}
	untilAll(t, d, 5*time.Second, map[string]func(protocol.Message) bool{
		"clear of LTZ1294's board card": isClear(ltz1294),
		"off card":                      isCard("session:off"),
	})
}

// sessionJSON is `llm-bar status --json`'s session, with each field a
// pointer, so a missing one shows.
type sessionJSON struct {
	On      *bool      `json:"on"`
	Started *time.Time `json:"started"`
	Ends    *time.Time `json:"ends"`
}

// statusSession is `llm-bar status --json`'s session, nil if it has none.
func statusSession(t *testing.T, r *rig) *sessionJSON {
	t.Helper()
	stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
	if code != 0 {
		t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
	}
	var st struct {
		Session *sessionJSON `json:"session"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("status --json printed what isn't JSON: %v\n%s", err, stdout)
	}
	return st.Session
}

// TestStatusShowsSession (S1-1, R1.2): `status --json` has session: {on,
// started, ends}. Off, it's on false. After `on --for 1h`, it's on, started
// on serve's clock, just after the fixture's time, and ends an hour after it
// started.
func TestStatusShowsSession(t *testing.T) {
	r, _ := offRig(t)
	if s := statusSession(t, r); s == nil || s.On == nil || *s.On {
		t.Errorf("off, status's session is %+v; want on false", s)
	}
	r.on(t, "--for", "1h")
	s := statusSession(t, r)
	if s == nil || s.On == nil || s.Started == nil || s.Ends == nil {
		t.Fatalf("on, status's session is %+v; want on, started and ends", s)
	}
	start, _ := time.Parse(time.RFC3339, fixtureTime)
	if !*s.On || s.Started.Before(start) || s.Started.After(start.Add(time.Minute)) || !s.Ends.Equal(s.Started.Add(time.Hour)) {
		t.Errorf("on, status's session is on %v, started %v, ends %v; want on, started just after %s, ending 1 h later", *s.On, *s.Started, *s.Ends, fixtureTime)
	}
}

// TestWarnFollowsTheProfile (S1-13, R1.5, R12.5): `on --for 5m` leaves 10
// minutes or less at once, so the pager gets the ends-soon warning, unless
// the profile's [session] says warn = false.
func TestWarnFollowsTheProfile(t *testing.T) {
	r, d := offRig(t)
	r.on(t, "--for", "5m")
	cardFor(t, d, "session:warn")

	r2 := newRig(t)
	profile := filepath.Join(r2.home, "profile.toml")
	if err := os.WriteFile(profile, []byte(testProfile+"\n[session]\nwarn = false\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r2.serve(t, "--profile", profile, "--clock", fixtureTime)
	d2 := r2.pager(t)
	cardFor(t, d2, "session:off")
	r2.on(t, "--for", "5m")
	for _, line := range drain(d2) {
		if strings.Contains(line, `"session:warn"`) {
			t.Errorf("with warn = false, the pager got the warning: %s", line)
		}
	}
}

// TestSessionSurvivesRestart (S1-13, R1.4, design §Architecture's
// session.json): serve, stopped 10 minutes into a 1 h session and started
// again, resumes it until the same ends, and polls: the board fills. Stopped
// and started again a second past that ends, it's off, and the pager has the
// off card.
func TestSessionSurvivesRestart(t *testing.T) {
	r, _ := offRig(t)
	r.on(t, "--for", "1h")
	s := statusSession(t, r)
	if s == nil || s.Ends == nil {
		t.Fatalf("on, status's session is %+v; want an end", s)
	}
	ends := *s.Ends
	r.stop()

	start, _ := time.Parse(time.RFC3339, fixtureTime)
	r.serve(t, "--clock", start.Add(10*time.Minute).Format(time.RFC3339))
	if s := statusSession(t, r); s == nil || s.On == nil || !*s.On || s.Ends == nil || !s.Ends.Equal(ends) {
		t.Errorf("restarted 10 minutes in, status's session is %+v; want on until %v", s, ends)
	}
	// The board's first row: at 23:24, worked by hand as ltz1294 is, the 88
	// YY66OYJ's (23:31:36, leaving in 2; LTZ1294 and BD65EWS are missed).
	cardFor(t, r.pager(t), "tfl:row:1")
	r.stop()

	r.serve(t, "--clock", ends.Add(time.Second).Format(time.RFC3339))
	if s := statusSession(t, r); s == nil || s.On == nil || *s.On {
		t.Errorf("restarted a second past %v, status's session is %+v; want off", ends, s)
	}
	cardFor(t, r.pager(t), "session:off")
}

// TestServeNotesNameTheModel (S1-13, phase 2's R9.5): serve's triage and
// brief name the example's [ops.triage] and [ops.brief] model,
// claude-opus-5-5, in their cards' notes: the triaged disruption's says
// "triaged by claude-opus-5-5" and the brief's "brief by claude-opus-5-5".
func TestServeNotesNameTheModel(t *testing.T) {
	r := newRigShifted(t, toMonday)
	oneDisruption(t, r)
	r.helloFirst(disruptionsURL, "tfl/one_disruption.json")
	script := r.llmScript(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"severe","line":"Diverted away from your stop"}}`)
	r.serve(t, "--clock", inCommute, "--llm-script", script)
	if c := cardWhere(t, r.pagerOn(t), "", isNotice); c.Note != "triaged by claude-opus-5-5" {
		t.Errorf("triaged notice %s's note is %q; want %q", c.ID, c.Note, "triaged by claude-opus-5-5")
	}

	b := newRig(t)
	script = b.llmScript(t, `{"op":"brief","input_sha256":"*","output":{"lines":["Buses running, dry morning"]}}`)
	b.serve(t, "--clock", "2026-11-02T07:31:58Z", "--llm-script", script)
	if c := cardWhere(t, b.pagerOn(t), "", func(c protocol.Card) bool { return c.Type == "brief" }); c.Note != "brief by claude-opus-5-5" {
		t.Errorf("brief %s's note is %q; want %q", c.ID, c.Note, "brief by claude-opus-5-5")
	}
}

// writeProfile writes text as the owner's profile in the rig's HOME, and
// gives its path for serve's --profile.
func (r *rig) writeProfile(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(r.home, "profile.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// reload asks serve to reload the profile over the control socket, as the
// setup page does after a save (design D32), and gives serve's reply.
func (r *rig) reload(t *testing.T) ctl.Reply {
	t.Helper()
	path, err := ctl.Path()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), waitFor)
	defer cancel()
	reply, err := ctl.Call(ctx, path, ctl.Request{T: ctl.TypeReload})
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	return reply
}

// isSetupTheme is whether a message is a setup whose display has theme.
func isSetupTheme(theme string) func(protocol.Message) bool {
	return func(m protocol.Message) bool {
		s, ok := m.(protocol.Setup)
		return ok && s.Display != nil && s.Display.Theme == theme
	}
}

// reloadRig serves the example app, whose [surface] display is
// "${profile.display}", with the profile testProfile and [display] theme =
// "platform", runs a one-hour session, and waits for LTZ1294's board row, a
// 453's.
func reloadRig(t *testing.T) (*rig, *devsim.Device) {
	t.Helper()
	r := newRig(t)
	profile := r.writeProfile(t, testProfile+"\n[display]\ntheme = \"platform\"\n")
	r.serve(t, "--profile", profile, "--clock", fixtureTime)
	d := r.pager(t)
	r.on(t, "--for", "1h")
	cardFor(t, d, ltz1294)
	return r, d
}

// TestReloadAppliesProfile (S1-13, R12.9, R6.4, D32): after the profile
// changes its theme to tracker and its place's routes from 453 and 88 to 12
// and 88 (the board's rows come from the places' routes, phase 2's R10.3),
// `ctl reload` makes the connected pager get a new setup within 2 s, with
// the theme tracker, and the board's rows change: LTZ1294's row, a 453's, is
// cleared, and a 12 to Oxford Circus (LTZ1456 or LTZ1894 in
// tfl/arrivals_1.json, whichever can still be caught) gets a row.
func TestReloadAppliesProfile(t *testing.T) {
	r, d := reloadRig(t)
	edited := replaceOnce(t, testProfile, `direction = "towards Marylebone"`, `direction = "towards Marylebone"`+"\n"+`routes    = ["12", "88"]`)
	r.writeProfile(t, edited+"\n[display]\ntheme = \"tracker\"\n")
	begin := time.Now()
	if reply := r.reload(t); !reply.OK {
		t.Fatalf("reload: %+v; want ok", reply)
	}
	untilAll(t, d, 2*time.Second-time.Since(begin), map[string]func(protocol.Message) bool{
		"setup with the theme tracker":          isSetupTheme("tracker"),
		"clear of LTZ1294's board row, a 453's": isClear(ltz1294),
		"board row for a 12": func(m protocol.Message) bool {
			c, ok := m.(protocol.CardMsg)
			return ok && strings.HasPrefix(c.Card.ID, "tfl:row:") && strings.HasPrefix(c.Card.Lines[0], "12 Oxford Circus ")
		},
	})
}

// statusSessionWhere polls `status --json` until its session is one for
// which ok holds, within within, and gives it; the test fails if none
// comes.
func statusSessionWhere(t *testing.T, r *rig, within time.Duration, ok func(s *sessionJSON) bool) *sessionJSON {
	t.Helper()
	var s *sessionJSON
	for deadline := time.Now().Add(within); time.Now().Before(deadline); time.Sleep(250 * time.Millisecond) {
		if s = statusSession(t, r); ok(s) {
			return s
		}
	}
	t.Fatalf("within %v, status's session is %+v at the latest", within, s)
	return nil
}

// running is whether a status session is on, with a start and an end.
func running(s *sessionJSON) bool {
	return s != nil && s.On != nil && *s.On && s.Started != nil && s.Ends != nil
}

// TestReloadTakesSessionSettings (S1-13, R12.9, ADR 0021's decision 8, the
// code review's C4): serve runs at 5× from 07:28:30 on Monday 2 November,
// with the profile's [session] default 1 h. `on` starts a session of an
// hour, and the strip's End asks. Unanswered, the profile is saved with
// default 90 min and a [[sessions]] slot, Mon–Fri at 07:30 for 30 min, and
// reloaded. The running session runs on to the same end, and the End
// question stays: no clear of it within 2 s. Yes ends the session; at 07:30
// on serve's clock the slot starts one, from 07:30 to 08:00. Ended with
// `off`, `on` with no length starts one of 90 minutes.
func TestReloadTakesSessionSettings(t *testing.T) {
	r := newRig(t)
	profile := r.writeProfile(t, testProfile+"\n[session]\ndefault = \"1h\"\n")
	r.serve(t, "--profile", profile, "--clock", "2026-11-02T07:28:30Z", "--speed", "5")
	d := r.pager(t)
	cardFor(t, d, "session:off")
	r.on(t)
	before := statusSession(t, r)
	if !running(before) || !before.Ends.Equal(before.Started.Add(time.Hour)) {
		t.Fatalf("on, with default 1 h, status's session is %+v; want on for an hour", before)
	}
	confirmAfter(t, d, "session:strip")

	r.writeProfile(t, testProfile+`
[session]
default = "90m"

[[sessions]]
days = "Mon-Fri"
at   = "07:30"
for  = "30m"
`)
	begin := time.Now()
	if reply := r.reload(t); !reply.OK {
		t.Fatalf("reload: %+v; want ok", reply)
	}
	for end := begin.Add(2 * time.Second); time.Now().Before(end); {
		if m, ok := lineMsg(t, d, time.Until(end)).(protocol.Clear); ok && (m.ID == "session:confirm" || m.ID == "session:strip") {
			t.Errorf("after the reload, the pager got a clear of %s; want the End question and the strip kept", m.ID)
		}
	}
	if s := statusSession(t, r); !running(s) || !s.Ends.Equal(*before.Ends) {
		t.Errorf("after the reload, status's session is %+v; want it running on until %v", s, *before.Ends)
	}

	tap(t, d, "act", "session:confirm", "confirm:end")
	cardFor(t, d, "session:off")
	slot := statusSessionWhere(t, r, 30*time.Second, running)
	if want := time.Date(2026, 11, 2, 7, 30, 0, 0, time.UTC); !slot.Started.Equal(want) || !slot.Ends.Equal(want.Add(30*time.Minute)) {
		t.Errorf("the slot's session runs from %v to %v; want 07:30 to 08:00", *slot.Started, *slot.Ends)
	}

	if _, stderr, code := r.llmBarCLI(t, "off"); code != 0 {
		t.Fatalf("off: exit %d, stderr %q", code, stderr)
	}
	r.on(t)
	if s := statusSession(t, r); !running(s) || !s.Ends.Equal(s.Started.Add(90*time.Minute)) {
		t.Errorf("on after the reload, status's session is %+v; want the new default, 90 minutes", s)
	}
}

// TestReloadKeepsGoodConfig (S1-13, R12.9, D32): a profile that fails check,
// with the theme neon, is refused by `ctl reload`, with the problem, which
// names display.theme. The running config stays: the pager gets no setup and
// no clear. `status --json`'s reload says why.
func TestReloadKeepsGoodConfig(t *testing.T) {
	r, d := reloadRig(t)
	r.writeProfile(t, testProfile+"\n[display]\ntheme = \"neon\"\n")
	reply := r.reload(t)
	if reply.OK || !strings.Contains(strings.Join(reply.Problems, "\n"), "display.theme") {
		t.Errorf("reload of a profile with theme neon: %+v; want refused, with a problem naming display.theme", reply)
	}
	for _, line := range drain(d) {
		m, err := protocol.Decode([]byte(line))
		if err != nil {
			t.Fatalf("serve sent a line the protocol rejects: %v\n%s", err, line)
		}
		switch m.(type) {
		case protocol.Setup, protocol.Clear:
			t.Errorf("after the refused reload, the pager got %s; want the running config kept", line)
		}
	}
	stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
	if code != 0 {
		t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
	}
	var st struct {
		Reload *struct {
			OK       *bool    `json:"ok"`
			Problems []string `json:"problems"`
		} `json:"reload"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("status --json printed what isn't JSON: %v\n%s", err, stdout)
	}
	if st.Reload == nil || st.Reload.OK == nil || *st.Reload.OK || !strings.Contains(strings.Join(st.Reload.Problems, "\n"), "display.theme") {
		t.Errorf("after the refused reload, status's reload is %+v; want ok false, with the problem naming display.theme", st.Reload)
	}
}
