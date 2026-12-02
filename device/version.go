// Package device gives the host the firmware's version: PROJECT_VER in
// CMakeLists.txt beside this file, the one place it's set (phase 3's 1.3,
// R13.4, ADR 0014's decision 19). The firmware sends it in hello (`fw`), and
// llm-bar --version, the archive's name and the firmware's manifest all say
// it (D50).
//
// It's read at build time: go:embed takes the file into the binary, so every
// build of llm-bar, make build's, go test's and the archive's, says the
// version of the tree it was built from. Only Go reads this file; ESP-IDF's
// build ignores it.
package device

import (
	_ "embed"
	"regexp"
)

//go:embed CMakeLists.txt
var cmakeLists string

// projectVer finds set(PROJECT_VER "…") at a line's start.
var projectVer = regexp.MustCompile(`(?m)^set\(PROJECT_VER "([^"]+)"\)`)

// Version is the firmware's version, PROJECT_VER, such as "0.3.0"; "" if
// CMakeLists.txt doesn't set it.
func Version() string {
	m := projectVer.FindStringSubmatch(cmakeLists)
	if m == nil {
		return ""
	}
	return m[1]
}
