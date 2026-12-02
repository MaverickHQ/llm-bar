package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// inCommute is a time inside the commute window, on the Monday the shifted
// arrivals are served at (toMonday).
const inCommute = "2026-11-02T08:16:30Z"

// oneDisruption serves, as the profile's lines' disruptions, the first
// disruption recorded in tfl/mode_bus_disruption.json, alone: a real TfL
// text, so the pipeline triages exactly one.
func oneDisruption(t *testing.T, r *rig) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "tfl", "mode_bus_disruption.json"))
	if err != nil {
		t.Fatal(err)
	}
	var all []json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil || len(all) == 0 {
		t.Fatalf("mode_bus_disruption.json: %d disruptions, %v", len(all), err)
	}
	one, err := json.Marshal(all[:1])
	if err != nil {
		t.Fatal(err)
	}
	r.fixture(t, "tfl/one_disruption.json", one)
	r.fx.Script(disruptionsURL, fixturesrv.Reply{File: "tfl/one_disruption.json"})
}

// TestCapsFromTheLastHello (S1-13 and S1-8, R8.2, lane goldens' note on
// 15.6 and 15.7; the width since 17.4b, ADR 0020): serve keeps each pager's
// caps from its last hello, its width and advances with its characters, so a
// line made before the pager's first hello of a later run is fitted to them.
// A first serve learns the pager's caps (hello.ndjson's: 26 characters, 616
// px a line, and the advances) and stops. Two more each triage the
// disruption at their first poll, before the pager connects, to a line with
// no number. Worked by hand from the advances:
//   - "Diverted away from your stop for the whole of today", 51 characters,
//     is 529 px: over 26 characters but inside 600 px, so it's shown, by
//     the width kept;
//   - the same with " and all of tomorrow", 71 characters, is 735 px: too
//     wide, so the notice is the template's, marked.
func TestCapsFromTheLastHello(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", fixtureTime)
	d := r.pagerOn(t)
	cardFor(t, d, ltz1294) // serve has the pager's hello
	d.Close()
	r.stop()

	oneDisruption(t, r)
	for _, c := range []struct {
		line string
		fits bool
	}{
		{"Diverted away from your stop for the whole of today", true},                      // 529 px
		{"Diverted away from your stop for the whole of today and all of tomorrow", false}, // 735 px
	} {
		polls := func() int {
			n := 0
			for _, q := range r.fx.Requests() {
				if q.Path == disruptionsURL {
					n++
				}
			}
			return n
		}
		before := polls()
		script := r.llmScript(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"minor","line":"`+c.line+`"}}`)
		r.serve(t, "--clock", fixtureTime, "--llm-script", script)
		r.on(t) // the example app polls only in a session (phase 2's R1.1)
		deadline := time.Now().Add(waitFor)
		for polls() == before {
			if time.Now().After(deadline) {
				t.Fatal("serve never polled the disruptions")
			}
			time.Sleep(20 * time.Millisecond)
		}
		time.Sleep(300 * time.Millisecond) // triage runs at once, on the fake LLM
		d = r.pager(t)
		n := cardWhere(t, d, "", isNotice)
		switch shown := slices.Contains(n.Lines, c.line); {
		case c.fits && (!shown || n.Template):
			t.Errorf("the notice triaged before the pager's hello is %q, template %v; want triage's %q, which fits the 600 px of the pager's last hello", n.Lines, n.Template, c.line)
		case !c.fits && (shown || !n.Template):
			t.Errorf("the notice triaged before the pager's hello is %q, template %v; want the template's, marked, since %q is over the 600 px of the pager's last hello", n.Lines, n.Template, c.line)
		}
		d.Close()
		r.stop()
	}
}

// isNotice is whether a card is a notice. The session's own cards (the off card is a notice, phase 2's R3.1) aren't
// one.
func isNotice(c protocol.Card) bool {
	return c.Type == "notice" && !strings.HasPrefix(c.ID, "session:")
}

// TestDisruptionTriagedAndShown (S1-13, R5.1): the fake LLM's triage says the
// disruption affects the owner and is severe, so inside the commute window
// its notice is an interrupt, with triage's line and the interrupt tone (the
// example's second interrupt rule).
func TestDisruptionTriagedAndShown(t *testing.T) {
	r := newRigShifted(t, toMonday)
	oneDisruption(t, r)
	r.helloFirst(disruptionsURL, "tfl/one_disruption.json")
	script := r.llmScript(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"severe","line":"Diverted away from your stop"}}`)
	r.serve(t, "--clock", inCommute, "--llm-script", script)
	d := r.pagerOn(t)

	c := cardWhere(t, d, "", isNotice)
	if want := []string{"Diverted away from your stop"}; !slices.Equal(c.Lines, want) || c.Template {
		t.Errorf("notice %s's lines are %q (template %v); want triage's %q", c.ID, c.Lines, c.Template, want)
	}
	if c.Class != "interrupt" || c.Tone != "interrupt" {
		t.Errorf("notice %s is class %q with tone %q; want class interrupt with tone interrupt", c.ID, c.Class, c.Tone)
	}
}

// TestRejectedLineKeepsTheJudgement (S1-13, ADR 0017's decision 4, task
// 17.2c): the fake LLM's triage says the disruption affects the owner and is
// severe, but its line, "Diverted away from your stop for the whole of
// today and all of tomorrow", is 735 px by the board's advances
// (TestCapsFromTheLastHello), over the pager's 616 px less 16 (ADR 0020).
// The line is rejected and
// the judgement isn't: inside the commute window the notice is still an
// interrupt with the interrupt tone, worded by its template and marked, and
// serve's log says the fit guard rejected the line.
func TestRejectedLineKeepsTheJudgement(t *testing.T) {
	r := newRigShifted(t, toMonday)
	oneDisruption(t, r)
	r.helloFirst(disruptionsURL, "tfl/one_disruption.json")
	const long = "Diverted away from your stop for the whole of today and all of tomorrow"
	script := r.llmScript(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"severe","line":"`+long+`"}}`)
	r.serve(t, "--clock", inCommute, "--llm-script", script)
	d := r.pagerOn(t)

	c := cardWhere(t, d, "", isNotice)
	if !c.Template || slices.Contains(c.Lines, long) {
		t.Errorf("notice %s's lines are %q (template %v); want the template's, marked", c.ID, c.Lines, c.Template)
	}
	if c.Class != "interrupt" || c.Tone != "interrupt" {
		t.Errorf("notice %s is class %q with tone %q; want class interrupt with tone interrupt, from triage's judgement", c.ID, c.Class, c.Tone)
	}
	r.waitLog(t, `msg="triage: line not used"`, `reason=fit`)
}

// TestDisruptionNotAffectingLogged (S1-13, R5.3): the fake LLM's triage says
// the disruption doesn't affect the owner, so serve logs its card and never
// sends it to the pager.
func TestDisruptionNotAffectingLogged(t *testing.T) {
	r := newRigShifted(t, toMonday)
	oneDisruption(t, r)
	script := r.llmScript(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":false,"severity":"minor","line":"Not on your route"}}`)
	r.serve(t, "--clock", inCommute, "--llm-script", script)
	d := r.pagerOn(t)

	r.waitLog(t, `msg="card logged"`, `class=log`, `id=tfl:dis:`)
	for _, line := range drain(d) {
		if m, err := protocol.Decode([]byte(line)); err == nil {
			if c, ok := m.(protocol.CardMsg); ok && isNotice(c.Card) {
				t.Errorf("the pager got the notice:\n%s", line)
			}
		}
	}
}
