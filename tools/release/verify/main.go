// Command verify checks a release's files before they're public, and after
// (phase 4's R7.3, R4.1, D62), as tools/release/internal/release says a
// release is. It's adapted from herdr-pager's tools/release/verify:
//
//	go run ./tools/release/verify [--with-bottle] <dir>
//	go run ./tools/release/verify --archive-only <dir>
//
// <dir> holds exactly the release's files: the archive, libssh's source,
// THIRD_PARTY.md and SHA256SUMS, and with --with-bottle Homebrew's bottle,
// llm-bar-<version>.arm64_sequoia.bottle.tar.gz, which the release
// workflow's bottle job adds (D62). It fails on a missing or extra file, a
// checksum that doesn't match SHA256SUMS, an archive without llm-bar, its
// share folder (the app and the firmware), its notices or its licence texts,
// or no libssh source, and prints every problem it finds. The build
// attestations aren't files in <dir>: `gh attestation verify` checks those.
//
// With --archive-only, it checks just make dist's archive in <dir> for the
// version device/CMakeLists.txt's PROJECT_VER says, and its .sha256 beside
// it, as the phase gate runs it: <dir> may hold older archives too.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/MaverickHQ/llm-bar/device"
	"github.com/MaverickHQ/llm-bar/tools/release/internal/release"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

const usage = `usage: verify [--with-bottle] <dir>
       verify --archive-only <dir>

Checks the release's files in <dir>: the archive, libssh's source,
THIRD_PARTY.md and SHA256SUMS, and with --with-bottle Homebrew's bottle.
With --archive-only, checks just make dist's archive for PROJECT_VER's
version in <dir>.
`

func run(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	withBottle := fs.Bool("with-bottle", false, "")
	archiveOnly := fs.Bool("archive-only", false, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 1 || (*withBottle && *archiveOnly) {
		fs.Usage()
		return 2
	}
	dir := fs.Arg(0)

	if *archiveOnly {
		version := device.Version()
		problems, err := release.VerifyArchive(dir, version)
		if code := report(stderr, problems, err); code != 0 {
			return code
		}
		fmt.Fprintf(stdout, "verify: %s (llm-bar, the app, the firmware, the notices and licences) checks out\n", release.ArchiveName(version))
		return 0
	}

	c, problems, err := release.Verify(dir, *withBottle)
	if code := report(stderr, problems, err); code != 0 {
		return code
	}
	bottle := ""
	if c.Bottle != "" {
		bottle = ", the bottle " + c.Bottle
	}
	fmt.Fprintf(stdout, "verify: llm-bar %s: the archive (llm-bar, the app, the firmware, the notices and licences), libssh %s's source%s, %s and %s check out\n",
		c.Version, c.LibsshVersion, bottle, release.ThirdParty, release.SumsName)
	return 0
}

// report prints err or each problem, and gives verify's exit code.
func report(stderr io.Writer, problems []string, err error) int {
	if err != nil {
		fmt.Fprintf(stderr, "verify: %v\n", err)
		return 1
	}
	for _, p := range problems {
		fmt.Fprintf(stderr, "verify: %s\n", p)
	}
	if len(problems) > 0 {
		return 1
	}
	return 0
}
