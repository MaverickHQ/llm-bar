package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckUsesTheProfileSetupWrites (S1-1; R11.1, D64): in a HOME holding
// ~/.config/llm-bar/travel-bar.toml, the profile llm-bar setup writes, check
// -c on the example app with no --profile checks that file, as --profile
// would (phase 3's D52: the whole). The file holds the whole profile, with
// the docs' example stop at home, and a second place at the same stop, a
// fault of the file's places alone: check exits 1 with that one problem, at
// the file's places.work.tfl_stop. With --profile naming a good file, that
// file is checked instead, and check exits 0.
func TestCheckUsesTheProfileSetupWrites(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	secrets := filepath.Join(home, ".config", "llm-bar", "secrets.toml")
	writeSecrets(t, home, "[tfl]\napp_key = \"tfl-test-key-not-real\"\n")
	own := ownProfile(t, home, wholeProfile+`
[places.work]
tfl_stop = "490000173RC"
walk     = "2m"
routes   = ["453"]
`)

	out, errOut, code := llmBar(t, "check", "-c", travelBar)
	wrong, missing := problemLines(out, travelBar, own, secrets)
	if code != 1 || len(wrong) != 1 || len(missing) > 0 ||
		!strings.HasPrefix(wrong[0], own+":") || !strings.Contains(wrong[0], "places.work.tfl_stop") || !strings.Contains(wrong[0], "the same stop as places.home") {
		t.Errorf("check with no --profile: exit %d, wrong %q, missing %q, stderr %q; want exit 1 and one problem, the file's places.work.tfl_stop, the same stop as places.home", code, wrong, missing, errOut)
	}

	good := filepath.Join(t.TempDir(), "profile.toml")
	if err := os.WriteFile(good, []byte(wholeProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, errOut, code := llmBar(t, "check", "-c", travelBar, "--profile", good); code != 0 {
		t.Errorf("check --profile <a whole profile>: exit %d, stdout %q, stderr %q; want 0: --profile overrides the file", code, out, errOut)
	}
}
