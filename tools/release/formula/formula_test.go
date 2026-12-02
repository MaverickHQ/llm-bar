package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/tools/release/internal/fixture"
)

// Phase 4's 5.6 (S4-3, R8.1 to R8.5, D62): the formula, adapted from
// herdr-pager's, from the repository's template.

// The repository's template, which the release workflow fills.
var template = filepath.Join("..", "..", "..", "contrib", "homebrew", "llm-bar.rb.tmpl")

const (
	version = "1.0.0-rc.1"
	rootURL = "https://github.com/MaverickHQ/llm-bar/releases/download/v1.0.0-rc.1"
	archive = "llm-bar-1.0.0-rc.1-darwin-arm64.tar.gz"
	bottle  = "llm-bar-1.0.0-rc.1.arm64_sequoia.bottle.tar.gz"
)

func runFormula(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// released writes a fixture release of version into a new folder: stand-ins
// for its files, and SHA256SUMS over them, the bottle's line included. It
// returns the folder and each file's sha256.
func released(t *testing.T) (string, map[string]string) {
	t.Helper()
	dir := t.TempDir()
	sums := map[string]string{}
	var names []string
	for _, name := range []string{"THIRD_PARTY.md", "libssh-0.12.2-source.tar.gz", archive, bottle} {
		data := []byte("a stand-in for " + name)
		fixture.Write(t, filepath.Join(dir, name), data)
		sums[name] = fmt.Sprintf("%x", sha256.Sum256(data))
		names = append(names, name)
	}
	fixture.Write(t, filepath.Join(dir, "SHA256SUMS"), fixture.SHA256SUMS(t, dir, names...))
	return dir, sums
}

// rubyAccepts checks that ruby -c finds rb's syntax good.
func rubyAccepts(t *testing.T, rb string) {
	t.Helper()
	ruby, err := exec.LookPath("ruby")
	if err != nil {
		t.Skipf("no ruby here to check the formula's syntax: %v", err)
	}
	f := filepath.Join(t.TempDir(), "llm-bar.rb")
	fixture.Write(t, f, []byte(rb))
	out, err := exec.Command(ruby, "-c", f).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "Syntax OK") {
		t.Errorf("ruby -c: %v\n%s\nthe formula:\n%s", err, out, rb)
	}
}

// TestFormulaRenders is 5.6's slice: from a fixture SHA256SUMS and a fixture
// bottle JSON, the formula installs the release's archive by its URL and
// sha256, on arm64 only, bin/llm-bar and share/llm-bar; has the bottle block
// with the release's download URL as root_url and the arm64 bottle's sha256;
// runs llm-bar serve as its service, logging to var/log/llm-bar.log; and
// tests that llm-bar --version prints the version's release part. ruby -c
// accepts it. Without --bottle it has no bottle block; with --local-archive
// its URL is the archive's file:// path, for the bottle job.
func TestFormulaRenders(t *testing.T) {
	dir, sums := released(t)
	json := filepath.Join(t.TempDir(), "llm-bar.bottle.json")
	fixture.Write(t, json, fixture.BottleJSON(version, rootURL, sums[bottle]))
	sumsFile := filepath.Join(dir, "SHA256SUMS")

	everywhere := []string{
		"class LlmBar < Formula\n",
		`sha256 "` + sums[archive] + `"` + "\n",
		`version "1.0.0-rc.1"` + "\n",
		`license "Apache-2.0"` + "\n",
		"depends_on arch: :arm64\n",
		`bin.install "bin/llm-bar"` + "\n",
		`share.install "share/llm-bar"` + "\n",
		"service do\n",
		`run [opt_bin/"llm-bar", "serve"]` + "\n",
		`log_path var/"log/llm-bar.log"` + "\n",
		"test do\n",
		`assert_match "llm-bar 1.0.0", shell_output("#{bin}/llm-bar --version")` + "\n",
	}
	check := func(t *testing.T, rb string, want []string) {
		t.Helper()
		for _, w := range append(want, everywhere...) {
			if !strings.Contains(rb, w) {
				t.Errorf("the formula doesn't hold %q:\n%s", w, rb)
			}
		}
		if strings.Contains(rb, "{{") || strings.Contains(rb, "}}") {
			t.Errorf("the formula still holds a template action:\n%s", rb)
		}
		if strings.Count(rb, "\n  url ") != 1 {
			t.Errorf("the formula names more than one download:\n%s", rb)
		}
		rubyAccepts(t, rb)
	}

	t.Run("with the bottle", func(t *testing.T) {
		code, rb, stderr := runFormula(t, "--version", version, "--sums", sumsFile, "--bottle", json, "--template", template)
		if code != 0 {
			t.Fatalf("formula: exit %d, stderr %q", code, stderr)
		}
		check(t, rb, []string{
			`url "` + rootURL + "/" + archive + `"` + "\n",
			"bottle do\n",
			`root_url "` + rootURL + `"` + "\n",
			`sha256 cellar: :any_skip_relocation, arm64_sequoia: "` + sums[bottle] + `"` + "\n",
		})
	})
	t.Run("without the bottle", func(t *testing.T) {
		code, rb, stderr := runFormula(t, "--version", version, "--sums", sumsFile, "--template", template)
		if code != 0 {
			t.Fatalf("formula: exit %d, stderr %q", code, stderr)
		}
		check(t, rb, []string{`url "` + rootURL + "/" + archive + `"` + "\n"})
		if strings.Contains(rb, "bottle do") || strings.Contains(rb, "root_url") {
			t.Errorf("the formula has a bottle block without --bottle:\n%s", rb)
		}
	})
	t.Run("from the local archive, for the bottle job", func(t *testing.T) {
		local := filepath.Join(dir, archive)
		code, rb, stderr := runFormula(t, "--version", version, "--sums", sumsFile, "--local-archive", local, "--template", template)
		if code != 0 {
			t.Fatalf("formula: exit %d, stderr %q", code, stderr)
		}
		abs, err := filepath.Abs(local)
		if err != nil {
			t.Fatal(err)
		}
		check(t, rb, []string{`url "file://` + abs + `"` + "\n"})
		if strings.Contains(rb, "bottle do") {
			t.Errorf("the local archive's formula has a bottle block:\n%s", rb)
		}
	})
	t.Run("the release itself", func(t *testing.T) {
		dir := t.TempDir()
		data := []byte("a stand-in for the 1.0.0 archive")
		fixture.Write(t, filepath.Join(dir, "llm-bar-1.0.0-darwin-arm64.tar.gz"), data)
		fixture.Write(t, filepath.Join(dir, "SHA256SUMS"), fixture.SHA256SUMS(t, dir, "llm-bar-1.0.0-darwin-arm64.tar.gz"))
		code, rb, stderr := runFormula(t, "--version", "1.0.0", "--sums", filepath.Join(dir, "SHA256SUMS"), "--template", template)
		if code != 0 {
			t.Fatalf("formula: exit %d, stderr %q", code, stderr)
		}
		for _, w := range []string{
			`url "https://github.com/MaverickHQ/llm-bar/releases/download/v1.0.0/llm-bar-1.0.0-darwin-arm64.tar.gz"`,
			`version "1.0.0"`,
			`assert_match "llm-bar 1.0.0"`,
		} {
			if !strings.Contains(rb, w) {
				t.Errorf("the formula doesn't hold %q:\n%s", w, rb)
			}
		}
	})
}

// A bottle that isn't relocatable names its cellar by its path, which the
// formula's bottle block quotes as a Ruby string (lane release's review: the
// path form had no test).
func TestFormulaQuotesACellarPath(t *testing.T) {
	dir, sums := released(t)
	json := filepath.Join(t.TempDir(), "llm-bar.bottle.json")
	fixture.Write(t, json, regexp.MustCompile(`"cellar": "[^"]*"`).ReplaceAll(
		fixture.BottleJSON(version, rootURL, sums[bottle]), []byte(`"cellar": "/opt/homebrew/Cellar"`)))
	code, rb, stderr := runFormula(t, "--version", version, "--sums", filepath.Join(dir, "SHA256SUMS"), "--bottle", json, "--template", template)
	if code != 0 {
		t.Fatalf("formula: exit %d, stderr %q", code, stderr)
	}
	if want := `sha256 cellar: "/opt/homebrew/Cellar", arm64_sequoia: "` + sums[bottle] + `"` + "\n"; !strings.Contains(rb, want) {
		t.Errorf("the formula doesn't hold %q:\n%s", want, rb)
	}
	rubyAccepts(t, rb)
}

func TestFormulaRefuses(t *testing.T) {
	good := fixture.Read(t, template)
	cases := []struct {
		name   string
		args   func(dir, sums, json string) []string
		change func(t *testing.T, dir, json string, shas map[string]string)
		tmpl   []byte // the template, if not the repository's
		say    string
	}{
		{
			name: "a version that isn't a release's",
			args: func(dir, sums, json string) []string { return []string{"--version", "v1.0.0", "--sums", sums} },
			say:  `version "v1.0.0"`,
		},
		{
			name: "SHA256SUMS without the archive",
			args: func(dir, sums, json string) []string { return []string{"--version", "1.0.1", "--sums", sums} },
			say:  "SHA256SUMS lists no llm-bar-1.0.1-darwin-arm64.tar.gz",
		},
		{
			name: "a bottle of another version",
			args: func(dir, sums, json string) []string {
				return []string{"--version", version, "--sums", sums, "--bottle", json}
			},
			change: func(t *testing.T, dir, json string, shas map[string]string) {
				fixture.Write(t, json, fixture.BottleJSON("1.0.0", rootURL, shas[bottle]))
			},
			say: "llm-bar 1.0.0's, not llm-bar 1.0.0-rc.1's",
		},
		{
			name: "a bottle by its local name, with two dashes",
			args: func(dir, sums, json string) []string {
				return []string{"--version", version, "--sums", sums, "--bottle", json}
			},
			change: func(t *testing.T, dir, json string, shas map[string]string) {
				fixture.Write(t, json, bytes.Replace(fixture.BottleJSON(version, rootURL, shas[bottle]),
					[]byte(`"filename": "llm-bar-`), []byte(`"filename": "llm-bar--`), 1))
			},
			say: "want " + bottle,
		},
		{
			name: "a bottle for another download URL",
			args: func(dir, sums, json string) []string {
				return []string{"--version", version, "--sums", sums, "--bottle", json}
			},
			change: func(t *testing.T, dir, json string, shas map[string]string) {
				fixture.Write(t, json, fixture.BottleJSON(version, "https://example.invalid/bottles", shas[bottle]))
			},
			say: "root_url",
		},
		{
			name: "a bottle SHA256SUMS doesn't agree with",
			args: func(dir, sums, json string) []string {
				return []string{"--version", version, "--sums", sums, "--bottle", json}
			},
			change: func(t *testing.T, dir, json string, shas map[string]string) {
				fixture.Write(t, json, fixture.BottleJSON(version, rootURL, strings.Repeat("0", 64)))
			},
			say: "SHA256SUMS",
		},
		{
			name: "a bottle for another Mac",
			args: func(dir, sums, json string) []string {
				return []string{"--version", version, "--sums", sums, "--bottle", json}
			},
			change: func(t *testing.T, dir, json string, shas map[string]string) {
				fixture.Write(t, json, bytes.ReplaceAll(fixture.BottleJSON(version, rootURL, shas[bottle]), []byte("arm64_sequoia"), []byte("sonoma")))
			},
			say: "arm64_sequoia",
		},
		{
			name: "a bottle and a local archive",
			args: func(dir, sums, json string) []string {
				return []string{"--version", version, "--sums", sums, "--bottle", json, "--local-archive", filepath.Join(dir, archive)}
			},
			say: "--local-archive",
		},
		{
			name: "a local archive SHA256SUMS doesn't list",
			args: func(dir, sums, json string) []string {
				return []string{"--version", version, "--sums", sums, "--local-archive", filepath.Join(dir, archive)}
			},
			change: func(t *testing.T, dir, json string, shas map[string]string) {
				fixture.Write(t, filepath.Join(dir, archive), []byte("another build"))
			},
			say: "SHA256SUMS",
		},
		{
			name: "a template that doesn't pin the sha256",
			args: func(dir, sums, json string) []string { return []string{"--version", version, "--sums", sums} },
			tmpl: bytes.Replace(good, []byte("{{.SHA256}}"), []byte("TODO"), 1),
			say:  "doesn't pin the archive",
		},
		{
			name: "a template with an unknown field",
			args: func(dir, sums, json string) []string { return []string{"--version", version, "--sums", sums} },
			tmpl: append(bytes.Clone(good), []byte("# {{.Checksum}}\n")...),
			say:  "Checksum",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, shas := released(t)
			json := filepath.Join(t.TempDir(), "llm-bar.bottle.json")
			fixture.Write(t, json, fixture.BottleJSON(version, rootURL, shas[bottle]))
			if c.change != nil {
				c.change(t, dir, json, shas)
			}
			tmpl := filepath.Join(t.TempDir(), "llm-bar.rb.tmpl")
			if c.tmpl == nil {
				c.tmpl = good
			}
			fixture.Write(t, tmpl, c.tmpl)
			args := append(c.args(dir, filepath.Join(dir, "SHA256SUMS"), json), "--template", tmpl)
			code, stdout, stderr := runFormula(t, args...)
			if code != 1 || stdout != "" || !strings.Contains(stderr, c.say) {
				t.Errorf("formula: exit %d, stdout %d bytes, stderr %q; want 1, nothing, saying %q", code, len(stdout), stderr, c.say)
			}
		})
	}
}

func TestFormulaUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"--version", "1.0.0"}, {"--sums", "x"}, {"--version", "1.0.0", "--sums", "x", "extra"}} {
		if code, _, stderr := runFormula(t, args...); code != 2 || !strings.Contains(stderr, "usage: formula") {
			t.Errorf("formula %q: exit %d, stderr %q; want 2 and the usage", args, code, stderr)
		}
	}
	if _, err := os.Stat(template); err != nil {
		t.Errorf("the repository's template: %v", err)
	}
}
