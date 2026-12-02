package release

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The repository's files a release's version is checked against (R7.4,
// D62's version job, D72).
const (
	CMakeListsPath = "device/CMakeLists.txt"
	ChangelogPath  = "CHANGELOG.md"
)

// projectVerRE finds set(PROJECT_VER "…") at a line's start, as
// device/version.go does.
var projectVerRE = regexp.MustCompile(`(?m)^set\(PROJECT_VER "([^"]+)"\)`)

// ProjectVer is PROJECT_VER in the repository repo's device/CMakeLists.txt:
// the firmware's version, and llm-bar's.
func ProjectVer(repo string) (string, error) {
	b, err := os.ReadFile(filepath.Join(repo, filepath.FromSlash(CMakeListsPath)))
	if err != nil {
		return "", fmt.Errorf("the repository's PROJECT_VER: %w", err)
	}
	m := projectVerRE.FindSubmatch(b)
	if m == nil {
		return "", fmt.Errorf("the repository's %s sets no PROJECT_VER", CMakeListsPath)
	}
	return string(m[1]), nil
}

// CheckRelease checks that the repository repo is version's to release:
// version's release part is its PROJECT_VER, and its CHANGELOG.md has that
// release part's entry, which it returns: the release's notes. A release
// candidate, 1.0.0-rc.1, takes 1.0.0's entry (D72).
func CheckRelease(repo, version string) ([]byte, error) {
	if err := CheckVersion(version); err != nil {
		return nil, err
	}
	pv, err := ProjectVer(repo)
	if err != nil {
		return nil, err
	}
	if rp := ReleasePart(version); rp != pv {
		return nil, fmt.Errorf("version %s is %s's release, but %s's PROJECT_VER is %s: tag the version the tree says", version, rp, CMakeListsPath, pv)
	}
	changelog, err := os.ReadFile(filepath.Join(repo, ChangelogPath))
	if err != nil {
		return nil, fmt.Errorf("the release's notes: %w", err)
	}
	return Notes(changelog, ReleasePart(version))
}

// Notes is changelog's entry for version: the lines under its heading, up to
// the next entry's, without the blank lines around them. An entry is headed
// "## <version>", "## v<version>" or "## [<version>]", and a date or other
// words may follow after a space ("## 1.0.0 (2026-12-09)",
// "## [1.0.0] - 2026-12-09").
func Notes(changelog []byte, version string) ([]byte, error) {
	var entry []string
	found, in := false, false
	for _, line := range strings.Split(string(changelog), "\n") {
		if strings.HasPrefix(line, "## ") {
			if in {
				break
			}
			in = headsEntry(line, version)
			found = found || in
			continue
		}
		if in {
			entry = append(entry, line)
		}
	}
	if !found {
		return nil, fmt.Errorf("%s has no entry for %s: add one headed \"## %s\" before the release", ChangelogPath, version, version)
	}
	notes := bytes.TrimSpace([]byte(strings.Join(entry, "\n")))
	if len(notes) == 0 {
		return nil, errors.New(ChangelogPath + "'s entry for " + version + " is empty: the release's notes are its entry")
	}
	return append(notes, '\n'), nil
}

// headsEntry reports whether line heads version's entry.
func headsEntry(line, version string) bool {
	for _, h := range []string{"## " + version, "## v" + version} {
		if line == h || strings.HasPrefix(line, h+" ") {
			return true
		}
	}
	return strings.HasPrefix(line, "## ["+version+"]")
}
