package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/device"
)

// Lane flash's review (6.5): dist's refusals, each before it builds or
// writes anything, and what it copies. TestArchive (e2e/host_dist_test.go)
// runs make dist whole.

// A fixture ESP-IDF build directory's files, as idf.py v5.5.6 writes them
// for travel-bar's partition table (internal/setup's firmware_test.go has
// the verbatim flasher_args.json).
const (
	flasherArgs = `{"flash_files": {"0x0": "bootloader/bootloader.bin", "0x8000": "partition_table/partition-table.bin", "0x10000": "llm-bar.bin"},
 "extra_esptool_args": {"chip": "esp32s3"}}`
	// The project at fmt's %q version.
	project = `{"project_name": "llm-bar", "project_version": %q, "target": "esp32s3", "app_bin": "llm-bar.bin"}`
	// sdkconfig.json with test hooks at fmt's %t.
	sdkconfig = `{"IDF_TARGET": "esp32s3", "LLMBAR_TEST_HOOKS": %t, "LLMBAR_UI_DEMO": false}`
)

// fixtureBuild writes a build directory of llm-bar at version, with test
// hooks if testHooks, whose app image is app, and gives its path.
func fixtureBuild(t *testing.T, version string, testHooks bool, app string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "build")
	for name, content := range map[string]string{
		"flasher_args.json":                   flasherArgs,
		"project_description.json":            fmt.Sprintf(project, version),
		"config/sdkconfig.json":               fmt.Sprintf(sdkconfig, testHooks),
		"bootloader/bootloader.bin":           "a bootloader",
		"partition_table/partition-table.bin": "a partition table",
		"llm-bar.bin":                         app,
	} {
		full := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// moduleDir is the module's root, from this package's folder.
func moduleDir(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// TestDistRefuses checks that dist writes no archive from firmware it
// mustn't ship, and says why: another version than llm-bar's (R13.4), a
// test build, whose fw is <version>+test, and an image holding a credential
// (N6; tools/imagecheck's marks).
func TestDistRefuses(t *testing.T) {
	version := device.Version()
	cases := []struct {
		name     string
		firmware string
		says     []string
		logs     string // dist's log holds this, if not ""
	}{
		{"another version", fixtureBuild(t, "0.2.9", false, "an app"), []string{"0.2.9", version}, ""},
		{"a test build", fixtureBuild(t, version, true, "an app"), []string{"test build", version + "+test"}, ""},
		// imagecheck's own report names the image and the mark it found, so
		// the refusal is the credential's, not go run's failing for any
		// other reason (lane flash's lane review).
		{"a credential in the image", fixtureBuild(t, version, false, "an app\x00sk-ant-api03-PLANTED\x00"), []string{"imagecheck"}, "llm-bar.bin: sk-ant"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			out := t.TempDir()
			var log strings.Builder
			_, _, err := build(moduleDir(t), out, c.firmware, "", &log)
			if err == nil {
				t.Fatalf("dist built an archive from %s", c.name)
			}
			for _, s := range c.says {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("dist's error %q; want it to name %q", err, s)
				}
			}
			if !strings.Contains(log.String(), c.logs) {
				t.Errorf("dist's log %q; want it to hold %q", log.String(), c.logs)
			}
			if entries, _ := os.ReadDir(out); len(entries) != 0 {
				t.Errorf("dist left %d files in %s; want none", len(entries), out)
			}
		})
	}
}

// TestCopyTreeSkipsHiddenFiles checks that licenses/ goes into the archive
// without what Finder or an editor leaves there, such as .DS_Store: only
// what the folder ships.
func TestCopyTreeSkipsHiddenFiles(t *testing.T) {
	from, to := t.TempDir(), filepath.Join(t.TempDir(), "licenses")
	for _, name := range []string{"esp-web-tools.txt", ".DS_Store", ".hidden/x.txt"} {
		full := filepath.Join(from, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyTree(from, to); err != nil {
		t.Fatal(err)
	}
	var got []string
	filepath.WalkDir(to, func(path string, d os.DirEntry, err error) error {
		if err == nil && path != to {
			rel, _ := filepath.Rel(to, path)
			got = append(got, filepath.ToSlash(rel))
		}
		return nil
	})
	if want := []string{"esp-web-tools.txt"}; !slices.Equal(got, want) {
		t.Errorf("copyTree copied %q; want %q", got, want)
	}
}
