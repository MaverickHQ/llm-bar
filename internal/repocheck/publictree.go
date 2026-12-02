package repocheck

// The publish allowlist's rules (phase 4's D56, R1.4, R1.5, R1.7, R1.8,
// R2.1; seam S4-1; task 9.5). The allowlist, publish.allowlist, is the line
// between public and private: the kit's export copies only the files it
// names. The public tree doesn't hold it, so there each rule is
// ErrNoAllowlist, and its test skips.

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/mod/zip"
)

// allowlistPath is the allowlist, at the tree's root (D56).
const allowlistPath = "publish.allowlist"

// ErrNoAllowlist is a public-tree rule's answer for a tree with no
// publish.allowlist, as the public tree is.
var ErrNoAllowlist = errors.New("no " + allowlistPath + ": this is the public tree, or the allowlist is missing")

// allowLine is one allowlist line that names a path: its line number, the
// path (a folder ends with /), and, for a remap (`src -> dest`), dest.
type allowLine struct {
	n          int
	path, dest string
}

// readAllowlist reads root's allowlist as the kit's export does: one path a
// line, trimmed, with blank lines and lines starting # skipped.
func readAllowlist(root string) ([]allowLine, error) {
	data, err := os.ReadFile(filepath.Join(root, allowlistPath))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNoAllowlist
	}
	if err != nil {
		return nil, err
	}
	var lines []allowLine
	for i, l := range strings.Split(string(data), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		src, dest, _ := strings.Cut(l, "->")
		lines = append(lines, allowLine{i + 1, strings.TrimSpace(src), strings.TrimSpace(dest)})
	}
	return lines, nil
}

// allowlisted is whether rel, a file's slash path, is one lines name: the
// file itself, or in a folder they name.
func allowlisted(lines []allowLine, rel string) bool {
	return slices.ContainsFunc(lines, func(l allowLine) bool {
		return rel == l.path || strings.HasSuffix(l.path, "/") && strings.HasPrefix(rel, l.path)
	})
}

// PrivateAllowlisted is R1.5's rule, as D56 draws the line: no allowlist line
// names one of privatePaths, is in one, or holds one (a folder such as
// docs/, which holds docs/adr/). A name that only starts like a private one,
// such as docs/adrs.md, is public. Each line gets one violation, naming the
// first private path it lets out.
func PrivateAllowlisted(root string) ([]Violation, error) {
	lines, err := readAllowlist(root)
	if err != nil {
		return nil, err
	}
	var vs []Violation
	for _, l := range lines {
		if i := slices.IndexFunc(privatePaths, func(p string) bool { return letsOut(l.path, p) }); i >= 0 {
			vs = append(vs, Violation{allowlistPath, l.n, l.path + " lets out " + privatePaths[i] + ", which is private (D56, R1.5)"})
		}
	}
	return vs, nil
}

// letsOut is whether an allowlist line's path (a folder ends with /) lets
// out p, one of privatePaths: it names p, with or without p's slash; it's
// inside p, a folder; or it's a folder that holds p.
func letsOut(line, p string) bool {
	names := strings.TrimSuffix(line, "/") == strings.TrimSuffix(p, "/")
	inside := strings.HasSuffix(p, "/") && strings.HasPrefix(line, p)
	holds := strings.HasSuffix(line, "/") && strings.HasPrefix(p, line)
	return names || inside || holds
}

// r21Root are R2.1's: the public tree's root holds exactly these files, and
// these folders (ending /).
var r21Root = []string{
	"README.md", "LICENSE", "CHANGELOG.md", "CONTRIBUTING.md", "SECURITY.md", "CODE_OF_CONDUCT.md",
	"THIRD_PARTY.md", "GLOSSARY.md", "go.mod", "go.sum", "Makefile", ".gitignore", ".editorconfig",
	".github/", ".claude-plugin/", "apps/", "cmd/", "contrib/", "core/", "device/", "docs/", "e2e/",
	"eval/", "internal/", "kit/", "licenses/", "llm/", "packs/", "plugin/", "source/", "testdata/", "tools/",
}

// rootEntry is the root file or folder (ending /) an allowlist path is
// in or names.
func rootEntry(p string) string {
	if first, _, deeper := strings.Cut(p, "/"); deeper {
		return first + "/"
	}
	return p
}

// PublicRoot is R2.1's rule over the allowlist (D56): its lines' root
// entries are exactly R2.1's files and folders; it has no remaps, so the
// public tree is the private tree's allowlisted part, where the same tests
// run; and each line names a file, or a folder, that's there. Each line
// gets one violation at most; an R2.1 entry no line names is one at line 1.
func PublicRoot(root string) ([]Violation, error) {
	lines, err := readAllowlist(root)
	if err != nil {
		return nil, err
	}
	var vs []Violation
	named := map[string]bool{}
	for _, l := range lines {
		entry := rootEntry(l.path)
		named[entry] = true
		info, err := os.Stat(filepath.Join(root, filepath.FromSlash(strings.TrimSuffix(l.path, "/"))))
		switch {
		case l.dest != "":
			vs = append(vs, Violation{allowlistPath, l.n, l.path + " -> " + l.dest + " is a remap: the allowlist has none (D56)"})
		case !slices.Contains(r21Root, entry):
			vs = append(vs, Violation{allowlistPath, l.n, l.path + " puts " + entry + " in the public tree's root, which R2.1 doesn't list"})
		case errors.Is(err, fs.ErrNotExist):
			vs = append(vs, Violation{allowlistPath, l.n, l.path + " names nothing that's there"})
		case err != nil:
			return nil, err
		case strings.HasSuffix(l.path, "/") != info.IsDir():
			vs = append(vs, Violation{allowlistPath, l.n, l.path + " names a folder as a file, or a file as a folder"})
		}
	}
	for _, e := range r21Root {
		if !named[e] {
			vs = append(vs, Violation{allowlistPath, 1, "names nothing in " + e + ", which R2.1 puts in the public tree's root"})
		}
	}
	return vs, nil
}

// ModuleZip is R1.7 and R1.8's rule (D58): golang.org/x/mod/zip.CheckDir,
// over a copy of the files the allowlist names, omits nothing and finds
// nothing invalid. An omitted file is one the module's zip, which `go
// install …@<version>` fetches, wouldn't hold: in a folder with a go.mod of
// its own (herdr-pager's tools/release was), or vendored. Every omission is
// refused, so none the build needs can pass. An invalid file is one whose
// name a module zip can't hold.
func ModuleZip(root string) ([]Violation, error) {
	lines, err := readAllowlist(root)
	if err != nil {
		return nil, err
	}
	stage, err := os.MkdirTemp("", "llm-bar-modzip-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	err = walk(root, func(rel string, data []byte) error {
		if !allowlisted(lines, rel) {
			return nil
		}
		dst := filepath.Join(stage, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, data, 0o644)
	})
	if err != nil {
		return nil, err
	}
	cf, err := zip.CheckDir(stage)
	if err != nil && len(cf.Invalid) == 0 && cf.SizeError == nil {
		return nil, err
	}
	var vs []Violation
	add := func(fe zip.FileError, why string) error {
		rel, err := filepath.Rel(stage, fe.Path)
		if err != nil {
			return err
		}
		vs = append(vs, Violation{path.Clean(filepath.ToSlash(rel)), 1, fmt.Sprintf("the module zip %s it: %v (R1.8)", why, fe.Err)})
		return nil
	}
	for _, fe := range cf.Omitted {
		if err := add(fe, "leaves out"); err != nil {
			return nil, err
		}
	}
	for _, fe := range cf.Invalid {
		if err := add(fe, "can't hold"); err != nil {
			return nil, err
		}
	}
	if cf.SizeError != nil {
		vs = append(vs, Violation{allowlistPath, 1, "the module zip is too large: " + cf.SizeError.Error()})
	}
	return vs, nil
}
