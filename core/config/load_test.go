package config_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/kit"
)

// exampleApp is the repository's example app (design §App config).
const exampleApp = "../../apps/travel-bar/llm-bar.toml"

// TestLoadExampleApp is the lane's tracer bullet (seam S1-12; R2.1, R10.1):
// the example app loads with no problems, and has the sources, processors
// and ops design §App config gives it, and its profile's lines. Phase 2's
// app adds a status source and its processor (R4.1), and lines now
// default to the place's routes (phase 2's R10.4). The fix group adds the
// followed vehicles' source (ADR 0021's decision 10).
func TestLoadExampleApp(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	app, problems := config.Load(exampleApp, "", "")
	for _, p := range problems {
		t.Errorf("problem: %s", p)
	}
	if n := len(app.Sources); n != 6 {
		t.Errorf("%d sources; want 6", n)
	}
	if n := len(app.Processors); n != 6 {
		t.Errorf("%d processors; want 6", n)
	}
	if n := len(app.Ops); n != 3 {
		t.Errorf("%d ops; want 3", n)
	}
	if want := []string{"453", "88"}; !slices.Equal(app.Profile.Lines, want) {
		t.Errorf("profile.lines is %q; want %q", app.Profile.Lines, want)
	}
}

// TestExpireDefaultsToFifteenMinutes (S1-12, R4.6, task 18.1's review, C3):
// an app with no policy.expire.default gets design §App config's 15 min, so
// a signal its pack gives no expiry still has one, and its card is one the
// pager takes (the protocol refuses a card that never expires). An app's own
// default stands.
func TestExpireDefaultsToFifteenMinutes(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, tc := range []struct {
		name, policy string
		want         time.Duration
	}{
		{"none given", "", 15 * time.Minute},
		{"a source's only", "[policy]\nexpire = { src = \"45s\" }\n", 15 * time.Minute},
		{"the app's own", "[policy]\nexpire = { default = \"2m\" }\n", 2 * time.Minute},
	} {
		path := filepath.Join(t.TempDir(), "app.toml")
		if err := os.WriteFile(path, []byte("[app]\nname = \"demo\"\n\n"+tc.policy), 0o600); err != nil {
			t.Fatal(err)
		}
		app, problems := config.Load(path, "", "")
		if len(problems) > 0 {
			t.Fatalf("%s: %v", tc.name, problems)
		}
		if got := app.Expire["default"]; got != tc.want {
			t.Errorf("%s: policy.expire.default is %v; want %v", tc.name, got, tc.want)
		}
	}
}

// source is the app's source named name.
func source(t *testing.T, app config.App, name string) config.Source {
	t.Helper()
	for _, s := range app.Sources {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no source %q", name)
	return config.Source{}
}

// processorWith is the app's first processor that sets field.
func processorWith(t *testing.T, app config.App, field string) config.Processor {
	t.Helper()
	for _, p := range app.Processors {
		if p.Params.Has(field) {
			return p
		}
	}
	t.Fatalf("no processor sets %q", field)
	return config.Processor{}
}

// home is the place named home in p's places, "${profile.places}" once
// resolved (phase 2's R10.1): its stop and its walk.
func home(t *testing.T, field string, p kit.Params) (stop, walk string) {
	t.Helper()
	places, ok := p["places"].(map[string]any)
	if !ok {
		t.Fatalf("%s's places is %v; want a table of places", field, p["places"])
	}
	h, ok := places["home"].(map[string]any)
	if !ok {
		t.Fatalf("%s's places has no home: %v", field, places)
	}
	stop, _ = kit.Params(h).String("tfl_stop")
	walk, _ = kit.Params(h).String("walk")
	return stop, walk
}

// writeFile writes data to name in a new temporary directory, at mode 0600,
// and returns its path.
func writeFile(t *testing.T, name, data string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestReferencesResolve checks that a ${…} reference becomes the value it
// names (seam S1-12; R2.1): the arrivals source's places are the example
// profile's, whose home is Oxford Circus with a 4-minute walk.
func TestReferencesResolve(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app, problems := config.Load(exampleApp, "", "")
	for _, p := range problems {
		t.Errorf("problem: %s", p)
	}
	if stop, walk := home(t, "arrivals", source(t, app, "arrivals").Params); stop != "490000173RC" || walk != "4m" {
		t.Errorf("arrivals' home is stop %q, walk %q; want 490000173RC, 4m", stop, walk)
	}
}

// TestProfileOverlayWins checks that the owner's profile file overrides the
// app's [profile] (seam S1-12; D9, R13.3): its home stop and walk reach the
// settings that refer to them, and what it doesn't set stays the app's.
func TestProfileOverlayWins(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	profile := writeFile(t, "profile.toml", `
[places.home]
tfl_stop = "STOPB1"
walk     = "9m"
`)
	app, problems := config.Load(exampleApp, profile, "")
	for _, p := range problems {
		t.Errorf("problem: %s", p)
	}
	if stop, walk := home(t, "arrivals", source(t, app, "arrivals").Params); stop != "STOPB1" || walk != "9m" {
		t.Errorf("arrivals' home is stop %q, walk %q; want the profile's STOPB1, 9m", stop, walk)
	}
	if stop, walk := home(t, "leave_by", processorWith(t, app, "places").Params); stop != "STOPB1" || walk != "9m" {
		t.Errorf("leave_by's home is stop %q, walk %q; want the profile's STOPB1, 9m", stop, walk)
	}
	if want := []string{"453", "88"}; !slices.Equal(app.Profile.Lines, want) {
		t.Errorf("profile.lines is %q; want the app's %q", app.Profile.Lines, want)
	}
}

// TestUnknownReferenceIsAProblem checks that a reference to nothing is a
// problem naming the file, the line and the field (seam S1-12; R2.1).
func TestUnknownReferenceIsAProblem(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app := writeFile(t, "app.toml", `[app]
name = "demo"

[profile]
lines = ["1"]

[sources.feed]
pack  = "demo.feed"
stop  = "${profile.places.work.stop}"
every = "30s"
`)
	_, problems := config.Load(app, "", "")
	if len(problems) != 1 {
		t.Fatalf("problems: %q; want one", problems)
	}
	p := problems[0]
	if p.File != app || p.Line != 9 || p.Field != "sources.feed.stop" || !strings.Contains(p.What, "profile.places.work.stop") {
		t.Errorf("problem is %s; want %s:9: sources.feed.stop: naming profile.places.work.stop", p, app)
	}
}

// TestProfileFileIsChecked (S1-12, F19, D9): the profile file's top level is
// the profile, so a [profile] header in it, or a key the profile doesn't
// have, is a problem named by the profile file, its line and its key,
// instead of being laid over nothing while the app's example stands. A new
// window, and the app's own keys, are fine.
func TestProfileFileIsChecked(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, c := range []struct {
		name, profile string
		line          int
		field, what   string
	}{
		{"a [profile] header", "[profile]\ntimezone = \"Europe/London\"\n", 1, "profile", "no [profile] header"},
		{"a misspelt top-level key", "timezone   = \"Europe/London\"\nquiet_hour = \"23:00-07:00\"\n", 2, "quiet_hour", "unknown key"},
		{"a misspelt place key", "[places.home]\ntfl_stp = \"STOP-B\"\nwalk    = \"9m\"\n", 2, "places.home.tfl_stp", "unknown key"},
		{"a misspelt window key", "[windows.commute]\ndays = \"Mon-Fri\"\nhours = \"07:00-09:00\"\n", 3, "windows.commute.hours", "unknown key"},
		{"good", "lines = [\"453\"]\n[windows.evening]\ndays = \"Mon-Fri\"\nat   = \"17:00-19:00\"\n[places.home]\nwalk = \"9m\"\n", 0, "", ""},
	} {
		profile := writeFile(t, "profile.toml", c.profile)
		_, problems := config.Load(exampleApp, profile, "")
		if c.what == "" {
			if len(problems) > 0 {
				t.Errorf("%s: problems %q; want none", c.name, problems)
			}
			continue
		}
		if len(problems) != 1 {
			t.Errorf("%s: problems %q; want one, %s:%d: %s: …%s…", c.name, problems, profile, c.line, c.field, c.what)
			continue
		}
		if p := problems[0]; p.File != profile || p.Line != c.line || p.Field != c.field || !strings.Contains(p.What, c.what) {
			t.Errorf("%s: problem %s; want %s:%d: %s: …%s…", c.name, p, profile, c.line, c.field, c.what)
		}
	}
}
