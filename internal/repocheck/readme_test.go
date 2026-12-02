package repocheck_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// readmeSections are R3.2's, in its order: the README's ## sections, as
// herdr-pager's README has them (phase 4's D69).
var readmeSections = []string{
	"Status", "Why a bar", "What it does", "How it works", "Safety", "The hardware",
	"Install", "Build from source", "Limitations", "The buttons and the screen",
	"By the numbers", "Roadmap", "Develop", "Documentation", "Built with", "Licence",
}

// The README's header, R3.1's parts in its order, one per line.
const (
	readmeImage   = `<img src="docs/images/social-preview.gif" width="100%" alt="The bar's screens">`
	readmeTagline = `**Leave in 3. Due 8.**`
	readmePitch   = `A bus pager for your door, on a 640×172 bar. An LLM reads the notices; plain code decides when you leave.`
	badgeCI       = `[![CI](https://github.com/MaverickHQ/llm-bar/actions/workflows/ci.yml/badge.svg)](https://github.com/MaverickHQ/llm-bar/actions/workflows/ci.yml)`
	badgeLicence  = `[![Licence: Apache-2.0](https://img.shields.io/badge/licence-Apache--2.0-blue.svg)](LICENSE)`
	badgeRelease  = `[![Latest version](https://img.shields.io/github/v/release/MaverickHQ/llm-bar?label=version&sort=semver)](https://github.com/MaverickHQ/llm-bar/releases/latest)`
	readmeLinks   = `[Why](#why-a-bar) · [Install](#install) · [The buttons](#the-buttons-and-the-screen)`
)

// readmeFiles are the files a fixture README links to, so that its links
// resolve, with a private folder (D56) that one may wrongly link to.
var readmeFiles = map[string]string{
	"LICENSE":                        "Apache-2.0\n",
	"docs/images/social-preview.gif": "GIF89a",
	"docs/images/screen-board.png":   "\x89PNG",
	"docs/setup.md":                  "# Setting up\n\n## The page\n",
	"docs/adr/0001-grilling.md":      "# 0001\n",
}

// goodReadme is a README in R3.1 and R3.2's shape, line by line; each
// section's body is a line naming it.
func goodReadme() []string {
	lines := []string{
		`<div align="center">`, "",
		readmeImage, "",
		readmeTagline, "",
		readmePitch, "",
		badgeCI, badgeLicence, badgeRelease, "",
		readmeLinks, "",
		`</div>`,
	}
	for _, s := range readmeSections {
		lines = append(lines, "", "## "+s, "", "About "+strings.ToLower(s)+".")
	}
	return lines
}

// readmeTree plants a README of these lines among readmeFiles.
func readmeTree(t *testing.T, lines []string) string {
	t.Helper()
	files := map[string]string{"README.md": strings.Join(lines, "\n") + "\n"}
	for name, body := range readmeFiles {
		files[name] = body
	}
	return plant(t, files)
}

// lineHolding is "README.md:<n>", n the 1-based line of the first line
// holding s.
func lineHolding(t *testing.T, lines []string, s string) string {
	t.Helper()
	for i, l := range lines {
		if strings.Contains(l, s) {
			return "README.md:" + strconv.Itoa(i+1)
		}
	}
	t.Fatalf("no line holds %q", s)
	return ""
}

// without is lines less the first line equal to drop.
func without(lines []string, drop string) []string {
	i := slices.Index(lines, drop)
	return slices.Delete(slices.Clone(lines), i, i+1)
}

// replaced is lines with the first line equal to old replaced by news.
func replaced(lines []string, old string, news ...string) []string {
	i := slices.Index(lines, old)
	return slices.Concat(lines[:i], news, lines[i+1:])
}

// TestReadmeHasItsSections (S4-5; phase 4's R3.1, R3.2, R3.8; task 9.1):
// the README opens with a centred block holding the social preview, a
// tagline, a two-sentence pitch, the three badges (CI, licence, release) and
// a line of links to its sections; its ## sections are R3.2's, in its order;
// every image and relative link resolves to a file in the public tree (so
// never to a private path, D56) or a heading; and the only stop it names is
// the docs' example, 490000173RC, code 71995.
func TestReadmeHasItsSections(t *testing.T) {
	good := goodReadme()
	// Two stops that aren't the example, spelt in parts so that this file
	// names neither: Baker Street's stop B and its code.
	otherStop, otherCode := "490"+"000011B", "573"+"07"

	cases := []struct {
		name  string
		lines []string
		want  func(lines []string) []string
	}{
		{"in shape", good, nil},
		{"no centred block", replaced(good, `<div align="center">`, `<div>`),
			func(l []string) []string { return []string{"README.md:1"} }},
		{"something before the block", append([]string{"# llm-bar", ""}, good...),
			func(l []string) []string { return []string{"README.md:1"} }},
		{"no image", without(good, readmeImage),
			func(l []string) []string { return []string{lineHolding(t, l, readmeTagline)} }},
		{"no tagline", without(good, readmeTagline),
			func(l []string) []string { return []string{lineHolding(t, l, readmePitch)} }},
		{"no pitch", without(good, readmePitch),
			func(l []string) []string { return []string{lineHolding(t, l, badgeCI)} }},
		{"a pitch of one sentence", replaced(good, readmePitch, "A bus pager for your door."),
			func(l []string) []string { return []string{lineHolding(t, l, "A bus pager for your door.")} }},
		{"a pitch of three sentences", replaced(good, readmePitch, readmePitch+" No cloud."),
			func(l []string) []string { return []string{lineHolding(t, l, readmePitch)} }},
		{"two badges", without(good, badgeLicence),
			func(l []string) []string { return []string{lineHolding(t, l, badgeCI)} }},
		{"the badges out of order", replaced(without(good, badgeCI), badgeRelease, badgeRelease, badgeCI),
			func(l []string) []string { return []string{lineHolding(t, l, badgeLicence)} }},
		{"no links line", without(good, readmeLinks),
			func(l []string) []string { return []string{lineHolding(t, l, "</div>")} }},
		{"the block never ends", without(good, "</div>"),
			func(l []string) []string { return []string{"README.md:1"} }},
		{"Safety before How it works", swapSections(good, "How it works", "Safety"),
			func(l []string) []string { return []string{lineHolding(t, l, "## Safety")} }},
		{"a section missing", without(good, "## Limitations"),
			func(l []string) []string { return []string{lineHolding(t, l, "## The buttons and the screen")} }},
		{"the last section missing", without(good, "## Licence"),
			func(l []string) []string { return []string{"README.md:" + strconv.Itoa(len(l))} }},
		{"a section of its own", replaced(good, "## Status", "## Quick start", "", "## Status"),
			func(l []string) []string { return []string{lineHolding(t, l, "## Quick start")} }},
		{"a heading in code isn't a section", append(slices.Clone(good), "", "```", "## Not a section", "```"), nil},
		{"a ### heading isn't a section", append(slices.Clone(good), "", "### Without Homebrew"), nil},
		{"an image that isn't there", append(slices.Clone(good), `<img src="docs/images/missing.png" width="400">`),
			func(l []string) []string { return []string{lineHolding(t, l, "missing.png")} }},
		{"a Markdown image that isn't there", append(slices.Clone(good), `![The board](docs/images/gone.png)`),
			func(l []string) []string { return []string{lineHolding(t, l, "gone.png")} }},
		{"a link that isn't there", append(slices.Clone(good), "See [the guide](docs/nothing.md#setup)."),
			func(l []string) []string { return []string{lineHolding(t, l, "docs/nothing.md")} }},
		{"a link to a private file", append(slices.Clone(good), "See [the decision](docs/adr/0001-grilling.md)."),
			func(l []string) []string { return []string{lineHolding(t, l, "docs/adr/")} }},
		{"a link to a heading that isn't there", append(slices.Clone(good), "See [quick start](#quick-start)."),
			func(l []string) []string { return []string{lineHolding(t, l, "#quick-start")} }},
		{"links that resolve", append(slices.Clone(good),
			`See [the page](docs/setup.md#the-page), [the board](docs/images/screen-board.png),`,
			`<a href="docs/setup.md">setup</a>, [Status](#status), [Built with](#built-with),`,
			`[Homebrew](https://brew.sh), `+"`[not a link](nowhere.md)`"+` and [mail](mailto:x@example.com).`,
			"```", "[in code](nowhere.md)", "```"), nil},
		{"another stop's id", append(slices.Clone(good), "My stop is "+otherStop+"."),
			func(l []string) []string { return []string{lineHolding(t, l, otherStop)} }},
		{"another stop's code", append(slices.Clone(good), "Its code is "+otherCode+"."),
			func(l []string) []string { return []string{lineHolding(t, l, otherCode)} }},
		{"the example stop", append(slices.Clone(good),
			"The example is 490000173RC, code 71995, with 33,783 bytes free on :2278,",
			"[a page](https://example.com/item?sku=32375)."), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			vs, err := repocheck.Readme(readmeTree(t, c.lines))
			if err != nil {
				t.Fatal(err)
			}
			var want []string
			if c.want != nil {
				want = c.want(c.lines)
			}
			if got := where(vs); !slices.Equal(got, want) {
				t.Errorf("found %q; want %q", got, want)
			}
			for _, v := range vs {
				t.Logf("planted: %s", v)
			}
		})
	}

	// And the repository's own README, as the public tree has it.
	vs, err := repocheck.Readme(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		t.Errorf("the repository: %s", v)
	}
}

// swapSections is lines with the ## headings a and b swapped, each keeping
// its body.
func swapSections(lines []string, a, b string) []string {
	out := slices.Clone(lines)
	i, j := slices.Index(out, "## "+a), slices.Index(out, "## "+b)
	out[i], out[j] = out[j], out[i]
	out[i+2], out[j+2] = out[j+2], out[i+2]
	return out
}
