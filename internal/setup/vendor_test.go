package setup_test

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"testing"
)

// flasherDir is ESP Web Tools' vendored browser build (phase 3's 1.1, D45):
// one folder per version, each with the SOURCE.md that says where it's from.
const flasherDir = "web/esp-web-tools"

// sourceHashLine is one row of a SOURCE.md's file table:
// | `name` | `sha256 in hex` |
var sourceHashLine = regexp.MustCompile("^\\|\\s*`([^`]+)`\\s*\\|\\s*`([0-9a-f]{64})`\\s*\\|")

// TestVendoredFlasherMatchesSource checks every file under esp-web-tools/
// against the sha256 its version's SOURCE.md lists (S1-0, R3.1, R13.1). The
// hashes in SOURCE.md are herdr-pager's copy's, at the commit it was taken
// from, so a file changed here, added, or left out fails.
func TestVendoredFlasherMatchesSource(t *testing.T) {
	versions, err := os.ReadDir(flasherDir)
	if err != nil {
		t.Fatal(err)
	}
	seen := 0
	for _, v := range versions {
		if !v.IsDir() {
			t.Errorf("%s/%s: only version folders belong here", flasherDir, v.Name())
			continue
		}
		dir := filepath.Join(flasherDir, v.Name())
		listed := sourceHashes(t, filepath.Join(dir, "SOURCE.md"))
		if len(listed) == 0 {
			t.Errorf("%s/SOURCE.md lists no file's sha256", dir)
		}
		found := map[string]bool{}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			rel, err := filepath.Rel(dir, path)
			if err != nil {
				return err
			}
			if rel == "SOURCE.md" {
				return nil
			}
			found[rel] = true
			want, ok := listed[rel]
			if !ok {
				t.Errorf("%s: not in SOURCE.md's list", path)
				return nil
			}
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(b)
			if got := hex.EncodeToString(sum[:]); got != want {
				t.Errorf("%s: sha256 %s, but SOURCE.md lists %s", path, got, want)
			}
			seen++
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		var missing []string
		for name := range listed {
			if !found[name] {
				missing = append(missing, name)
			}
		}
		sort.Strings(missing)
		for _, name := range missing {
			t.Errorf("%s/%s: SOURCE.md lists it, and it isn't there", dir, name)
		}
	}
	if seen == 0 {
		t.Errorf("no vendored flasher file was checked under %s", flasherDir)
	}
}

// sourceHashes reads a SOURCE.md's file table: each file's name and sha256.
func sourceHashes(t *testing.T, path string) map[string]string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, line := range regexp.MustCompile("\r?\n").Split(string(b), -1) {
		m := sourceHashLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		if _, dup := out[m[1]]; dup {
			t.Errorf("%s lists %s twice", path, m[1])
		}
		out[m[1]] = m[2]
	}
	return out
}
