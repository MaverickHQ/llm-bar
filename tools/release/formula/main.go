// Command formula writes llm-bar's Homebrew formula for a release (phase 4's
// R8.1 to R8.5, D62), from contrib/homebrew/llm-bar.rb.tmpl. It's adapted
// from herdr-pager's tools/release/formula, with Homebrew's bottle:
//
//	go run ./tools/release/formula --version 1.0.0-rc.1 --sums dist/SHA256SUMS \
//	    [--bottle <brew bottle --json's file>] [--local-archive <archive>] \
//	    [--template contrib/homebrew/llm-bar.rb.tmpl] > llm-bar.rb
//
// The formula's version is the tag's without its v (1.0.0-rc.1, then 1.0.0),
// so brew upgrade moves from the candidate to the release. It installs the
// archive SHA256SUMS lists, from the release's download URL, by its sha256;
// with --bottle, it has the bottle brew bottle --json described; with
// --local-archive, its URL is that archive's file:// path, for the release
// workflow's bottle job, which builds the bottle before the release exists.
// It prints the formula. The release workflow runs it and keeps the formula
// as an artefact; the formula reaches the tap only by the owner's approval.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/MaverickHQ/llm-bar/tools/release/internal/release"
)

func main() { os.Exit(run(os.Args[1:], os.Stdout, os.Stderr)) }

const usage = `usage: formula --version <version> --sums <SHA256SUMS> [--bottle <json>] [--local-archive <file>] [--template <file>]

Prints llm-bar's Homebrew formula for the release of <version> (its tag
without the v), pinned to the archive <SHA256SUMS> lists.
  --bottle         brew bottle --json's file: the formula gets its bottle block
  --local-archive  the archive itself: the formula's URL is its file:// path (the bottle job's)
  --template       the formula's template (default contrib/homebrew/llm-bar.rb.tmpl)
`

func run(args []string, stdout, stderr io.Writer) int {
	var o release.FormulaOptions
	fs := flag.NewFlagSet("formula", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, usage) }
	fs.StringVar(&o.Version, "version", "", "")
	fs.StringVar(&o.Sums, "sums", "", "")
	fs.StringVar(&o.Bottle, "bottle", "", "")
	fs.StringVar(&o.LocalArchive, "local-archive", "", "")
	tmpl := fs.String("template", "contrib/homebrew/llm-bar.rb.tmpl", "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() != 0 || o.Version == "" || o.Sums == "" || *tmpl == "" {
		fs.Usage()
		return 2
	}
	t, err := os.ReadFile(*tmpl)
	if err != nil {
		fmt.Fprintf(stderr, "formula: %v\n", err)
		return 1
	}
	o.Template = t
	rb, err := release.Formula(o)
	if err != nil {
		fmt.Fprintf(stderr, "formula: %v\n", err)
		return 1
	}
	if _, err := stdout.Write(rb); err != nil {
		fmt.Fprintf(stderr, "formula: %v\n", err)
		return 1
	}
	return 0
}
