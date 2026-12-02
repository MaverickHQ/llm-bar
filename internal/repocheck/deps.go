package repocheck

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// A required is one module go.mod requires, and its line there.
type required struct {
	mod, version string
	line         int
}

// requires are the modules in go.mod's require lines and blocks.
func requires(gomod []byte) []required {
	var rs []required
	block := false
	for i, line := range strings.Split(string(gomod), "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) == 0 || strings.HasPrefix(f[0], "//"):
		case block && f[0] == ")":
			block = false
		case block && len(f) >= 2:
			rs = append(rs, required{f[0], f[1], i + 1})
		case f[0] == "require" && len(f) == 2 && f[1] == "(":
			block = true
		case f[0] == "require" && len(f) >= 3:
			rs = append(rs, required{f[1], f[2], i + 1})
		}
	}
	return rs
}

// backticked is a name in backticks, as THIRD_PARTY.md's tables give a
// module, whole or by the end of its path ("`otel/metric`", "`…/rpc`").
var backticked = regexp.MustCompile("`([^`]+)`")

// listed is whether row names the module mod at version: a name in
// backticks that is mod, or the end of its path, and version as a word.
func listed(row, mod, version string) bool {
	if !regexp.MustCompile(`(?:^|[^\w.-])` + regexp.QuoteMeta(version) + `(?:$|[^\w.-])`).MatchString(row) {
		return false
	}
	for _, m := range backticked.FindAllStringSubmatch(row, -1) {
		name := strings.TrimPrefix(m[1], "…/")
		if mod == name || strings.HasSuffix(mod, "/"+name) {
			return true
		}
	}
	return false
}

// ThirdParty is R1.5's and N7's rule over the host's modules: THIRD_PARTY.md
// has a table row for every module go.mod requires, direct or indirect, at
// its exact version, and no such row's licence is GPL. The valvur and hand
// checks behind each row are the run log's (R1.4, the checkpoint's K12).
func ThirdParty(root string) ([]Violation, error) {
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	doc, err := os.ReadFile(filepath.Join(root, "THIRD_PARTY.md"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var rows []string
	for _, line := range strings.Split(string(doc), "\n") {
		if strings.HasPrefix(line, "|") {
			rows = append(rows, line)
		}
	}
	var vs []Violation
	for _, r := range requires(gomod) {
		found := false
		for _, row := range rows {
			if !listed(row, r.mod, r.version) {
				continue
			}
			found = true
			if gpl.MatchString(row) {
				vs = append(vs, Violation{"go.mod", r.line, r.mod + " is GPL in THIRD_PARTY.md"})
			}
		}
		if !found {
			vs = append(vs, Violation{"go.mod", r.line, r.mod + " " + r.version + " has no row in THIRD_PARTY.md"})
		}
	}
	return vs, nil
}

// gpl is the GPL named as a licence: not the LGPL, which N7 allows as a
// separate library, and not a word that only contains the letters.
var gpl = regexp.MustCompile(`(?:^|[^A-Za-z])(?:A)?GPL`)
