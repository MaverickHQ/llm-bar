package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/tools/release/internal/fixture"
)

// herdr-pager's pack tests (reference/herdr-pager/tools/release/pack),
// adapted to llm-bar's archive, phase 3's R13.1 layout, which make dist
// writes too.

// entry is one member of a tar archive, as the test reads it (with its own
// reader, not the tool's).
type entry struct {
	typ  byte
	mode int64
	data []byte
}

func readArchive(t *testing.T, path string) map[string]entry {
	t.Helper()
	got := map[string]entry{}
	for _, e := range fixture.ReadTarGz(t, path) {
		if _, dup := got[e.Name]; dup {
			t.Errorf("%s holds %s twice", path, e.Name)
		}
		got[e.Name] = entry{typ: e.Type, mode: e.Mode, data: e.Data}
	}
	return got
}

// The archive is R13.1's layout under one folder: the binary, the app, the
// firmware's images with ESP Web Tools' manifest, and the notices and
// licence texts. A release candidate's archive is named by its tag, and
// holds the firmware at its release part (D72).
func TestPackLaysOutTheArchive(t *testing.T) {
	for _, version := range []string{"1.0.0", "1.0.0-rc.1"} {
		t.Run(version, func(t *testing.T) {
			in := fixture.New(t, "1.0.0")
			out := filepath.Join(t.TempDir(), "dist")
			code, stdout, stderr := runPack(t, packArgs(in, version, out)...)
			if code != 0 {
				t.Fatalf("pack: exit %d, stderr %q", code, stderr)
			}
			path := filepath.Join(out, "llm-bar-"+version+"-darwin-arm64.tar.gz")
			if first, _, _ := strings.Cut(stdout, "\n"); first != path {
				t.Errorf("pack printed %q; want the archive's path first, %q", stdout, path)
			}
			got := readArchive(t, path)

			root := "llm-bar-" + version + "-darwin-arm64/"
			app := root + "share/llm-bar/apps/travel-bar/"
			fw := root + "share/llm-bar/firmware/"
			files := map[string][]byte{
				root + "bin/llm-bar":         fixture.Read(t, in.Host),
				app + "llm-bar.toml":         []byte(fixture.AppFiles["llm-bar.toml"]),
				app + "models.toml":          []byte(fixture.AppFiles["models.toml"]),
				fw + "bootloader.bin":        fixture.Read(t, filepath.Join(in.Firmware, "bootloader", "bootloader.bin")),
				fw + "partition-table.bin":   fixture.Read(t, filepath.Join(in.Firmware, "partition_table", "partition-table.bin")),
				fw + "llm-bar.bin":           fixture.Read(t, filepath.Join(in.Firmware, "llm-bar.bin")),
				root + "LICENSE":             fixture.Read(t, filepath.Join(in.Repo, "LICENSE")),
				root + "THIRD_PARTY.md":      fixture.Read(t, filepath.Join(in.Repo, "THIRD_PARTY.md")),
				root + "licenses/go.txt":     []byte(fixture.Licences["go.txt"]),
				root + "licenses/lvgl.txt":   []byte(fixture.Licences["lvgl.txt"]),
				root + "licenses/libssh.txt": []byte(fixture.Licences["libssh.txt"]),
				fw + "manifest.json":         nil, // checked below
			}
			dirs := []string{
				root, root + "bin/", root + "licenses/", root + "share/", root + "share/llm-bar/",
				root + "share/llm-bar/apps/", app, fw,
			}
			want := append(slices.Collect(maps.Keys(files)), dirs...)
			slices.Sort(want)
			names := slices.Sorted(maps.Keys(got))
			if !slices.Equal(names, want) {
				t.Errorf("the archive holds\n  %s\nwant\n  %s", strings.Join(names, "\n  "), strings.Join(want, "\n  "))
			}
			for _, d := range dirs {
				if e, ok := got[d]; ok && (e.typ != tar.TypeDir || e.mode != 0o755) {
					t.Errorf("%s: type %q, mode %o; want a directory, 0755", d, e.typ, e.mode)
				}
			}
			for name, data := range files {
				e, ok := got[name]
				if !ok {
					continue
				}
				wantMode := int64(0o644)
				if name == root+"bin/llm-bar" {
					wantMode = 0o755
				}
				if e.typ != tar.TypeReg || e.mode != wantMode {
					t.Errorf("%s: type %q, mode %o; want a regular file, %o", name, e.typ, e.mode, wantMode)
				}
				if data != nil && !bytes.Equal(e.data, data) {
					t.Errorf("%s isn't its input's copy (%d bytes; want %d)", name, len(e.data), len(data))
				}
			}

			// ESP Web Tools' manifest, as the setup page reads it: the three
			// images at their offsets, beside the manifest, and the version
			// the bar's own fw says, PROJECT_VER. The Flash station's, so it
			// never sets new_install_prompt_erase.
			var m struct {
				Name    string `json:"name"`
				Version string `json:"version"`
				Erase   *bool  `json:"new_install_prompt_erase"`
				Builds  []struct {
					ChipFamily string `json:"chipFamily"`
					Parts      []struct {
						Path   string `json:"path"`
						Offset int64  `json:"offset"`
					} `json:"parts"`
				} `json:"builds"`
			}
			if err := json.Unmarshal(got[fw+"manifest.json"].data, &m); err != nil {
				t.Fatalf("manifest.json: %v\n%s", err, got[fw+"manifest.json"].data)
			}
			if m.Name != "llm-bar" || m.Version != "1.0.0" || m.Erase != nil {
				t.Errorf("manifest: name %q, version %q, new_install_prompt_erase %v; want llm-bar, 1.0.0, unset", m.Name, m.Version, m.Erase)
			}
			if len(m.Builds) != 1 || m.Builds[0].ChipFamily != "ESP32-S3" {
				t.Fatalf("manifest's builds: %+v; want one, for ESP32-S3", m.Builds)
			}
			type part struct {
				path   string
				offset int64
			}
			var parts []part
			for _, p := range m.Builds[0].Parts {
				parts = append(parts, part{p.Path, p.Offset})
			}
			wantParts := []part{{"bootloader.bin", 0x0}, {"partition-table.bin", 0x8000}, {"llm-bar.bin", 0x10000}}
			if !slices.Equal(parts, wantParts) {
				t.Errorf("manifest's parts: %+v; want %+v", parts, wantParts)
			}
		})
	}
}

// libssh's source: every file of the component as fetched, under one
// folder, executables still executable.
func TestPackKeepsTheComponentsFiles(t *testing.T) {
	in := fixture.New(t, "1.0.0")
	out := filepath.Join(t.TempDir(), "dist")
	if code, _, stderr := runPack(t, packArgs(in, "1.0.0", out)...); code != 0 {
		t.Fatalf("pack: exit %d, stderr %q", code, stderr)
	}
	src := readArchive(t, filepath.Join(out, "libssh-0.12.2-source.tar.gz"))
	const root = "libssh-0.12.2/"
	for name, text := range fixture.LibsshFiles {
		e, ok := src[root+name]
		wantMode := int64(0o644)
		if name == "install.sh" {
			wantMode = 0o755
		}
		if !ok || e.typ != tar.TypeReg || e.mode != wantMode || string(e.data) != text {
			t.Errorf("libssh's source: %s: %v, type %q, mode %o, %d bytes; want its file, mode %o", name, ok, e.typ, e.mode, len(e.data), wantMode)
		}
	}
}

// Without --libssh, pack takes the component the repository's firmware was
// built with, device/managed_components/david-cermak__libssh.
func TestPackFindsLibsshInTheRepository(t *testing.T) {
	in := fixture.New(t, "1.0.0")
	moved := filepath.Join(in.Repo, "device", "managed_components", "david-cermak__libssh")
	if err := os.MkdirAll(filepath.Dir(moved), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(in.Libssh, moved); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "dist")
	args := []string{"--version", "1.0.0", "--host", in.Host, "--firmware", in.Firmware, "--repo", in.Repo, "--out", out}
	if code, _, stderr := runPack(t, args...); code != 0 {
		t.Fatalf("pack without --libssh: exit %d, stderr %q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(out, "libssh-0.12.2-source.tar.gz")); err != nil {
		t.Error(err)
	}
}

// The packer writes only into a new or empty folder, so --out holds the
// release's files and nothing else.
func TestPackWantsAnEmptyOut(t *testing.T) {
	in := fixture.New(t, "1.0.0")
	out := t.TempDir()
	fixture.Write(t, filepath.Join(out, "old.tar.gz"), []byte("an earlier pack"))
	code, stdout, stderr := runPack(t, packArgs(in, "1.0.0", out)...)
	if code != 1 || stdout != "" || !strings.Contains(stderr, "isn't empty") {
		t.Errorf("pack into a folder with a file: exit %d, stdout %q, stderr %q; want 1, saying it isn't empty", code, stdout, stderr)
	}
	if left, _ := filepath.Glob(filepath.Join(out, "*")); len(left) != 1 {
		t.Errorf("--out holds %v; want only the earlier file", left)
	}
}

// Two packs of the same inputs are the same bytes, whenever and wherever they
// run: no time, owner or path of the machine that packed them is in them.
func TestPackIsReproducible(t *testing.T) {
	in := fixture.New(t, "1.0.0")
	var archives, sources [][]byte
	for i := range 2 {
		if i == 1 {
			// The second pack's inputs were written at another time.
			then := time.Now().Add(-90 * time.Minute)
			err := filepath.WalkDir(filepath.Dir(in.Repo), func(p string, _ fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				return os.Chtimes(p, then, then)
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		out := t.TempDir()
		if code, _, stderr := runPack(t, packArgs(in, "1.0.0", out)...); code != 0 {
			t.Fatalf("pack: exit %d, stderr %q", code, stderr)
		}
		archives = append(archives, fixture.Read(t, filepath.Join(out, "llm-bar-1.0.0-darwin-arm64.tar.gz")))
		sources = append(sources, fixture.Read(t, filepath.Join(out, "libssh-0.12.2-source.tar.gz")))
	}
	if !bytes.Equal(archives[0], archives[1]) {
		t.Error("two packs of the same inputs differ")
	}
	if !bytes.Equal(sources[0], sources[1]) {
		t.Error("two packs of the same libssh source differ")
	}
	for _, b := range [][]byte{archives[0], sources[0]} {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if zr.Name != "" || !zr.ModTime.IsZero() {
			t.Errorf("the gzip header names %q, time %v; want neither", zr.Name, zr.ModTime)
		}
		tr := tar.NewReader(zr)
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if h.Uid != 0 || h.Gid != 0 || h.Uname != "" || h.Gname != "" {
				t.Errorf("%s: owner %d:%d (%q:%q); want 0:0, unnamed", h.Name, h.Uid, h.Gid, h.Uname, h.Gname)
			}
		}
	}
}

// repoAt sets the fixture repository's PROJECT_VER and CHANGELOG.md entry to
// version, so a refusal is the firmware's, not the repository's (5.3).
func repoAt(version string) func(t *testing.T, in fixture.Inputs) {
	return func(t *testing.T, in fixture.Inputs) {
		fixture.Write(t, filepath.Join(in.Repo, "device", "CMakeLists.txt"), fmt.Appendf(nil, fixture.CMakeLists, version))
		fixture.Write(t, filepath.Join(in.Repo, "CHANGELOG.md"), fmt.Appendf(nil, fixture.Changelog, version))
	}
}

// The packer refuses inputs that would make a wrong release, says why, and
// leaves nothing behind.
func TestPackRefuses(t *testing.T) {
	remove := func(t *testing.T, elem ...string) {
		t.Helper()
		if err := os.RemoveAll(filepath.Join(elem...)); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		name    string
		version string // --version; the firmware says 1.0.0
		change  func(t *testing.T, in fixture.Inputs)
		say     string // in stderr
	}{
		{name: "the firmware is another version", version: "1.0.1", change: repoAt("1.0.1"), say: "is 1.0.0, not 1.0.1"},
		{name: "a release candidate of another version", version: "1.0.1-rc.1", change: repoAt("1.0.1"), say: "is 1.0.0, not 1.0.1"},
		{name: "a version that isn't a release's", version: "1.0", say: `version "1.0"`},
		{name: "a tag with its v", version: "v1.0.0", say: `version "v1.0.0"`},
		{name: "a version with a path in it", version: "1.0/0", say: `version "1.0/0"`},
		{
			name: "a test build", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) { fixture.WriteBuild(t, in.Firmware, "1.0.0", true) },
			say:    "test build",
		},
		{
			name: "the app image says another version", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Firmware, "llm-bar.bin"), fixture.App(fixture.ChipESP32S3, "0.3.0", "llm-bar"))
			},
			say: `the app says version "0.3.0"`,
		},
		{
			name: "another project's app", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Firmware, "llm-bar.bin"), fixture.App(fixture.ChipESP32S3, "1.0.0", "hello_world"))
			},
			say: `project "hello_world"`,
		},
		{
			name: "another project's build", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Firmware, "project_description.json"), []byte(strings.Replace(
					fmt.Sprintf(fixture.ProjectDescription, "1.0.0"), `"project_name": "llm-bar"`, `"project_name": "herdr-pager"`, 1)))
			},
			say: `"herdr-pager"`,
		},
		{
			name: "an app for another chip", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Firmware, "llm-bar.bin"), fixture.App(fixture.ChipESP32, "1.0.0", "llm-bar"))
			},
			say: "isn't for the ESP32-S3",
		},
		{
			name: "a file that isn't a bootloader image", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Firmware, "bootloader", "bootloader.bin"), []byte("not an image"))
			},
			say: "bootloader.bin isn't an ESP-IDF image",
		},
		{
			name: "a file that isn't a partition table", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Firmware, "partition_table", "partition-table.bin"), bytes.Repeat([]byte{0xFF}, 0xC00))
			},
			say: "partition-table.bin isn't a partition table",
		},
		{
			name: "a flash layout with another image", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Firmware, "ota_data_initial.bin"), bytes.Repeat([]byte{0xFF}, 0x2000))
				fixture.Write(t, filepath.Join(in.Firmware, "flasher_args.json"), []byte(strings.Replace(fixture.FlasherArgs,
					`"0x0" : "bootloader/bootloader.bin",`, `"0x0" : "bootloader/bootloader.bin", "0xd000" : "ota_data_initial.bin",`, 1)))
			},
			say: "flash layout",
		},
		{
			name: "the app at another offset", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Firmware, "flasher_args.json"), []byte(strings.NewReplacer(
					`"0x10000" : "llm-bar.bin"`, `"0x20000" : "llm-bar.bin"`,
					`"offset" : "0x10000"`, `"offset" : "0x20000"`).Replace(fixture.FlasherArgs)))
			},
			say: "flash layout",
		},
		{
			name: "a build for another chip", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Firmware, "flasher_args.json"), []byte(strings.Replace(fixture.FlasherArgs,
					`"chip"   : "esp32s3"`, `"chip"   : "esp32"`, 1)))
			},
			say: `"esp32"`,
		},
		{
			name: "an encrypted app", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Firmware, "flasher_args.json"), []byte(strings.Replace(fixture.FlasherArgs,
					`"file" : "llm-bar.bin", "encrypted" : "false"`, `"file" : "llm-bar.bin", "encrypted" : "true"`, 1)))
			},
			say: "encrypted",
		},
		{
			name: "no ESP-IDF build", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) { remove(t, in.Firmware, "flasher_args.json") },
			say:    "flasher_args.json",
		},
		{
			name: "a host binary for Intel Macs", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) { fixture.Write(t, in.Host, fixture.MachO(fixture.CPUAmd64)) },
			say:    "isn't a macOS arm64 executable",
		},
		{
			name: "a host binary for Linux", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, in.Host, append([]byte("\x7fELF\x02\x01\x01"), make([]byte, 64)...))
			},
			say: "isn't a macOS arm64 executable",
		},
		{
			name: "no third-party licences", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) { remove(t, in.Repo, "licenses") },
			say:    "licenses",
		},
		{
			name: "an empty licence", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Repo, "licenses", "go.txt"), nil)
			},
			say: "go.txt is empty",
		},
		{
			name: "no tested models", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) { remove(t, in.Repo, "apps", "travel-bar", "models.toml") },
			say:    "models.toml",
		},
		{
			name: "no THIRD_PARTY.md", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) { remove(t, in.Repo, "THIRD_PARTY.md") },
			say:    "THIRD_PARTY.md",
		},
		{
			name: "a folder that isn't a component", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) { remove(t, in.Libssh, "idf_component.yml") },
			say:    "idf_component.yml",
		},
		{
			name: "libssh's source without its licence", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) { remove(t, in.Libssh, "libssh-mirror", "COPYING") },
			say:    "libssh-mirror/COPYING",
		},
		{
			name: "a component whose libssh is another version", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Libssh, "libssh-mirror", "CMakeLists.txt"), []byte("project(libssh VERSION 0.11.1 LANGUAGES C)\n"))
			},
			say: "0.12.2",
		},
		{
			name: "a component that isn't LGPL-2.1", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) {
				fixture.Write(t, filepath.Join(in.Libssh, "idf_component.yml"), []byte(strings.Replace(fixture.LibsshFiles["idf_component.yml"], "LGPL-2.1", "MIT", 1)))
			},
			say: "LGPL-2.1",
		},
		{
			name: "no libssh component", version: "1.0.0",
			change: func(t *testing.T, in fixture.Inputs) { remove(t, in.Libssh) },
			say:    "libssh's source",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			in := fixture.New(t, "1.0.0")
			if c.change != nil {
				c.change(t, in)
			}
			out := filepath.Join(t.TempDir(), "dist")
			code, stdout, stderr := runPack(t, packArgs(in, c.version, out)...)
			if code != 1 || !strings.Contains(stderr, c.say) {
				t.Errorf("pack: exit %d, stderr %q; want 1, saying %q", code, stderr, c.say)
			}
			if stdout != "" {
				t.Errorf("pack printed %q on a refusal", stdout)
			}
			if left, _ := filepath.Glob(filepath.Join(out, "*")); len(left) != 0 {
				t.Errorf("pack left %v", left)
			}
		})
	}
}

// Without one of its four needed flags, pack says how to use it and exits 2.
// --libssh and --repo have defaults.
func TestPackUsage(t *testing.T) {
	in := fixture.New(t, "1.0.0")
	full := packArgs(in, "1.0.0", t.TempDir())
	for i := 0; i < len(full); i += 2 {
		if full[i] == "--libssh" || full[i] == "--repo" {
			continue
		}
		args := slices.Delete(slices.Clone(full), i, i+2)
		code, _, stderr := runPack(t, args...)
		if code != 2 || !strings.Contains(stderr, "usage: pack") {
			t.Errorf("without %s: exit %d, stderr %q; want 2 and the usage", full[i], code, stderr)
		}
	}
}
