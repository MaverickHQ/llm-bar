package main

import (
	"archive/tar"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/device"
	"github.com/MaverickHQ/llm-bar/tools/release/internal/fixture"
	"github.com/MaverickHQ/llm-bar/tools/release/internal/release"
)

// TestPackShipsLibsshSource is 5.5's slice (S4-3, R4.4, R4.5, D61): the
// release's libssh-0.12.2-source.tar.gz holds the libssh component as the
// build used it, every file, and a RELINK.md saying how to rebuild the
// firmware against a changed libssh; SHA256SUMS lists its sum.
func TestPackShipsLibsshSource(t *testing.T) {
	in := fixture.New(t, "1.0.0")
	out := filepath.Join(t.TempDir(), "dist")
	if code, _, stderr := runPack(t, packArgs(in, "1.0.0-rc.1", out)...); code != 0 {
		t.Fatalf("pack: exit %d, stderr %q", code, stderr)
	}
	const name = "libssh-0.12.2-source.tar.gz"
	const root = "libssh-0.12.2/"
	src := readArchive(t, filepath.Join(out, name))

	want := []string{root, root + "RELINK.md"}
	for f := range fixture.LibsshFiles {
		want = append(want, root+f)
		for d := path.Dir(f); d != "."; d = path.Dir(d) {
			want = append(want, root+d+"/")
		}
	}
	slices.Sort(want)
	want = slices.Compact(want)
	if got := slices.Sorted(maps.Keys(src)); !slices.Equal(got, want) {
		t.Errorf("%s holds\n  %s\nwant the component's files and RELINK.md\n  %s", name, strings.Join(got, "\n  "), strings.Join(want, "\n  "))
	}
	for f, text := range fixture.LibsshFiles {
		if e := src[root+f]; e.typ != tar.TypeReg || string(e.data) != text {
			t.Errorf("%s: %s isn't the component's file", name, f)
		}
	}

	relink := src[root+"RELINK.md"]
	if relink.typ != tar.TypeReg || relink.mode != 0o644 {
		t.Errorf("RELINK.md: type %q, mode %o; want a regular file, 0644", relink.typ, relink.mode)
	}
	// What a reader needs to relink: the licence, the release's source at its
	// tag, where the component goes in, ESP-IDF's version, and the build.
	for _, s := range []string{
		"LGPL-2.1",
		"libssh 0.12.2",
		"llm-bar 1.0.0-rc.1",
		"git checkout v1.0.0-rc.1",
		"https://github.com/MaverickHQ/llm-bar",
		"device/main/idf_component.yml",
		"david-cermak/libssh",
		"override_path",
		"ESP-IDF v5.5.6",
		"idf.py -C device set-target esp32s3 build",
		"llm-bar setup --firmware device/build",
	} {
		if !strings.Contains(string(relink.data), s) {
			t.Errorf("RELINK.md doesn't say %q:\n%s", s, relink.data)
		}
	}

	sums := string(fixture.Read(t, filepath.Join(out, "SHA256SUMS")))
	if line := string(fixture.SHA256SUMS(t, out, name)); !strings.Contains(sums, line) {
		t.Errorf("SHA256SUMS:\n%s\nwant the line %q", sums, line)
	}
}

// TestPackTakesTheBoardBuild packs this checkout's own board build and the
// libssh component it fetched (make board-build), with a fixture host
// binary and repository, and verifies the result: the real images, image
// headers and component layout, which the fixtures only stand in for. It
// skips where there's no board build, as in CI's Go jobs; the release
// workflow packs CI's own.
func TestPackTakesTheBoardBuild(t *testing.T) {
	build := filepath.Join("..", "..", "..", "device", "build")
	component := filepath.Join("..", "..", "..", "device", "managed_components", "david-cermak__libssh")
	for _, p := range []string{filepath.Join(build, "flasher_args.json"), filepath.Join(component, "idf_component.yml")} {
		if _, err := os.Stat(p); err != nil {
			t.Skipf("no board build here (%v): make board-build makes one", err)
		}
	}
	version := device.Version()
	in := fixture.New(t, version)
	out := filepath.Join(t.TempDir(), "dist")
	args := []string{"--version", version, "--host", in.Host, "--firmware", build, "--libssh", component, "--repo", in.Repo, "--out", out}
	if code, _, stderr := runPack(t, args...); code != 0 {
		t.Fatalf("pack of the board build: exit %d, stderr %q", code, stderr)
	}
	_, problems, err := release.Verify(out, false)
	if err != nil || len(problems) > 0 {
		t.Errorf("verify of the board build's release: %v %q", err, problems)
	}
}

// A component that holds a RELINK.md of its own would lose it to the
// release's, so pack refuses it.
func TestPackRefusesAComponentWithItsOwnRelink(t *testing.T) {
	in := fixture.New(t, "1.0.0")
	fixture.Write(t, filepath.Join(in.Libssh, "RELINK.md"), []byte("the component's own\n"))
	out := filepath.Join(t.TempDir(), "dist")
	code, _, stderr := runPack(t, packArgs(in, "1.0.0", out)...)
	if code != 1 || !strings.Contains(stderr, "RELINK.md") {
		t.Errorf("pack: exit %d, stderr %q; want 1, naming RELINK.md", code, stderr)
	}
}
