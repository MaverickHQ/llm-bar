package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/tools/release/internal/fixture"
)

// TestReleaseNeedsItsVersionAndNotes is 5.3's slice (S4-3, R7.4): pack
// refuses, before it writes anything, a version that isn't PROJECT_VER, or a
// CHANGELOG.md with no entry for it. A release candidate, 1.0.0-rc.1,
// matches PROJECT_VER 1.0.0 and takes 1.0.0's entry (D72).
func TestReleaseNeedsItsVersionAndNotes(t *testing.T) {
	changelog := func(text string) func(t *testing.T, in fixture.Inputs) {
		return func(t *testing.T, in fixture.Inputs) {
			fixture.Write(t, filepath.Join(in.Repo, "CHANGELOG.md"), []byte(text))
		}
	}
	cases := []struct {
		name     string
		firmware string // the fixture's firmware, and its repository's PROJECT_VER unless change says otherwise
		version  string // --version
		change   func(t *testing.T, in fixture.Inputs)
		say      []string // in stderr; none if pack should pass
	}{
		{
			name: "a version that isn't PROJECT_VER", firmware: "1.0.1", version: "1.0.1",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Repo, "device", "CMakeLists.txt"), fmt.Appendf(nil, fixture.CMakeLists, "1.0.0"))
			},
			say: []string{"1.0.1", "PROJECT_VER", "1.0.0"},
		},
		{
			name: "a release candidate of a version that isn't PROJECT_VER", firmware: "1.0.1", version: "1.0.1-rc.1",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Repo, "device", "CMakeLists.txt"), fmt.Appendf(nil, fixture.CMakeLists, "1.0.0"))
			},
			say: []string{"1.0.1", "PROJECT_VER", "1.0.0"},
		},
		{
			name: "no PROJECT_VER", firmware: "1.0.0", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Repo, "device", "CMakeLists.txt"), []byte("project(llm-bar)\n"))
			},
			say: []string{"device/CMakeLists.txt", "PROJECT_VER"},
		},
		{
			name: "a CHANGELOG with no entry for it", firmware: "1.0.0", version: "1.0.0",
			change: changelog("# Changelog\n\n## 0.3.0 (2026-11-29)\n\n- An older entry.\n"),
			say:    []string{"CHANGELOG.md has no entry for 1.0.0"},
		},
		{
			name: "a CHANGELOG whose entry is another version's prefix", firmware: "1.0.0", version: "1.0.0",
			change: changelog("# Changelog\n\n## 1.0.01\n\n- Not this one.\n"),
			say:    []string{"CHANGELOG.md has no entry for 1.0.0"},
		},
		{
			name: "a CHANGELOG whose entry is empty", firmware: "1.0.0", version: "1.0.0",
			change: changelog("# Changelog\n\n## 1.0.0\n\n\n## 0.3.0\n\n- An older entry.\n"),
			say:    []string{"CHANGELOG.md's entry for 1.0.0 is empty"},
		},
		{
			name: "no CHANGELOG", firmware: "1.0.0", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				if err := os.Remove(filepath.Join(in.Repo, "CHANGELOG.md")); err != nil {
					t.Fatal(err)
				}
			},
			say: []string{"CHANGELOG.md"},
		},
		{name: "1.0.0 with its entry", firmware: "1.0.0", version: "1.0.0"},
		{name: "1.0.0-rc.1 takes 1.0.0's entry", firmware: "1.0.0", version: "1.0.0-rc.1"},
		{name: "an entry headed v1.0.0", firmware: "1.0.0", version: "1.0.0", change: changelog("## v1.0.0\n\n- Notes.\n")},
		{name: "an entry headed [1.0.0]", firmware: "1.0.0", version: "1.0.0", change: changelog("## [1.0.0] - 2026-12-09\n\n- Notes.\n")},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := fixture.New(t, c.firmware)
			if c.change != nil {
				c.change(t, in)
			}
			out := filepath.Join(t.TempDir(), "dist")
			code, stdout, stderr := runPack(t, packArgs(in, c.version, out)...)
			if len(c.say) == 0 {
				if code != 0 {
					t.Errorf("pack --version %s: exit %d, stderr %q; want 0", c.version, code, stderr)
				}
				return
			}
			if code != 1 || stdout != "" {
				t.Errorf("pack --version %s: exit %d, stdout %q, stderr %q; want 1, printing nothing", c.version, code, stdout, stderr)
			}
			for _, s := range c.say {
				if !strings.Contains(stderr, s) {
					t.Errorf("pack's stderr %q doesn't say %q", stderr, s)
				}
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Errorf("pack made %s (%v); want nothing written", out, err)
			}
		})
	}
}
