package setup

import (
	"context"
	"time"
)

// SetExecutable makes the page take path as this llm-bar's resolved path,
// the seam for Run at login's (phase 4's task 4.4, D74), and gives what
// puts the real one back. Only tests that don't run in parallel may set it.
func SetExecutable(path string) (restore func()) {
	old := executable
	executable = func() string { return path }
	return func() { executable = old }
}

// Homebrewed is the page's homebrewed: whether Homebrew installed the
// llm-bar at exe (phase 6's D79).
func Homebrewed(exe string) bool { return homebrewed(exe) }

// SetRunBrew makes the page's Start serve now call run in place of
// startBrew (phase 6's D78, S6-9's boundary), and gives what puts the real
// one back. Only tests that don't run in parallel may set it.
func SetRunBrew(run func(ctx context.Context, brew string, env []string) (exit int, out []byte, err error)) (restore func()) {
	old := runBrew
	runBrew = run
	return func() { runBrew = old }
}

// StartBrew is the page's startBrew, its one launch of brew, for a fake
// that passes a call on to it.
var StartBrew = startBrew

// SetBrewLimit makes the longest a Start serve now run may take limit
// (phase 6's D89), and gives what puts 60 s back. Only tests that don't run
// in parallel may set it.
func SetBrewLimit(limit time.Duration) (restore func()) {
	old := brewLimit
	brewLimit = limit
	return func() { brewLimit = old }
}

// BrewLate is what a run's answer says when brew didn't finish within
// limit.
func BrewLate(limit time.Duration) string { return brewLate(limit) }
