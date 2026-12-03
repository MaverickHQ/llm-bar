package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// linuxPackages are the packages the workflows' Linux jobs give to go run,
// go vet, go test or go build: each ./ argument of such a line in a job whose
// runs-on is ubuntu-*, over .github/workflows/*.yml.
func linuxPackages(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", ".github", "workflows", "*.yml"))
	if err != nil || len(files) == 0 {
		t.Fatalf("the workflows: %v (%d files)", err, len(files))
	}
	jobKey := regexp.MustCompile(`^  ([a-z][a-z0-9_-]*):\s*$`)
	runsOn := regexp.MustCompile(`^    runs-on:\s*(\S+)`)
	goCmd := regexp.MustCompile(`\bgo (?:run|vet|test|build) (.*)$`)
	var pkgs []string
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		var job, cmds []string
		linux := false
		flush := func() {
			if linux {
				pkgs = append(pkgs, cmds...)
			}
			job, cmds, linux = nil, nil, false
		}
		for _, line := range strings.Split(string(b), "\n") {
			if m := jobKey.FindStringSubmatch(line); m != nil {
				flush()
				job = append(job, m[1])
				continue
			}
			if job == nil {
				continue
			}
			if m := runsOn.FindStringSubmatch(line); m != nil {
				linux = strings.HasPrefix(m[1], "ubuntu-")
			}
			if m := goCmd.FindStringSubmatch(line); m != nil {
				for _, w := range shellWords(m[1]) {
					if strings.HasPrefix(w, "./") {
						cmds = append(cmds, w)
					}
				}
			}
		}
		flush()
	}
	slices.Sort(pkgs)
	return slices.Compact(pkgs)
}

// TestLinuxJobsBuildOnLinux (S4-4; 13.4, v1.0.0-rc.1's release run): every
// package a Linux job runs, vets or tests builds for linux/amd64, its tests
// included. rc.1's version job failed here: the release tools import
// internal/setup, and through it provision's serial port, which named
// macOS's ioctls on every system. On a Mac it cross-checks; on Linux, under
// -short as release.yml's pack job runs it, the job's own go vet does.
func TestLinuxJobsBuildOnLinux(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: the job's own go vet checks this on Linux")
	}
	pkgs := linuxPackages(t)
	for _, want := range []string{"./tools/release/notes", "./tools/release/pack", "./tools/imagecheck"} {
		if !slices.Contains(pkgs, want) {
			t.Fatalf("the Linux jobs' packages %q don't include %s: the workflows' parse is wrong", pkgs, want)
		}
	}
	cmd := exec.Command("go", append([]string{"vet"}, pkgs...)...)
	cmd.Dir = filepath.Join("..", "..")
	cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH=amd64", "CGO_ENABLED=0")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("GOOS=linux go vet %s: %v\n%s", strings.Join(pkgs, " "), err, out)
	}
}
