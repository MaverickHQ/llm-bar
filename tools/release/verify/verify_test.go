package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/device"
	"github.com/MaverickHQ/llm-bar/tools/release/internal/fixture"
	"github.com/MaverickHQ/llm-bar/tools/release/internal/release"
)

// Phase 4's 5.2 (S4-3, R7.3, R4.1): verify, adapted from herdr-pager's, over
// releases the packer makes from tools/release's fixtures.

const (
	archive = "llm-bar-1.0.0-darwin-arm64.tar.gz"
	libssh  = "libssh-0.12.2-source.tar.gz"
	bottle  = "llm-bar-1.0.0.arm64_sequoia.bottle.tar.gz"
)

func runVerify(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// packed is a complete release of version, made by the packer, in a folder
// of its own.
func packed(t *testing.T, version string) string {
	t.Helper()
	in := fixture.New(t, release.ReleasePart(version))
	out := filepath.Join(t.TempDir(), "release")
	_, err := release.Pack(release.PackOptions{
		Version: version, Host: in.Host, Firmware: in.Firmware, Libssh: in.Libssh, Repo: in.Repo, Out: out,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// complete is a complete 1.0.0 release.
func complete(t *testing.T) string { return packed(t, "1.0.0") }

// resum rewrites dir's SHA256SUMS over names, as a release whose files were
// built wrong but summed right would have it.
func resum(t *testing.T, dir string, names ...string) {
	t.Helper()
	slices.Sort(names)
	fixture.Write(t, filepath.Join(dir, "SHA256SUMS"), fixture.SHA256SUMS(t, dir, names...))
}

// addBottle adds the bottle name holds, and its line in SHA256SUMS, as the
// release workflow's bottle job does.
func addBottle(t *testing.T, dir, name string, es []fixture.Entry) {
	t.Helper()
	fixture.WriteTarGz(t, filepath.Join(dir, name), es)
	sums := fixture.Read(t, filepath.Join(dir, "SHA256SUMS"))
	fixture.Write(t, filepath.Join(dir, "SHA256SUMS"), append(sums, fixture.SHA256SUMS(t, dir, name)...))
}

// rewrite rewrites the gzipped tar dir/name without the entries drop says,
// and sums the set again.
func rewrite(t *testing.T, dir, name string, drop func(string) bool) {
	t.Helper()
	var kept []fixture.Entry
	for _, e := range fixture.ReadTarGz(t, filepath.Join(dir, name)) {
		if !drop(e.Name) {
			kept = append(kept, e)
		}
	}
	fixture.WriteTarGz(t, filepath.Join(dir, name), kept)
	resum(t, dir, archive, libssh, "THIRD_PARTY.md")
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

// TestVerifyRefusesABadRelease is 5.2's slice: a good release passes, with
// its bottle under --with-bottle; a missing file, an extra file, a wrong sum,
// an archive without licenses/ or without its share folder, and a bottle
// that isn't in the exact set, are each refused, naming the problem.
func TestVerifyRefusesABadRelease(t *testing.T) {
	t.Run("a good release passes", func(t *testing.T) {
		code, stdout, stderr := runVerify(t, complete(t))
		if code != 0 || stderr != "" {
			t.Fatalf("verify: exit %d, stderr %q; want 0", code, stderr)
		}
		if !strings.Contains(stdout, "llm-bar 1.0.0") {
			t.Errorf("verify printed %q; want it to name the version it checked", stdout)
		}
	})
	t.Run("a good release with its bottle passes --with-bottle", func(t *testing.T) {
		dir := complete(t)
		addBottle(t, dir, bottle, fixture.Bottle("1.0.0"))
		code, stdout, stderr := runVerify(t, "--with-bottle", dir)
		if code != 0 || stderr != "" {
			t.Fatalf("verify --with-bottle: exit %d, stderr %q; want 0", code, stderr)
		}
		if !strings.Contains(stdout, bottle) {
			t.Errorf("verify printed %q; want it to name the bottle it checked", stdout)
		}
	})
	t.Run("a release candidate passes", func(t *testing.T) {
		dir := packed(t, "1.0.0-rc.1")
		addBottle(t, dir, "llm-bar-1.0.0-rc.1.arm64_sequoia.bottle.tar.gz", fixture.Bottle("1.0.0-rc.1"))
		if code, _, stderr := runVerify(t, "--with-bottle", dir); code != 0 || stderr != "" {
			t.Fatalf("verify --with-bottle: exit %d, stderr %q; want 0", code, stderr)
		}
	})

	cases := []struct {
		name   string
		bottle bool // run with --with-bottle
		change func(t *testing.T, dir string)
		say    []string // each in stderr
	}{
		{
			name:   "a missing file",
			change: func(t *testing.T, dir string) { remove(t, filepath.Join(dir, "THIRD_PARTY.md")) },
			say:    []string{"THIRD_PARTY.md is missing"},
		},
		{
			name:   "a missing archive",
			change: func(t *testing.T, dir string) { remove(t, filepath.Join(dir, archive)) },
			say:    []string{archive + " is missing"},
		},
		{
			name: "an extra file",
			change: func(t *testing.T, dir string) {
				fixture.Write(t, filepath.Join(dir, "llm-bar.rb"), []byte("class LlmBar < Formula\nend\n"))
			},
			say: []string{"llm-bar.rb isn't one of the release's files"},
		},
		{
			name: "a wrong sum",
			change: func(t *testing.T, dir string) {
				f, err := os.OpenFile(filepath.Join(dir, "THIRD_PARTY.md"), os.O_APPEND|os.O_WRONLY, 0)
				if err != nil {
					t.Fatal(err)
				}
				f.WriteString("an edit after SHA256SUMS\n")
				f.Close()
			},
			say: []string{"THIRD_PARTY.md doesn't match SHA256SUMS"},
		},
		{
			name: "an archive without licenses/",
			change: func(t *testing.T, dir string) {
				rewrite(t, dir, archive, func(n string) bool { return strings.Contains(n, "/licenses/") })
			},
			say: []string{archive, "no third-party licences in licenses/"},
		},
		{
			name: "an archive without its share folder",
			change: func(t *testing.T, dir string) {
				rewrite(t, dir, archive, func(n string) bool { return strings.Contains(n, "/share/") })
			},
			say: []string{archive, "share/llm-bar/firmware/manifest.json", "share/llm-bar/apps/travel-bar/llm-bar.toml"},
		},
		{
			name:   "a bottle without --with-bottle",
			change: func(t *testing.T, dir string) { addBottle(t, dir, bottle, fixture.Bottle("1.0.0")) },
			say:    []string{bottle + " isn't one of the release's files"},
		},
		{
			name:   "--with-bottle without a bottle",
			bottle: true,
			change: func(t *testing.T, dir string) {},
			say:    []string{"no bottle", "llm-bar-<version>.arm64_sequoia.bottle.tar.gz"},
		},
		{
			name:   "--with-bottle, and SHA256SUMS doesn't list it",
			bottle: true,
			change: func(t *testing.T, dir string) {
				fixture.WriteTarGz(t, filepath.Join(dir, bottle), fixture.Bottle("1.0.0"))
			},
			say: []string{"SHA256SUMS doesn't list " + bottle},
		},
		{
			name:   "--with-bottle, a bottle of another version",
			bottle: true,
			change: func(t *testing.T, dir string) {
				addBottle(t, dir, "llm-bar-1.0.1.arm64_sequoia.bottle.tar.gz", fixture.Bottle("1.0.1"))
			},
			say: []string{"llm-bar-1.0.1.arm64_sequoia.bottle.tar.gz", "1.0.0"},
		},
		{
			name:   "--with-bottle, a bottle without llm-bar",
			bottle: true,
			change: func(t *testing.T, dir string) {
				es := slices.DeleteFunc(fixture.Bottle("1.0.0"), func(e fixture.Entry) bool { return strings.HasSuffix(e.Name, "/bin/llm-bar") })
				addBottle(t, dir, bottle, es)
			},
			say: []string{bottle, "llm-bar/1.0.0/bin/llm-bar"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := complete(t)
			c.change(t, dir)
			args := []string{dir}
			if c.bottle {
				args = []string{"--with-bottle", dir}
			}
			code, stdout, stderr := runVerify(t, args...)
			if code != 1 {
				t.Errorf("verify: exit %d, stdout %q, stderr %q; want 1", code, stdout, stderr)
			}
			for _, s := range c.say {
				if !strings.Contains(stderr, s) {
					t.Errorf("verify's stderr %q doesn't say %q", stderr, s)
				}
			}
		})
	}
}

// distDir is a folder as make dist leaves it: the archive for PROJECT_VER's
// version with its .sha256 in shasum's form, and an older version's.
func distDir(t *testing.T) (dir, name string) {
	t.Helper()
	version := device.Version()
	dir = t.TempDir()
	for _, v := range []string{version, "0.3.0"} {
		from := filepath.Join(packed(t, v), "llm-bar-"+v+"-darwin-arm64.tar.gz")
		to := filepath.Join(dir, filepath.Base(from))
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
		fixture.Write(t, to+".sha256", fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(fixture.Read(t, to)), filepath.Base(to)))
	}
	return dir, "llm-bar-" + version + "-darwin-arm64.tar.gz"
}

// --archive-only checks just make dist's archive for PROJECT_VER's version,
// as the phase gate runs it, whatever else dist/ holds.
func TestVerifyArchiveOnly(t *testing.T) {
	t.Run("make dist's archive passes", func(t *testing.T) {
		dir, name := distDir(t)
		code, stdout, stderr := runVerify(t, "--archive-only", dir)
		if code != 0 || stderr != "" {
			t.Fatalf("verify --archive-only: exit %d, stderr %q; want 0", code, stderr)
		}
		if !strings.Contains(stdout, name) {
			t.Errorf("verify printed %q; want it to name %s", stdout, name)
		}
	})
	cases := []struct {
		name   string
		change func(t *testing.T, dir, name string)
		say    []string
	}{
		{
			name:   "no archive for PROJECT_VER",
			change: func(t *testing.T, dir, name string) { remove(t, filepath.Join(dir, name)) },
			say:    []string{"no " + "llm-bar-" + device.Version() + "-darwin-arm64.tar.gz"},
		},
		{
			name: "an archive without licenses/",
			change: func(t *testing.T, dir, name string) {
				var kept []fixture.Entry
				for _, e := range fixture.ReadTarGz(t, filepath.Join(dir, name)) {
					if !strings.Contains(e.Name, "/licenses/") {
						kept = append(kept, e)
					}
				}
				fixture.WriteTarGz(t, filepath.Join(dir, name), kept)
				b := fixture.Read(t, filepath.Join(dir, name))
				fixture.Write(t, filepath.Join(dir, name+".sha256"), fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(b), name))
			},
			say: []string{"no third-party licences in licenses/"},
		},
		{
			name: "an archive its .sha256 doesn't match",
			change: func(t *testing.T, dir, name string) {
				fixture.Write(t, filepath.Join(dir, name+".sha256"), fmt.Appendf(nil, "%x  %s\n", sha256.Sum256([]byte("another")), name))
			},
			say: []string{"llm-bar-" + device.Version() + "-darwin-arm64.tar.gz.sha256"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir, name := distDir(t)
			c.change(t, dir, name)
			code, stdout, stderr := runVerify(t, "--archive-only", dir)
			if code != 1 {
				t.Errorf("verify --archive-only: exit %d, stdout %q, stderr %q; want 1", code, stdout, stderr)
			}
			for _, s := range c.say {
				if !strings.Contains(stderr, s) {
					t.Errorf("verify's stderr %q doesn't say %q", stderr, s)
				}
			}
		})
	}
}
