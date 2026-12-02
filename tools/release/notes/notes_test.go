package main

import (
	"bytes"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/tools/release/internal/fixture"
)

func runNotes(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// The release workflow's version job runs notes on every run (D62, 5.3's
// rule): it prints CHANGELOG.md's entry for the tag's release part, which
// becomes the GitHub release's notes, and refuses a tag that isn't
// PROJECT_VER's or has no entry, before anything is built.
func TestNotesPrintsTheEntry(t *testing.T) {
	in := fixture.New(t, "1.0.0")
	const want = "### Added\n\n- The fixture release's notes.\n\n### Known problems\n\n- None in the fixture.\n"
	for _, version := range []string{"1.0.0", "1.0.0-rc.1"} {
		code, stdout, stderr := runNotes(t, "--version", version, "--repo", in.Repo)
		if code != 0 || stdout != want {
			t.Errorf("notes --version %s: exit %d, stdout %q, stderr %q; want 0 and 1.0.0's entry %q", version, code, stdout, stderr, want)
		}
	}
}

func TestNotesRefuses(t *testing.T) {
	in := fixture.New(t, "1.0.0")
	fixture.Write(t, filepath.Join(in.Repo, "device", "CMakeLists.txt"), fmt.Appendf(nil, fixture.CMakeLists, "1.0.0"))
	for version, say := range map[string]string{
		"1.0.1":      "PROJECT_VER is 1.0.0",
		"1.0.1-rc.2": "PROJECT_VER is 1.0.0",
		"v1.0.0":     `version "v1.0.0"`,
	} {
		code, stdout, stderr := runNotes(t, "--version", version, "--repo", in.Repo)
		if code != 1 || stdout != "" || !strings.Contains(stderr, say) {
			t.Errorf("notes --version %s: exit %d, stdout %q, stderr %q; want 1, saying %q", version, code, stdout, stderr, say)
		}
	}
	fixture.Write(t, filepath.Join(in.Repo, "CHANGELOG.md"), []byte("# Changelog\n\n## 0.3.0\n\n- Older.\n"))
	if code, _, stderr := runNotes(t, "--version", "1.0.0", "--repo", in.Repo); code != 1 || !strings.Contains(stderr, "no entry for 1.0.0") {
		t.Errorf("notes with no entry: exit %d, stderr %q; want 1, saying there's no entry", code, stderr)
	}
	for _, args := range [][]string{nil, {"--repo", in.Repo}, {"--version", "1.0.0", "extra"}} {
		if code, _, stderr := runNotes(t, args...); code != 2 || !strings.Contains(stderr, "usage: notes") {
			t.Errorf("notes %q: exit %d, stderr %q; want 2 and the usage", args, code, stderr)
		}
	}
}
