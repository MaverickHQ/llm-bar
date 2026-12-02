package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestShareFolder checks where llm-bar finds its share folder (S1-1; phase
// 3's 1.5, D47, R13.2), in this order: $LLMBAR_SHARE; else <the binary's
// real path>/../share/llm-bar, found through a symlink to the binary, as
// the archive lays it out; else none. With one, serve and setup take -c from
// its apps/travel-bar/llm-bar.toml: an empty share folder makes each fail on
// that file, by name. With none, -c is required, as before.
func TestShareFolder(t *testing.T) {
	appIn := func(share string) string { return filepath.Join(share, "apps", "travel-bar", "llm-bar.toml") }
	commands := [][]string{{"serve"}, {"setup", "--no-open"}}

	t.Run("LLMBAR_SHARE", func(t *testing.T) {
		share := filepath.Join(t.TempDir(), "share", "llm-bar")
		if err := os.MkdirAll(share, 0o755); err != nil {
			t.Fatal(err)
		}
		for _, args := range commands {
			stderr, code := runAs(t, os.Args[0], []string{"LLMBAR_SHARE=" + share}, args...)
			if code == 0 || !strings.Contains(stderr, appIn(share)) || strings.Contains(stderr, "usage:") {
				t.Errorf("%s with LLMBAR_SHARE=%s: exit %d, stderr %q; want it to fail on %s", args[0], share, code, stderr, appIn(share))
			}
		}
	})

	t.Run("beside the binary, through a symlink", func(t *testing.T) {
		root := t.TempDir()
		dist := filepath.Join(root, "llm-bar-0.3.0-darwin-arm64")
		bin := filepath.Join(dist, "bin", "llm-bar")
		share := filepath.Join(dist, "share", "llm-bar")
		for _, dir := range []string{filepath.Dir(bin), share, filepath.Join(root, "elsewhere")} {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		linkBinary(t, os.Args[0], bin)
		link := filepath.Join(root, "elsewhere", "llm-bar")
		if err := os.Symlink(bin, link); err != nil {
			t.Fatal(err)
		}
		real, err := filepath.EvalSymlinks(share)
		if err != nil {
			t.Fatal(err)
		}
		for _, args := range commands {
			stderr, code := runAs(t, link, nil, args...)
			if code == 0 || !strings.Contains(stderr, appIn(real)) || strings.Contains(stderr, "usage:") {
				t.Errorf("%s run through %s: exit %d, stderr %q; want it to fail on %s", args[0], link, code, stderr, appIn(real))
			}
		}
	})

	t.Run("none", func(t *testing.T) {
		for _, args := range commands {
			stderr, code := runAs(t, os.Args[0], nil, args...)
			if code != 2 || !strings.Contains(stderr, "usage: llm-bar "+args[0]+" -c <app.toml>") {
				t.Errorf("%s with no share folder and no -c: exit %d, stderr %q; want exit 2 and its usage", args[0], code, stderr)
			}
		}
	})
}

// runAs runs bin as llm-bar with args, in an environment without
// LLMBAR_SHARE but for env, and gives its stderr and exit code. It's cut
// off after 20 s.
func runAs(t *testing.T, bin string, env []string, args ...string) (string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "LLMBAR_SHARE=") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(append(cmd.Env, runMainEnv+"=1"), env...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		return stderr.String(), exit.ExitCode()
	case err != nil:
		t.Fatal(err)
	}
	return stderr.String(), 0
}

// linkBinary puts the test binary at dst, as the archive's bin/llm-bar: a
// hard link, or a copy where one can't be made.
func linkBinary(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.Link(src, dst); err == nil {
		return
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		t.Fatal(err)
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
}
