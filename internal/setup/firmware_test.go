package setup_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/device"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// The fixture ESP-IDF build directory: the files `idf.py build` leaves that
// the page reads (D45), in the shape ESP-IDF v5.5.6 writes them for
// travel-bar's partition table (device/partitions.csv: the app at 0x10000),
// as the phase-2 release build's flasher_args.json has them, and three small
// images in place of the real ones. Lane flash owns only firmware*.go, so
// the fixture is written here rather than kept under testdata/.

// fixtureFlasherArgs is flasher_args.json as idf.py writes it.
const fixtureFlasherArgs = `{
    "write_flash_args" : [ "--flash_mode", "dio",
                           "--flash_size", "16MB",
                           "--flash_freq", "80m" ],
    "flash_settings" : {
        "flash_mode": "dio",
        "flash_size": "16MB",
        "flash_freq": "80m"
    },
    "flash_files" : {
        "0x0" : "bootloader/bootloader.bin",
        "0x10000" : "llm-bar.bin",
        "0x8000" : "partition_table/partition-table.bin"
    },
    "bootloader" : { "offset" : "0x0", "file" : "bootloader/bootloader.bin", "encrypted" : "false" },
    "app" : { "offset" : "0x10000", "file" : "llm-bar.bin", "encrypted" : "false" },
    "partition-table" : { "offset" : "0x8000", "file" : "partition_table/partition-table.bin", "encrypted" : "false" },
    "extra_esptool_args" : {
        "after"  : "hard_reset",
        "before" : "default_reset",
        "stub"   : true,
        "chip"   : "esp32s3"
    }
}
`

// fixtureProject is project_description.json's fields the page reads, with
// a few of its others, as idf.py writes it; name, version and target are
// fmt's three %q.
const fixtureProject = `{
    "version":            "1.3",
    "project_name":       %q,
    "project_version":    %q,
    "project_path":       "/tmp/llm-bar-test/llm-bar/device",
    "idf_path":           "/tmp/llm-bar-test/esp/v5.5.6/esp-idf",
    "build_dir":          "/tmp/llm-bar-test/llm-bar/device/build",
    "app_elf":            "llm-bar.elf",
    "app_bin":            "llm-bar.bin",
    "target":             %q,
    "idf_ver":            "v5.5.6"
}
`

// fixtureImages are the build's three images, by their place in the build
// directory, with bytes small enough to compare.
var fixtureImages = map[string]string{
	"bootloader/bootloader.bin":           "bootloader image\x00\xe9",
	"partition_table/partition-table.bin": "partition table\xaa\x50",
	"llm-bar.bin":                         "llm-bar app image\xe9\x03",
}

// fixtureConfig is config/sdkconfig.json, which idf.py writes beside
// sdkconfig, with the target and llm-bar's two build options (device/main/
// Kconfig.projbuild), as the phase-3 release build has them; test hooks and
// the UI demo are fmt's two %t.
const fixtureConfig = `{
    "IDF_TARGET": "esp32s3",
    "LLMBAR_TEST_HOOKS": %t,
    "LLMBAR_UI_DEMO": %t
}
`

// releaseConfig is a release build's sdkconfig.json: no test hooks, no UI
// demo.
var releaseConfig = fmt.Sprintf(fixtureConfig, false, false)

// buildDir writes a fixture ESP-IDF build directory of project name at
// version for target, a release build, and gives its path.
func buildDir(t *testing.T, name, version, target string) string {
	t.Helper()
	return buildDirConfig(t, name, version, target, releaseConfig)
}

// buildDirConfig is buildDir with config/sdkconfig.json holding config, or
// none if it's "".
func buildDirConfig(t *testing.T, name, version, target, config string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "build")
	files := map[string]string{
		"flasher_args.json":        fixtureFlasherArgs,
		"project_description.json": fmt.Sprintf(fixtureProject, name, version, target),
	}
	if config != "" {
		files["config/sdkconfig.json"] = config
	}
	for path, content := range fixtureImages {
		files[path] = content
	}
	for path, content := range files {
		full := filepath.Join(dir, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// fixtureRelease is a release folder's manifest.json, as the archive's
// share/llm-bar/firmware/ holds it (R13.1): the build directory's manifest,
// its images beside it by their base names. Its version is fmt's %q, and
// each part's path fmt's %q.
const fixtureRelease = `{
  "name": "llm-bar",
  "version": %q,
  "builds": [
    {
      "chipFamily": "ESP32-S3",
      "parts": [
        { "path": %q, "offset": 0 },
        { "path": %q, "offset": 32768 },
        { "path": %q, "offset": 65536 }
      ]
    }
  ]
}
`

// releaseDir writes a fixture release folder at version, its manifest
// naming parts (three paths, for 0x0, 0x8000 and 0x10000), with the build's
// three images beside it by their base names, and gives its path.
func releaseDir(t *testing.T, version string, parts ...string) string {
	t.Helper()
	if len(parts) == 0 {
		parts = []string{"bootloader.bin", "partition-table.bin", "llm-bar.bin"}
	}
	dir := filepath.Join(t.TempDir(), "firmware")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{"manifest.json": fmt.Sprintf(fixtureRelease, version, parts[0], parts[1], parts[2])}
	for path, content := range fixtureImages {
		files[filepath.Base(path)] = content
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// writeFile writes content to dir's file name, making its folder.
func writeFile(t *testing.T, dir, name, content string) {
	t.Helper()
	full := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// getFollowing GETs path as the page, following up to three redirects on
// the page's own address, as a browser would, and gives the last answer.
func (p *page) getFollowing(path string) *http.Response {
	p.t.Helper()
	resp := p.send(http.MethodGet, path, "", nil)
	for range 3 {
		if resp.StatusCode < 300 || resp.StatusCode > 399 {
			break
		}
		loc, err := resp.Location()
		if err != nil {
			p.t.Fatalf("GET %s: %s with no Location: %v", path, resp.Status, err)
		}
		resp = p.send(http.MethodGet, loc.String(), "", nil)
	}
	return resp
}

// manifest is ESP Web Tools' manifest, as the page serves it.
type manifest struct {
	Name                  string `json:"name"`
	Version               string `json:"version"`
	NewInstallPromptErase *bool  `json:"new_install_prompt_erase"`
	Builds                []struct {
		ChipFamily string `json:"chipFamily"`
		Parts      []struct {
			Path   string `json:"path"`
			Offset int    `json:"offset"`
		} `json:"parts"`
	} `json:"builds"`
}

// TestFirmwareManifestFromBuild is lane flash's tracer bullet (S2-2; R3.2,
// D45): with --firmware pointing at an ESP-IDF build directory, GET
// /firmware/manifest.json answers ESP Web Tools' manifest for it, named
// llm-bar, for the ESP32-S3, at the build's version, with its three images
// at the offsets flasher_args.json gives (travel-bar's partition table's:
// the bootloader at 0x0, the partition table at 0x8000, the app at 0x10000).
// Each part's path, beside the manifest, serves its image's bytes.
func TestFirmwareManifestFromBuild(t *testing.T) {
	dir := buildDir(t, "llm-bar", "0.3.0", "esp32s3")
	p := openPage(t, setup.Config{Firmware: dir})

	resp := p.send(http.MethodGet, "/firmware/manifest.json", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /firmware/manifest.json: %s %q; want 200", resp.Status, text(resp))
	}
	var m manifest
	if err := json.Unmarshal([]byte(text(resp)), &m); err != nil {
		t.Fatalf("the manifest %q: %v", text(resp), err)
	}
	if m.Name != "llm-bar" || m.Version != "0.3.0" {
		t.Errorf("the manifest's name and version are %q and %q; want llm-bar and 0.3.0", m.Name, m.Version)
	}
	if len(m.Builds) != 1 || m.Builds[0].ChipFamily != "ESP32-S3" {
		t.Fatalf("the manifest's builds are %+v; want one, for the ESP32-S3", m.Builds)
	}
	want := map[string]struct {
		offset int
		image  string
	}{
		"bootloader.bin":      {0x0, "bootloader/bootloader.bin"},
		"partition-table.bin": {0x8000, "partition_table/partition-table.bin"},
		"llm-bar.bin":         {0x10000, "llm-bar.bin"},
	}
	parts := m.Builds[0].Parts
	if len(parts) != len(want) {
		t.Errorf("the manifest has %d parts, %+v; want the build's %d", len(parts), parts, len(want))
	}
	for _, part := range parts {
		w, ok := want[part.Path]
		if !ok {
			t.Errorf("the manifest names %q; want only %v", part.Path, want)
			continue
		}
		if part.Offset != w.offset {
			t.Errorf("%s is at %#x; want %#x", part.Path, part.Offset, w.offset)
		}
		img := p.send(http.MethodGet, "/firmware/"+part.Path, "", nil)
		if img.StatusCode != http.StatusOK || text(img) != fixtureImages[w.image] {
			t.Errorf("GET /firmware/%s: %s, %d bytes; want 200 and the build's %s", part.Path, img.Status, len(text(img)), w.image)
		}
	}
}

// planted is in files beside and outside the firmware folder that no
// manifest names: no answer may hold it.
const planted = "PLANTED: not an image the manifest names"

// TestFirmwareServesOnlyNamedImages checks that the page serves only the
// images its manifest names (S2-2; R3.2): from a build directory or a
// release folder, a file in the folder the manifest doesn't name, the
// build's own path for a named image, a path out of the folder through
// ../ (plain, escaped, or dots escaped), and an absolute path are 404, and
// no answer holds the file. A release manifest that names an image outside
// its folder gives no manifest at all.
func TestFirmwareServesOnlyNamedImages(t *testing.T) {
	// Each folder is a temp folder's child, with outside.bin beside it.
	build := buildDir(t, "llm-bar", "0.3.0", "esp32s3")
	writeFile(t, build, "llm-bar.elf", planted)
	writeFile(t, build, "secret.txt", planted)
	release := releaseDir(t, "0.3.0")
	writeFile(t, release, "secret.txt", planted)
	for _, dir := range []string{build, release} {
		writeFile(t, filepath.Dir(dir), "outside.bin", planted)
	}

	refused := func(t *testing.T, p *page, paths ...string) {
		t.Helper()
		for _, path := range paths {
			resp := p.getFollowing(path)
			if body := text(resp); resp.StatusCode != http.StatusNotFound || strings.Contains(body, planted) {
				t.Errorf("GET %s: %s %q; want 404, and not the file", path, resp.Status, body)
			}
		}
	}
	outside := func(dir string) []string {
		abs := filepath.Join(filepath.Dir(dir), "outside.bin")
		return []string{
			"/firmware/../outside.bin",
			"/firmware/..%2Foutside.bin",
			"/firmware/%2E%2E/outside.bin",
			"/firmware/%2E%2E%2Foutside.bin",
			"/firmware/" + url.PathEscape(abs),
			"/firmware/" + abs,
		}
	}

	t.Run("a build directory", func(t *testing.T) {
		p := openPage(t, setup.Config{Firmware: build})
		if resp := p.send(http.MethodGet, "/firmware/manifest.json", "", nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /firmware/manifest.json: %s %q; want 200", resp.Status, text(resp))
		}
		refused(t, p, "/firmware/secret.txt", "/firmware/llm-bar.elf", "/firmware/flasher_args.json",
			"/firmware/project_description.json", "/firmware/bootloader/bootloader.bin",
			"/firmware/partition_table/partition-table.bin", "/firmware/", "/firmware/bootloader")
		refused(t, p, outside(build)...)
	})

	t.Run("a release folder", func(t *testing.T) {
		p := openPage(t, setup.Config{Firmware: release})
		if resp := p.send(http.MethodGet, "/firmware/manifest.json", "", nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /firmware/manifest.json: %s %q; want 200", resp.Status, text(resp))
		}
		refused(t, p, "/firmware/secret.txt", "/firmware/", "/firmware/manifest.json/")
		refused(t, p, outside(release)...)
	})

	t.Run("an image that's a symlink out of its folder", func(t *testing.T) {
		// The manifest names llm-bar.bin, which leads to outside.bin.
		dir := releaseDir(t, "0.3.0")
		writeFile(t, filepath.Dir(dir), "outside.bin", planted)
		app := filepath.Join(dir, "llm-bar.bin")
		if err := os.Remove(app); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join("..", "outside.bin"), app); err != nil {
			t.Fatal(err)
		}
		p := openPage(t, setup.Config{Firmware: dir})
		refused(t, p, "/firmware/manifest.json", "/firmware/llm-bar.bin")
	})

	t.Run("a release manifest naming an image outside its folder", func(t *testing.T) {
		for _, name := range []string{"../outside.bin", "/etc/hosts", "sub/../../outside.bin"} {
			dir := releaseDir(t, "0.3.0", "bootloader.bin", "partition-table.bin", name)
			writeFile(t, filepath.Dir(dir), "outside.bin", planted)
			p := openPage(t, setup.Config{Firmware: dir})
			refused(t, p, "/firmware/manifest.json", "/firmware/"+url.PathEscape(name), "/firmware/outside.bin")
			refused(t, p, outside(dir)...)
		}
	})
}

// apiFirmware is GET /api/firmware's answer, which must be 200.
func (p *page) apiFirmware() setup.FirmwareAnswer {
	p.t.Helper()
	resp := p.send(http.MethodGet, "/api/firmware", "", nil)
	if resp.StatusCode != http.StatusOK {
		p.t.Fatalf("GET /api/firmware: %s %q; want 200", resp.Status, text(resp))
	}
	var a setup.FirmwareAnswer
	if err := json.Unmarshal([]byte(text(resp)), &a); err != nil {
		p.t.Fatalf("GET /api/firmware: %q: %v", text(resp), err)
	}
	return a
}

// TestFirmwareRefusesOtherBuilds checks that the page flashes only an
// llm-bar build for the ESP32-S3 (S2-2; R3.2): a build for another chip, of
// another project, or with a version the bar's hello can't carry as its fw
// (1 to 32 bytes, kit/protocol's hello) gives no manifest and no image, and
// GET /api/firmware says why, naming what's wrong. A release folder whose
// manifest is for another chip or product is refused alike. With no
// firmware folder at all, it says to give one with --firmware; with
// llm-bar's build, it gives the version and the folder.
func TestFirmwareRefusesOtherBuilds(t *testing.T) {
	long := "0.3.0-a-version-too-long-for-hello" // 34 bytes
	releaseFor := func(t *testing.T, old, new string) string {
		dir := releaseDir(t, "0.3.0")
		writeFile(t, dir, "manifest.json", strings.Replace(fmt.Sprintf(fixtureRelease, "0.3.0", "bootloader.bin", "partition-table.bin", "llm-bar.bin"), old, new, 1))
		return dir
	}
	cases := []struct {
		name string
		dir  string
		says string // the Problem names this
	}{
		{"another chip", buildDir(t, "llm-bar", "0.3.0", "esp32c6"), "esp32c6"},
		{"another project", buildDir(t, "herdr-pager", "0.3.0", "esp32s3"), "herdr-pager"},
		{"a version too long for fw", buildDir(t, "llm-bar", long, "esp32s3"), long},
		{"no version", buildDir(t, "llm-bar", "", "esp32s3"), "version"},
		{"a release for another chip", releaseFor(t, `"ESP32-S3"`, `"ESP32-C6"`), "ESP32-C6"},
		{"a release of another product", releaseFor(t, `"llm-bar"`, `"herdr-pager"`), "herdr-pager"},
		{"a release too long for fw", releaseDir(t, long), long},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := openPage(t, setup.Config{Firmware: c.dir})
			for _, path := range []string{"/firmware/manifest.json", "/firmware/llm-bar.bin", "/firmware/bootloader.bin"} {
				if resp := p.send(http.MethodGet, path, "", nil); resp.StatusCode != http.StatusNotFound {
					t.Errorf("GET %s: %s; want 404", path, resp.Status)
				}
			}
			a := p.apiFirmware()
			if a.Problem == "" || !strings.Contains(a.Problem, c.says) || a.Version != "" {
				t.Errorf("GET /api/firmware: %+v; want no version, and a problem naming %q", a, c.says)
			}
		})
	}

	t.Run("no firmware folder", func(t *testing.T) {
		p := openPage(t, setup.Config{})
		if resp := p.send(http.MethodGet, "/firmware/manifest.json", "", nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET /firmware/manifest.json: %s; want 404", resp.Status)
		}
		if a := p.apiFirmware(); !strings.Contains(a.Problem, "--firmware") || a.Version != "" {
			t.Errorf("GET /api/firmware: %+v; want no version, and a problem saying to give --firmware", a)
		}
	})

	t.Run("llm-bar's build", func(t *testing.T) {
		v := device.Version() // this llm-bar's version, PROJECT_VER
		for _, dir := range []string{buildDir(t, "llm-bar", v, "esp32s3"), releaseDir(t, v)} {
			p := openPage(t, setup.Config{Firmware: dir})
			if a := p.apiFirmware(); a != (setup.FirmwareAnswer{Version: v, From: dir, LLMBar: v}) {
				t.Errorf("GET /api/firmware with %s: %+v; want version %s from that folder, and no problem", dir, a, v)
			}
		}
	})
}

// TestFirmwareRefusesMalformedFolders checks the rest of what a firmware
// folder needs before the page serves it (S2-2; R3.2; lane flash's lane
// review, which found these untested): it names images, each a file of its
// own in the folder, at its own offset from the flash's start, under its own
// name, which neither manifest has. A folder that breaks one gives no
// manifest and no image, and GET /api/firmware names the fixture's wrong
// value where it has one.
func TestFirmwareRefusesMalformedFolders(t *testing.T) {
	// A release folder whose manifest names parts, beside the three images.
	release := func(t *testing.T, parts string) string {
		t.Helper()
		dir := releaseDir(t, "0.3.0")
		writeFile(t, dir, "manifest.json", `{"name": "llm-bar", "version": "0.3.0", "builds": [{"chipFamily": "ESP32-S3", "parts": [`+parts+`]}]}`)
		return dir
	}
	// A build directory whose flasher_args.json flashes flashFiles, for chip.
	build := func(t *testing.T, chip, flashFiles string) string {
		t.Helper()
		dir := buildDir(t, "llm-bar", "0.3.0", "esp32s3")
		writeFile(t, dir, "flasher_args.json", `{"flash_files": {`+flashFiles+`}, "extra_esptool_args": {"chip": "`+chip+`"}}`)
		return dir
	}
	threeParts := `{"path": "bootloader.bin", "offset": 0}, {"path": "partition-table.bin", "offset": 32768}, `

	// Each fixture's one fault, with an image or folder it needs.
	updateNamed := release(t, threeParts+`{"path": "update.json", "offset": 65536}`)
	writeFile(t, updateNamed, "update.json", "an image named as Manage's manifest")
	folderNamed := release(t, threeParts+`{"path": "images", "offset": 65536}`)
	if err := os.Mkdir(filepath.Join(folderNamed, "images"), 0o755); err != nil {
		t.Fatal(err)
	}
	outOfBuild := build(t, "esp32s3", `"0x0": "bootloader/bootloader.bin", "0x8000": "partition_table/partition-table.bin", "0x10000": "../outside.bin"`)
	writeFile(t, filepath.Dir(outOfBuild), "outside.bin", planted)

	cases := []struct {
		name string
		dir  string
		says string // the problem names this; "" for any problem
	}{
		{"a release naming no image", release(t, ``), ""},
		{"a release with two images at one offset", release(t, `{"path": "bootloader.bin", "offset": 0}, {"path": "partition-table.bin", "offset": 0}, {"path": "llm-bar.bin", "offset": 65536}`), ""},
		{"a release naming one image twice", release(t, threeParts+`{"path": "partition-table.bin", "offset": 65536}`), "partition-table.bin"},
		{"a release with an image before the flash's start", release(t, threeParts+`{"path": "llm-bar.bin", "offset": -4096}`), "-4096"},
		{"a release naming an image manifest.json", release(t, threeParts+`{"path": "manifest.json", "offset": 65536}`), "manifest.json"},
		{"a release naming an image update.json", updateNamed, "update.json"},
		{"a release naming a folder as an image", folderNamed, "images"},
		{"a release naming a missing image", release(t, threeParts+`{"path": "llm-bar-0.2.9.bin", "offset": 65536}`), "llm-bar-0.2.9.bin"},
		{"a build flashing an image outside it", outOfBuild, "../outside.bin"},
		{"a build flashing an absolute path", build(t, "esp32s3", `"0x0": "bootloader/bootloader.bin", "0x8000": "partition_table/partition-table.bin", "0x10000": "/etc/hosts"`), "/etc/hosts"},
		{"a build with an offset that isn't a number", build(t, "esp32s3", `"0x0": "bootloader/bootloader.bin", "0x8000": "partition_table/partition-table.bin", "0x10000x": "llm-bar.bin"`), "0x10000x"},
		{"a build with two images at one offset", build(t, "esp32s3", `"0x0": "bootloader/bootloader.bin", "0x8000": "partition_table/partition-table.bin", "32768": "llm-bar.bin"`), ""},
		{"a build with two images of one name", build(t, "esp32s3", `"0x0": "bootloader/bootloader.bin", "0x8000": "partition_table/partition-table.bin", "0x10000": "bootloader/../bootloader/bootloader.bin"`), "bootloader.bin"},
		{"a build whose flasher_args.json is for another chip", build(t, "esp32c3", `"0x0": "bootloader/bootloader.bin", "0x8000": "partition_table/partition-table.bin", "0x10000": "llm-bar.bin"`), "esp32c3"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := openPage(t, setup.Config{Firmware: c.dir})
			for _, path := range []string{"/firmware/manifest.json", "/firmware/update.json", "/firmware/bootloader.bin", "/firmware/llm-bar.bin"} {
				if resp := p.send(http.MethodGet, path, "", nil); resp.StatusCode != http.StatusNotFound || strings.Contains(text(resp), planted) {
					t.Errorf("GET %s: %s %q; want 404", path, resp.Status, text(resp))
				}
			}
			if a := p.apiFirmware(); a.Version != "" || a.Problem == "" || !strings.Contains(a.Problem, c.says) {
				t.Errorf("GET /api/firmware: %+v; want no version, and a problem naming %q", a, c.says)
			}
		})
	}
}

// TestFirstInstallErasesUpdateAsks checks the two manifests (S2-2; R3.3,
// D45, ADR 0016): the Flash station's, /firmware/manifest.json, has no
// new_install_prompt_erase, so ESP Web Tools erases a first install
// without asking; Manage's update, /firmware/update.json, sets it true, so
// it asks, and the page recommends Keep. Both are otherwise the same
// manifest. It holds from a build directory and from a release folder
// alike, even one whose own manifest.json sets the key.
func TestFirstInstallErasesUpdateAsks(t *testing.T) {
	asking := releaseDir(t, "0.3.0")
	writeFile(t, asking, "manifest.json", strings.Replace(fmt.Sprintf(fixtureRelease, "0.3.0", "bootloader.bin", "partition-table.bin", "llm-bar.bin"),
		`"version"`, `"new_install_prompt_erase": true, "version"`, 1))
	folders := map[string]string{
		"a build directory":             buildDir(t, "llm-bar", "0.3.0", "esp32s3"),
		"a release folder":              releaseDir(t, "0.3.0"),
		"a release folder that sets it": asking,
	}
	for name, dir := range folders {
		t.Run(name, func(t *testing.T) {
			p := openPage(t, setup.Config{Firmware: dir})
			get := func(path string) (map[string]any, manifest) {
				t.Helper()
				resp := p.send(http.MethodGet, path, "", nil)
				if resp.StatusCode != http.StatusOK {
					t.Fatalf("GET %s: %s %q; want 200", path, resp.Status, text(resp))
				}
				var raw map[string]any
				var m manifest
				if err := json.Unmarshal([]byte(text(resp)), &raw); err != nil {
					t.Fatalf("GET %s: %q: %v", path, text(resp), err)
				}
				if err := json.Unmarshal([]byte(text(resp)), &m); err != nil {
					t.Fatalf("GET %s: %q: %v", path, text(resp), err)
				}
				return raw, m
			}
			flashRaw, flash := get("/firmware/manifest.json")
			if v, ok := flashRaw["new_install_prompt_erase"]; ok {
				t.Errorf("the Flash station's manifest has new_install_prompt_erase %v; want none, so a first install erases", v)
			}
			_, update := get("/firmware/update.json")
			if update.NewInstallPromptErase == nil || !*update.NewInstallPromptErase {
				t.Errorf("Manage's update manifest has new_install_prompt_erase %v; want true, so it asks", update.NewInstallPromptErase)
			}
			update.NewInstallPromptErase = nil
			if a, b := fmt.Sprintf("%+v", flash), fmt.Sprintf("%+v", update); a != b || flash.Name != "llm-bar" || len(flash.Builds) != 1 {
				t.Errorf("the update's manifest is %s; want the Flash station's, %s", b, a)
			}
		})
	}
}

// TestFirmwareTestBuildSaysSo checks a build directory's version against
// the one the bar will say (S2-2; R3.2, R3.5, R13.4; lane flash's review):
// a build with LLMBAR_TEST_HOOKS sends fw "<PROJECT_VER>+test"
// (device/main/CMakeLists.txt), so its manifest and /api/firmware say that,
// never the release's version. A build with LLMBAR_UI_DEMO renders fixtures
// and never links, and a build directory without config/sdkconfig.json
// can't say which it is: both give no manifest, and /api/firmware names why.
func TestFirmwareTestBuildSaysSo(t *testing.T) {
	t.Run("test hooks", func(t *testing.T) {
		v := device.Version() // this llm-bar's version, PROJECT_VER
		dir := buildDirConfig(t, "llm-bar", v, "esp32s3", fmt.Sprintf(fixtureConfig, true, false))
		p := openPage(t, setup.Config{Firmware: dir})
		if a := p.apiFirmware(); a != (setup.FirmwareAnswer{Version: v + "+test", From: dir, LLMBar: v}) {
			t.Errorf("GET /api/firmware: %+v; want version %s+test, as the bar's fw says it", a, v)
		}
		var m manifest
		resp := p.send(http.MethodGet, "/firmware/manifest.json", "", nil)
		if err := json.Unmarshal([]byte(text(resp)), &m); err != nil || m.Version != v+"+test" {
			t.Errorf("GET /firmware/manifest.json: %s %q; want version %s+test", resp.Status, text(resp), v)
		}
	})
	for _, c := range []struct {
		name, config, says string
	}{
		{"the UI demo", fmt.Sprintf(fixtureConfig, false, true), "LLMBAR_UI_DEMO"},
		{"no sdkconfig.json", "", "sdkconfig.json"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := openPage(t, setup.Config{Firmware: buildDirConfig(t, "llm-bar", "0.3.0", "esp32s3", c.config)})
			if resp := p.send(http.MethodGet, "/firmware/manifest.json", "", nil); resp.StatusCode != http.StatusNotFound {
				t.Errorf("GET /firmware/manifest.json: %s; want 404", resp.Status)
			}
			if a := p.apiFirmware(); a.Version != "" || !strings.Contains(a.Problem, c.says) {
				t.Errorf("GET /api/firmware: %+v; want no version, and a problem naming %s", a, c.says)
			}
		})
	}
}
