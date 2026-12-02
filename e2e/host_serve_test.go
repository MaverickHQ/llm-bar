package e2e

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// fixtureTime is just before tfl/arrivals_1.json was recorded, at
// 23:14:01.91Z: on Saturday 31 October 2026, outside the commute window.
const fixtureTime = "2026-10-31T23:14:00Z"

// TestServeSendsBoardCardFromFixture is the tracer bullet (S1-13, R9.2):
// serve, polling fixturesrv's arrivals at the fixture's time, sends the
// paired pager a board card for LTZ1294 with the tfl.board template's line.
//
// Worked by hand: LTZ1294 is expected at 23:22:05, so at 23:14:00 (and for 5
// s after) it's due in ⌊8m05s⌋ = 8 min; with the example's walk of 4 m and
// margin of 1 m, the owner leaves in ⌊3m05s⌋ = 3 min.
func TestServeSendsBoardCardFromFixture(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", fixtureTime)
	d := r.pagerOn(t)

	c := cardFor(t, d, ltz1294)
	if c.Type != "board" || c.Class != "show" {
		t.Errorf("card %s is a %s %s; want a show board card", c.ID, c.Class, c.Type)
	}
	if want := []string{"453 Marylebone  leave in 3  due 8"}; !slices.Equal(c.Lines, want) {
		t.Errorf("card %s's lines are %q; want %q", c.ID, c.Lines, want)
	}
}

// TestServeRunsTheShippedApp (S1-13, R10.1, R10.2, R11.5): serve runs the app
// the repository ships, every source and processor of apps/travel-bar's, with an
// owner's profile, fixturesrv and the fake LLM. The pager gets LTZ1294's board
// card. Then `llm-bar notify --source agents`, run as a process, puts the
// notice on the pager.
//
// The notice's line is the hook's text: contrib/claude-code/hooks.md says
// travel-bar shows one notice as itself, "such as `claude: llm-bar done`", and
// folds several into "N agents done".
func TestServeRunsTheShippedApp(t *testing.T) {
	r := newRig(t)
	script := r.llmScript(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":false,"severity":"minor","line":"Not on your route"}}`)
	r.serve(t, "--profile", r.profile(t), "--clock", fixtureTime, "--llm-script", script)
	d := r.pagerOn(t)
	cardFor(t, d, ltz1294)

	_, stderr, code := r.llmBarCLI(t, "notify", "--source", "agents", "--key", "claude:llm-bar", "claude: llm-bar done")
	if code != 0 {
		t.Fatalf("notify --source agents: exit %d, stderr %q; want exit 0", code, stderr)
	}
	want := []string{"claude: llm-bar done"}
	c := cardWhere(t, d, "", func(c protocol.Card) bool { return isNotice(c) && slices.Equal(c.Lines, want) })
	if c.Class != "show" || c.Tone != "" {
		t.Errorf("notice %s is class %q with tone %q; want show with no tone (the agents pack's ceiling, R10.3)", c.ID, c.Class, c.Tone)
	}
}

// TestServeBoardOnlyProfileLines (S1-13, R3.1, R4.1, task 15.16, review F6;
// phase 2's R10.3): serve, with the shipped app and the profile's place,
// whose routes are 453 and 88 (the app's own [profile] gives them to the
// test profile's home), shows a board row for those routes only: one row a
// route, the arrival with the soonest leave that can still be caught, soonest
// first. tfl/arrivals_1.json, read by hand, also has 12s, 139s and 22s,
// which must give no row.
//
// Worked by hand at 23:14:00 (ltz1294): row 1 is LTZ1294, "453 Marylebone
// leave in 3  due 8", and row 2 BD65EWS, at 23:22:33, "88 Parliament Hill
// Fields  leave in 3  due 8". There's no third route, so no third row.
func TestServeBoardOnlyProfileLines(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--profile", r.profile(t), "--clock", fixtureTime)
	d := r.pagerOn(t)

	want := []string{
		"453 Marylebone  leave in 3  due 8",
		"88 Parliament Hill Fields  leave in 3  due 8",
	}
	b := &board{rows: map[string]protocol.Card{}}
	for deadline := time.Now().Add(waitFor); !slices.Equal(b.lines(), want) && time.Now().Before(deadline); {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		b.take(t, line)
	}
	for _, line := range drain(d) {
		b.take(t, line)
	}
	if got := b.lines(); !slices.Equal(got, want) {
		t.Fatalf("the pager's bus rows read\n  %s\nwant\n  %s\nit got:\n%s", strings.Join(got, "\n  "), strings.Join(want, "\n  "), strings.Join(b.seen, "\n"))
	}
	for id, c := range b.rows {
		if wantID := map[string]string{"453": "tfl:row:1", "88": "tfl:row:2"}[strings.Fields(c.Lines[0])[0]]; id != wantID {
			t.Errorf("%q is row %s; want %s", c.Lines[0], id, wantID)
		}
	}
	if b.most > 2 {
		t.Errorf("the pager held %d bus rows at once; want one for each of the two routes", b.most)
	}
}

// TestSetupCarriesCredits (S1-13, R9.10, D13; phase 2's R14.2, checkpoint
// 11.2's F11): the pager's first line after its hello is the app's setup,
// and its credits are, in the owner's words, "travel-bar, by MaverickHQ"
// first, then both packs' credits, TfL's and Open-Meteo's with its CC BY
// 4.0, then that travel-bar isn't affiliated with or endorsed by TfL, as the
// scenes' credits screen has them (testdata/screens/credits.ndjson). For
// the example app it's phase 2's hand-written protocol
// fixture to-device/valid/setup-display.ndjson, byte for byte: the tube
// screen, a PWR hold that sends act:end (phase 2's R3.4), and the display,
// with the app's default theme, platform, where the fixture has tracker
// (phase 2's R6.1, R6.5).
func TestSetupCarriesCredits(t *testing.T) {
	r := newRig(t)
	r.serve(t, "--clock", fixtureTime)
	d := r.pager(t)

	line, m := next(t, d)
	setup, ok := m.(protocol.Setup)
	if !ok {
		t.Fatalf("the first line is %s; want the setup", line)
	}
	if want := []string{
		"travel-bar, by MaverickHQ", "Powered by TfL Open Data", "Weather: Open-Meteo, CC BY 4.0", "Not affiliated with or endorsed by TfL",
	}; !slices.Equal(setup.Credits, want) {
		t.Errorf("setup's credits are %q; want %q", setup.Credits, want)
	}
	want := replaceOnce(t, fixture(t, "to-device/valid/setup-display.ndjson"), `"theme":"tracker"`, `"theme":"platform"`)
	if line != want {
		t.Errorf("setup is\n%s\nwant\n%s", line, want)
	}
}
