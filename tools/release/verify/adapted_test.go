package main

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/tools/release/internal/fixture"
)

// herdr-pager's verify tests (reference/herdr-pager/tools/release/verify),
// adapted to llm-bar's release: the rest of what verify checks, each in a set
// that's summed right.

// edit rewrites the gzipped tar dir/name with change applied to each of its
// entries, and sums the set again.
func edit(t *testing.T, dir, name string, change func(e *fixture.Entry)) {
	t.Helper()
	es := fixture.ReadTarGz(t, filepath.Join(dir, name))
	for i := range es {
		change(&es[i])
	}
	fixture.WriteTarGz(t, filepath.Join(dir, name), es)
	resum(t, dir, archive, libssh, "THIRD_PARTY.md")
}

func TestVerifyReleaseArtefacts(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, dir string)
		say    []string // each in stderr
	}{
		{
			name:   "no SHA256SUMS",
			change: func(t *testing.T, dir string) { remove(t, filepath.Join(dir, "SHA256SUMS")) },
			say:    []string{"SHA256SUMS is missing"},
		},
		{
			name:   "no libssh source",
			change: func(t *testing.T, dir string) { remove(t, filepath.Join(dir, libssh)) },
			say:    []string{libssh, "missing"},
		},
		{
			name: "no libssh source, nor its line in SHA256SUMS",
			change: func(t *testing.T, dir string) {
				remove(t, filepath.Join(dir, libssh))
				resum(t, dir, archive, "THIRD_PARTY.md")
			},
			say: []string{"no libssh source"},
		},
		{
			name: "libssh's source without its licence",
			change: func(t *testing.T, dir string) {
				rewrite(t, dir, libssh, func(n string) bool { return strings.HasSuffix(n, "/libssh-mirror/COPYING") })
			},
			say: []string{libssh, "libssh-mirror/COPYING"},
		},
		{
			name: "libssh's source without its C sources",
			change: func(t *testing.T, dir string) {
				rewrite(t, dir, libssh, func(name string) bool {
					return strings.Contains(name, "/libssh-mirror/src/") && strings.HasSuffix(name, ".c")
				})
			},
			say: []string{libssh, "no C sources in libssh-mirror/src/"},
		},
		{
			// 5.5 (R4.4): the source comes with how to relink.
			name: "libssh's source without RELINK.md",
			change: func(t *testing.T, dir string) {
				rewrite(t, dir, libssh, func(n string) bool { return n == "libssh-0.12.2/RELINK.md" })
			},
			say: []string{libssh, "no RELINK.md"},
		},
		{
			name: "libssh's source isn't the version its name says",
			change: func(t *testing.T, dir string) {
				edit(t, dir, libssh, func(e *fixture.Entry) {
					if e.Name == "libssh-0.12.2/idf_component.yml" || e.Name == "libssh-0.12.2/libssh-mirror/CMakeLists.txt" {
						e.Data = bytes.ReplaceAll(e.Data, []byte("0.12.2"), []byte("0.12.3"))
					}
				})
			},
			say: []string{libssh, "holds libssh 0.12.3, not 0.12.2"},
		},
		{
			name: "the archive's checksum doesn't match",
			change: func(t *testing.T, dir string) {
				sums := fixture.Read(t, filepath.Join(dir, "SHA256SUMS"))
				i := bytes.Index(sums, []byte("  "+archive))
				// One hex digit of the archive's sum, still a hex digit.
				if sums[i-1] == '0' {
					sums[i-1] = '1'
				} else {
					sums[i-1] = '0'
				}
				fixture.Write(t, filepath.Join(dir, "SHA256SUMS"), sums)
			},
			say: []string{archive, "doesn't match SHA256SUMS"},
		},
		{
			name: "an archive without its app image",
			change: func(t *testing.T, dir string) {
				rewrite(t, dir, archive, func(n string) bool { return strings.HasSuffix(n, "/firmware/llm-bar.bin") })
			},
			say: []string{archive, "share/llm-bar/firmware/llm-bar.bin"},
		},
		{
			name: "an archive without its tested models",
			change: func(t *testing.T, dir string) {
				rewrite(t, dir, archive, func(n string) bool { return strings.HasSuffix(n, "/models.toml") })
			},
			say: []string{archive, "share/llm-bar/apps/travel-bar/models.toml"},
		},
		{
			name: "an archive without llm-bar",
			change: func(t *testing.T, dir string) {
				rewrite(t, dir, archive, func(n string) bool { return strings.HasSuffix(n, "/bin/llm-bar") })
			},
			say: []string{archive, "no bin/llm-bar"},
		},
		{
			name: "an archive whose manifest isn't travel-bar's",
			change: func(t *testing.T, dir string) {
				edit(t, dir, archive, func(e *fixture.Entry) {
					if strings.HasSuffix(e.Name, "/firmware/manifest.json") {
						e.Data = bytes.Replace(e.Data, []byte(": 65536"), []byte(": 131072"), 1)
					}
				})
			},
			say: []string{archive, "manifest.json isn't travel-bar's"},
		},
		{
			name: "an archive whose manifest asks whether to erase",
			change: func(t *testing.T, dir string) {
				edit(t, dir, archive, func(e *fixture.Entry) {
					if strings.HasSuffix(e.Name, "/firmware/manifest.json") {
						e.Data = bytes.Replace(e.Data, []byte(`"version"`), []byte(`"new_install_prompt_erase": true, "version"`), 1)
					}
				})
			},
			say: []string{archive, "manifest.json isn't travel-bar's"},
		},
		{
			name: "an archive whose app says another version",
			change: func(t *testing.T, dir string) {
				edit(t, dir, archive, func(e *fixture.Entry) {
					if strings.HasSuffix(e.Name, "/firmware/llm-bar.bin") {
						e.Data = fixture.App(fixture.ChipESP32S3, "0.3.0", "llm-bar")
					}
				})
			},
			say: []string{archive, `the app says version "0.3.0"`},
		},
		{
			name: "an archive whose llm-bar isn't executable",
			change: func(t *testing.T, dir string) {
				edit(t, dir, archive, func(e *fixture.Entry) {
					if strings.HasSuffix(e.Name, "/bin/llm-bar") {
						e.Mode = 0o644
					}
				})
			},
			say: []string{archive, "bin/llm-bar isn't executable"},
		},
		{
			name: "an archive whose llm-bar is for Intel Macs",
			change: func(t *testing.T, dir string) {
				edit(t, dir, archive, func(e *fixture.Entry) {
					if strings.HasSuffix(e.Name, "/bin/llm-bar") {
						e.Data = fixture.MachO(fixture.CPUAmd64)
					}
				})
			},
			say: []string{archive, "isn't a macOS arm64 executable"},
		},
		{
			name: "an archive whose THIRD_PARTY.md isn't the release's",
			change: func(t *testing.T, dir string) {
				edit(t, dir, archive, func(e *fixture.Entry) {
					if strings.HasSuffix(e.Name, "/THIRD_PARTY.md") {
						e.Data = append(bytes.Clone(e.Data), "an older list\n"...)
					}
				})
			},
			say: []string{archive, "THIRD_PARTY.md isn't the release's"},
		},
		{
			name: "an archive with a file it doesn't ship",
			change: func(t *testing.T, dir string) {
				edit(t, dir, archive, func(e *fixture.Entry) {
					if strings.HasSuffix(e.Name, "/apps/travel-bar/models.toml") {
						e.Name = strings.Replace(e.Name, "models.toml", ".DS_Store", 1)
					}
				})
			},
			say: []string{archive, "share/llm-bar/apps/travel-bar/.DS_Store isn't one of the archive's files"},
		},
		{
			name: "an archive with an entry outside its folder",
			change: func(t *testing.T, dir string) {
				edit(t, dir, archive, func(e *fixture.Entry) {
					if strings.HasSuffix(e.Name, "/LICENSE") {
						e.Name = "elsewhere/LICENSE"
					}
				})
			},
			say: []string{archive, "elsewhere/LICENSE is outside its folder"},
		},
		{
			name: "an archive with an entry that climbs out of its folder",
			change: func(t *testing.T, dir string) {
				edit(t, dir, archive, func(e *fixture.Entry) {
					if strings.HasSuffix(e.Name, "/LICENSE") {
						e.Name = "llm-bar-1.0.0-darwin-arm64/../../LICENSE"
					}
				})
			},
			say: []string{archive, "llm-bar-1.0.0-darwin-arm64/../../LICENSE is outside its folder"},
		},
		{
			name: "SHA256SUMS not in sha256sum's form",
			change: func(t *testing.T, dir string) {
				sums := fixture.Read(t, filepath.Join(dir, "SHA256SUMS"))
				fixture.Write(t, filepath.Join(dir, "SHA256SUMS"), append(bytes.Clone(sums), "not a checksum line\n"...))
			},
			say: []string{"SHA256SUMS line 4 isn't sha256sum's form"},
		},
		{
			name: "two archives",
			change: func(t *testing.T, dir string) {
				fixture.Write(t, filepath.Join(dir, "llm-bar-0.3.0-darwin-arm64.tar.gz"), fixture.Read(t, filepath.Join(dir, archive)))
				resum(t, dir, archive, "llm-bar-0.3.0-darwin-arm64.tar.gz", libssh, "THIRD_PARTY.md")
			},
			say: []string{"more than one archive", "llm-bar-0.3.0-darwin-arm64.tar.gz"},
		},
		{
			name: "an archive whose version isn't a release's",
			change: func(t *testing.T, dir string) {
				const other = "llm-bar-1.0-darwin-arm64.tar.gz"
				var es []fixture.Entry
				for _, e := range fixture.ReadTarGz(t, filepath.Join(dir, archive)) {
					e.Name = strings.Replace(e.Name, "llm-bar-1.0.0-darwin-arm64", "llm-bar-1.0-darwin-arm64", 1)
					es = append(es, e)
				}
				remove(t, filepath.Join(dir, archive))
				fixture.WriteTarGz(t, filepath.Join(dir, other), es)
				resum(t, dir, other, libssh, "THIRD_PARTY.md")
			},
			say: []string{`version "1.0"`},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := complete(t)
			c.change(t, dir)
			code, stdout, stderr := runVerify(t, dir)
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

func TestVerifyUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"a", "b"}, {"--with-bottle", "--archive-only", "a"}, {"--archive"}} {
		if code, _, stderr := runVerify(t, args...); code != 2 || !strings.Contains(stderr, "usage: verify") {
			t.Errorf("verify %q: exit %d, stderr %q; want 2 and the usage", args, code, stderr)
		}
	}
}
