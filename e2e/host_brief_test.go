package e2e

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// TestBriefRefusesAPrivateSource (S1-13, F17, R2.8): the shipped app with
// its private agents source (llm = "deny") added to the brief's uses won't
// run: serve exits 1 naming ops.brief.uses and agents, before anything
// listens, so the agents' text never reaches the LLM API in a brief.
func TestBriefRefusesAPrivateSource(t *testing.T) {
	r := newRig(t)
	app := r.writeApp(t, func(app string) string {
		return replaceOnce(t, app, `uses = ["arrivals", "disruptions"]`, `uses = ["arrivals", "disruptions", "agents"]`)
	})
	_, stderr, code := r.llmBarCLI(t, "serve", "-c", app, "--clock", fixtureTime)
	if code != 1 || !strings.Contains(stderr, "ops.brief.uses") || !strings.Contains(stderr, `"agents"`) || strings.Contains(stderr, "listening") {
		t.Errorf("serve with agents in the brief's uses: exit %d, stderr %q; want exit 1 naming ops.brief.uses and agents, and no listener", code, stderr)
	}
}

// TestBriefOnDeviceAtScheduledTime (S1-13, R6.1, R6.4): the example's brief
// is at 07:35 on weekdays and is composed up to 3 min before. Started at
// 07:31:58 on Monday 2 November, serve composes it at 07:32 with the fake
// LLM's lines, then the weather's own line (add_lines, ADR 0019), and the
// pager has it well before 07:35.
//
// Worked by hand: the example's until_window is the commute, 07:30 to 09:00,
// which holds the brief's time, so the card lasts until 09:00 (R6.5; until
// 17.4h it was policy.expire's 15 m, to 07:47). London is UTC in
// November. The weather's line covers the three hours not yet ended at
// 07:32, 07:00 to 09:00, which mondayWeather gives as hourly.json's 1
// November: 9.4, 9.5 and 9.7 C, each with a 0% chance of rain. Rounded,
// 9 to 10 C, and no rain: "9-10C, dry".
func TestBriefOnDeviceAtScheduledTime(t *testing.T) {
	r := newRig(t)
	script := r.llmScript(t, `{"op":"brief","input_sha256":"*","output":{"lines":["Buses running, dry morning"]}}`)
	mondayWeather(t, r)
	start := time.Now()
	r.serve(t, "--clock", "2026-11-02T07:31:58Z", "--llm-script", script)
	d := r.pagerOn(t)

	c := cardWhere(t, d, "", func(c protocol.Card) bool { return c.Type == "brief" })
	// The clock started at 07:31:58, so 07:35 is 3m02s of real time later.
	if got := time.Since(start); got >= 3*time.Minute+2*time.Second {
		t.Errorf("the brief came %v after serve started, after 07:35", got)
	}
	if want := []string{"Buses running, dry morning", "9-10C, dry"}; !slices.Equal(c.Lines, want) || c.Template {
		t.Errorf("brief %s's lines are %q (template %v); want the fake LLM's line, then the weather's: %q", c.ID, c.Lines, c.Template, want)
	}
	if want := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC).Unix(); c.Expires != want {
		t.Errorf("brief %s expires at %s; want 09:00:00, the commute's end", c.ID, time.Unix(c.Expires, 0).UTC())
	}
}

// TestBriefTemplateKeepsTheWeatherLine (R6.3, R6.4): when the brief op
// fails (the fake LLM answers it overloaded), the template brief words the card, and
// the weather's own line still follows it: the card is marked a template and
// ends "9-10C, dry", worked by hand as in TestBriefOnDeviceAtScheduledTime.
func TestBriefTemplateKeepsTheWeatherLine(t *testing.T) {
	r := newRig(t)
	script := r.llmScript(t, `{"op":"brief","input_sha256":"*","error":"overloaded"}`)
	mondayWeather(t, r)
	r.serve(t, "--clock", "2026-11-02T07:31:58Z", "--llm-script", script)
	d := r.pagerOn(t)

	c := cardWhere(t, d, "", func(c protocol.Card) bool { return c.Type == "brief" })
	if !c.Template || len(c.Lines) < 2 || c.Lines[len(c.Lines)-1] != "9-10C, dry" {
		t.Errorf("brief %s's lines are %q (template %v); want the template brief's lines, marked a template, ending with the weather's \"9-10C, dry\"", c.ID, c.Lines, c.Template)
	}
}

// mondayWeather serves hourly.json a day later, so its 1 November is Monday
// 2 November, the day the brief tests run on.
func mondayWeather(t *testing.T, r *rig) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "openmeteo", "hourly.json"))
	if err != nil {
		t.Fatal(err)
	}
	s := strings.ReplaceAll(string(b), `"2026-11-01T`, `"2026-11-02T`)
	s = strings.ReplaceAll(s, `"2026-10-31T`, `"2026-11-01T`)
	r.fixture(t, "openmeteo/hourly.json", []byte(s))
}
