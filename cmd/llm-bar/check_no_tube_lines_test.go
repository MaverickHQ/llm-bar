package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCheckTakesNoTubeLines (S1-1; phase 4's review C1): the setup page's
// "None, thanks" for tube lines saves tube_lines = [], and docs/setup.md calls
// it a choice. With that profile, check on the shipped app has nothing wrong
// and exits 0, so serve starts: the status source, which takes the profile's
// tube lines, takes none.
func TestCheckTakesNoTubeLines(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeSecrets(t, home, "[tfl]\napp_key = \"tfl-test-key-not-real\"\n")
	none := strings.Replace(fullProfile, `tube_lines   = ["victoria", "central"]`, `tube_lines   = []`, 1)
	if none == fullProfile {
		t.Fatal("fullProfile has no tube_lines line to empty")
	}
	profile := filepath.Join(t.TempDir(), "travel-bar.toml")
	if err := os.WriteFile(profile, []byte(none), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := llmBar(t, "check", "-c", travelBar, "--profile", profile)
	if code != 0 || stderr != "" || strings.Contains(stdout, travelBar+":") || strings.Contains(stdout, profile+":") {
		t.Errorf("check with tube_lines = []: exit %d, stdout %q, stderr %q; want exit 0 and no problem", code, stdout, stderr)
	}
}
