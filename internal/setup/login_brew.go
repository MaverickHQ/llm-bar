package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/doctor"
)

// Start serve now (phase 6's D78, ADR 0026, which narrows phase 3's R8.2
// and phase 4's D74): on an llm-bar Homebrew installed, Run at login's
// button runs one command, Homebrew's brew services start llm-bar, which
// starts serve now and at each login. It's the page's one launch, under
// these limits:
//   - the brew is the one in the prefix this llm-bar was installed in,
//     <prefix>/bin/brew, a regular, executable file, never one from PATH;
//   - its arguments are the constants services start llm-bar: nothing from
//     the request, the profile or the bar;
//   - it runs with no shell, with the caller's environment and
//     HOMEBREW_NO_AUTO_UPDATE=1, for at most 60 s, one run at a time, its
//     output kept to 64 KiB;
//   - it's refused while the page's own agent is there (two starters).
//
// startBrew holds the only launch, and internal/repocheck's N8 rule allows
// it as its third named exception, following startBrew's brew parameter to
// its callers: runBrew's default, and the handler's one call, which passes
// brewFor(executable()). brew services stop stays a command shown, not run.

const (
	maxBrewOut  = 64 << 10 // the output kept, its last 64 KiB
	maxBrewBody = 1 << 10  // POST /api/login/brew's body: {} or none
	maxBrewLast = 500      // the last line's length, at most, in bytes
)

// brewLimit is the longest a run may take: 60 s. A variable only so that a
// test can shorten it (phase 6's D89), as runBrew is the seam a test fakes.
var brewLimit = 60 * time.Second

// runBrew runs brew services start llm-bar with the brew at brew, in env,
// until ctx ends: the seam a test fakes. It's startBrew.
var runBrew = startBrew

// brewRun is held while a run goes: one at a time.
var brewRun sync.Mutex

// brewFor is the brew of the Homebrew prefix exe, an llm-bar's resolved
// path, is in: the folder above the Cellar that holds llm-bar (the last
// /Cellar/llm-bar/, as doctor.Homebrewed matches it, so a Cellar folder in
// the prefix's own path isn't taken for it), then bin/brew; "" when exe
// isn't in one.
func brewFor(exe string) string {
	i := strings.LastIndex(exe, "/Cellar/llm-bar/")
	if i < 0 {
		return ""
	}
	return filepath.Join(exe[:i], "bin", "brew")
}

// startBrew runs brew services start llm-bar, brew being the program, with
// env as its environment, until ctx ends, and gives its exit status (-1 if
// it didn't exit), the last 64 KiB of its output, and why it failed. It's
// the page's one launch (N8's third exception): only these constant
// arguments, and no shell.
func startBrew(ctx context.Context, brew string, env []string) (exit int, out []byte, err error) {
	cmd := exec.CommandContext(ctx, brew, "services", "start", "llm-bar")
	cmd.Env = env
	tail := &tailBuffer{max: maxBrewOut}
	cmd.Stdout, cmd.Stderr = tail, tail
	cmd.WaitDelay = time.Second // launchctl's children may hold the output open
	err = cmd.Run()
	exit = -1
	if cmd.ProcessState != nil {
		exit = cmd.ProcessState.ExitCode()
	}
	if exit == 0 && errors.Is(err, exec.ErrWaitDelay) {
		err = nil // brew succeeded; only a child of its still held the output
	}
	return exit, tail.b, err
}

// A tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - t.max; over > 0 {
		t.b = append([]byte(nil), t.b[over:]...)
	}
	return len(p), nil
}

// loginBrew answers POST /api/login/brew, whose body is {} or none: it runs
// brew services start llm-bar, and answers a BrewAnswer; or 409, with why,
// when this llm-bar isn't Homebrew's, the page's agent is there, the
// prefix has no brew to run, or a run is going.
func (s *Server) loginBrew(w http.ResponseWriter, r *http.Request) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBrewBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&struct{}{}); err != nil && !errors.Is(err, io.EOF) {
		writeError(w, http.StatusBadRequest, errors.New("POST /api/login/brew takes no fields: its body is {}"))
		return
	}
	exe := executable()
	if !homebrewed(exe) {
		writeError(w, http.StatusConflict, errors.New("this llm-bar isn't one Homebrew installed, so the page runs no brew: turn on Run at login here instead"))
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if agent := doctor.AgentPath(home); fileExists(agent) {
		writeError(w, http.StatusConflict, fmt.Errorf("the setup page's launch agent, %s, is there: with Homebrew's service too, two things would start serve. "+
			"Remove the agent first (turn Run at login off), then start Homebrew's", tilde(agent)))
		return
	}
	brew := brewFor(exe)
	if info, err := os.Stat(brew); err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o111 == 0 {
		writeError(w, http.StatusConflict, fmt.Errorf("there's no brew to run at %s, the bin/brew of the prefix Homebrew installed llm-bar in. Run in Terminal: %s", brew, brewStart))
		return
	}
	if !brewRun.TryLock() {
		writeError(w, http.StatusConflict, errors.New(brewStart+" is running already: wait for it to finish"))
		return
	}
	defer brewRun.Unlock()
	// A closed tab doesn't stop brew half-way; 60 s does.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), brewLimit)
	defer cancel()
	// brewFor(executable()) again, not brew: N8's rule (internal/repocheck,
	// brewCallers) allows runBrew's call only with exactly that argument, so
	// the program can't come from anything but this llm-bar's own path.
	exit, out, err := runBrew(ctx, brewFor(executable()), append(os.Environ(), "HOMEBREW_NO_AUTO_UPDATE=1"))
	ans := BrewAnswer{OK: err == nil && exit == 0}
	if ans.OK {
		s.say(chanSteps, "Ran "+brewStart+": Homebrew's service starts serve now, and at each login.")
		writeJSON(w, http.StatusOK, ans)
		return
	}
	ans.Last = lastLine(out)
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		ans.Last = brewLate(brewLimit)
	case ans.Last == "" && err != nil:
		ans.Last = err.Error()
	case ans.Last == "":
		ans.Last = fmt.Sprintf("brew exited with status %d", exit)
	}
	s.say(chanSteps, brewStart+" failed: "+ans.Last)
	writeJSON(w, http.StatusOK, ans)
}

// brewLate is what a run's answer says when brew didn't finish within
// limit, in seconds: 60 s, or a test's 0.3 s.
func brewLate(limit time.Duration) string {
	return fmt.Sprintf("brew didn't finish within %g s", limit.Seconds())
}

// lastLine is out's last line that isn't blank, trimmed, and cut to
// maxBrewLast bytes at a rune's start.
func lastLine(out []byte) string {
	lines := strings.Split(strings.ReplaceAll(string(out), "\r", "\n"), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(lines[i]); line != "" {
			return strings.ToValidUTF8(cut(line, maxBrewLast), "")
		}
	}
	return ""
}

// cut is s at most n bytes long.
func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// fileExists is whether a file, or anything, is at path.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
