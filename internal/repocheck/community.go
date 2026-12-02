package repocheck

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// The community files phase 4's rule reads (R2.2, R2.5 to R2.7, D71).
const (
	contributingPath = "CONTRIBUTING.md"
	changelogPath    = "CHANGELOG.md"
	issueConfigPath  = ".github/ISSUE_TEMPLATE/config.yml"
)

// contributingPoints are what CONTRIBUTING.md must say (R2.5, R2.6, D71,
// task 9.3), each in one paragraph: every pattern of a point, without case,
// in the same paragraph.
var contributingPoints = []struct {
	says     string
	patterns []*regexp.Regexp
}{
	{"that issues are welcome", res(`issues are welcome`)},
	{"that pull requests aren't taken while publishing is export-only", res(`pull requests (?:aren't|aren’t|are not) taken`, `export`)},
	{"that Dependabot's pull requests are notices", res(`dependabot`, `\bnotices?\b`)},
	{"how to build and test", res("`make build`", "`make check`")},
	{"what the IDs in comments mean, and that they refer to the private design record", res(`\bIDs\b`, `\bprivate\b`, `design record`)},
	{"that models.toml is written by a private eval", res(`models\.toml`, `private eval`)},
}

// res compiles patterns to match without case.
func res(patterns ...string) []*regexp.Regexp {
	var out []*regexp.Regexp
	for _, p := range patterns {
		out = append(out, regexp.MustCompile(`(?i)`+p))
	}
	return out
}

// blankIssuesOff is config.yml's top-level key turning blank issues off.
var blankIssuesOff = regexp.MustCompile(`(?m)^blank_issues_enabled:\s*false\s*(?:#.*)?$`)

// privateReporting is a contact link's url to GitHub's private vulnerability
// reporting, as its value, not in a comment.
var privateReporting = regexp.MustCompile(`(?m)^\s*(?:-\s+)?url:\s*["']?https://github\.com/[^/\s]+/[^/\s]+/security/advisories/new["']?\s*(?:#.*)?$`)

// CommunityFiles is phase 4's rule for the community files (R2.2, R2.5 to
// R2.7, D71; seam S4-5):
//   - CONTRIBUTING.md says each of contributingPoints, each in a paragraph;
//   - CHANGELOG.md has a non-empty entry for version, headed as
//     tools/release/notes reads one: "## <version>", "## v<version>" or
//     "## [<version>]", with any words after a space;
//   - the issue templates' config.yml turns blank issues off, and links
//     GitHub's private vulnerability reporting.
//
// A file that isn't there is one violation, at its line 1.
func CommunityFiles(root, version string) ([]Violation, error) {
	var vs []Violation
	read := func(rel string) (string, bool, error) {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if errors.Is(err, fs.ErrNotExist) {
			vs = append(vs, Violation{rel, 1, "there's no " + rel + " (D71)"})
			return "", false, nil
		}
		return string(data), err == nil, err
	}

	contributing, ok, err := read(contributingPath)
	if err != nil {
		return nil, err
	}
	if ok {
		paras := paragraphs(contributing)
		for _, p := range contributingPoints {
			if !anyParagraph(paras, p.patterns) {
				vs = append(vs, Violation{contributingPath, 1, "doesn't say " + p.says + ", in a paragraph of its own (R2.5, R2.6, D71)"})
			}
		}
	}

	changelog, ok, err := read(changelogPath)
	if err != nil {
		return nil, err
	}
	if ok {
		vs = append(vs, changelogEntry(changelog, version)...)
	}

	config, ok, err := read(issueConfigPath)
	if err != nil {
		return nil, err
	}
	if ok {
		if !blankIssuesOff.MatchString(config) {
			vs = append(vs, Violation{issueConfigPath, 1, "doesn't set blank_issues_enabled: false (D71)"})
		}
		if !privateReporting.MatchString(config) {
			vs = append(vs, Violation{issueConfigPath, 1, "doesn't link private vulnerability reporting, a contact link's url: https://github.com/<owner>/<repo>/security/advisories/new (R2.2)"})
		}
	}
	return vs, nil
}

// paragraphs splits Markdown text at its blank lines.
func paragraphs(s string) []string {
	var out []string
	var cur []string
	for _, l := range strings.Split(s, "\n") {
		if strings.TrimSpace(l) == "" {
			if len(cur) > 0 {
				out = append(out, strings.Join(cur, "\n"))
				cur = nil
			}
			continue
		}
		cur = append(cur, l)
	}
	if len(cur) > 0 {
		out = append(out, strings.Join(cur, "\n"))
	}
	return out
}

// anyParagraph is whether one of paras matches every one of patterns.
func anyParagraph(paras []string, patterns []*regexp.Regexp) bool {
	for _, p := range paras {
		all := true
		for _, re := range patterns {
			if !re.MatchString(p) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

// changelogEntry checks that changelog has a non-empty entry for version
// (R2.7: the entry is the release's notes).
func changelogEntry(changelog, version string) []Violation {
	lines := strings.Split(changelog, "\n")
	for i, l := range lines {
		if !headsChangelogEntry(l, version) {
			continue
		}
		for _, body := range lines[i+1:] {
			if strings.HasPrefix(body, "## ") {
				break
			}
			if strings.TrimSpace(body) != "" {
				return nil
			}
		}
		return []Violation{{changelogPath, i + 1, "its entry for " + version + " is empty: the entry is the release's notes (R2.7)"}}
	}
	return []Violation{{changelogPath, 1, "has no entry for " + version + ": head one \"## " + version + "\" (R2.7)"}}
}

// headsChangelogEntry is whether line heads version's entry, as
// tools/release/notes reads it (release.Notes's headsEntry).
func headsChangelogEntry(line, version string) bool {
	for _, h := range []string{"## " + version, "## v" + version} {
		if line == h || strings.HasPrefix(line, h+" ") {
			return true
		}
	}
	return strings.HasPrefix(line, "## ["+version+"]")
}
