package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Phase 4's 5.7 (S4-3, R7.2, N5, D62): make dist and the release workflow
// build llm-bar one way, and that way gives the same binary wherever the
// tree is.

// releaseYML is the release workflow, from this package.
var releaseYML = filepath.Join("..", "..", ".github", "workflows", "release.yml")

// The flags D62 gives the host build: no cgo, no paths, no VCS stamp, no
// build ID, no symbol table or DWARF, and no -X (llm-bar's version is
// embedded from device/CMakeLists.txt).
var d62Flags = []string{"-trimpath", "-buildvcs=false", "-ldflags", "-buildid= -s -w"}

// shellWords splits a command line into its words, as sh would for plain
// words and double-quoted ones.
func shellWords(line string) []string {
	var words []string
	for _, m := range regexp.MustCompile(`"([^"]*)"|(\S+)`).FindAllStringSubmatch(line, -1) {
		if strings.HasPrefix(m[0], `"`) {
			words = append(words, m[1])
		} else {
			words = append(words, m[2])
		}
	}
	return words
}

// hostJob is release.yml's host job: its lines, from its key to the next
// job's.
func hostJob(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(releaseYML)
	if err != nil {
		t.Fatalf("the release workflow: %v", err)
	}
	var job []string
	in := false
	for _, line := range strings.Split(string(b), "\n") {
		switch {
		case line == "  host:":
			in = true
		case in && regexp.MustCompile(`^  [a-z]`).MatchString(line):
			return job
		}
		if in {
			job = append(job, line)
		}
	}
	if !in {
		t.Fatalf("%s has no host job", releaseYML)
	}
	return job
}

// TestDistAndReleaseBuildAlike is 5.7's first slice: make dist builds
// llm-bar with the release workflow's host job's flags and environment, and
// those are D62's.
func TestDistAndReleaseBuildAlike(t *testing.T) {
	job := hostJob(t)
	var builds [][]string
	env := map[string]string{}
	envLine := regexp.MustCompile(`^\s+(CGO_ENABLED|GOOS|GOARCH):\s*"?([^"\s]*)"?\s*$`)
	for _, line := range job {
		if i := strings.Index(line, "go build "); i >= 0 {
			builds = append(builds, shellWords(line[i+len("go build "):]))
		}
		if m := envLine.FindStringSubmatch(line); m != nil {
			env[m[1]] = m[2]
		}
	}
	if len(builds) != 1 {
		t.Fatalf("release.yml's host job runs go build %d times; want once, on one line:\n%s", len(builds), strings.Join(job, "\n"))
	}
	// Its flags: the words before -o, and the package after it.
	words := builds[0]
	o := slices.Index(words, "-o")
	if o < 0 || o+3 != len(words) || words[o+2] != "./cmd/llm-bar" {
		t.Fatalf("release.yml's host job's go build %q; want <flags> -o <file> ./cmd/llm-bar", words)
	}
	yml := words[:o]
	if !slices.Equal(yml, d62Flags) {
		t.Errorf("release.yml's host job builds with %q; want D62's %q", yml, d62Flags)
	}
	if !slices.Equal(hostFlags, yml) {
		t.Errorf("make dist builds with %q, and release.yml with %q: they must be one", hostFlags, yml)
	}
	want := map[string]string{"CGO_ENABLED": "0", "GOOS": "darwin", "GOARCH": "arm64"}
	if !maps.Equal(env, want) {
		t.Errorf("release.yml's host job's environment is %v; want %v", env, want)
	}
	if !maps.Equal(hostEnv, env) {
		t.Errorf("make dist builds with %v, and release.yml with %v: they must be one", hostEnv, env)
	}
}

// buildCopy copies the files go build reads for ./cmd/llm-bar, from the
// module at root into a new folder at dir: its Go files and embedded files,
// go.mod and go.sum.
func buildCopy(t *testing.T, root, dir string) {
	t.Helper()
	cmd := exec.Command("go", "list", "-deps", "-json=Dir,Module,GoFiles,SFiles,EmbedFiles", "./cmd/llm-bar")
	cmd.Dir = root
	cmd.Env = buildEnv()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	files := []string{"go.mod", "go.sum"}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p struct {
			Dir                         string
			Module                      *struct{ Main bool }
			GoFiles, SFiles, EmbedFiles []string
		}
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatal(err)
		}
		if p.Module == nil || !p.Module.Main {
			continue
		}
		rel, err := filepath.Rel(root, p.Dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range slices.Concat(p.GoFiles, p.SFiles, p.EmbedFiles) {
			files = append(files, filepath.Join(rel, f))
		}
	}
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(root, f))
		if err != nil {
			t.Fatal(err)
		}
		to := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(to, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// buildEnv is the tests' environment with make dist's host build's.
func buildEnv() []string {
	env := os.Environ()
	for _, k := range slices.Sorted(maps.Keys(hostEnv)) {
		env = append(env, k+"="+hostEnv[k])
	}
	return env
}

// TestHostBuildIsReproducible is 5.7's second slice (R7.2, N5): llm-bar
// built with make dist's flags from two copies of the tree, at different
// paths, is the same bytes, and names neither path, so the release's binary
// is the one anyone gets from the same commit.
func TestHostBuildIsReproducible(t *testing.T) {
	if testing.Short() {
		t.Skip("builds llm-bar twice")
	}
	root := moduleDir(t)
	var sums [][32]byte
	var dirs []string
	for _, name := range []string{"one", "elsewhere/two"} {
		dir := filepath.Join(t.TempDir(), name, "llm-bar")
		buildCopy(t, root, dir)
		bin := filepath.Join(t.TempDir(), "llm-bar")
		cmd := exec.Command("go", slices.Concat([]string{"build"}, hostFlags, []string{"-o", bin, "./cmd/llm-bar"})...)
		cmd.Dir = dir
		cmd.Env = buildEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build in %s: %v\n%s", dir, err, out)
		}
		b, err := os.ReadFile(bin)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range append(dirs, dir) {
			if bytes.Contains(b, []byte(d)) {
				t.Errorf("the binary built in %s names the path %s", dir, d)
			}
		}
		dirs = append(dirs, dir)
		sums = append(sums, sha256.Sum256(b))
	}
	if sums[0] != sums[1] {
		t.Errorf("llm-bar built at two paths: sha256 %x and %x; want one", sums[0], sums[1])
	}
}
