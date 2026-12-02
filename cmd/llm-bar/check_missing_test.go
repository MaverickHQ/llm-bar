package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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

// problemLines are check's problem lines in stdout, wrong and missing (D52):
// those that start with one of files, then a colon.
func problemLines(stdout string, files ...string) (wrong, missing []string) {
	for _, l := range strings.Split(stdout, "\n") {
		for _, f := range files {
			if strings.HasPrefix(l, f+":") {
				if strings.Contains(l, ": missing: ") {
					missing = append(missing, l)
				} else {
					wrong = append(wrong, l)
				}
				break
			}
		}
	}
	return wrong, missing
}

// TestCheckFromTheTerminalNeedsTheWhole (S1-1, S1-12; R1.8, design D52):
// check from the terminal with a profile needs nothing wrong and nothing
// missing. With a temp HOME and no secrets file:
//   - a profile with a stop and nothing else exits 1, with no wrong problem,
//     and lists as missing, among the rest, [session] and the TfL key, which
//     TfL's sources use, at its place in the secrets file;
//   - a profile with a fourth place exits 1, with that as a wrong problem.
//
// The whole profile, with the TfL key set, exits 0. Without --profile,
// check checks the app alone, as before: nothing is missing from no file.
func TestCheckFromTheTerminalNeedsTheWhole(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	app := filepath.Join("..", "..", "apps", "travel-bar", "llm-bar.toml")
	secrets := filepath.Join(home, ".config", "llm-bar", "secrets.toml")
	write := func(text string) string {
		path := filepath.Join(t.TempDir(), "travel-bar.toml")
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	stopOnly := write("[places.home]\ntfl_stop = \"490000173RC\"\n")
	out, errOut, code := llmBar(t, "check", "-c", app, "--profile", stopOnly)
	wrong, missing := problemLines(out, app, stopOnly, secrets)
	if code != 1 || len(wrong) > 0 {
		t.Errorf("a stop alone: exit %d, wrong %q, stderr %q; want exit 1 and nothing wrong", code, wrong, errOut)
	}
	got := strings.Join(missing, "\n")
	if !strings.Contains(got, stopOnly+": session: missing: ") || !strings.Contains(got, secrets+": tfl.app_key: missing: ") {
		t.Errorf("a stop alone lists as missing:\n%s\nwant [session] and the TfL key among them", got)
	}

	fourth := write(wholeProfile + `
[places.work]
tfl_stop = "STOPWORK"
walk     = "2m"
routes   = ["30"]

[places.gym]
tfl_stop = "STOPGYM"
walk     = "6m"
routes   = ["C2"]

[places.pool]
tfl_stop = "STOPPOOL"
walk     = "5m"
routes   = ["13"]
`)
	out, _, code = llmBar(t, "check", "-c", app, "--profile", fourth)
	wrong, _ = problemLines(out, app, fourth, secrets)
	if code != 1 || len(wrong) != 1 || !strings.Contains(wrong[0], "a fourth place") {
		t.Errorf("a fourth place: exit %d, wrong %q; want exit 1 with the fourth place wrong", code, wrong)
	}

	writeSecrets(t, home, "[tfl]\napp_key = \"tfl-test-key-not-real\"\n")
	whole := write(wholeProfile)
	if out, errOut, code := llmBar(t, "check", "-c", app, "--profile", whole); code != 0 {
		t.Errorf("the whole profile with the TfL key: exit %d, stdout %q, stderr %q; want 0", code, out, errOut)
	}
	if err := os.Remove(secrets); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := llmBar(t, "check", "-c", app); code != 0 {
		t.Errorf("the app alone, with no profile and no TfL key: exit %d, stdout %q, stderr %q; want 0, as before", code, out, errOut)
	}
}
