package config_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/config"
)

// wholeProfile sets every station's part of travel-bar's profile (phase 3's
// D39): a place with its stop and routes, the tube lines, [session],
// [display] and the AI, No AI.
const wholeProfile = `tube_lines = ["victoria", "central"]

[places.home]
tfl_stop = "490000173RC"
routes   = ["453"]

[session]
default = "90m"

[display]
theme = "platform"

[llm]
provider = "none"
`

// kinds loads the shipped app with profile, asking for what's missing, and
// gives the fields of its wrong problems and of its missing ones.
func kinds(t *testing.T, profile string) (wrong, missing []string) {
	t.Helper()
	path := writeFile(t, "profile.toml", profile)
	_, problems := config.Load(exampleApp, path, "", config.WithMissing())
	for _, p := range problems {
		if p.Missing {
			missing = append(missing, p.Field)
			if !strings.Contains(p.String(), ": missing: ") {
				t.Errorf("a missing problem reads %q; want it to say missing", p)
			}
		} else {
			wrong = append(wrong, p.String())
		}
	}
	return wrong, missing
}

// TestCheckTellsMissingFromWrong (S1-12; R1.8, design D52, ADR 0014's
// decision 16): with WithMissing, Load tells what the profile file itself
// hasn't set yet (missing) from what can't be right (wrong). A part is
// missing when the app's own [profile] has it and the profile file
// doesn't, whatever the app's defaults fill for serve (D39):
//   - a profile with a stop and nothing else has no wrong problem; its
//     missing are its place's routes, the tube lines, [session], [display]
//     and the AI;
//   - a profile with a fourth place has a wrong problem;
//   - the whole profile has neither.
//
// Without WithMissing, Load gives the stop alone no problem, as before: serve
// and the page's checks still read the app's defaults.
func TestCheckTellsMissingFromWrong(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	stopOnly := "[places.home]\ntfl_stop = \"490000173RC\"\n"
	wrong, missing := kinds(t, stopOnly)
	if len(wrong) > 0 {
		t.Errorf("a profile with a stop and nothing else: wrong %q; want none", wrong)
	}
	slices.Sort(missing)
	if want := []string{"display", "llm.provider", "places", "session", "tube_lines"}; !slices.Equal(missing, want) {
		t.Errorf("a profile with a stop and nothing else: missing %q; want %q", missing, want)
	}
	if _, problems := config.Load(exampleApp, writeFile(t, "profile.toml", stopOnly), ""); len(problems) > 0 {
		t.Errorf("without WithMissing, the stop alone: problems %q; want none", problems)
	}

	fourth := wholeProfile + `
[places.work]
tfl_stop = "STOPWORK"
routes   = ["30"]

[places.gym]
tfl_stop = "STOPGYM"
routes   = ["C2"]

[places.pool]
tfl_stop = "STOPPOOL"
routes   = ["13"]
`
	wrong, missing = kinds(t, fourth)
	if len(wrong) != 1 || !strings.Contains(wrong[0], "a fourth place") || len(missing) > 0 {
		t.Errorf("a fourth place: wrong %q, missing %q; want the fourth place as the one wrong problem", wrong, missing)
	}

	if wrong, missing = kinds(t, wholeProfile); len(wrong)+len(missing) > 0 {
		t.Errorf("the whole profile: wrong %q, missing %q; want neither", wrong, missing)
	}
}
