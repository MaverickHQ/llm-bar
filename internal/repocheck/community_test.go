package repocheck_test

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/device"
	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// The community files' paragraphs, each making one of the points phase 4's
// R2.5, R2.6 and D71 ask CONTRIBUTING.md to make.
const (
	pointIssues     = "Issues are welcome: a bug, an idea or a question."
	pointPulls      = "Pull requests aren't taken while publishing is export-only: each version is an export of a private working copy."
	pointDependabot = "Dependabot's pull requests are notices: the update is made in the private copy."
	pointBuild      = "To build and test, run `make build`, then `make check`."
	pointIDs        = "The IDs in comments, such as R2.5, D71, S4-5 and ADR 0024, refer to the private design record."
	pointModels     = "`apps/travel-bar/models.toml` is written by a private eval, not by hand."
)

// communityFiles are the files in the shape R2.2, R2.5 to R2.7 and D71 ask for.
func communityFiles() map[string]string {
	return map[string]string{
		"CONTRIBUTING.md": "# Contributing\n\n" + strings.Join([]string{
			pointIssues, pointPulls, pointDependabot, pointBuild, pointIDs, pointModels,
		}, "\n\n") + "\n",
		"CHANGELOG.md": "# Changelog\n\n## 1.0.0 (unreleased)\n\n### Added\n\n- travel-bar.\n",
		".github/ISSUE_TEMPLATE/config.yml": "blank_issues_enabled: false\ncontact_links:\n" +
			"  - name: Report a security problem privately\n" +
			"    url: https://github.com/MaverickHQ/llm-bar/security/advisories/new\n" +
			"    about: Please don't open a public issue for a vulnerability.\n",
	}
}

// with is files with name's body changed by edit.
func with(files map[string]string, name string, edit func(string) string) map[string]string {
	out := maps.Clone(files)
	out[name] = edit(out[name])
	return out
}

// dropping is an edit that takes out s.
func dropping(s string) func(string) string {
	return func(body string) string { return strings.Replace(body, s, "", 1) }
}

// TestCommunityFilesSayWhatTheyMust (S4-5; phase 4's R2.2, R2.5, R2.6, R2.7,
// D71; task 9.3): CONTRIBUTING.md makes each of its points in a paragraph of
// its own (issues welcome; no pull requests while publishing is
// export-only; Dependabot's pull requests are notices; how to build and
// test; what the IDs in comments mean; models.toml is a private eval's);
// CHANGELOG.md has an entry, "## <version>", for the version; and the issue
// templates' config.yml turns blank issues off and links GitHub's private
// vulnerability reporting.
func TestCommunityFilesSayWhatTheyMust(t *testing.T) {
	good := communityFiles()
	cases := []struct {
		name  string
		files map[string]string
		where []string // file:line
		what  string   // in each violation's words
	}{
		{"in shape", good, nil, ""},
		{"no CONTRIBUTING.md", withoutFile(good, "CONTRIBUTING.md"), []string{"CONTRIBUTING.md:1"}, "no CONTRIBUTING.md"},
		{"issues not welcome", with(good, "CONTRIBUTING.md", dropping(pointIssues)), []string{"CONTRIBUTING.md:1"}, "issues are welcome"},
		{"pull requests taken", with(good, "CONTRIBUTING.md", dropping(pointPulls)), []string{"CONTRIBUTING.md:1"}, "pull requests"},
		{"pull requests, but not why", with(good, "CONTRIBUTING.md", func(b string) string {
			return strings.Replace(b, pointPulls, "Pull requests aren't taken.", 1)
		}), []string{"CONTRIBUTING.md:1"}, "pull requests"},
		{"Dependabot unsaid", with(good, "CONTRIBUTING.md", dropping(pointDependabot)), []string{"CONTRIBUTING.md:1"}, "Dependabot"},
		{"Dependabot and notices in two paragraphs", with(good, "CONTRIBUTING.md", func(b string) string {
			return strings.Replace(b, pointDependabot, "Dependabot checks weekly.\n\nThe docs are notices.", 1)
		}), []string{"CONTRIBUTING.md:1"}, "Dependabot"},
		{"no build", with(good, "CONTRIBUTING.md", dropping(pointBuild)), []string{"CONTRIBUTING.md:1"}, "build and test"},
		{"no IDs", with(good, "CONTRIBUTING.md", dropping(pointIDs)), []string{"CONTRIBUTING.md:1"}, "IDs"},
		{"no models.toml", with(good, "CONTRIBUTING.md", dropping(pointModels)), []string{"CONTRIBUTING.md:1"}, "models.toml"},
		{"no CHANGELOG.md", withoutFile(good, "CHANGELOG.md"), []string{"CHANGELOG.md:1"}, "no CHANGELOG.md"},
		{"no entry for the version", with(good, "CHANGELOG.md", func(b string) string {
			return strings.Replace(b, "## 1.0.0", "## 0.9.0", 1)
		}), []string{"CHANGELOG.md:1"}, "1.0.0"},
		{"the version only as a subheading", with(good, "CHANGELOG.md", func(b string) string {
			return strings.Replace(b, "## 1.0.0", "### 1.0.0", 1)
		}), []string{"CHANGELOG.md:1"}, "1.0.0"},
		{"another version that starts the same", with(good, "CHANGELOG.md", func(b string) string {
			return strings.Replace(b, "## 1.0.0", "## 1.0.01", 1)
		}), []string{"CHANGELOG.md:1"}, "1.0.0"},
		// The headings tools/release/notes takes (release.Notes): "## <version>",
		// "## v<version>" and "## [<version>]", each with words after a space.
		{"the entry in brackets, with a date", with(good, "CHANGELOG.md", func(b string) string {
			return strings.Replace(b, "## 1.0.0 (unreleased)", "## [1.0.0] - 2026-12-09", 1)
		}), nil, ""},
		{"the entry as the tag", with(good, "CHANGELOG.md", func(b string) string {
			return strings.Replace(b, "## 1.0.0 (unreleased)", "## v1.0.0", 1)
		}), nil, ""},
		{"an empty entry", with(good, "CHANGELOG.md", func(b string) string {
			return b[:strings.Index(b, "### Added")] + "## 0.3.0\n\n- Before.\n"
		}), []string{"CHANGELOG.md:3"}, "empty"},
		{"no config.yml", withoutFile(good, ".github/ISSUE_TEMPLATE/config.yml"), []string{".github/ISSUE_TEMPLATE/config.yml:1"}, "no .github/ISSUE_TEMPLATE/config.yml"},
		{"blank issues on", with(good, ".github/ISSUE_TEMPLATE/config.yml", func(b string) string {
			return strings.Replace(b, "blank_issues_enabled: false", "blank_issues_enabled: true", 1)
		}), []string{".github/ISSUE_TEMPLATE/config.yml:1"}, "blank_issues_enabled"},
		{"blank issues unset", with(good, ".github/ISSUE_TEMPLATE/config.yml", dropping("blank_issues_enabled: false\n")),
			[]string{".github/ISSUE_TEMPLATE/config.yml:1"}, "blank_issues_enabled"},
		{"blank issues off only in a comment", with(good, ".github/ISSUE_TEMPLATE/config.yml", func(b string) string {
			return strings.Replace(b, "blank_issues_enabled: false", "# blank_issues_enabled: false", 1)
		}), []string{".github/ISSUE_TEMPLATE/config.yml:1"}, "blank_issues_enabled"},
		{"no private reporting", with(good, ".github/ISSUE_TEMPLATE/config.yml", func(b string) string {
			return strings.Replace(b, "/security/advisories/new", "/issues", 1)
		}), []string{".github/ISSUE_TEMPLATE/config.yml:1"}, "private"},
		{"private reporting only in a comment", with(good, ".github/ISSUE_TEMPLATE/config.yml", func(b string) string {
			return strings.Replace(b, "    url: https://github.com/MaverickHQ/llm-bar/security/advisories/new",
				"    url: https://github.com/MaverickHQ/llm-bar/issues # not security/advisories/new", 1)
		}), []string{".github/ISSUE_TEMPLATE/config.yml:1"}, "private"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			vs, err := repocheck.CommunityFiles(plant(t, c.files), "1.0.0")
			if err != nil {
				t.Fatal(err)
			}
			want := slices.Clone(c.where)
			slices.Sort(want)
			if got := where(vs); !slices.Equal(got, want) {
				t.Errorf("found %q; want %q", got, want)
			}
			for _, v := range vs {
				if !strings.Contains(v.What, c.what) {
					t.Errorf("%s doesn't say %q", v, c.what)
				}
				t.Logf("planted: %s", v)
			}
		})
	}

	// And the repository's own, for the version this tree builds.
	vs, err := repocheck.CommunityFiles(repo, device.Version())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		t.Errorf("the repository: %s", v)
	}
}

// withoutFile is files less the one named.
func withoutFile(files map[string]string, name string) map[string]string {
	out := maps.Clone(files)
	delete(out, name)
	return out
}
