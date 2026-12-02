package e2e

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// Lane flash's 6.4 (S3-5; phase 3's R13.1–R13.4, D50, N5): make dist's
// archive, listed, then unpacked into a temp folder and run as a newcomer
// would, with a PATH of /usr/bin:/bin and a new HOME: no Go, no ESP-IDF, no
// Node and no checkout. It misses Gatekeeper, which phase 4's signing
// handles.
//
// make dist builds the firmware with idf.py unless DIST_FIRMWARE names a
// build directory. This test gives it a fixture build directory, as
// ESP-IDF v5.5.6 writes one, so it runs in make check in seconds; with
// LLMBAR_DIST_IDF=1 it builds the real firmware with idf.py instead, which
// takes minutes and needs ESP-IDF.

// projectVer is device/CMakeLists.txt's version line, the one place the
// version is set (R13.4).
var projectVer = regexp.MustCompile(`(?m)^set\(PROJECT_VER "([^"]+)"\)`)

// distFlasherArgs is flasher_args.json as idf.py v5.5.6 writes it for
// travel-bar's partition table: the phase-2 release build's offsets and
// files, compacted, without its flash_settings (internal/setup's
// firmware_test.go has it verbatim).
const distFlasherArgs = `{
    "write_flash_args" : [ "--flash_mode", "dio", "--flash_size", "16MB", "--flash_freq", "80m" ],
    "flash_files" : {
        "0x0" : "bootloader/bootloader.bin",
        "0x10000" : "llm-bar.bin",
        "0x8000" : "partition_table/partition-table.bin"
    },
    "bootloader" : { "offset" : "0x0", "file" : "bootloader/bootloader.bin", "encrypted" : "false" },
    "app" : { "offset" : "0x10000", "file" : "llm-bar.bin", "encrypted" : "false" },
    "partition-table" : { "offset" : "0x8000", "file" : "partition_table/partition-table.bin", "encrypted" : "false" },
    "extra_esptool_args" : { "after" : "hard_reset", "before" : "default_reset", "stub" : true, "chip" : "esp32s3" }
}
`

// distImage is an ESP-IDF image for the ESP32-S3 (esp_image_header_t: the
// magic 0xE9 and chip ID 9), with one segment holding payload, so the
// archive passes tools/release/verify's checks of its images too.
func distImage(payload []byte) []byte {
	h := make([]byte, 24)
	h[0], h[1], h[2] = 0xE9, 1, 2 // the magic, one segment, DIO
	binary.LittleEndian.PutUint16(h[12:], 0x0009)
	seg := make([]byte, 8)
	binary.LittleEndian.PutUint32(seg[4:], uint32(len(payload)))
	return append(append(h, seg...), payload...)
}

// distApp is llm-bar's app image at version: its description
// (esp_app_desc_t, at the start of its first segment) says the project and
// PROJECT_VER, as ESP-IDF writes it.
func distApp(version string) []byte {
	desc := make([]byte, 256)
	binary.LittleEndian.PutUint32(desc, 0xABCD5432)
	copy(desc[16:48], version)
	copy(desc[48:80], "llm-bar")
	return distImage(append(desc, "fixture llm-bar app"...))
}

// distImages are the fixture build's images at version, by their place in
// it.
func distImages(version string) map[string]string {
	table := bytes.Repeat([]byte{0xFF}, 0xC00)
	copy(table, "\xaa\x50fixture partition table")
	return map[string]string{
		"bootloader/bootloader.bin":           string(distImage([]byte("fixture bootloader"))),
		"partition_table/partition-table.bin": string(table),
		"llm-bar.bin":                         string(distApp(version)),
	}
}

// distBuildDir writes a fixture ESP-IDF build directory of llm-bar for the
// esp32s3 at version, and gives its path.
func distBuildDir(t *testing.T, version string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "build")
	files := map[string]string{
		"flasher_args.json": distFlasherArgs,
		"project_description.json": fmt.Sprintf(`{"version": "1.3", "project_name": "llm-bar", "project_version": %q, `+
			`"target": "esp32s3", "app_bin": "llm-bar.bin", "idf_ver": "v5.5.6"}`, version),
		// A release build's options (device/main/Kconfig.projbuild).
		"config/sdkconfig.json": `{"IDF_TARGET": "esp32s3", "LLMBAR_TEST_HOOKS": false, "LLMBAR_UI_DEMO": false}`,
	}
	for name, content := range distImages(version) {
		files[name] = content
	}
	for name, content := range files {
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

// makeDist runs make dist from the module's root into out, with the
// firmware's build directory firmware ("" to build it with idf.py), as the
// owner does, and gives the archive's path for version. It runs with the
// owner's HOME (emu_rig_test.go's ownerHome), not the tests' temp one, so go
// finds its module and build caches and idf.py its tools.
func makeDist(t *testing.T, out, firmware, version string) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"-C", root, "dist", "DIST_OUT=" + out}
	if firmware != "" {
		args = append(args, "DIST_FIRMWARE="+firmware)
	}
	cmd := exec.Command("make", args...)
	cmd.Env = ownerEnv()
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("make dist: %v\n%s", err, output)
	}
	t.Logf("make dist:\n%s", output)
	return filepath.Join(out, "llm-bar-"+version+"-darwin-arm64.tar.gz")
}

// ownerEnv is the tests' environment with the owner's HOME, not the temp
// one, and without a parent make's flags and jobserver.
func ownerEnv() []string {
	env := []string{"HOME=" + ownerHome}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if !slices.Contains([]string{"HOME", "MAKEFLAGS", "MFLAGS", "MAKELEVEL"}, name) {
			env = append(env, kv)
		}
	}
	return env
}

// distInputs are what make dist reads beside the Go sources, from the
// module's root. TestArchive stats them, with the Go sources (statSources),
// so go test runs it again when one changes: it can't see what make reads.
var distInputs = []string{
	"Makefile", "LICENSE", "THIRD_PARTY.md", "apps/travel-bar/llm-bar.toml", "apps/travel-bar/models.toml",
	"device/CMakeLists.txt", "device/version.go", "device/partitions.csv",
}

// TestArchive is S3-5: make dist's archive holds R13.1's layout and nothing
// else, says one version everywhere (R13.4), and works from where it's
// unpacked with nothing but /usr/bin:/bin on the PATH and a new HOME (N5):
// doctor finds the app and the firmware in the share folder beside the
// binary, and setup serves the firmware's manifest.
func TestArchive(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skipf("the archive is for darwin/arm64, and this is %s/%s: its binary can't run here", runtime.GOOS, runtime.GOARCH)
	}
	idf := os.Getenv("LLMBAR_DIST_IDF") == "1"
	trackSources.Do(statSources)
	for _, f := range distInputs {
		os.Stat(filepath.Join("..", filepath.FromSlash(f)))
	}
	if idf {
		// The firmware's sources too, which statSources skips, so a change
		// to them builds the firmware again rather than keeping a pass.
		filepath.WalkDir(filepath.Join("..", "device"), func(path string, d os.DirEntry, err error) error {
			switch {
			case err != nil:
				return nil
			case d.IsDir() && (strings.HasPrefix(d.Name(), "build") || d.Name() == "managed_components"):
				return filepath.SkipDir
			case !d.IsDir():
				os.Stat(path)
			}
			return nil
		})
	}
	cmake, err := os.ReadFile(filepath.Join("..", "device", "CMakeLists.txt"))
	if err != nil {
		t.Fatal(err)
	}
	m := projectVer.FindSubmatch(cmake)
	if m == nil {
		t.Fatal("device/CMakeLists.txt sets no PROJECT_VER")
	}
	version := string(m[1])
	firmware := ""
	if !idf {
		firmware = distBuildDir(t, version)
	}
	out := t.TempDir()
	archive := makeDist(t, out, firmware, version)
	top := "llm-bar-" + version + "-darwin-arm64/"

	t.Run("its sha256", func(t *testing.T) {
		b, err := os.ReadFile(archive)
		if err != nil {
			t.Fatalf("the archive %s: %v", filepath.Base(archive), err)
		}
		sum := sha256.Sum256(b)
		want := hex.EncodeToString(sum[:]) + "  " + filepath.Base(archive) + "\n"
		if got, err := os.ReadFile(archive + ".sha256"); err != nil || string(got) != want {
			t.Errorf("%s.sha256 is %q (%v); want %q", filepath.Base(archive), got, err, want)
		}
		// A download, for anyone to read, as its sha256 is.
		for _, f := range []string{archive, archive + ".sha256"} {
			if info, err := os.Stat(f); err != nil || info.Mode().Perm() != 0o644 {
				t.Errorf("%s: %v, %v; want mode 0644", filepath.Base(f), info.Mode(), err)
			}
		}
	})

	t.Run("its layout", func(t *testing.T) {
		list, err := exec.Command("/usr/bin/tar", "-tzf", archive).Output()
		if err != nil {
			t.Fatalf("tar -tzf %s: %v", archive, err)
		}
		want := []string{
			"bin/llm-bar",
			"share/llm-bar/apps/travel-bar/llm-bar.toml",
			"share/llm-bar/apps/travel-bar/models.toml",
			"share/llm-bar/firmware/manifest.json",
			"share/llm-bar/firmware/bootloader.bin",
			"share/llm-bar/firmware/partition-table.bin",
			"share/llm-bar/firmware/llm-bar.bin",
			"LICENSE",
			"THIRD_PARTY.md",
		}
		licences, err := os.ReadDir(filepath.Join("..", "licenses"))
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range licences {
			// What licenses/ ships: not a .DS_Store or an editor's file.
			if !strings.HasPrefix(l.Name(), ".") {
				want = append(want, "licenses/"+l.Name())
			}
			os.Stat(filepath.Join("..", "licenses", l.Name()))
		}
		var files []string
		for _, entry := range strings.Split(strings.TrimSpace(string(list)), "\n") {
			if !strings.HasPrefix(entry, top) {
				t.Errorf("%s is outside %s", entry, top)
				continue
			}
			if strings.HasPrefix(path.Base(entry), ".") {
				t.Errorf("the archive holds the hidden %s", entry)
			}
			if rest := strings.TrimPrefix(entry, top); rest != "" && !strings.HasSuffix(rest, "/") {
				files = append(files, rest)
			}
		}
		slices.Sort(want)
		slices.Sort(files)
		if !slices.Equal(files, want) {
			t.Errorf("the archive's files are\n  %s\nwant R13.1's\n  %s", strings.Join(files, "\n  "), strings.Join(want, "\n  "))
		}
	})

	// The phase gate's check of make dist's archive (phase 4's 5.2): the
	// release's checks of its layout, binary, app, firmware and licences, so
	// the archive make dist writes and the one tools/release/pack writes stay
	// one layout.
	t.Run("verify --archive-only, as the phase gate runs it", func(t *testing.T) {
		root, err := filepath.Abs("..")
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("go", "run", "./tools/release/verify", "--archive-only", out)
		cmd.Dir = root
		cmd.Env = ownerEnv()
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("verify --archive-only: %v\n%s", err, output)
		}
	})

	// Unpacked into a temp folder, as a newcomer does with the download.
	unpacked := t.TempDir()
	if output, err := exec.Command("/usr/bin/tar", "-xzf", archive, "-C", unpacked).CombinedOutput(); err != nil {
		t.Fatalf("tar -xzf: %v\n%s", err, output)
	}
	dist := filepath.Join(unpacked, top)
	bin := filepath.Join(dist, "bin", "llm-bar")
	bare := func(home string) []string { return []string{"PATH=/usr/bin:/bin", "HOME=" + home} }

	t.Run("one version", func(t *testing.T) {
		cmd := exec.Command(bin, "--version")
		cmd.Env = bare(t.TempDir())
		got, err := cmd.Output()
		if err != nil || !strings.Contains(string(got), version) {
			t.Errorf("bin/llm-bar --version: %q, %v; want %s", got, err, version)
		}
		var manifest struct {
			Name, Version string
		}
		b, err := os.ReadFile(filepath.Join(dist, "share", "llm-bar", "firmware", "manifest.json"))
		if err != nil || json.Unmarshal(b, &manifest) != nil || manifest.Name != "llm-bar" || manifest.Version != version {
			t.Errorf("the archive's manifest.json: %q, %v; want llm-bar %s", b, err, version)
		}
	})

	// The firmware it ships is the build's: each image byte for byte, under
	// the name the page serves it by, at the offset flasher_args.json gives
	// it (the bootloader at 0x0, the partition table at 0x8000, and the app
	// at 0x10000, device/partitions.csv's factory app). Lane flash's lane
	// review: nothing else checks the images' bytes or offsets, since setup,
	// run bare, compares what it serves with the archive's own files.
	t.Run("its firmware, as built", func(t *testing.T) {
		build := firmware
		if idf {
			build = filepath.Join("..", "build", "dist-firmware")
		}
		want := map[string]struct {
			offset int
			image  string // its place in the build directory
		}{
			"bootloader.bin":      {0x0, "bootloader/bootloader.bin"},
			"partition-table.bin": {0x8000, "partition_table/partition-table.bin"},
			"llm-bar.bin":         {0x10000, "llm-bar.bin"},
		}
		shipped := filepath.Join(dist, "share", "llm-bar", "firmware")
		var manifest struct {
			Builds []struct {
				ChipFamily string
				Parts      []struct {
					Path   string
					Offset int
				}
			}
		}
		b, err := os.ReadFile(filepath.Join(shipped, "manifest.json"))
		if err != nil || json.Unmarshal(b, &manifest) != nil || len(manifest.Builds) != 1 || manifest.Builds[0].ChipFamily != "ESP32-S3" {
			t.Fatalf("the archive's manifest.json: %q, %v; want one build, for the ESP32-S3", b, err)
		}
		parts := manifest.Builds[0].Parts
		if len(parts) != len(want) {
			t.Errorf("the archive's manifest names %+v; want the build's %d images", parts, len(want))
		}
		for _, p := range parts {
			w, ok := want[p.Path]
			if !ok {
				t.Errorf("the archive's manifest names %q; want only the build's images", p.Path)
				continue
			}
			if p.Offset != w.offset {
				t.Errorf("the archive's manifest puts %s at %#x; want %#x", p.Path, p.Offset, w.offset)
			}
			got, gotErr := os.ReadFile(filepath.Join(shipped, p.Path))
			built, builtErr := os.ReadFile(filepath.Join(build, filepath.FromSlash(w.image)))
			if gotErr != nil || builtErr != nil || !bytes.Equal(got, built) {
				t.Errorf("the archive's %s: %d bytes (%v); want the build's %s, %d bytes (%v)", p.Path, len(got), gotErr, w.image, len(built), builtErr)
			}
		}
	})

	t.Run("doctor, run bare", func(t *testing.T) {
		cmd := exec.Command(bin, "doctor", "--json")
		cmd.Env = bare(t.TempDir())
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		ran := cmd.Run()
		// The foundation's stub, until lane mac's doctor is merged beside
		// this lane's archive (design §Lanes: lane flash depends on the
		// foundation alone).
		if strings.Contains(stderr.String(), "doctor: not built yet") {
			t.Skipf("this branch's doctor is the foundation's stub (%q): it's checked once lane mac's doctor is merged", strings.TrimSpace(stderr.String()))
		}
		var report struct {
			Checks []struct {
				ID, Detail string
				OK         bool
			}
		}
		if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
			t.Fatalf("doctor --json (%v): %q, stderr %q: %v", ran, stdout.String(), stderr.String(), err)
		}
		app := filepath.Join("share", "llm-bar", "apps", "travel-bar", "llm-bar.toml")
		fw := filepath.Join("share", "llm-bar", "firmware")
		// The design's ids have no check of the shipped firmware with no bar
		// paired (bar:<name>, firmware:<name> are per bar): so an ok check
		// must name the firmware's folder in the share folder, not just a
		// version. If lane mac's doctor has none, the merge stage settles it
		// (6.4's run log).
		var foundApp, foundFirmware bool
		for _, c := range report.Checks {
			if c.ID == "app" && c.OK && strings.Contains(c.Detail, app) {
				foundApp = true
			}
			if c.OK && strings.Contains(c.Detail, fw) {
				foundFirmware = true
			}
		}
		if !foundApp || !foundFirmware {
			t.Errorf("doctor --json: %s; want the app check ok at %s, and an ok check naming the firmware in %s", stdout.String(), app, fw)
		}
	})

	t.Run("setup, run bare", func(t *testing.T) {
		cmd := exec.Command(bin, "setup", "--no-open")
		cmd.Env = bare(t.TempDir())
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		stdout, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			cmd.Process.Kill()
			cmd.Wait()
		})
		lines := make(chan string, 1)
		go func() {
			sc := bufio.NewScanner(stdout)
			if sc.Scan() {
				lines <- sc.Text()
			}
			close(lines)
			io.Copy(io.Discard, stdout)
		}()
		var address string
		select {
		case address = <-lines:
		case <-time.After(10 * time.Second):
		}
		u, err := url.Parse(address)
		if address == "" || err != nil || u.Query().Get("t") == "" {
			t.Fatalf("setup --no-open printed %q, stderr %q; want the page's address", address, stderr.String())
		}
		client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Get(address)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		var cookie *http.Cookie
		for _, c := range resp.Cookies() {
			cookie = c
		}
		if cookie == nil {
			t.Fatalf("spending the token: %s, no cookie", resp.Status)
		}
		get := func(path string) []byte {
			t.Helper()
			req, err := http.NewRequest(http.MethodGet, "http://"+u.Host+path, nil)
			if err != nil {
				t.Fatal(err)
			}
			req.AddCookie(cookie)
			resp, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			b, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("GET %s: %s %q; want 200", path, resp.Status, b)
			}
			return b
		}
		for _, path := range []string{"/firmware/manifest.json", "/firmware/update.json"} {
			var manifest struct {
				Name, Version string
				Builds        []struct {
					ChipFamily string
					Parts      []struct{ Path string }
				}
			}
			if err := json.Unmarshal(get(path), &manifest); err != nil || manifest.Name != "llm-bar" || manifest.Version != version || len(manifest.Builds) != 1 {
				t.Fatalf("GET %s: %+v, %v; want llm-bar %s, one build", path, manifest, err, version)
			}
			for _, part := range manifest.Builds[0].Parts {
				want, err := os.ReadFile(filepath.Join(dist, "share", "llm-bar", "firmware", part.Path))
				if err != nil || !bytes.Equal(get("/firmware/"+part.Path), want) {
					t.Errorf("GET /firmware/%s: not the archive's %s (%v)", part.Path, part.Path, err)
				}
			}
		}
	})
}
