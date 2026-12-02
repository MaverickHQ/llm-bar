package repocheck_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// The docs index's lines, one per public doc, each a link and a line on it.
const (
	indexGuide = "- [`llm-bar.md`](llm-bar.md): the guide, with every command."
	indexSetup = "- [`setup.md`](setup.md): setting up from a release, station by station."
	indexNums  = "- [`measurements.md`](measurements.md): the board's checks and every measurement."
)

// docsTree is a docs folder whose index, docs/README.md, holds these lines,
// beside the three public docs it must link, a private folder it mustn't
// (D56), an image, and the root's README and SECURITY.md.
func docsTree(t *testing.T, index []string) string {
	t.Helper()
	files := map[string]string{
		"README.md":                 "# llm-bar\n",
		"SECURITY.md":               "# Security\n",
		"docs/llm-bar.md":           "# The guide\n\n## Commands\n",
		"docs/setup.md":             "# Setting up\n",
		"docs/measurements.md":      "# Measurements\n",
		"docs/adr/0001-grilling.md": "# 0001\n",
		"docs/images/board.png":     "\x89PNG",
	}
	if index != nil {
		files["docs/README.md"] = strings.Join(index, "\n") + "\n"
	}
	return plant(t, files)
}

// goodIndex is an index in R2.3's shape.
func goodIndex() []string {
	return []string{
		"# llm-bar's docs", "",
		"## Using it", "",
		indexSetup, indexGuide, "",
		"## How it's built", "",
		indexNums, "",
		"Start at the [README](../README.md); report a problem as [SECURITY.md](../SECURITY.md) says.",
	}
}

// docsLine is "docs/README.md:<n>", n the 1-based line of the first line
// holding s.
func docsLine(t *testing.T, lines []string, s string) string {
	t.Helper()
	for i, l := range lines {
		if strings.Contains(l, s) {
			return "docs/README.md:" + strconv.Itoa(i+1)
		}
	}
	t.Fatalf("no line holds %q", s)
	return ""
}

// TestDocsIndexLinksEveryDoc (S4-5; phase 4's R2.3; task 9.4): docs/README.md,
// the docs' index, links every public docs/*.md, each from a line of its
// own (a line whose first link is that doc) with words on it besides the
// link; and every link in the index resolves: to a heading of the index, or
// to a file of the public tree, relative to docs/, never to a private one.
func TestDocsIndexLinksEveryDoc(t *testing.T) {
	good := goodIndex()
	cases := []struct {
		name  string
		lines []string
		want  func(l []string) []string
	}{
		{"in shape", good, nil},
		{"no index", nil, func([]string) []string { return []string{"docs/README.md:1"} }},
		{"a doc not linked", without(good, indexNums),
			func([]string) []string { return []string{"docs/README.md:1"} }},
		{"two docs on one line", replaced(without(good, indexSetup), indexGuide,
			"- [`llm-bar.md`](llm-bar.md) and [`setup.md`](setup.md): the guide and the setup."),
			func([]string) []string { return []string{"docs/README.md:1"} }},
		{"a doc linked in passing", replaced(without(good, indexSetup), indexGuide,
			indexGuide+" Set up with [`setup.md`](setup.md) first."),
			func([]string) []string { return []string{"docs/README.md:1"} }},
		{"a link and no words", replaced(good, indexNums, "- [`measurements.md`](measurements.md)"),
			func(l []string) []string { return []string{docsLine(t, l, "(measurements.md)")} }},
		{"a link in a table, with its words", replaced(good, indexNums,
			"| Doc | What |", "|---|---|", "| [`measurements.md`](measurements.md) | The board's checks |"), nil},
		{"a link that isn't there", append(slices.Clone(good), "- [Pairing](pairing.md): pairing a bar."),
			func(l []string) []string { return []string{docsLine(t, l, "pairing.md")} }},
		{"a link to a private folder", append(slices.Clone(good), "- [Decisions](adr/): the decisions."),
			func(l []string) []string { return []string{docsLine(t, l, "(adr/)")} }},
		{"a link to a private file", append(slices.Clone(good), "- [0001](adr/0001-grilling.md): grilling."),
			func(l []string) []string { return []string{docsLine(t, l, "adr/0001")} }},
		{"a link out of the docs that isn't there", append(slices.Clone(good), "See [the changes](../CHANGELOG.md)."),
			func(l []string) []string { return []string{docsLine(t, l, "CHANGELOG")} }},
		{"a link out of the repository", append(slices.Clone(good), "See [home](../../home.md)."),
			func(l []string) []string { return []string{docsLine(t, l, "../../home.md")} }},
		{"a heading that isn't there", append(slices.Clone(good), "See [below](#nowhere)."),
			func(l []string) []string { return []string{docsLine(t, l, "#nowhere")} }},
		{"links that resolve", append(slices.Clone(good),
			"See [Using it](#using-it), [commands](llm-bar.md#commands), [a board](images/board.png),",
			"[TfL](https://api-portal.tfl.gov.uk), `[not a link](gone.md)`.",
			"```", "[in code](gone.md)", "```"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			vs, err := repocheck.DocsIndex(docsTree(t, c.lines))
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

	// A doc the index doesn't link is named.
	vs, err := repocheck.DocsIndex(docsTree(t, without(good, indexNums)))
	if err != nil {
		t.Fatal(err)
	}
	if len(vs) != 1 || !strings.Contains(vs[0].What, "measurements.md") {
		t.Errorf("an index without measurements.md: %v; want one violation naming it", vs)
	}

	// And the repository's own index.
	vs, err = repocheck.DocsIndex(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		t.Errorf("the repository: %s", v)
	}
}
