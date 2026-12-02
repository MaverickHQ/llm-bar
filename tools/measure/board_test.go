package measure

import (
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// Require skips t unless LLMBAR_BOARD=1. With it, it fails t unless both
// LLMBAR_SERVE_BIN and LLMBAR_MEASURE_OUT are set, naming each that isn't:
// neither has a default (phase 4's D72), since a default would name one Mac's
// own folders.
func Require(t testing.TB) {
	t.Helper()
	if os.Getenv("LLMBAR_BOARD") != "1" {
		t.Skip("a board check: set LLMBAR_BOARD=1, with the board on USB")
	}
	if unset := unsetPaths(); unset != "" {
		t.Fatalf("a board check needs %s set: LLMBAR_SERVE_BIN, the fixed llm-bar binary the firewall allows (serveSHA256 pins it), and LLMBAR_MEASURE_OUT, a folder outside the repository for the checks' builds and logs", unset)
	}
}

// unsetPaths names those of LLMBAR_SERVE_BIN and LLMBAR_MEASURE_OUT that
// aren't set, joined with "and", or "" when both are.
func unsetPaths() string {
	var unset []string
	for _, v := range []string{"LLMBAR_SERVE_BIN", "LLMBAR_MEASURE_OUT"} {
		if os.Getenv(v) == "" {
			unset = append(unset, v)
		}
	}
	return strings.Join(unset, " and ")
}

// RepoDir is the repository's root.
func RepoDir() string {
	_, file, _, _ := runtime.Caller(0)
	return filepath.Join(filepath.Dir(file), "..", "..")
}

// DeviceDir is the firmware's project, device/.
func DeviceDir() string { return filepath.Join(RepoDir(), "device") }

// OutDir is where builds, logs and results go: LLMBAR_MEASURE_OUT, a folder
// outside the repository, which has no default (phase 4's D72).
func OutDir(t testing.TB) string {
	t.Helper()
	dir := os.Getenv("LLMBAR_MEASURE_OUT")
	if dir == "" {
		t.Fatal("LLMBAR_MEASURE_OUT isn't set: name a folder outside the repository for the board checks' builds and logs")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// Port is LLMBAR_BOARD_PORT, or the only /dev/cu.usbmodem*.
func Port(t testing.TB) string {
	t.Helper()
	if p := os.Getenv("LLMBAR_BOARD_PORT"); p != "" {
		return p
	}
	ports, _ := filepath.Glob("/dev/cu.usbmodem*")
	if len(ports) != 1 {
		t.Fatalf("want the board on USB as the only /dev/cu.usbmodem*, found %q (or set LLMBAR_BOARD_PORT)", ports)
	}
	return ports[0]
}

var (
	lockOnce sync.Once
	lockErr  error // why the lock wasn't taken, for every caller, not just the first
)

// lockWait is how long Lock waits for another holder of the board lock.
const lockWait = 10 * time.Minute

// Lock holds the board lock until the test binary exits, unless the caller
// holds it (LCD349_BOARD_LOCK_HELD=1).
func Lock(t testing.TB) {
	t.Helper()
	if os.Getenv("LCD349_BOARD_LOCK_HELD") == "1" {
		return
	}
	lockOnce.Do(func() { lockErr = takeLock() })
	if lockErr != nil {
		t.Fatalf("the board lock: %v", lockErr)
	}
}

// takeLock takes ~/.lcd349-board.lock, waiting up to lockWait, and leaves its
// file open: the lock lasts as long as the file does. Nothing keeps the
// *os.File reachable after this returns, so a GC can close it and drop the
// lock (lane board's review, finding 3, in runlog/board.md).
func takeLock() error {
	home, _ := os.UserHomeDir()
	f, err := os.OpenFile(filepath.Join(home, ".lcd349-board.lock"), os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	for deadline := time.Now().Add(lockWait); ; time.Sleep(2 * time.Second) {
		if err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("another process held it for %v", lockWait)
		}
	}
	f.Truncate(0)
	f.WriteAt([]byte(fmt.Sprintf("llm-bar tools/measure pid %d, since %s\n", os.Getpid(), time.Now().Format(time.RFC3339))), 0)
	return nil
}

var (
	flashOnce sync.Once
	flashed   string // the ELF, once flashed
)

// FlashTest builds the test build (sdkconfig.test: the test hooks) into
// buildDir and flashes it to port, with idf.py from PATH, once per
// test binary: the checks after the first run on what it flashed. It never
// erases the flash, so NVS, and the bar's pairing in it, survives (R9.9,
// ADR 0016's decision 8). It returns the ELF's path; idf.py's output goes to
// buildDir's name with .log. The sdkconfig is made afresh from the firmware's
// defaults, so a check never runs a configuration the repository doesn't
// have.
func FlashTest(t testing.TB, port string) string {
	t.Helper()
	flashOnce.Do(func() { flashed = flashTest(t, port) })
	if flashed == "" {
		t.Fatal("the test build wasn't flashed (an earlier check failed to)")
	}
	return flashed
}

// buildDir is the test build's directory under OutDir: build-test, then
// the first 8 hex digits of the firmware project's path's sha256. CMake
// refuses a build directory made from another source tree, and phase 2's
// checks run from lane worktrees as well as the main checkout (task 10.1's
// first run stopped on phase 1's build-test, made from the main checkout's
// device/), so each tree has its own.
func buildDir(t testing.TB) string {
	t.Helper()
	dev, err := filepath.Abs(DeviceDir())
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(filepath.Clean(dev)))
	return filepath.Join(OutDir(t), "build-test-"+hex.EncodeToString(sum[:4]))
}

func flashTest(t testing.TB, port string) string {
	t.Helper()
	Lock(t)
	bdir := buildDir(t)
	if err := os.Remove(filepath.Join(bdir, "sdkconfig")); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	_, self, _, _ := runtime.Caller(0)
	defaults := filepath.Join(DeviceDir(), "sdkconfig.defaults") + ";" + filepath.Join(filepath.Dir(self), "sdkconfig.test")
	args := []string{"-C", DeviceDir(), "-B", bdir,
		"-D", "SDKCONFIG=" + filepath.Join(bdir, "sdkconfig"),
		"-D", "SDKCONFIG_DEFAULTS=" + defaults,
		"-D", "IDF_TARGET=esp32s3",
		"-p", port, "build", "flash"}
	logPath := bdir + ".log"
	logf, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	defer logf.Close()
	cmd := exec.Command("idf.py", args...)
	cmd.Stdout, cmd.Stderr = logf, logf
	start := time.Now()
	if err := cmd.Run(); err != nil {
		t.Fatalf("idf.py build flash (the test build): %v; see %s", err, logPath)
	}
	t.Logf("idf.py build flash (the test build) took %.0f s; its log is %s", time.Since(start).Seconds(), logPath)
	return filepath.Join(bdir, "llm-bar.elf")
}

// HasSymbol reports whether the ELF at path defines the symbol name.
func HasSymbol(t testing.TB, path, name string) bool {
	t.Helper()
	f, err := elf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	syms, err := f.Symbols()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range syms {
		if s.Name == name && s.Section != elf.SHN_UNDEF {
			return true
		}
	}
	return false
}

// fwVersion is the version a test build reports: device/CMakeLists.txt's
// PROJECT_VER with "+test" (device/main/CMakeLists.txt).
func fwVersion(t testing.TB) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(DeviceDir(), "CMakeLists.txt"))
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^set\(PROJECT_VER "([0-9]+\.[0-9]+\.[0-9]+)"\)`).FindSubmatch(data)
	if m == nil {
		t.Fatal(`device/CMakeLists.txt has no set(PROJECT_VER "x.y.z")`)
	}
	return string(m[1]) + "+test"
}
