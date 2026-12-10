package setup_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/doctor"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// brewAnswer sends method to /api/login with body, and gives a 200's
// LoginAnswer and what it says of Homebrew besides: whether Homebrew
// installed this llm-bar.
func brewAnswer(t *testing.T, p *page, method, body string) (setup.LoginAnswer, bool) {
	t.Helper()
	resp := p.send(method, "/api/login", body, nil)
	var ans setup.LoginAnswer
	var brew struct {
		Homebrew bool `json:"homebrew"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(text(resp)), &ans) != nil || json.Unmarshal([]byte(text(resp)), &brew) != nil {
		t.Fatalf("%s /api/login %s: %s %q; want 200 and an answer", method, body, resp.Status, text(resp))
	}
	return ans, brew.Homebrew
}

// TestRunAtLoginPointsHomebrewToServices (S2-2, a temp HOME; R8.6, D74):
// with this llm-bar's resolved path under Homebrew's Cellar,
// /opt/homebrew/Cellar/llm-bar/1.0.0/bin/ (the path's seam, faked here),
// turning Run at login on, with consent or without, answers with brew
// services start llm-bar, says Homebrew installed it, and writes no agent:
// the agent would name the versioned folder, which brew upgrade removes.
// Turning it off answers brew services stop llm-bar. Under any other path,
// /tmp/llm-bar-test/build/llm-bar, it writes the agent running that path,
// as before, and says nothing of Homebrew.
func TestRunAtLoginPointsHomebrewToServices(t *testing.T) {
	p, agent, _ := loginPage(t)
	gone := func(when string) {
		t.Helper()
		if _, err := os.Stat(agent); !os.IsNotExist(err) {
			t.Errorf("%s, the agent is there (%v); want none", when, err)
		}
	}

	restore := setup.SetExecutable("/opt/homebrew/Cellar/llm-bar/1.0.0/bin/llm-bar")
	t.Cleanup(restore)
	if _, brew := brewAnswer(t, p, http.MethodGet, ""); !brew {
		t.Error("GET /api/login from Homebrew's llm-bar doesn't say Homebrew installed it")
	}
	for _, body := range []string{`{"on":true,"consent":false}`, `{"on":true,"consent":true}`} {
		ans, brew := brewAnswer(t, p, http.MethodPost, body)
		if !brew || ans.Written || ans.Plist != "" || !slices.Equal(ans.Commands, []string{"brew services start llm-bar"}) {
			t.Errorf("POST /api/login %s from Homebrew's llm-bar: %+v, homebrew %v; want Homebrew named, no agent, and the command brew services start llm-bar", body, ans, brew)
		}
		gone("after " + body + " from Homebrew's llm-bar")
	}
	if ans, brew := brewAnswer(t, p, http.MethodPost, `{"on":false}`); !brew || !slices.Equal(ans.Commands, []string{"brew services stop llm-bar"}) {
		t.Errorf("POST /api/login {off} from Homebrew's llm-bar: %+v, homebrew %v; want the command brew services stop llm-bar", ans, brew)
	}

	const built = "/tmp/llm-bar-test/build/llm-bar"
	restore()
	t.Cleanup(setup.SetExecutable(built))
	ans, brew := brewAnswer(t, p, http.MethodPost, `{"on":true,"consent":true}`)
	if brew || !ans.Written || !ans.On || len(ans.Commands) == 0 {
		t.Errorf("POST /api/login {on, consent} from %s: %+v, homebrew %v; want the agent written, and its command", built, ans, brew)
	}
	if program, err := doctor.LaunchdProgram(agent); err != nil || program != built {
		t.Errorf("the agent runs %q (%v); want %s", program, err, built)
	}
}

// A brewCall is one call of the page's runBrew, as the fake saw it.
type brewCall struct {
	brew     string
	env      []string
	deadline time.Time // zero if its context had none
	at       time.Time
}

// A brewFake fakes the page's runBrew (S6-9's boundary), recording each
// call.
type brewFake struct {
	mu    sync.Mutex
	calls []brewCall
}

// fakeBrew makes the page's runBrew a brewFake until the test ends: each
// call is recorded, then answered by answer.
func fakeBrew(t *testing.T, answer func(ctx context.Context, brew string, env []string) (int, []byte, error)) *brewFake {
	t.Helper()
	f := &brewFake{}
	t.Cleanup(setup.SetRunBrew(func(ctx context.Context, brew string, env []string) (int, []byte, error) {
		d, _ := ctx.Deadline()
		f.mu.Lock()
		f.calls = append(f.calls, brewCall{brew: brew, env: env, deadline: d, at: time.Now()})
		f.mu.Unlock()
		return answer(ctx, brew, env)
	}))
	return f
}

// seen are the calls so far.
func (f *brewFake) seen() []brewCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]brewCall(nil), f.calls...)
}

// argsScript is a fake brew: it writes its arguments, one a line, to
// brew-args in the folder above its own.
const argsScript = `#!/bin/sh
printf '%s\n' "$@" > "$(dirname "$0")/../brew-args"
`

// brewPage opens the page on a new HOME, with a Homebrew install of llm-bar
// 1.0.1 in a temp prefix as this llm-bar (brewPrefix), and an executable
// bin/brew there, argsScript. It gives the page, the prefix and the HOME.
func brewPage(t *testing.T) (*page, string, string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	prefix, _ := brewPrefix(t)
	brew := filepath.Join(prefix, "bin", "brew")
	if err := os.MkdirAll(filepath.Dir(brew), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(brew, []byte(argsScript), 0o755); err != nil {
		t.Fatal(err)
	}
	p := openPage(t, exampleConfig(t, startFixtures(t), filepath.Join(t.TempDir(), "travel-bar.toml"), ""))
	return p, prefix, home
}

// brewStart is POST /api/login/brew's answer, as the page sends it: its
// status, its body decoded, and its body.
func brewStart(t *testing.T, p *page) (int, map[string]any, string) {
	t.Helper()
	resp := p.send(http.MethodPost, "/api/login/brew", `{}`, &extras{within: 70 * time.Second})
	body := text(resp)
	var ans map[string]any
	if err := json.Unmarshal([]byte(body), &ans); err != nil {
		t.Fatalf("POST /api/login/brew: %s %q; want a JSON answer", resp.Status, body)
	}
	return resp.StatusCode, ans, body
}

// TestBrewStartRunsTheFixedCommand (S6-9; R2.5, R2.9, R2.10, D78): on a
// Homebrew install in a temp prefix, POST /api/login/brew, with the page's
// token and key, calls runBrew once, with <prefix>/bin/brew, the caller's
// environment with HOMEBREW_NO_AUTO_UPDATE=1, and a context that ends
// within 60 s. Passed on to the real startBrew, bin/brew runs with the
// arguments services start llm-bar and nothing else. It answers { ok: true }.
func TestBrewStartRunsTheFixedCommand(t *testing.T) {
	p, prefix, _ := brewPage(t)
	f := fakeBrew(t, setup.StartBrew)

	status, ans, body := brewStart(t, p)
	if status != http.StatusOK || ans["ok"] != true || ans["last"] != nil {
		t.Errorf("POST /api/login/brew: %d %s; want 200 and ok true", status, body)
	}
	calls := f.seen()
	if len(calls) != 1 {
		t.Fatalf("runBrew was called %d times; want once", len(calls))
	}
	c := calls[0]
	if want := filepath.Join(prefix, "bin", "brew"); c.brew != want {
		t.Errorf("runBrew's brew: %q; want %q", c.brew, want)
	}
	if !slices.Contains(c.env, "HOMEBREW_NO_AUTO_UPDATE=1") || !slices.Contains(c.env, "HOME="+os.Getenv("HOME")) {
		t.Errorf("runBrew's environment: %q; want the caller's, with HOMEBREW_NO_AUTO_UPDATE=1", c.env)
	}
	if c.deadline.IsZero() || c.deadline.Sub(c.at) > 60*time.Second {
		t.Errorf("runBrew's context ends %v after the call; want within 60 s", c.deadline.Sub(c.at))
	}
	args, err := os.ReadFile(filepath.Join(prefix, "brew-args"))
	if err != nil || string(args) != "services\nstart\nllm-bar\n" {
		t.Errorf("bin/brew ran with %q (%v); want services start llm-bar, and nothing else", args, err)
	}
}

// TestBrewStartFailsWithLastLine (S6-9; R2.10): when brew exits 1 with two
// lines of output, the answer is { ok: false, last: <the second line> }.
func TestBrewStartFailsWithLastLine(t *testing.T) {
	p, _, _ := brewPage(t)
	const last = "Error: Failure while executing; `/bin/launchctl bootstrap gui/501` exited with 5."
	fakeBrew(t, func(context.Context, string, []string) (int, []byte, error) {
		return 1, []byte("==> Successfully started `llm-bar`\n" + last + "\n"), nil
	})
	status, ans, body := brewStart(t, p)
	if status != http.StatusOK || ans["ok"] != false || ans["last"] != last {
		t.Errorf("POST /api/login/brew, brew failing: %d %s; want ok false, and brew's last line", status, body)
	}
}

// TestBrewStartRefuses (S6-9; R2.11, D78): each answers 409 with why, and
// runBrew isn't called: an llm-bar outside a Cellar; the page's agent in
// the HOME (two starters); a bin/brew that isn't there, or isn't
// executable; and a run already going.
func TestBrewStartRefuses(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prepare func(t *testing.T, prefix, home string)
		why     string // in the refusal
	}{
		{name: "an llm-bar outside a Cellar", why: "isn't one Homebrew installed",
			prepare: func(t *testing.T, _, _ string) { t.Cleanup(setup.SetExecutable("/tmp/llm-bar-test/build/llm-bar")) }},
		{name: "the page's agent is there", why: "dev.llm-bar.serve.plist",
			prepare: func(t *testing.T, _, home string) { writeIn(t, doctor.AgentPath(home), "<plist/>") }},
		{name: "no bin/brew", why: "bin/brew",
			prepare: func(t *testing.T, prefix, _ string) {
				if err := os.Remove(filepath.Join(prefix, "bin", "brew")); err != nil {
					t.Fatal(err)
				}
			}},
		{name: "a bin/brew that isn't executable", why: "bin/brew",
			prepare: func(t *testing.T, prefix, _ string) {
				if err := os.Chmod(filepath.Join(prefix, "bin", "brew"), 0o644); err != nil {
					t.Fatal(err)
				}
			}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, prefix, home := brewPage(t)
			f := fakeBrew(t, func(context.Context, string, []string) (int, []byte, error) { return 0, nil, nil })
			tc.prepare(t, prefix, home)
			status, ans, body := brewStart(t, p)
			why, _ := ans["error"].(string)
			if status != http.StatusConflict || !strings.Contains(why, tc.why) {
				t.Errorf("POST /api/login/brew: %d %s; want 409, saying why (%q)", status, body, tc.why)
			}
			if n := len(f.seen()); n != 0 {
				t.Errorf("runBrew was called %d times; want none", n)
			}
		})
	}

	t.Run("a run already going", func(t *testing.T) {
		p, _, _ := brewPage(t)
		started, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		f := fakeBrew(t, func(context.Context, string, []string) (int, []byte, error) {
			once.Do(func() { close(started) })
			<-release
			return 0, nil, nil
		})
		first := make(chan int, 1)
		go func() {
			resp := p.send(http.MethodPost, "/api/login/brew", `{}`, &extras{within: 30 * time.Second})
			first <- resp.StatusCode
		}()
		select {
		case <-started:
		case <-time.After(10 * time.Second):
			close(release)
			t.Fatal("the first POST /api/login/brew didn't call runBrew within 10 s")
		}
		status, ans, body := brewStart(t, p)
		close(release)
		if why, _ := ans["error"].(string); status != http.StatusConflict || why == "" {
			t.Errorf("POST /api/login/brew while a run is going: %d %s; want 409, saying why", status, body)
		}
		if got := <-first; got != http.StatusOK {
			t.Errorf("the first POST /api/login/brew: %d; want 200 once its run ends", got)
		}
		if n := len(f.seen()); n != 1 {
			t.Errorf("runBrew was called %d times; want once, for the first", n)
		}
	})
}

// TestBrewStartNeedsThePagesChecks (S6-9; R2.12): without the cookie the
// token bought, without the page's key, from another Origin, or as a GET,
// POST /api/login/brew is refused as every other change is, and runBrew
// isn't called.
func TestBrewStartNeedsThePagesChecks(t *testing.T) {
	p, _, _ := brewPage(t)
	f := fakeBrew(t, func(context.Context, string, []string) (int, []byte, error) { return 0, nil, nil })
	for _, tc := range []struct {
		name   string
		method string
		x      *extras
		want   int
	}{
		{"without the cookie", http.MethodPost, &extras{noAuth: true}, http.StatusForbidden},
		{"without the key", http.MethodPost, &extras{noKey: true}, http.StatusForbidden},
		{"from another Origin", http.MethodPost, &extras{origin: "http://rebind.example"}, http.StatusForbidden},
		{"as a GET", http.MethodGet, nil, http.StatusMethodNotAllowed},
	} {
		body := `{}`
		if tc.method == http.MethodGet {
			body = ""
		}
		if resp := p.send(tc.method, "/api/login/brew", body, tc.x); resp.StatusCode != tc.want {
			t.Errorf("%s /api/login/brew %s: %s; want %d", tc.method, tc.name, resp.Status, tc.want)
		}
	}
	if n := len(f.seen()); n != 0 {
		t.Errorf("runBrew was called %d times; want none", n)
	}
}

// plantBrew makes the prefix's bin/brew the shell script script.
func plantBrew(t *testing.T, prefix, script string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(prefix, "bin", "brew"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

// heldOpenScript is a bin/brew that starts the service, then exits 0 while
// a child of its holds its output open for 3 s, as a child of launchctl's
// might.
const heldOpenScript = `#!/bin/sh
sleep 3 &
echo '==> Successfully started llm-bar'
exit 0
`

// TestLoginBrewOKWhenOutputHeldOpen (S6-9; R2.10, phase 6's D89, lane page's
// review finding 1): with the real startBrew as runBrew, a bin/brew that
// exits 0 while a child holds its output open for 3 s, past the 1 s that
// startBrew waits for its output, did start serve: POST /api/login/brew
// answers ok true, not ok false with brew's last line.
func TestLoginBrewOKWhenOutputHeldOpen(t *testing.T) {
	p, prefix, _ := brewPage(t)
	plantBrew(t, prefix, heldOpenScript)
	f := fakeBrew(t, setup.StartBrew)

	status, ans, body := brewStart(t, p)
	if status != http.StatusOK || ans["ok"] != true || ans["last"] != nil {
		t.Errorf("POST /api/login/brew, brew exiting 0 with its output held open: %d %s; want 200 and ok true", status, body)
	}
	if n := len(f.seen()); n != 1 {
		t.Errorf("runBrew was called %d times; want once", n)
	}
}

// TestLoginBrewTimesOut (S6-9; R2.10, phase 6's D89, lane page's review
// finding 6): with the limit set to 300 ms, the real startBrew as runBrew
// and a bin/brew that sleeps 5 s, the answer is ok false, and last says brew
// didn't finish within the limit. At its real 60 s, the words say 60 s.
func TestLoginBrewTimesOut(t *testing.T) {
	p, prefix, _ := brewPage(t)
	plantBrew(t, prefix, "#!/bin/sh\nsleep 5\n")
	fakeBrew(t, setup.StartBrew)
	t.Cleanup(setup.SetBrewLimit(300 * time.Millisecond))

	status, ans, body := brewStart(t, p)
	if want := "brew didn't finish within 0.3 s"; status != http.StatusOK || ans["ok"] != false || ans["last"] != want {
		t.Errorf("POST /api/login/brew, brew sleeping past a 300 ms limit: %d %s; want ok false, and last %q", status, body, want)
	}
	if got, want := setup.BrewLate(60*time.Second), "brew didn't finish within 60 s"; got != want {
		t.Errorf("at the 60 s limit, last says %q; want %q", got, want)
	}
}

// TestBrewForCellarAbovePrefix (S6-9; R2.9, phase 6's D89, lane page's
// review finding 4): for an llm-bar at
// <tmp>/Cellar/brew/Cellar/llm-bar/1.0.1/bin/llm-bar, a prefix whose own
// path holds a Cellar folder, the program the run is given is
// <tmp>/Cellar/brew/bin/brew: the prefix is above the Cellar that holds
// llm-bar, as doctor.Homebrewed reads it. <tmp>/bin/brew is there too, so a
// wrong prefix shows which brew it took.
func TestBrewForCellarAbovePrefix(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	prefix := filepath.Join(tmp, "Cellar", "brew")
	for _, dir := range []string{tmp, prefix} {
		if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o700); err != nil {
			t.Fatal(err)
		}
		plantBrew(t, dir, argsScript)
	}
	t.Cleanup(setup.SetExecutable(filepath.Join(prefix, "Cellar", "llm-bar", "1.0.1", "bin", "llm-bar")))
	f := fakeBrew(t, func(context.Context, string, []string) (int, []byte, error) { return 0, nil, nil })
	p := openPage(t, exampleConfig(t, startFixtures(t), filepath.Join(t.TempDir(), "travel-bar.toml"), ""))

	status, _, body := brewStart(t, p)
	calls := f.seen()
	if status != http.StatusOK || len(calls) != 1 {
		t.Fatalf("POST /api/login/brew: %d %s, runBrew called %d times; want 200, and once", status, body, len(calls))
	}
	if want := filepath.Join(prefix, "bin", "brew"); calls[0].brew != want {
		t.Errorf("runBrew's brew: %q; want %q, the bin/brew above the Cellar that holds llm-bar", calls[0].brew, want)
	}
}
