package repocheck

import (
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// docsIndexPath is the docs' index (phase 4's R2.3, D71).
const docsIndexPath = "docs/README.md"

// letter is a word's letter: what a line on a doc has besides its link.
var letter = regexp.MustCompile(`\pL`)

// DocsIndex is phase 4's rule for the docs' index (R2.3, D71; seam S4-5):
//   - docs/README.md links every public Markdown file in docs/ (not the
//     index itself, nor a private one, D56), each from a line of its own:
//     a line whose first link is that doc, with words on it besides its
//     links;
//   - every link and image in the index resolves, relative to docs/: to a
//     heading of the index, or to a file or folder of the public tree.
func DocsIndex(root string) ([]Violation, error) {
	data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(docsIndexPath)))
	if errors.Is(err, fs.ErrNotExist) {
		return []Violation{{docsIndexPath, 1, "there's no " + docsIndexPath + ", the docs' index (R2.3)"}}, nil
	}
	if err != nil {
		return nil, err
	}
	docs, err := publicDocs(root)
	if err != nil {
		return nil, err
	}
	lines := readmeLines(string(data))

	// Each line's first link to a doc in docs/, and whether it has words.
	type entry struct {
		n     int
		words bool
	}
	entries := map[string][]entry{}
	for _, l := range lines {
		targets := lineTargets(l)
		if len(targets) == 0 {
			continue
		}
		first, _, _ := strings.Cut(targets[0], "#")
		doc := path.Join("docs", first)
		words := letter.MatchString(wholeLink.ReplaceAllString(l.text, ""))
		entries[doc] = append(entries[doc], entry{l.n, words})
	}

	var vs []Violation
	for _, doc := range docs {
		es := entries[doc]
		switch {
		case len(es) == 0:
			vs = append(vs, Violation{docsIndexPath, 1, "doesn't link " + doc + " from a line of its own (R2.3): add one, with a line on what it is"})
		case !slices.ContainsFunc(es, func(e entry) bool { return e.words }):
			vs = append(vs, Violation{docsIndexPath, es[0].n, "links " + doc + " with no words on the line: say what it is (R2.3)"})
		}
	}
	links, err := linkViolations(root, docsIndexPath, lines)
	if err != nil {
		return nil, err
	}
	return append(vs, links...), nil
}

// wholeLink is a Markdown link or image, its text and its target: what isn't
// a line's own words.
var wholeLink = regexp.MustCompile(`!?\[[^\]]*\]\([^)]*\)`)

// publicDocs are the public Markdown files in docs/, by slash path, less the
// index: the files R2.3's index must link.
func publicDocs(root string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, "docs"))
	if err != nil {
		return nil, err
	}
	var docs []string
	for _, e := range entries {
		rel := "docs/" + e.Name()
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".md") && rel != docsIndexPath && !private(rel) {
			docs = append(docs, rel)
		}
	}
	return docs, nil
}
