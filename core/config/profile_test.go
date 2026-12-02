package config_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/kit"
)

// TestProfileTubeLines (S1-12, R4.1, R4.2): the profile's tube_lines and
// tube_station, as design §Profile additions writes them, are known keys:
// the loaded app has them, and a tube_lines that isn't a list of line ids,
// or a tube_station that isn't a string, is a problem at its line of the
// profile.
func TestProfileTubeLines(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := writeFile(t, "app.toml", sessionApp(""))
	a, problems := config.Load(app, writeFile(t, "profile.toml", `tube_lines = ["victoria", "central"]
tube_station = "Oxford Circus"
`), "")
	for _, p := range problems {
		t.Errorf("problem: %s", p)
	}
	if want := []string{"victoria", "central"}; !slices.Equal(a.Profile.TubeLines, want) || a.Profile.TubeStation != "Oxford Circus" {
		t.Errorf("the profile's tube lines are %q at %q; want %q at Oxford Circus", a.Profile.TubeLines, a.Profile.TubeStation, want)
	}

	oneProblem(t, "tube_lines not a list", sessionApp(""), "tube_station = \"Oxford Circus\"\ntube_lines = \"victoria\"\n",
		"profile", 2, "tube_lines", "list of strings")
	oneProblem(t, "tube_station not a string", sessionApp(""), "tube_lines = [\"central\"]\ntube_station = 940\n",
		"profile", 2, "tube_station", "a string")
}

// TestProfileTubeLinesAtMostThree (S1-12, R4.1; the owner's choice for the
// pre-board review's P2, 2026-11-16, which settles O-7): the board's tube
// row shows three lines, so a fourth would never be shown. Oxford Circus's
// three lines load; four are one problem, at tube_lines' line of the
// profile, saying at most three.
func TestProfileTubeLinesAtMostThree(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	three := "tube_station = \"Oxford Circus\"\ntube_lines = [\"victoria\", \"central\", \"bakerloo\"]\n"
	a, problems := config.Load(writeFile(t, "app.toml", sessionApp("")), writeFile(t, "profile.toml", three), "")
	for _, p := range problems {
		t.Errorf("problem: %s", p)
	}
	if want := []string{"victoria", "central", "bakerloo"}; !slices.Equal(a.Profile.TubeLines, want) {
		t.Errorf("the profile's tube lines are %q; want %q", a.Profile.TubeLines, want)
	}

	oneProblem(t, "four tube lines", sessionApp(""),
		"tube_station = \"Oxford Circus\"\ntube_lines = [\"victoria\", \"central\", \"bakerloo\", \"circle\"]\n",
		"profile", 2, "tube_lines", "at most three")
}

// threePlaces is a profile with three places, as R10.1 writes them; the
// example's stop is the only real one (R13.3).
const threePlaces = `[places.home]
tfl_stop  = "490000173RC"
walk      = "4m"
direction = "towards Marylebone"
routes    = ["453", "88"]

[places.work]
tfl_stop = "STOPWORK"
walk     = "2m"
routes   = ["88", "13"]

[places.gym]
tfl_stop = "STOPGYM"
walk     = "6m"
routes   = ["C2"]
`

// TestProfilePlaces (S1-12, R10.1, R10.4): three [places.*] load, in the
// file's order, and lines, which the profile doesn't set, defaults to the
// union of their routes: 453, 88, 13, C2. check refuses, each as one
// problem naming its place:
//   - a fourth place;
//   - the same stop twice;
//   - a place with no routes.
func TestProfilePlaces(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, problems := config.Load(writeFile(t, "app.toml", sessionApp("")), writeFile(t, "profile.toml", threePlaces), "")
	for _, p := range problems {
		t.Errorf("problem: %s", p)
	}
	want := []config.Place{
		{Name: "home", Stop: "490000173RC", Walk: 4 * time.Minute, Direction: "towards Marylebone", Routes: []string{"453", "88"}},
		{Name: "work", Stop: "STOPWORK", Walk: 2 * time.Minute, Routes: []string{"88", "13"}},
		{Name: "gym", Stop: "STOPGYM", Walk: 6 * time.Minute, Routes: []string{"C2"}},
	}
	if !reflect.DeepEqual(a.Profile.Places, want) {
		t.Errorf("the profile's places are\n  %+v\nwant\n  %+v", a.Profile.Places, want)
	}
	if want := []string{"453", "88", "13", "C2"}; !slices.Equal(a.Profile.Lines, want) {
		t.Errorf("the profile's lines are %q; want the places' routes, %q", a.Profile.Lines, want)
	}

	oneProblem(t, "a fourth place", sessionApp(""), threePlaces+"\n[places.pool]\ntfl_stop = \"STOPPOOL\"\nroutes   = [\"C2\"]\n",
		"profile", 17, "places.pool", "at most three")
	oneProblem(t, "the same stop twice", sessionApp(""), strings.Replace(threePlaces, `"STOPWORK"`, `"490000173RC"`, 1),
		"profile", 8, "places.work.tfl_stop", "places.home")
	oneProblem(t, "a place with no routes", sessionApp(""), strings.Replace(threePlaces, "routes   = [\"C2\"]\n", "", 1),
		"profile", 12, "places.gym.routes", "routes")
}

// TestProfilePlacesRefuseTfLShapes (S1-12, R13.6, design §Threat notes; the
// pre-board review's W1): a hand-written place meets the rules the setup
// page's search applies to the stop search's text, since a place's text goes into the
// ops' prompts and the offline fetch's URL. Each is one problem at its
// field: a direction with a line break, a stop id that isn't 4 to 20 letters
// and digits (such as "490000173RC&x=1"), and a route that isn't 1 to 5
// letters and digits. A real stop id, 490000173RC, and routes 453, N88, are
// kept.
func TestProfilePlacesRefuseTfLShapes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	place := func(stop, direction, routes string) string {
		return "[places.home]\ntfl_stop = \"" + stop + "\"\ndirection = \"" + direction + "\"\nroutes = " + routes + "\n"
	}
	good := place("490000173RC", "towards Marylebone", `["453", "N88"]`)
	a, problems := config.Load(writeFile(t, "app.toml", sessionApp("")), writeFile(t, "profile.toml", good), "")
	if len(problems) > 0 || len(a.Profile.Places) != 1 {
		t.Fatalf("a good place: problems %q, places %+v; want none, and one place", problems, a.Profile.Places)
	}
	oneProblem(t, "a direction with a line break", sessionApp(""), place("490000173RC", `towards X\nY`, `["453"]`),
		"profile", 3, "places.home.direction", "control")
	oneProblem(t, "a stop id with a query", sessionApp(""), place("490000173RC&x=1", "towards X", `["453"]`),
		"profile", 2, "places.home.tfl_stop", "stop id")
	oneProblem(t, "a route with a slash", sessionApp(""), place("490000173RC", "towards X", `["453", "88/x"]`),
		"profile", 4, "places.home.routes", "route")
}

// phaseOneProfile is a profile in phase 1's form, as the owner's is
// (checkpoint 11.2's C1): the lines at the top, and [places.home] with its
// stop, walk and direction but no routes.
const phaseOneProfile = `lines = ["18", "C2"]

[places.home]
tfl_stop  = "STOPHOME"
walk      = "5m"
direction = "towards the town"
`

// TestProfilePhaseOneFormTakesItsLines (S1-12, R10.1, R10.4; checkpoint
// 11.2's F1): over the example app, whose [profile.places.home] has the
// example's routes, 453 and 88, a phase-1-form profile's home takes the
// profile's lines as its routes, never the example's: the loaded place, the
// profile's lines, and the places the arrivals source and leave_by read
// through ${profile.places} all have 18 and C2, and nothing has 453 or 88.
func TestProfilePhaseOneFormTakesItsLines(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, problems := config.Load(exampleApp, writeFile(t, "profile.toml", phaseOneProfile), "")
	for _, p := range problems {
		t.Errorf("problem: %s", p)
	}
	want := []string{"18", "C2"}
	if len(a.Profile.Places) != 1 || a.Profile.Places[0].Name != "home" || a.Profile.Places[0].Stop != "STOPHOME" ||
		!slices.Equal(a.Profile.Places[0].Routes, want) {
		t.Errorf("the profile's places are %+v; want home at STOPHOME with the profile's lines, %q", a.Profile.Places, want)
	}
	if !slices.Equal(a.Profile.Lines, want) {
		t.Errorf("the profile's lines are %q; want %q", a.Profile.Lines, want)
	}
	for field, p := range map[string]kit.Params{
		"sources.arrivals.places": source(t, a, "arrivals").Params,
		"leave_by's places":       processorWith(t, a, "margin").Params,
	} {
		places, _ := p["places"].(map[string]any)
		routes, err := kit.Params(table(places, "home")).Strings("routes")
		if err != nil || !slices.Equal(routes, want) {
			t.Errorf("%s: home's routes are %q (%v); want the profile's lines, %q", field, routes, err, want)
		}
	}
}

// table is t's table named name, or nil.
// TestProfilePhaseOneFormTakesOnlyItsRoutes (S1-12, R10.1, R3.4; after
// 12.1's route check): phase 1's lines held the tube lines too, as the
// owner's do, and a tube line's id, such as "hammersmith-city", is no route.
// So home takes only the lines a route can be as its routes, and the
// profile's lines keep every line, the disruptions source's (R3.4). Before
// the fix, home's routes held the tube lines and the profile didn't load.
func TestProfilePhaseOneFormTakesOnlyItsRoutes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	profile := strings.Replace(phaseOneProfile, `lines = ["18", "C2"]`, `lines = ["18", "northern", "C2", "hammersmith-city"]`, 1)
	a, problems := config.Load(exampleApp, writeFile(t, "profile.toml", profile), "")
	for _, p := range problems {
		t.Errorf("problem: %s", p)
	}
	if len(a.Profile.Places) != 1 || !slices.Equal(a.Profile.Places[0].Routes, []string{"18", "C2"}) {
		t.Errorf("the profile's places are %+v; want home with the routes among its lines, [18 C2]", a.Profile.Places)
	}
	if want := []string{"18", "northern", "C2", "hammersmith-city"}; !slices.Equal(a.Profile.Lines, want) {
		t.Errorf("the profile's lines are %q; want every line, %q", a.Profile.Lines, want)
	}
}

func table(t map[string]any, name string) map[string]any {
	m, _ := t[name].(map[string]any)
	return m
}

// displayApp reads the profile's session default, daily budget and brief
// time through ${profile.…}, as design §The profile, after the page, says an
// app does, and configures phase 1's two providers (ADR 0007's
// [llm.providers]).
const displayApp = `[app]
name = "demo"

[session]
default = "${profile.session.default}"
max     = "2h"
choices = ["30m", "1h", "90m", "2h"]
step    = "15m"

[budget]
daily_usd = "${profile.llm.daily_usd}"

[ops.brief]
at = "${profile.llm.brief_at}"

[llm.providers.claude]
[llm.providers.minimax]
`

// displayProfile is design §The profile, after the page's [session],
// [display] and [llm].
const displayProfile = `[session]
default = "90m"
warn    = true

[display]
theme          = "platform"
bright         = 80
dim            = 8
tones_per_hour = 4
tube_on_board  = true

[llm]
provider  = "minimax"
daily_usd = 1.00
brief_at  = "07:35"
`

// TestProfileDisplayAndLLM (S1-12, R6.5, R6.6, R12.5–R12.7): the profile's
// [display] (theme, bright, dim, tones_per_hour, tube_on_board), [session]
// (default, warn) and [llm] (provider, daily_usd, brief_at) are known keys,
// and the app reads them through ${profile.…} with their types: the
// session's default is 90 minutes, the brief is at "07:35", and the budget
// is the number 1.00, which check would refuse as a string. check refuses,
// each as one problem at its line:
//   - an unknown theme;
//   - bright or dim outside 0–100;
//   - a default that isn't one of session.choices;
//   - a provider the app doesn't configure.
func TestProfileDisplayAndLLM(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	a, problems := config.Load(writeFile(t, "app.toml", displayApp), writeFile(t, "profile.toml", displayProfile), "")
	for _, p := range problems {
		t.Errorf("problem: %s", p)
	}
	p := a.Profile
	if want := (config.Display{Theme: "platform", Bright: 80, Dim: 8, TonesPerHour: 4, TubeOnBoard: true}); p.Display != want {
		t.Errorf("the profile's display is %+v; want %+v", p.Display, want)
	}
	if want := (config.ProfileSession{Default: 90 * time.Minute, Warn: true}); p.Session != want {
		t.Errorf("the profile's session is %+v; want %+v", p.Session, want)
	}
	if want := (config.ProfileLLM{Provider: "minimax", DailyUSD: 1.00, BriefAt: "07:35"}); !reflect.DeepEqual(p.LLM, want) {
		t.Errorf("the profile's llm is %+v; want %+v", p.LLM, want)
	}
	if a.Session == nil || a.Session.Default != 90*time.Minute {
		t.Errorf("the app's session is %+v; want its default from the profile, 90m", a.Session)
	}
	if len(a.Ops) != 1 || a.Ops[0].Params["at"] != "07:35" {
		t.Errorf("the app's ops are %+v; want brief at the profile's 07:35", a.Ops)
	}

	edit := func(old, new string) string { return strings.Replace(displayProfile, old, new, 1) }
	oneProblem(t, "an unknown theme", displayApp, edit(`"platform"`, `"neon"`),
		"profile", 6, "display.theme", "platform, tracker or map")
	oneProblem(t, "bright over 100", displayApp, edit("= 80", "= 120"),
		"profile", 7, "display.bright", "0 to 100")
	oneProblem(t, "dim under 0", displayApp, edit("= 8\n", "= -1\n"),
		"profile", 8, "display.dim", "0 to 100")
	oneProblem(t, "a default not among the choices", displayApp, edit(`"90m"`, `"45m"`),
		"app", 5, "session.default", "session.choices")
	oneProblem(t, "a provider the app doesn't configure", displayApp, edit(`"minimax"`, `"openai"`),
		"profile", 13, "llm.provider", "claude or minimax")
}
