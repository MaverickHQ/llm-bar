package main

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/tools/release/internal/fixture"
)

// Phase 4's 5.1 (S4-3, R7.3): pack, adapted from herdr-pager's, over a
// fixture firmware folder, host binary, libssh component and repository.

func runPack(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func packArgs(in fixture.Inputs, version, out string) []string {
	return []string{"--version", version, "--host", in.Host, "--firmware", in.Firmware, "--libssh", in.Libssh, "--repo", in.Repo, "--out", out}
}

// TestPackWritesTheReleaseFiles is 5.1's tracer: pack --version 1.0.0 writes
// exactly the release's four files, each 0644, prints their paths, copies
// the repository's THIRD_PARTY.md, and lists the other three in SHA256SUMS
// in sha256sum's form, sorted by name. The bottle is the workflow's (D62).
func TestPackWritesTheReleaseFiles(t *testing.T) {
	in := fixture.New(t, "1.0.0")
	out := filepath.Join(t.TempDir(), "dist")
	code, stdout, stderr := runPack(t, packArgs(in, "1.0.0", out)...)
	if code != 0 {
		t.Fatalf("pack: exit %d, stderr %q", code, stderr)
	}
	set := []string{
		"llm-bar-1.0.0-darwin-arm64.tar.gz",
		"libssh-0.12.2-source.tar.gz",
		"THIRD_PARTY.md",
		"SHA256SUMS",
	}
	var printed []string
	for _, name := range set {
		printed = append(printed, filepath.Join(out, name))
	}
	if want := strings.Join(printed, "\n") + "\n"; stdout != want {
		t.Errorf("pack printed\n%s\nwant\n%s", stdout, want)
	}

	ents, err := os.ReadDir(out)
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, e := range ents {
		found = append(found, e.Name())
		if info, err := e.Info(); err != nil || info.Mode() != 0o644 {
			t.Errorf("%s: mode %v (%v); want 0644", e.Name(), info.Mode(), err)
		}
	}
	if want := slices.Sorted(slices.Values(set)); !slices.Equal(found, want) {
		t.Errorf("--out holds %q; want exactly %q", found, want)
	}

	if got, want := fixture.Read(t, filepath.Join(out, "THIRD_PARTY.md")), fixture.Read(t, filepath.Join(in.Repo, "THIRD_PARTY.md")); !bytes.Equal(got, want) {
		t.Error("THIRD_PARTY.md isn't the repository's")
	}
	sums := fixture.Read(t, filepath.Join(out, "SHA256SUMS"))
	if want := fixture.SHA256SUMS(t, out, "THIRD_PARTY.md", "libssh-0.12.2-source.tar.gz", "llm-bar-1.0.0-darwin-arm64.tar.gz"); !bytes.Equal(sums, want) {
		t.Errorf("SHA256SUMS:\n%s\nwant (sha256sum's form, sorted by name):\n%s", sums, want)
	}
}
