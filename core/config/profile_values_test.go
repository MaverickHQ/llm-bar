package config_test

import (
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/config"
)

// TestProfileFileValuesAreItsOwn is the code review's C26: a bad timezone,
// window or quiet hours that the profile file sets is a problem at the
// profile file's line, under its own field (no "profile." prefix, as the
// file has no [profile] header), not at the app file's.
func TestProfileFileValuesAreItsOwn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	for _, c := range []struct {
		name, profile string
		line          int
		field, what   string
	}{
		{"a bad timezone", "lines = [\"453\"]\ntimezone = \"Europe/Lundon\"\n", 2, "timezone", "unknown time zone"},
		{"bad quiet hours", "quiet_hours = \"late\"\n", 1, "quiet_hours", "want a span of local time"},
		{"a bad window's hours", "[windows.commute]\ndays = \"Mon-Fri\"\nat   = \"morning\"\n", 3, "windows.commute.at", "want a span of local time"},
		{"a bad window's days", "[windows.commute]\ndays = \"Weekdays\"\nat   = \"07:00-09:00\"\n", 2, "windows.commute.days", "isn't a day"},
	} {
		profile := writeFile(t, "profile.toml", c.profile)
		_, problems := config.Load(exampleApp, profile, "")
		// A window that doesn't parse also leaves the app's references to it
		// unmet, each a problem of the app's: only the value's own is checked.
		var own []config.Problem
		for _, p := range problems {
			if strings.Contains(p.What, c.what) {
				own = append(own, p)
			}
		}
		if len(own) != 1 {
			t.Errorf("%s: problems %q; want one, %s:%d: %s: …%s…", c.name, problems, profile, c.line, c.field, c.what)
			continue
		}
		if p := own[0]; p.File != profile || p.Line != c.line || p.Field != c.field {
			t.Errorf("%s: problem %s; want %s:%d: %s: …%s…", c.name, p, profile, c.line, c.field, c.what)
		}
	}
}
