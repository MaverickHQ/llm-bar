package repocheck_test

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/repocheck"
)

// brewPage is a planted setup page in the form of internal/setup's
// login_brew.go (phase 6's D78): startBrew, the one launch of brew, with
// the constant arguments services start llm-bar; runBrew, the seam that
// defaults to it; and the handler's one call, with brewFor(executable()).
const brewPage = `package setup

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
)

var executable = func() string { return "" }

var runBrew = startBrew

func brewFor(exe string) string {
	i := strings.Index(exe, "/Cellar/")
	if i < 0 {
		return ""
	}
	return filepath.Join(exe[:i], "bin", "brew")
}

func startBrew(ctx context.Context, brew string, env []string) (int, []byte, error) {
	cmd := exec.CommandContext(ctx, brew, "services", "start", "llm-bar")
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	return cmd.ProcessState.ExitCode(), out, err
}

func loginBrew(ctx context.Context, env []string) {
	runBrew(ctx, brewFor(executable()), env)
}
`

// brewLaunch is brewPage's launch line.
const brewLaunch = `	cmd := exec.CommandContext(ctx, brew, "services", "start", "llm-bar")`

// refusedLines are the lines of each planted file marked "// refused", as
// file:line, sorted.
func refusedLines(files map[string]string) []string {
	var out []string
	for name, body := range files {
		for i, line := range strings.Split(body, "\n") {
			if strings.HasSuffix(line, "// refused") {
				out = append(out, name+":"+strconv.Itoa(i+1))
			}
		}
	}
	slices.Sort(out)
	return out
}

// TestBrewExceptionOnlyThisCommand is N8's third named exception (S6-9;
// phase 6's R2.13, D78, ADR 0026): only in internal/setup, only in
// startBrew, a launch of startBrew's brew parameter with the constant
// arguments services start llm-bar; and that parameter is followed one
// level, to startBrew's callers: runBrew's default, and calls passing
// brewFor(executable()). Each planted variant's refused lines are the
// rule's violations, and the real form has none. On the repository, the
// rule finds none (internal/setup's real startBrew, its runBrew default and
// the handler's call pass).
func TestBrewExceptionOnlyThisCommand(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	launchRefused := strings.Replace(brewPage, brewLaunch, brewLaunch+" // refused", 1)
	for _, tc := range []struct {
		name  string
		files map[string]string
	}{
		{"the real form", map[string]string{"internal/setup/login_brew.go": brewPage}},
		{"the same startBrew in another package", map[string]string{
			"internal/setup/login_brew.go":  brewPage,
			"internal/doctor/login_brew.go": strings.Replace(launchRefused, "package setup", "package doctor", 1),
		}},
		{"an exec call outside startBrew", map[string]string{"internal/setup/login_brew.go": brewPage + `
func again(ctx context.Context, brew string) error {
	return exec.CommandContext(ctx, brew, "services", "start", "llm-bar").Run() // refused
}
`}},
		{"stop in place of start", map[string]string{"internal/setup/login_brew.go": strings.Replace(launchRefused, `"start"`, `"stop"`, 1)}},
		{"a variable in place of llm-bar", map[string]string{"internal/setup/login_brew.go": strings.Replace(launchRefused, `"llm-bar")`, `formula)`, 1) + `
var formula = "llm-bar"
`}},
		{"a word more", map[string]string{"internal/setup/login_brew.go": strings.Replace(launchRefused, `"llm-bar")`, `"llm-bar", "--all")`, 1)}},
		{"brew changed in startBrew", map[string]string{"internal/setup/login_brew.go": strings.Replace(launchRefused, brewLaunch, "\tbrew = \"/bin/sh\"\n"+brewLaunch, 1)}},
		{"a caller passing another program", map[string]string{"internal/setup/login_brew.go": brewPage + `
func other(ctx context.Context, env []string) {
	runBrew(ctx, "/bin/sh", env) // refused
}
`}},
		{"a caller of startBrew passing another path to brewFor", map[string]string{"internal/setup/login_brew.go": brewPage + `
func other(ctx context.Context, exe string, env []string) {
	startBrew(ctx, brewFor(exe), env) // refused
}
`}},
		{"a caller whose executable is its own", map[string]string{"internal/setup/login_brew.go": brewPage + `
func other(ctx context.Context, env []string, executable func() string) {
	runBrew(ctx, brewFor(executable()), env) // refused
}
`}},
		{"startBrew as another value", map[string]string{"internal/setup/login_brew.go": brewPage + `
var another = startBrew // refused
`}},
		{"runBrew passed on", map[string]string{"internal/setup/login_brew.go": brewPage + `
func keep(any) {}

func other() {
	keep(runBrew) // refused
}
`}},
		{"runBrew changed", map[string]string{"internal/setup/login_brew.go": brewPage + `
func other() {
	runBrew = nil // refused
}
`}},
		{"executable changed", map[string]string{"internal/setup/login_brew.go": brewPage + `
func other() {
	executable = func() string { return "/bin" } // refused
}
`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			vs, err := repocheck.TextInArgv(plant(t, tc.files))
			if err != nil {
				t.Fatal(err)
			}
			if got, want := where(vs), refusedLines(tc.files); !slices.Equal(got, want) {
				t.Errorf("on the planted tree, the rule found %q; want %q", got, want)
				for _, v := range vs {
					t.Logf("planted: %s", v)
				}
			}
		})
	}
	vs, err := repocheck.TextInArgv(repo)
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range vs {
		t.Errorf("the repository: %s", v)
	}
}
