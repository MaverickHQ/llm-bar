package main

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

// TestVersionMatchesTheFirmware checks that llm-bar --version prints the
// firmware's version, device/CMakeLists.txt's PROJECT_VER, which the test
// reads from the file itself (S1-1; phase 3's 1.3, R13.4, ADR 0014's
// decision 19): the binary and the firmware it ships with say one version.
func TestVersionMatchesTheFirmware(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "device", "CMakeLists.txt"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^set\(PROJECT_VER "([^"]+)"\)`).FindSubmatch(b)
	if m == nil {
		t.Fatal(`device/CMakeLists.txt has no set(PROJECT_VER "…")`)
	}
	want := "llm-bar " + string(m[1]) + "\n"
	for _, flag := range []string{"--version", "-version"} {
		stdout, stderr, code := llmBar(t, flag)
		if code != 0 || stdout != want || stderr != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want exit 0 and %q", flag, code, stdout, stderr, want)
		}
	}
	if stdout, _, _ := llmBar(t, "help"); !regexp.MustCompile(`\n  llm-bar --version\n`).MatchString(stdout) {
		t.Errorf("help doesn't list --version:\n%s", stdout)
	}
}
