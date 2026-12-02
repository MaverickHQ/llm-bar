// Command pack makes a published version's files (phase 4's R7.3, D61, D62),
// as tools/release/internal/release describes them: the archive (llm-bar,
// the app, the firmware's images with ESP Web Tools' manifest beside them,
// LICENSE, THIRD_PARTY.md and the licence texts), libssh's source,
// THIRD_PARTY.md and SHA256SUMS. It's adapted from herdr-pager's
// tools/release/pack. The release workflow runs it on CI's builds, from the
// repository's root:
//
//	go run ./tools/release/pack --version 1.0.0 --host <llm-bar> \
//	    --firmware <ESP-IDF build dir> --out <new folder> \
//	    [--libssh <device/managed_components/david-cermak__libssh>] [--repo .]
//
// It checks what it packs, and writes nothing if anything is wrong: the host
// must be a macOS arm64 executable; the firmware must be llm-bar's ESP-IDF
// release build for the ESP32-S3, with travel-bar's flash layout (0x0,
// 0x8000, 0x10000), at --version's release part (1.0.0 for 1.0.0-rc.1, D72);
// and the libssh component must hold libssh's source and build files. It
// prints the paths of the files it wrote.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/MaverickHQ/llm-bar/tools/release/internal/release"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

const usage = `usage: pack --version <version> --host <file> --firmware <dir> --out <dir> [--libssh <dir>] [--repo <dir>]

Writes a release's files to <out>: llm-bar-<version>-darwin-arm64.tar.gz,
libssh-<libssh version>-source.tar.gz, THIRD_PARTY.md and SHA256SUMS.
  --version   the release's version: its tag without the v (1.0.0, or 1.0.0-rc.1)
  --host      llm-bar, built for macOS arm64
  --firmware  the firmware's ESP-IDF build directory (flasher_args.json and its images)
  --out       a new or empty folder for the release's files
  --libssh    the libssh component the firmware was built with
              (default <repo>/device/managed_components/david-cermak__libssh)
  --repo      the repository: LICENSE, THIRD_PARTY.md, licenses/ and apps/travel-bar/ (default .)
`

func run(args []string, stdout, stderr io.Writer) int {
	var o release.PackOptions
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	fs.StringVar(&o.Version, "version", "", "")
	fs.StringVar(&o.Host, "host", "", "")
	fs.StringVar(&o.Firmware, "firmware", "", "")
	fs.StringVar(&o.Libssh, "libssh", "", "")
	fs.StringVar(&o.Repo, "repo", ".", "")
	fs.StringVar(&o.Out, "out", "", "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || o.Version == "" || o.Host == "" || o.Firmware == "" || o.Repo == "" || o.Out == "" {
		fs.Usage()
		return 2
	}
	if o.Libssh == "" {
		o.Libssh = filepath.Join(o.Repo, "device", "managed_components", "david-cermak__libssh")
	}
	paths, err := release.Pack(o)
	if err != nil {
		fmt.Fprintf(stderr, "pack: %v\n", err)
		return 1
	}
	for _, p := range paths {
		fmt.Fprintln(stdout, p)
	}
	return 0
}
