// Package repocheck holds the repository's rules (R1.1, R1.3, R1.5, R9.7,
// R10.1, R13.1, R13.3, N7, N8).
// Each is a function over a tree that returns what breaks the rule there; its
// test shows it failing on a temporary tree with a planted violation, then
// passing on the repository (seam S1-0).
package repocheck

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// A Violation is one place that breaks a rule.
type Violation struct {
	File string // relative to the tree's root, with forward slashes
	Line int
	What string
}

func (v Violation) String() string { return fmt.Sprintf("%s:%d: %s", v.File, v.Line, v.What) }

// skipDirs are never walked, wherever they are: git's own, and folders no
// source is ever in.
var skipDirs = []string{".git", "managed_components", ".security-scan", "node_modules"}

// skipPaths are never walked, by their slash path from the root: what builds
// write (.gitignore, device/.gitignore), make build's build/ and make dist's
// archive (phase 3's 1.5) among it. A source folder of the same name
// elsewhere, such as tools/dist, is walked (the phase 4 code review's C6).
var skipPaths = []string{"build", "dist", "device/build", "device/build-emu", "device/*/build", "device/*/build-emu", "spikes/*/build*"}

// skipped is whether the folder at rel, from the root, isn't walked.
func skipped(rel, name string) bool {
	if slices.Contains(skipDirs, name) {
		return true
	}
	return slices.ContainsFunc(skipPaths, func(p string) bool {
		ok, _ := path.Match(p, rel)
		return ok
	})
}

// walk calls fn with each regular file under root, by its slash path
// relative to root, skipping skipDirs and skipPaths.
func walk(root string, fn func(rel string, data []byte) error) error {
	return filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if e.IsDir() {
			if path != root && skipped(filepath.ToSlash(rel), e.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !e.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return fn(filepath.ToSlash(rel), data)
	})
}

// lineOf is the 1-based line of byte offset off in data.
func lineOf(data []byte, off int) int {
	return strings.Count(string(data[:off]), "\n") + 1
}

// liveHost is a live API's host as a whole name, not as the end of another
// host's (countdown.api.tfl.gov.uk is the Countdown feed's own host).
var liveHost = regexp.MustCompile(`(?:^|[^A-Za-z0-9.-])(api\.tfl\.gov\.uk|api\.open-meteo\.com|api\.anthropic\.com)`)

// liveAllowed is whether rel may name a live host (design §Test strategy):
// a pack's defaults.go, tools/capture, testdata/capture.toml, a *_live_test.go
// file, or Markdown, which is prose and can't reach a host.
func liveAllowed(rel string) bool {
	if ok, _ := path.Match("packs/*/defaults.go", rel); ok {
		return true
	}
	return rel == "testdata/capture.toml" || strings.HasPrefix(rel, "tools/capture/") ||
		strings.HasSuffix(rel, "_live_test.go") || strings.HasSuffix(rel, ".md")
}

// LiveHosts is R13.1's rule: no test may reach the live APIs (TfL's,
// Open-Meteo's and Anthropic's, the hosts liveHost spells), so nothing but
// the allowed files names them.
func LiveHosts(root string) ([]Violation, error) {
	var vs []Violation
	err := walk(root, func(rel string, data []byte) error {
		if liveAllowed(rel) {
			return nil
		}
		for _, m := range liveHost.FindAllSubmatchIndex(data, -1) {
			vs = append(vs, Violation{rel, lineOf(data, m[2]), "names the live host " + string(data[m[2]:m[3]])})
		}
		return nil
	})
	return vs, err
}

// stopID is a NaPTAN stop id, 490 and more letters or digits, as a word of
// its own: not the middle of a longer number or token.
var stopID = regexp.MustCompile(`\b490[0-9A-Z]+\b`)

// exampleStop is the example app's stop, Oxford Circus (R13.3).
const exampleStop = "490000173RC"

// profileExempt are the directories that may hold other stops: recordings,
// the eval set, the example app, and the docs and spec.
var profileExempt = []string{"testdata/", "eval/sets/", "apps/travel-bar/", "docs/", ".kiro/"}

// ProfileIDs is R13.3's rule: the owner's profile lives only in
// ~/.config/llm-bar/, so no stop id but the example's is in the repository
// outside profileExempt.
func ProfileIDs(root string) ([]Violation, error) {
	var vs []Violation
	err := walk(root, func(rel string, data []byte) error {
		for _, dir := range profileExempt {
			if strings.HasPrefix(rel, dir) {
				return nil
			}
		}
		for _, m := range stopID.FindAllIndex(data, -1) {
			if id := string(data[m[0]:m[1]]); id != exampleStop {
				vs = append(vs, Violation{rel, lineOf(data, m[0]), "names the stop " + id + ", not the example's"})
			}
		}
		return nil
	})
	return vs, err
}

// ProbeFiles is B5's rule: no file named zz_… anywhere in the tree. Review
// sessions leave their probes so when they can't delete them.
func ProbeFiles(root string) ([]Violation, error) {
	var vs []Violation
	err := walk(root, func(rel string, _ []byte) error {
		if strings.HasPrefix(path.Base(rel), "zz_") {
			vs = append(vs, Violation{rel, 1, "is a review's probe (zz_…): delete it"})
		}
		return nil
	})
	return vs, err
}

// coreDirs are the directories that must not know the domain (R10.1).
var coreDirs = []string{"kit", "core", "source", "llm", "internal/surface", "device/main/app"}

// domainWord is R10.1's grep -iw pattern: a whole word, in any case, where a
// word is letters, digits and underscores, as grep's -w has it.
var domainWord = regexp.MustCompile(`(?i)\b(?:tfl|bus|buses|weather)\b`)

// DomainWords is R10.1's rule: the core never learns about buses, so no file
// under coreDirs names TfL, buses or the weather. It's the requirement's
// grep -rniwE 'tfl|bus|buses|weather' over those directories.
func DomainWords(root string) ([]Violation, error) {
	var vs []Violation
	for _, dir := range coreDirs {
		if _, err := os.Stat(filepath.Join(root, dir)); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		err := walk(filepath.Join(root, dir), func(rel string, data []byte) error {
			rel = dir + "/" + rel
			for _, m := range domainWord.FindAllIndex(data, -1) {
				vs = append(vs, Violation{rel, lineOf(data, m[0]), "names the domain: " + string(data[m[0]:m[1]])})
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return vs, nil
}
