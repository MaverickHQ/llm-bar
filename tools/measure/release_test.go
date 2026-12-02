package measure

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/device"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// archiveName is make dist's archive's name (phase 3's D50): the version is
// PROJECT_VER, as in the binary, the firmware and the manifest (R13.4).
var archiveName = regexp.MustCompile(`^llm-bar-([0-9]+\.[0-9]+\.[0-9]+)-darwin-arm64\.tar\.gz$`)

// DistArchive is LLMBAR_DIST_ARCHIVE, or the one archive make dist wrote in
// dist/, with the version its name gives.
func DistArchive(t testing.TB) (path, version string) {
	t.Helper()
	path = os.Getenv("LLMBAR_DIST_ARCHIVE")
	if path == "" {
		found, _ := filepath.Glob(filepath.Join(RepoDir(), "dist", "llm-bar-*-darwin-arm64.tar.gz"))
		if len(found) != 1 {
			t.Fatalf("want the one archive make dist wrote in dist/, found %q (or set LLMBAR_DIST_ARCHIVE)", found)
		}
		path = found[0]
	}
	m := archiveName.FindStringSubmatch(filepath.Base(path))
	if m == nil {
		t.Fatalf("%s isn't named llm-bar-<version>-darwin-arm64.tar.gz", path)
	}
	return path, m[1]
}

// DistFirmwareDir is LLMBAR_DIST_FIRMWARE, or build/dist-firmware: the
// ESP-IDF build directory make dist built the archive's firmware in, with its
// own sdkconfig from device/'s defaults (tools/dist).
func DistFirmwareDir() string {
	if d := os.Getenv("LLMBAR_DIST_FIRMWARE"); d != "" {
		return d
	}
	return filepath.Join(RepoDir(), "build", "dist-firmware")
}

// archiveFirmware unpacks the archive's share/llm-bar/firmware/ into a temp
// folder, and loads it as the page's Flash station does.
func archiveFirmware(t testing.TB, archive, version string) *setup.Firmware {
	t.Helper()
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("%s: %v", archive, err)
	}
	prefix := "llm-bar-" + version + "-darwin-arm64/share/llm-bar/firmware/"
	dir := t.TempDir()
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatalf("%s: %v", archive, err)
		}
		name, ok := strings.CutPrefix(hdr.Name, prefix)
		if !ok || hdr.Typeflag != tar.TypeReg || name == "" || name != filepath.Base(name) || name == ".." {
			continue // not a file of the firmware folder's own
		}
		out, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = io.Copy(out, tr)
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	fw, err := setup.LoadFirmware(dir)
	if err != nil {
		t.Fatalf("the archive's firmware: %v", err)
	}
	return fw
}

// imageSums is each of fw's images' sha256, by where it goes in flash.
func imageSums(t testing.TB, fw *setup.Firmware) map[int64]string {
	t.Helper()
	sums := map[int64]string{}
	for _, p := range fw.Parts {
		b, err := os.ReadFile(filepath.Join(fw.Dir, p.File))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		sums[p.Offset] = hex.EncodeToString(sum[:])
	}
	return sums
}

// sameImages fails t unless build's images are want's, byte for byte, at the
// same offsets, and gives them as "0x<offset> <name> <sha256>" lines.
func sameImages(t testing.TB, want, build *setup.Firmware) []string {
	t.Helper()
	ws, bs := imageSums(t, want), imageSums(t, build)
	var lines []string
	for _, p := range want.Parts {
		if bs[p.Offset] != ws[p.Offset] {
			t.Fatalf("at 0x%x, %s's image has sha256 %q, the archive's %s %s", p.Offset, build.Dir, bs[p.Offset], p.Name, ws[p.Offset])
		}
		lines = append(lines, "0x"+strconv.FormatInt(p.Offset, 16)+" "+p.Name+" "+ws[p.Offset])
	}
	if len(bs) != len(ws) {
		t.Fatalf("%s flashes %d images, the archive %d", build.Dir, len(bs), len(ws))
	}
	sort.Strings(lines)
	return lines
}

// FlashRelease builds and flashes the release build in dir, make dist's build
// directory, to port with idf.py from PATH: `idf.py -C device -p <port> build
// flash`, with the -B and -D's make dist gave it, so its build step finds
// nothing to do and the images flashed are the archive's. It never erases
// the flash, so NVS survives (ADR 0016). idf.py's output goes to
// OutDir/release-flash.log.
func FlashRelease(t testing.TB, port, dir string) {
	t.Helper()
	Lock(t)
	args := []string{"-C", DeviceDir(), "-B", dir,
		"-D", "SDKCONFIG=" + filepath.Join(dir, "sdkconfig"),
		"-D", "IDF_TARGET=esp32s3",
		"-p", port, "build", "flash"}
	logPath := filepath.Join(OutDir(t), "release-flash.log")
	logf, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logf.Close()
	cmd := exec.Command("idf.py", args...)
	cmd.Stdout, cmd.Stderr = logf, logf
	start := time.Now()
	// The test build is no longer on the bar, so a check after this one
	// flashes it again (phase 3's 9.3 ran before 9.2's checks in one binary).
	flashOnce, flashed = sync.Once{}, ""
	if err := cmd.Run(); err != nil {
		t.Fatalf("idf.py build flash (the release build): %v; see %s", err, logPath)
	}
	t.Logf("idf.py %s took %.0f s; its log is %s", strings.Join(args, " "), time.Since(start).Seconds(), logPath)
}

// anyBoot is main.c's boot line from any build: the version, then the kit's.
const anyBoot = `llm-bar (\S+), lcd349_init: `

// releaseBoot is main.c's boot line from the release build at version, with
// no "+test".
func releaseBoot(version string) string {
	return `llm-bar ` + regexp.QuoteMeta(version) + `, lcd349_init: `
}

// pumpBoot is pump.c's line, in every build, saying how the bar booted.
const pumpBoot = `pump: boot: (un)?paired$`

// bootAnyBuild waits for any build's boot line on s, resetting the board if
// it doesn't come by itself, and returns it; ok is false if none came.
func bootAnyBuild(t testing.TB, s *Serial) (Line, bool) {
	t.Helper()
	if l, ok := s.WaitFor(anyBoot, 15*time.Second); ok {
		return l, true
	}
	s.Reset()
	return s.WaitFor(anyBoot, 30*time.Second)
}

// waitBooted waits for a boot line matching re on s, resetting the board if
// it doesn't come by itself, and returns it, failing t if none came.
func waitBooted(t testing.TB, s *Serial, re string) Line {
	t.Helper()
	if l, ok := s.WaitFor(re, 15*time.Second); ok {
		return l
	}
	s.Reset()
	return s.Wait(re, 30*time.Second)
}

// TestBoardReleaseBuild is phase 3's task 9.1 (R3.5, R13.4): the firmware in
// make dist's archive, built and flashed with idf.py from the build directory
// make dist built it in, never erasing, boots as the release build, and the
// bar says the archive's version in its hello: the prov_hello an unpaired
// bar writes on USB every 2 s, which is what the page's Flash station reads
// from a bar on USB (R3.5). A paired bar writes no prov_hello on USB, and its
// hello goes only to the host it's paired with, so a paired bar is unpaired
// first with the test build's "@T unpair", which forgets the host key in
// llm-bar's own namespace and erases nothing.
func TestBoardReleaseBuild(t *testing.T) {
	Require(t)
	port := Port(t)
	Lock(t)
	archive, version := DistArchive(t)
	if version != device.Version() {
		t.Fatalf("the archive is %s, the binary's version %s (R13.4)", version, device.Version())
	}
	shipped := archiveFirmware(t, archive, version)
	if shipped.Version != version {
		t.Fatalf("the archive's manifest says %s, its name %s (R13.4)", shipped.Version, version)
	}
	dir := DistFirmwareDir()
	built, err := setup.LoadFirmware(dir)
	if err != nil {
		t.Fatalf("make dist's build directory: %v", err)
	}
	if built.Version != version {
		t.Fatalf("make dist's build directory holds %s, not the archive's %s", built.Version, version)
	}
	sameImages(t, shipped, built)

	// What the bar runs now, and whether it's paired. If it says nothing, or
	// is paired, the test build goes on first (idf.py resets the chip into its
	// bootloader itself), and unpairs it.
	s := Open(t, port, "release_before")
	before, seen := bootAnyBuild(t, s)
	var how Line
	if seen {
		how, seen = s.WaitFor(pumpBoot, 30*time.Second)
	}
	t.Logf("before: %q, %q", before.Text, how.Text)
	if !seen || !strings.HasSuffix(how.Text, " unpaired") {
		s.Close()
		FlashTest(t, port)
		s = Open(t, port, "release_unpair")
		BootUnpaired(t, s)
	}
	s.Close()

	FlashRelease(t, port, dir)
	after, err := setup.LoadFirmware(dir)
	if err != nil {
		t.Fatalf("make dist's build directory, after idf.py: %v", err)
	}
	images := sameImages(t, shipped, after) // idf.py's build step changed nothing: it flashed the archive's images

	s = Open(t, port, "release")
	boot := waitBooted(t, s, releaseBoot(version))
	s.Wait(`pump: boot: unpaired$`, 30*time.Second)
	line := s.Wait(`@P \{"t":"prov_hello",`, 10*time.Second)
	_, text, _ := strings.Cut(line.Text, "@P ")
	var hello struct {
		T      string `json:"t"`
		FW     string `json:"fw"`
		PubKey string `json:"pubkey"`
		State  string `json:"state"`
	}
	if err := json.Unmarshal([]byte(text), &hello); err != nil {
		t.Fatalf("the prov_hello %q: %v", text, err)
	}
	if hello.FW != version {
		t.Errorf("the bar's hello says fw %q; want the archive's %s", hello.FW, version)
	}
	if hello.State != "waiting" {
		t.Errorf("the bar's hello says state %q; want waiting, unpaired with no offer", hello.State)
	}
	// The release build has no test hooks: none of its lines is theirs.
	logged, err := os.ReadFile(s.LogPath())
	if err != nil {
		t.Fatal(err)
	}
	if hook := regexp.MustCompile(`testhooks: |@L \d+ `).Find(logged); hook != nil {
		t.Errorf("the release build logged a test hook's line, %q (the serial log is %s)", hook, s.LogPath())
	}
	t.Logf("the archive %s, version %s; its images, flashed:\n%s", filepath.Base(archive), version, strings.Join(images, "\n"))
	t.Logf("the bar booted %q and said %s (the serial log is %s)", boot.Text, text, s.LogPath())
}
