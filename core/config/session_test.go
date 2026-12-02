package config_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/session"
)

// sessionApp is an app with design §App config additions' [session], and
// extra after it, from line 9.
func sessionApp(extra string) string {
	return `[app]
name = "demo"

[session]
default = "90m"
max     = "2h"
choices = ["30m", "1h", "90m", "2h"]
step    = "15m"
` + extra
}

// oneProblem loads app, with the profile file profile if it isn't "", and
// checks it gives one problem, in file at line, of field, saying what.
func oneProblem(t *testing.T, name, app, profile, file string, line int, field, what string) {
	t.Helper()
	appPath := writeFile(t, "app.toml", app)
	profilePath := ""
	if profile != "" {
		profilePath = writeFile(t, "profile.toml", profile)
	}
	want := map[string]string{"app": appPath, "profile": profilePath}[file]
	_, problems := config.Load(appPath, profilePath, "")
	if len(problems) != 1 {
		t.Errorf("%s: problems %q; want one, %s:%d: %s: …%s…", name, problems, file, line, field, what)
		return
	}
	p := problems[0]
	if p.File != want || p.Line != line || p.Field != field || !strings.Contains(p.What, what) {
		t.Errorf("%s: problem %s; want %s:%d: %s: …%s…", name, p, want, line, field, what)
	}
}

// TestSessionConfig (S1-12, R1.2, R1.7, R1.8): [session] takes default, max,
// choices and step, and check refuses, each as one problem at its line:
//   - a default over max;
//   - a choice over max;
//   - a key [session] doesn't have;
//   - a profile [[sessions]] with bad days, or a bad time.
func TestSessionConfig(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	app, problems := config.Load(writeFile(t, "app.toml", sessionApp("")), "", "")
	for _, p := range problems {
		t.Errorf("problem: %s", p)
	}
	want := &session.Config{
		Default: 90 * time.Minute, Max: 2 * time.Hour, Step: 15 * time.Minute,
		Choices: []time.Duration{30 * time.Minute, time.Hour, 90 * time.Minute, 2 * time.Hour},
	}
	if !reflect.DeepEqual(app.Session, want) {
		t.Errorf("the app's session is %+v; want %+v", app.Session, want)
	}

	oneProblem(t, "a default over max", strings.Replace(sessionApp(""), `default = "90m"`, `default = "3h"`, 1), "",
		"app", 5, "session.default", "session.max")
	oneProblem(t, "a choice over max", strings.Replace(sessionApp(""), `"90m", "2h"]`, `"90m", "3h"]`, 1), "",
		"app", 7, "session.choices[3]", "session.max")
	oneProblem(t, "an unknown key", sessionApp(`snooze  = "5m"`+"\n"), "",
		"app", 9, "session.snooze", "unknown key")
	oneProblem(t, "bad days", sessionApp(""), "[[sessions]]\ndays = \"Tues\"\nat   = \"07:30\"\nfor  = \"90m\"\n",
		"profile", 2, "sessions[0].days", "Tues")
	oneProblem(t, "a bad time", sessionApp(""), "[[sessions]]\ndays = \"Tue\"\nat   = \"7:30am\"\nfor  = \"90m\"\n",
		"profile", 3, "sessions[0].at", "7:30am")
}

// TestSessionChoicesAtMostFour (S1-12, R3.1, R8.6; lane review's A6): the
// off card offers each of session.choices as an action, and a card carries
// at most 4 actions, so check refuses a fifth choice, as one problem at its
// line, rather than let serve make an off card the protocol refuses.
func TestSessionChoicesAtMostFour(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	oneProblem(t, "five choices", strings.Replace(sessionApp(""), `["30m", "1h"`, `["15m", "30m", "1h"`, 1), "",
		"app", 7, "session.choices", "at most 4")
}
