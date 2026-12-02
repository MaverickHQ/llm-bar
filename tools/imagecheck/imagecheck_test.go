package main

import (
	"bytes"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// runMainEnv makes the test binary run imagecheck itself, so the tests run
// it as a process (seam S1-1).
const runMainEnv = "LLMBAR_TEST_RUN_MAIN"

func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main()
		os.Exit(0)
	}
	home, err := os.MkdirTemp("", "lb")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home) // R13.2
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// imagecheck runs the program on args and gives its stdout and exit code.
func imagecheck(t *testing.T, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return out.String(), exit.ExitCode()
	case err != nil:
		t.Fatal(err)
	}
	return out.String(), 0
}

// image writes a stand-in firmware image: random bytes with planted in the
// middle, if it's not "".
func image(t *testing.T, name, planted string) string {
	t.Helper()
	b := make([]byte, 64<<10)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}
	if planted != "" {
		copy(b[len(b)/2:], "\x00"+planted+"\x00")
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestAppImageLeavesHeadroom (S1-1, B4): the app image, llm-bar.bin, must
// leave at least 32 KiB of its factory partition free, read from the
// partition table -partitions names, or the gate fails before the image
// outgrows the partition. With a factory partition of 0x20000 (128 KiB), an
// image of 96 KiB passes, and one of 96 KiB + 1 byte fails, naming the
// bytes free.
func TestAppImageLeavesHeadroom(t *testing.T) {
	dir := t.TempDir()
	csv := filepath.Join(dir, "partitions.csv")
	table := "# Name, Type, SubType, Offset, Size, Flags\nnvs, data, nvs, 0x9000, 0x6000,\nfactory, app, factory, 0x10000, 0x20000,\n"
	if err := os.WriteFile(csv, []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		size int
		code int
	}{{96 << 10, 0}, {96<<10 + 1, 1}} {
		bin := filepath.Join(t.TempDir(), "llm-bar.bin")
		if err := os.WriteFile(bin, make([]byte, c.size), 0o600); err != nil {
			t.Fatal(err)
		}
		out, code := imagecheck(t, "-partitions", csv, bin)
		if code != c.code {
			t.Errorf("an image of %d bytes in a 131072-byte partition: exit %d, output %q; want %d", c.size, code, out, c.code)
		}
		if c.code == 1 && !strings.Contains(out, "32767 bytes free") {
			t.Errorf("output %q doesn't say 32767 bytes free", out)
		}
	}
}

// TestImageHasNoCredentials (S1-1, N6): imagecheck finds a planted Anthropic
// key and a planted TfL app_key, as `strings` on the image would, exits 1,
// and never prints the secret. It passes a clean image, and then the
// firmware's own images in device/build, if there are any.
func TestImageHasNoCredentials(t *testing.T) {
	const key = "sk-ant-api03-PLANTEDPLANTEDPLANTED"
	for _, planted := range []string{key, "app_key=PLANTEDPLANTED"} {
		out, code := imagecheck(t, image(t, "app.bin", planted))
		if code != 1 || !strings.Contains(out, "app.bin") {
			t.Errorf("planted %q: exit %d, output %q; want exit 1 naming app.bin", planted, code, out)
		}
		if strings.Contains(out, "PLANTED") {
			t.Errorf("imagecheck printed the planted secret: %q", out)
		}
	}
	if out, code := imagecheck(t, image(t, "clean.bin", "")); code != 0 {
		t.Errorf("a clean image: exit %d, output %q; want exit 0", code, out)
	}

	built, _ := filepath.Glob(filepath.Join("..", "..", "device", "build", "*.bin"))
	if len(built) == 0 {
		t.Log("no device/build/*.bin to check: build the firmware first")
		return
	}
	if out, code := imagecheck(t, built...); code != 0 {
		t.Errorf("the firmware's images: exit %d:\n%s", code, out)
	}
}
