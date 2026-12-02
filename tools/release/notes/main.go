// Command notes checks that the repository is a version's to release, and
// prints the release's notes (phase 4's R7.4, D62's version job, 5.3's
// rule): the version's release part must be device/CMakeLists.txt's
// PROJECT_VER, and CHANGELOG.md's entry for it is the notes. A release
// candidate, 1.0.0-rc.1, takes 1.0.0's entry (D72). pack checks the same
// before it writes anything.
//
//	go run ./tools/release/notes --version 1.0.0-rc.1 [--repo .] > notes.md
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/MaverickHQ/llm-bar/tools/release/internal/release"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

const usage = `usage: notes --version <version> [--repo <dir>]

Prints CHANGELOG.md's entry for <version>'s release part, after checking
that it's device/CMakeLists.txt's PROJECT_VER.
  --version  the release's version: its tag without the v (1.0.0, or 1.0.0-rc.1)
  --repo     the repository (default .)
`

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("notes", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	version := fs.String("version", "", "")
	repo := fs.String("repo", ".", "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || *version == "" || *repo == "" {
		fs.Usage()
		return 2
	}
	notes, err := release.CheckRelease(*repo, *version)
	if err != nil {
		fmt.Fprintf(stderr, "notes: %v\n", err)
		return 1
	}
	stdout.Write(notes)
	return 0
}
