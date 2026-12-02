// Package skill checks the llm-bar Claude Code skill (R11.4, task 12.2):
// its example pack builds and passes its own tests in a temporary copy of
// the module, and its config reference is what llm-bar check --print-schema
// prints.
package skill

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/config"
)

// registerExample is the copy's registration of the example pack. It's a
// file of its own rather than an edit to cmd/llm-bar/packs.go, so it works
// whatever packs.go holds.
const registerExample = `package main

import "github.com/MaverickHQ/llm-bar/packs/health"

func init() { packRegisters = append(packRegisters, health.Register) }
`

// TestExamplePackBuildsInACopy copies the module to a temp directory, adds
// the example as packs/health and registers it, as SKILL.md tells a builder
// to, then builds everything, vets the pack and runs its tests there, and
// checks the example app with the copy's llm-bar. The copy builds offline,
// from this machine's Go caches.
func TestExamplePackBuildsInACopy(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a copy of the module")
	}
	root := moduleRoot(t)
	caches := goCaches(t) // before HOME moves, since the caches' defaults are under it
	t.Setenv("HOME", t.TempDir())

	cp := t.TempDir()
	copyModule(t, root, cp)
	if err := os.CopyFS(filepath.Join(cp, "packs", "health"), os.DirFS(filepath.Join("_example", "health"))); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cp, "cmd", "llm-bar", "zz_example_pack.go"), []byte(registerExample), 0o644); err != nil {
		t.Fatal(err)
	}
	env := append(caches, "GOPROXY=off", "GOFLAGS=-mod=readonly", "GOWORK=off", "GOTOOLCHAIN=local")
	run(t, cp, env, exec.Command("go", "build", "./..."))
	run(t, cp, env, exec.Command("go", "vet", "./packs/health/"))
	run(t, cp, env, exec.Command("go", "test", "-count=1", "./packs/health/"))

	// The example app is valid, and since its one source is private with
	// llm deny, no source's text may go to the LLM API.
	out := run(t, cp, env, exec.Command("go", "run", "./cmd/llm-bar", "check", "-c", "plugin/skills/llm-bar/_example/app.toml"))
	if want := "Text that may go to the LLM API, by source:\n  (none)\n"; out != want {
		t.Errorf("check on the example app printed %q, want %q", out, want)
	}
}

// TestReferenceIsThePrintedSchema: reference.md is llm-bar check
// --print-schema's output, so the skill's reference can't drift from what
// the loader accepts.
func TestReferenceIsThePrintedSchema(t *testing.T) {
	var want bytes.Buffer
	if err := config.WriteReference(&want); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("reference.md")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Error("plugin/skills/llm-bar/reference.md isn't what llm-bar check --print-schema prints; " +
			"regenerate it with: go run ./cmd/llm-bar check --print-schema > plugin/skills/llm-bar/reference.md")
	}
}

// moduleRoot is the directory of go.mod, from the working directory up.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("no go.mod above the working directory")
		}
		dir = parent
	}
}

// goCaches are GOMODCACHE and GOCACHE as this machine has them, as
// environment entries.
func goCaches(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("go", "env", "GOMODCACHE", "GOCACHE").Output()
	if err != nil {
		t.Fatalf("go env: %v", err)
	}
	v := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(v) != 2 || v[0] == "" || v[1] == "" {
		t.Fatalf("go env GOMODCACHE GOCACHE: %q", out)
	}
	return []string{"GOMODCACHE=" + v[0], "GOCACHE=" + v[1]}
}

// skipDirs aren't copied: git's, the spec, and what builds write (bin is
// where docs/llm-bar.md builds llm-bar). None holds Go the module builds.
// Nor are the firmware's folders, device/*/: only device/'s own files, whose
// version.go embeds CMakeLists.txt beside it for llm-bar --version (phase
// 3's 1.3).
var skipDirs = []string{".git", ".kiro", "bin", "build", "build-emu", "managed_components", ".security-scan", "node_modules"}

// copyModule copies the module's regular files from root to dst.
func copyModule(t *testing.T, root, dst string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if e.IsDir() {
			if path != root && (slices.Contains(skipDirs, e.Name()) || filepath.Dir(rel) == "device") {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		if !e.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// run runs cmd in dir with env added and gives its stdout, or fails the test
// with its output if it fails.
func run(t *testing.T, dir string, env []string, cmd *exec.Cmd) string {
	t.Helper()
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s: %v\n%s%s", strings.Join(cmd.Args, " "), err, stdout.Bytes(), stderr.Bytes())
	}
	return stdout.String()
}
