package repocheck

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// goInstall is a go install of a package at a version, in a recipe or a run
// step (not a comment).
var goInstall = regexp.MustCompile(`^\s*[^#\s].*\bgo install\s+(?:-\S+\s+)*([^\s@"]+)@([^\s"]+)`)

// ToolPins is the phase 4 code review's C10 rule: each tool the Makefile
// installs with go install is at a version, never @latest, and at the
// version CI's workflows install it at, where they install it too.
func ToolPins(root string) ([]Violation, error) {
	ci := map[string]string{}
	workflows, err := filepath.Glob(filepath.Join(root, ".github", "workflows", "*.y*ml"))
	if err != nil {
		return nil, err
	}
	slices.Sort(workflows)
	for _, path := range workflows {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		for _, line := range strings.Split(string(data), "\n") {
			if m := goInstall.FindStringSubmatch(line); m != nil {
				ci[m[1]] = m[2]
			}
		}
	}
	data, err := os.ReadFile(filepath.Join(root, "Makefile"))
	if err != nil {
		return nil, err
	}
	var vs []Violation
	for i, line := range strings.Split(string(data), "\n") {
		m := goInstall.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		pkg, ver := m[1], m[2]
		switch want, inCI := ci[pkg]; {
		case ver == "latest":
			vs = append(vs, Violation{"Makefile", i + 1, fmt.Sprintf("%s is installed @latest; pin it (CI's: %q)", pkg, want)})
		case inCI && ver != want:
			vs = append(vs, Violation{"Makefile", i + 1, fmt.Sprintf("%s is installed @%s; CI installs @%s", pkg, ver, want)})
		}
	}
	return vs, nil
}
