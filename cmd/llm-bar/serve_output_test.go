package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// outputAt makes a regular file of mode perm in a temp folder, open for
// writing as serve's output would be, and closed when the test ends.
func outputAt(t *testing.T, perm os.FileMode) *os.File {
	t.Helper()
	path := filepath.Join(t.TempDir(), "llm-bar.log")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	// Set after the open, so the test's umask doesn't change it.
	if err := os.Chmod(path, perm); err != nil {
		t.Fatal(err)
	}
	return f
}

// modeOf is the permission bits of the file at path.
func modeOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// TestPrivateOutputFile (S6-7, R6.1, O-58): serve's output is a regular
// file that its group or others can read, as Homebrew's service log is,
// created 0644. privateOutput makes it 0600, the spec's mode, through the
// open file; a file that's 0640 is made 0600 too, and one already 0600 is
// left as it is. Files that only others have any permission on, 0604 and
// 0602, are made 0600 too (R6.1's "or others", D83's 0o077 mask): a check
// of the group's bits alone, or of read bits alone, would leave them.
func TestPrivateOutputFile(t *testing.T) {
	for _, perm := range []os.FileMode{0o644, 0o640, 0o600, 0o604, 0o602} {
		f := outputAt(t, perm)
		if err := privateOutput("standard output", f); err != nil {
			t.Errorf("privateOutput on a %#o file: %v; want no error", perm, err)
		}
		if got := modeOf(t, f.Name()); got != 0o600 {
			t.Errorf("privateOutput on a %#o file left it %#o; want 0600", perm, got)
		}
	}
}

// TestPrivateOutputPipe (S6-7, R6.1): serve's output is a pipe, as it is
// under a test or `llm-bar serve | tee`. privateOutput leaves it alone, its
// mode as it was, with no error.
func TestPrivateOutputPipe(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	defer w.Close()
	before, err := w.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if err := privateOutput("standard error", w); err != nil {
		t.Errorf("privateOutput on a pipe: %v; want no error", err)
	}
	after, err := w.Stat()
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode() != before.Mode() {
		t.Errorf("privateOutput on a pipe changed its mode from %v to %v; want it left alone", before.Mode(), after.Mode())
	}
}

// chmodRefused is serve's output as a regular file whose mode can't be
// changed, as one another user owns: writes and Stat reach the file, and
// Chmod fails.
type chmodRefused struct{ *os.File }

func (chmodRefused) Chmod(os.FileMode) error {
	return &os.PathError{Op: "chmod", Path: "llm-bar.log", Err: syscall.EPERM}
}

// inProcess is serve run in this test's process by runServeUntil.
type inProcess struct {
	cancel context.CancelFunc
	code   chan int
}

// serveInProcess runs `llm-bar serve args…` in this process, with c's
// writers, until stop. It doesn't wait for serve to listen.
func serveInProcess(t *testing.T, c *cli, args ...string) *inProcess {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &inProcess{cancel: cancel, code: make(chan int, 1)}
	go func() { s.code <- runServeUntil(ctx, c, args) }()
	t.Cleanup(func() { s.stop(t) })
	return s
}

// stop ends serve and gives its exit code, failing the test if it hasn't
// returned within 5 s.
func (s *inProcess) stop(t *testing.T) int {
	t.Helper()
	s.cancel()
	select {
	case code := <-s.code:
		s.code <- code // for a later stop
		return code
	case <-time.After(5 * time.Second):
		t.Fatal("serve didn't return within 5 s of its context's end")
		return -1
	}
}

// waitListening waits up to 10 s for log() to hold serve's listening line,
// failing the test if serve returns first or the line doesn't come.
func (s *inProcess) waitListening(t *testing.T, log func() string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !listeningLine.MatchString(log()) {
		select {
		case code := <-s.code:
			s.code <- code
			t.Fatalf("serve returned %d before it listened:\n%s", code, log())
		case <-time.After(5 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("serve didn't listen within 10 s:\n%s", log())
		}
	}
}

// TestPrivateOutputChmodFails (S6-7, R6.2): serve's output is a 0644 file
// whose mode can't be changed. privateOutput's error names the stream
// ("standard output"); serve, started with it as its standard output, logs
// one warning naming the stream, and goes on: it listens, and exits 0 when
// it's stopped.
func TestPrivateOutputChmodFails(t *testing.T) {
	refused := chmodRefused{outputAt(t, 0o644)}
	err := privateOutput("standard output", refused)
	if err == nil || !strings.Contains(err.Error(), "standard output") {
		t.Errorf("privateOutput on a file whose Chmod fails: %v; want an error naming standard output", err)
	}

	shortHome(t)
	app := writeApp(t, serveApp)
	stderr := &lockedBuf{}
	s := serveInProcess(t, &cli{stdin: strings.NewReader(""), stdout: refused, stderr: stderr}, "-c", app)
	s.waitListening(t, stderr.String)
	if code := s.stop(t); code != 0 {
		t.Errorf("serve, stopped, returned %d; want 0", code)
	}
	var warned []string
	for line := range strings.Lines(stderr.String()) {
		if strings.Contains(line, "standard output") {
			warned = append(warned, line)
		}
	}
	if len(warned) != 1 || !strings.Contains(warned[0], "level=WARN") {
		t.Errorf("serve with a standard output whose Chmod fails logged:\n%s\nwant one warning (level=WARN) naming standard output", stderr)
	}
}

// TestServePrivatisesBeforeFirstLine (S6-7, R6.1, D83): serve's standard
// output and standard error are one 0644 file (*os.File), as launchd gives
// them when Homebrew's service starts it. serve, in this process, makes it
// 0600 before its first line: the test reads the file until the line is
// there, and the mode it then finds is 0600. privateOutput acts on the
// cli's writers, not on os.Stdout, which here is the test's. A usage
// error's line, serve's only one, comes after it too.
func TestServePrivatisesBeforeFirstLine(t *testing.T) {
	t.Run("started", func(t *testing.T) {
		shortHome(t)
		app := writeApp(t, serveApp)
		f := outputAt(t, 0o644)
		s := serveInProcess(t, &cli{stdin: strings.NewReader(""), stdout: f, stderr: f}, "-c", app)
		deadline := time.Now().Add(10 * time.Second)
		for {
			b, err := os.ReadFile(f.Name())
			if err != nil {
				t.Fatal(err)
			}
			if first, _, ok := strings.Cut(string(b), "\n"); ok {
				// The mode now: the line was there before it was read.
				if got := modeOf(t, f.Name()); got != 0o600 {
					t.Fatalf("serve's log was %#o when its first line, %q, was there; want 0600", got, first)
				}
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("serve wrote no line within 10 s")
			}
			time.Sleep(50 * time.Microsecond)
		}
		s.waitListening(t, func() string {
			b, _ := os.ReadFile(f.Name())
			return string(b)
		})
		if code := s.stop(t); code != 0 {
			t.Errorf("serve, stopped, returned %d; want 0", code)
		}
		if got := modeOf(t, f.Name()); got != 0o600 {
			t.Errorf("serve's log is %#o after serve; want 0600", got)
		}
	})
	t.Run("a usage error", func(t *testing.T) {
		f := outputAt(t, 0o644)
		code := runServeUntil(context.Background(), &cli{stdin: strings.NewReader(""), stdout: f, stderr: f}, []string{"--no-such-flag"})
		b, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		if code != 2 || !strings.Contains(string(b), "no-such-flag") {
			t.Fatalf("serve --no-such-flag: exit %d, log %q; want exit 2 and a line naming the flag", code, b)
		}
		if got := modeOf(t, f.Name()); got != 0o600 {
			t.Errorf("serve's log is %#o after its usage error's line; want 0600", got)
		}
	})
}
