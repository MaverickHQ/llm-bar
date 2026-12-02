package repocheck_test

import (
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// argvInDist is a launch with text in its argv, as N8 refuses.
const argvInDist = "package main\n\nimport \"os/exec\"\n\nfunc f(s string) { exec.Command(\"x\", s).Run() }\n"

// TestNestedBuildNamesAreRead (the phase 4 code review's C6): the rules skip
// what builds write by its path from the root (make dist's dist/ and make
// build's build/ at the top, and the firmware's build folders), not every
// folder of that name, so a source folder named dist or build, such as
// tools/dist, is read. A violation planted under a nested dist/ and build/
// is reported; the same under the root's dist/ and build/, and the
// firmware's build/, isn't. tools/dist's own launches of the build's tools
// are an explicit exception, by function: goBuild there passes, and the
// same launch in another function or package doesn't.
func TestNestedBuildNamesAreRead(t *testing.T) {
	const goBuild = "package main\n\nimport \"os/exec\"\n\nfunc goBuild(bin string) error { return exec.Command(\"go\", \"build\", \"-o\", bin).Run() }\n"
	check(t, repocheck.TextInArgv, map[string]string{
		"tools/dist/main.go":             argvInDist,
		"tools/dist/build.go":            goBuild,
		"tools/other/build.go":           goBuild,
		"internal/build/main.go":         argvInDist,
		"dist/main.go":                   argvInDist,
		"build/main.go":                  argvInDist,
		"device/build/main.go":           argvInDist,
		"device/tests/build-emu/main.go": argvInDist,
	}, []string{"internal/build/main.go:5", "tools/dist/main.go:5", "tools/other/build.go:5"})
}
