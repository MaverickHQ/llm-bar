package repocheck

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// Phase 4's S4-2 (R4.1–R4.3, D60): every component of what llm-bar ships
// has a row in THIRD_PARTY.md, at its version, and a licence text in
// licenses/, the folder make dist and tools/release/pack put in the
// archive. licenses/README.md is the texts' index: a row per file, naming
// in backticks the components the file is the text of.

// A Module is one Go module the host binary links, at its version.
type Module struct{ Path, Version string }

// LinkedModules are the modules go list -deps names for ./cmd/llm-bar in
// the module at root, but the module itself: what the binary links.
func LinkedModules(root string) ([]Module, error) {
	cmd := exec.Command("go", "list", "-deps", "-f", "{{with .Module}}{{if not .Main}}{{.Path}} {{.Version}}{{end}}{{end}}", "./cmd/llm-bar")
	cmd.Dir = root
	out, err := cmd.Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return nil, fmt.Errorf("go list -deps ./cmd/llm-bar: %v: %s", err, ee.Stderr)
		}
		return nil, fmt.Errorf("go list -deps ./cmd/llm-bar: %w", err)
	}
	var mods []Module
	for _, line := range strings.Split(string(out), "\n") {
		if p, v, ok := strings.Cut(strings.TrimSpace(line), " "); ok {
			mods = append(mods, Module{p, v})
		}
	}
	slices.SortFunc(mods, func(a, b Module) int { return strings.Compare(a.Path, b.Path) })
	return slices.Compact(mods), nil
}

// The files the rule reads, by their slash paths from the root.
const (
	thirdPartyPath  = "THIRD_PARTY.md"
	licensesDir     = "licenses"
	licensesIndex   = "licenses/README.md"
	firmwareLock    = "device/dependencies.lock.esp32s3"
	flasherLockGlob = "internal/setup/web/esp-web-tools/*/package-lock.json"
)

// montserrat is the key of the Montserrat font's row, which D60 makes a row
// of its own, as Go's is: LVGL's built-in fonts, which the firmware draws
// with, are Montserrat, under the OFL-1.1, not LVGL's MIT.
const montserrat = "montserrat"

// A component is one thing that needs a licence: its key, the name its rows
// give it in backticks, and its version, "" if its row needn't say one.
type component struct {
	key, version string
	// versions are the spellings of version a row may give: 5.5.6 as
	// v5.5.6, a commit by its short form.
	versions []string
	file     string // where it was found, for the violation
	line     int
}

// Licences is R4.1–R4.3's rule over the repository at root, whose host
// binary links mods: each component has a THIRD_PARTY.md row at its version
// and a licence text, and every text in licenses/ is some component's.
func Licences(root string, mods []Module) ([]Violation, error) {
	thirdParty, err := readText(root, thirdPartyPath)
	if err != nil {
		return nil, err
	}
	index, err := readText(root, licensesIndex)
	if err != nil {
		return nil, err
	}
	comps, err := components(root, mods, thirdParty)
	if err != nil {
		return nil, err
	}

	var rows []string
	for _, line := range strings.Split(thirdParty, "\n") {
		if strings.HasPrefix(line, "|") {
			rows = append(rows, line)
		}
	}
	texts := indexRows(index)

	var vs []Violation
	add := func(c component, format string, a ...any) {
		name := c.key
		if c.version != "" {
			name += " " + c.version
		}
		vs = append(vs, Violation{c.file, c.line, name + ": " + fmt.Sprintf(format, a...)})
	}
	named := map[string]bool{}
	for _, c := range comps {
		if c.version != "" && !slices.ContainsFunc(rows, func(row string) bool { return listedAt(row, c.key, c.spellings()) }) {
			add(c, "no row in THIRD_PARTY.md")
		}
		var files []string
		for _, r := range texts {
			if slices.Contains(r.components, c.key) {
				files = append(files, r.file)
			}
		}
		if len(files) == 0 {
			add(c, "no licence text: no row of %s names it", licensesIndex)
		}
		for _, f := range files {
			named[f] = true
			b, err := os.ReadFile(filepath.Join(root, licensesDir, filepath.FromSlash(f)))
			switch {
			case errors.Is(err, fs.ErrNotExist):
				add(c, "%s/%s is missing", licensesDir, f)
			case err != nil:
				return nil, err
			case len(strings.TrimSpace(string(b))) == 0:
				add(c, "%s/%s is empty", licensesDir, f)
			}
		}
	}

	ents, err := os.ReadDir(filepath.Join(root, licensesDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, e := range ents {
		if n := e.Name(); !strings.HasPrefix(n, ".") && path.Join(licensesDir, n) != licensesIndex && !named[n] {
			vs = append(vs, Violation{licensesDir + "/" + n, 0, fmt.Sprintf("no row of %s names it", licensesIndex)})
		}
	}
	return vs, nil
}

// readText is the file rel, a slash path from root, as text: "" if there's
// none.
func readText(root, rel string) (string, error) {
	b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}

// components are what needs a licence in the repository at root, whose host
// binary links mods and whose THIRD_PARTY.md is thirdParty: those modules,
// Go itself, the board lock's components, the Montserrat font and the other
// rows of THIRD_PARTY.md's firmware table, and the flasher's npm packages.
func components(root string, mods []Module, thirdParty string) ([]component, error) {
	var comps []component
	for _, m := range mods {
		comps = append(comps, component{key: m.Path, version: m.Version, file: "go.mod"})
	}
	gomod, err := readText(root, "go.mod")
	if err != nil {
		return nil, err
	}
	comps = append(comps, component{key: "go", version: goVersion(gomod), file: "go.mod"})
	lock, err := readText(root, firmwareLock)
	if err != nil {
		return nil, err
	}
	comps = append(comps, lockComponents(lock)...)
	for _, key := range append([]string{montserrat}, firmwareRows(thirdParty)...) {
		if !slices.ContainsFunc(comps, func(c component) bool { return c.key == key }) {
			comps = append(comps, component{key: key, file: thirdPartyPath})
		}
	}
	npm, err := npmComponents(root)
	if err != nil {
		return nil, err
	}
	return append(comps, npm...), nil
}

// spellings are the ways a row may write c's version.
func (c component) spellings() []string {
	return append([]string{c.version}, c.versions...)
}

// listedAt is whether row names key in backticks, whole or by the end of its
// path (listed's rule), at one of versions, as a word.
func listedAt(row, key string, versions []string) bool {
	return slices.ContainsFunc(versions, func(v string) bool { return listed(row, key, v) })
}

// goVersion is the Go that builds the binary: go.mod's toolchain, or its go
// line's if it names none.
func goVersion(gomod string) string {
	var goLine string
	for _, line := range strings.Split(gomod, "\n") {
		f := strings.Fields(line)
		switch {
		case len(f) == 2 && f[0] == "toolchain":
			return f[1]
		case len(f) == 2 && f[0] == "go":
			goLine = "go" + f[1]
		}
	}
	return goLine
}

// lockKey is a component's line in the lock's dependencies, and versionLine
// a version line under it.
var (
	lockKey     = regexp.MustCompile(`^  ([^ :][^:]*):\s*$`)
	versionLine = regexp.MustCompile(`^    version:\s*'?"?([^'"\s]+)`)
	commitRE    = regexp.MustCompile(`^[0-9a-f]{40}$`)
)

// lockComponents are the components the ESP-IDF component manager's lock
// resolves, each at its version. ESP-IDF itself is idf.
func lockComponents(lock string) []component {
	var comps []component
	in := false
	for i, line := range strings.Split(lock, "\n") {
		switch {
		case line == "dependencies:":
			in = true
		case in && line != "" && !strings.HasPrefix(line, " "):
			in = false
		case !in:
		case lockKey.MatchString(line):
			comps = append(comps, component{key: lockKey.FindStringSubmatch(line)[1], file: firmwareLock, line: i + 1})
		case len(comps) > 0 && comps[len(comps)-1].version == "" && versionLine.MatchString(line):
			c := &comps[len(comps)-1]
			c.version = versionLine.FindStringSubmatch(line)[1]
			c.versions = []string{"v" + c.version}
			if commitRE.MatchString(c.version) {
				c.versions = append(c.versions, c.version[:7])
			}
		}
	}
	return comps
}

// firmwareRows are the keys of THIRD_PARTY.md's firmware table: the first
// name in backticks in each row's first cell, in the section headed
// "## Firmware" up to the next heading. They name parts of the firmware the
// lock doesn't, such as ESP-IDF's own components and LVGL's fonts (D60).
func firmwareRows(doc string) []string {
	var keys []string
	in := false
	for _, line := range strings.Split(doc, "\n") {
		switch {
		case strings.HasPrefix(line, "## Firmware"):
			in = true
		case strings.HasPrefix(line, "#"):
			in = false
		case in && strings.HasPrefix(line, "|"):
			cells := strings.Split(line, "|")
			if len(cells) < 3 {
				continue
			}
			if m := backticked.FindStringSubmatch(cells[1]); m != nil {
				keys = append(keys, m[1])
			}
		}
	}
	return keys
}

// npmComponents are the packages in the flasher's npm lock, each at its
// version, but @types/*, which ship no code (herdr-pager's rule).
func npmComponents(root string) ([]component, error) {
	locks, err := filepath.Glob(filepath.Join(root, filepath.FromSlash(flasherLockGlob)))
	if err != nil {
		return nil, err
	}
	var comps []component
	for _, l := range locks {
		var lock struct {
			Packages map[string]struct {
				Name    string `json:"name"`
				Version string `json:"version"`
			} `json:"packages"`
		}
		b, err := os.ReadFile(l)
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(b, &lock); err != nil {
			return nil, fmt.Errorf("%s: %w", l, err)
		}
		rel, _ := filepath.Rel(root, l)
		for key, p := range lock.Packages {
			name := p.Name
			if key != "" {
				name = key[strings.LastIndex(key, "node_modules/")+len("node_modules/"):]
			}
			if name == "" || strings.HasPrefix(name, "@types/") {
				continue
			}
			comps = append(comps, component{key: name, version: p.Version, file: filepath.ToSlash(rel)})
		}
	}
	slices.SortFunc(comps, func(a, b component) int { return strings.Compare(a.key, b.key) })
	return comps, nil
}

// A textRow is a row of licenses/README.md: its file, and the components it
// names.
type textRow struct {
	file       string
	components []string
}

// indexRows are licenses/README.md's rows: the file in backticks in the
// first cell, and the names in backticks in the second.
func indexRows(index string) []textRow {
	var rows []textRow
	for _, line := range strings.Split(index, "\n") {
		cells := strings.Split(line, "|")
		if !strings.HasPrefix(line, "|") || len(cells) < 4 {
			continue
		}
		f := backticked.FindStringSubmatch(cells[1])
		if f == nil {
			continue
		}
		r := textRow{file: f[1]}
		for _, m := range backticked.FindAllStringSubmatch(cells[2], -1) {
			r.components = append(r.components, m[1])
		}
		rows = append(rows, r)
	}
	return rows
}
