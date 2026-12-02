package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// runMainEnv makes the test binary run the CLI itself instead of the tests,
// so that tests drive llm-bar as a process (seam S1-1).
const runMainEnv = "LLMBAR_TEST_RUN_MAIN"

// TestMain gives every test a temporary HOME (R13.2), so nothing can reach
// the owner's config or state.
func TestMain(m *testing.M) {
	if os.Getenv(runMainEnv) == "1" {
		main()
		os.Exit(0)
	}
	home, err := os.MkdirTemp("", "lb")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// llmBar runs the CLI as a process with args and stdin closed, and returns
// its stdout, stderr and exit code.
func llmBar(t *testing.T, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(os.Args[0], args...)
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.ExitCode()
	case err != nil:
		t.Fatal(err)
	}
	return out.String(), errOut.String(), code
}

// TestCLIListsEveryCommand checks that help names every command (R2.1,
// design §Architecture), phase 2's on, off and setup among them (phase 2's
// R1.2, R12.1), and phase 3's doctor, key and demo (phase 3's 1.3: R2.1,
// R6.7, R15), and that a missing or unknown command prints the same usage
// as an error.
func TestCLIListsEveryCommand(t *testing.T) {
	commands := []string{
		"check", "notify", "serve", "status", "replay", "eval", "ask", "devices", "provision",
		"on", "off", "setup",
		"doctor", "key", "demo",
	}
	for _, help := range []string{"help", "-h", "--help"} {
		stdout, stderr, code := llmBar(t, help)
		if code != 0 || stderr != "" {
			t.Errorf("%s: exit %d, stderr %q; want exit 0 and no stderr", help, code, stderr)
		}
		for _, c := range commands {
			// The whole name, then its arguments or the line's end: "on" alone.
			if !strings.Contains(stdout, "\n  llm-bar "+c+" ") && !strings.Contains(stdout, "\n  llm-bar "+c+"\n") {
				t.Errorf("%s doesn't list %q:\n%s", help, c, stdout)
			}
		}
	}
	for _, args := range [][]string{{}, {"frobnicate"}} {
		stdout, stderr, code := llmBar(t, args...)
		if code != 2 || stdout != "" || !strings.Contains(stderr, "\n  llm-bar provision") {
			t.Errorf("%q: exit %d, stdout %q, stderr %q; want exit 2 and the usage on stderr", args, code, stdout, stderr)
		}
	}
}
