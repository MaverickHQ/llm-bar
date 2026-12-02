package repocheck_test

import (
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// TestMakeToolsPinsCIsVersions (the phase 4 code review's C10): `make
// tools` installs each tool at a version, never @latest, and at the version
// CI installs where CI installs it too, so a contributor's lint is CI's. A
// tool CI doesn't install needs only a version. Text that isn't a go install
// isn't read.
func TestMakeToolsPinsCIsVersions(t *testing.T) {
	check(t, repocheck.ToolPins, map[string]string{
		"Makefile": "tools:\n" +
			"\tGOBIN=$(GOBIN) go install golang.org/x/vuln/cmd/govulncheck@v1.9.0\n" +
			"\tGOBIN=$(GOBIN) go install honnef.co/go/tools/cmd/staticcheck@latest\n" +
			"\tGOBIN=$(GOBIN) go install example.com/drift/cmd/drift@v1.0.0\n" +
			"\tGOBIN=$(GOBIN) go install example.com/own/cmd/own@v0.3.0\n" +
			"# go install example.com/said/cmd/said@latest is only a comment\n",
		".github/workflows/ci.yml": "jobs:\n  lint:\n    steps:\n      - run: |\n" +
			"          GOBIN=\"$HOME/go/bin\" go install golang.org/x/vuln/cmd/govulncheck@v1.9.0\n" +
			"          GOBIN=\"$HOME/go/bin\" go install example.com/drift/cmd/drift@v1.1.0\n",
	}, []string{"Makefile:3", "Makefile:4"})
}
