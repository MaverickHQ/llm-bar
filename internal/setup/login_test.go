package setup_test

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/doctor"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// loginCall sends method to /api/login with body, and decodes a 200's
// LoginAnswer.
func loginCall(t *testing.T, p *page, method, body string) setup.LoginAnswer {
	t.Helper()
	resp := p.send(method, "/api/login", body, nil)
	var ans setup.LoginAnswer
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(text(resp)), &ans) != nil {
		t.Fatalf("%s /api/login %s: %s %q; want 200 and an answer", method, body, resp.Status, text(resp))
	}
	return ans
}

// xmlText is s as XML text.
func xmlText(t *testing.T, s string) string {
	t.Helper()
	var b bytes.Buffer
	if err := xml.EscapeText(&b, []byte(s)); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// ownBinary is this test binary's real path: what the page's agent runs.
func ownBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// loginPage opens the page for the example app on a new HOME whose path
// XML and a shell both need escaped, and gives the page, the agent's path
// and the uid launchctl's commands name.
func loginPage(t *testing.T) (*page, string, string) {
	t.Helper()
	home := filepath.Join(t.TempDir(), "pat's a&b <home>")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	p := openPage(t, exampleConfig(t, startFixtures(t), filepath.Join(t.TempDir(), "travel-bar.toml"), ""))
	return p, filepath.Join(home, "Library", "LaunchAgents", "dev.llm-bar.serve.plist"), strconv.Itoa(os.Getuid())
}

// quoted is s as one word for a POSIX shell, in single quotes.
func quoted(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// TestSetupLoginWritesTheAgent (S2-2, a temp HOME; phase 3's 2.6, R8.1-R8.3,
// R8.5, D48): without consent, POST /api/login answers the agent it would
// write and writes nothing; with consent, it writes
// ~/Library/LaunchAgents/dev.llm-bar.serve.plist, running this binary's real
// path, every path XML-escaped (plutil -lint passes), and answers launchctl
// bootstrap gui/<uid> <path>, or, over an agent already there, the bootout
// and the bootstrap that reload it; off removes it and answers launchctl
// bootout gui/<uid>/dev.llm-bar.serve. The page runs none of them.
func TestSetupLoginWritesTheAgent(t *testing.T) {
	p, agent, uid := loginPage(t)
	exe := ownBinary(t)
	home, _ := os.UserHomeDir()
	bootstrap := "launchctl bootstrap gui/" + uid + " " + quoted(agent)
	bootout := "launchctl bootout gui/" + uid + "/dev.llm-bar.serve"
	gone := func(when string) {
		t.Helper()
		if _, err := os.Stat(agent); !os.IsNotExist(err) {
			t.Errorf("%s, the agent is there (%v); want none", when, err)
		}
	}

	if ans := loginCall(t, p, http.MethodGet, ""); ans.On || ans.Agent != agent {
		t.Errorf("GET /api/login with no agent: %+v; want off, at %s", ans, agent)
	}

	ans := loginCall(t, p, http.MethodPost, `{"on":true,"consent":false}`)
	if ans.Written || !strings.Contains(ans.Plist, xmlText(t, exe)) || !strings.Contains(ans.Plist, xmlText(t, home)) || len(ans.Commands) != 0 {
		t.Errorf("POST {on, no consent}: %+v; want the plist it would write, running %s, and nothing written or to run", ans, exe)
	}
	gone("after on without consent")

	ans = loginCall(t, p, http.MethodPost, `{"on":true,"consent":true}`)
	if !ans.Written || !ans.On || !slices.Equal(ans.Commands, []string{bootstrap}) {
		t.Errorf("POST {on, consent}: %+v; want it written, and the command %q", ans, bootstrap)
	}
	if program, err := doctor.LaunchdProgram(agent); err != nil || program != exe {
		t.Errorf("the agent runs %q (%v); want this binary, %s", program, err, exe)
	}
	data, err := os.ReadFile(agent)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "__REPO__") || strings.Contains(string(data), "__HOME__") || !strings.Contains(string(data), xmlText(t, home)) {
		t.Errorf("the agent has a placeholder left, or not the HOME:\n%s", data)
	}
	if plutil, err := exec.LookPath("plutil"); err == nil {
		out, err := exec.Command(plutil, "-lint", agent).CombinedOutput()
		if err != nil {
			t.Errorf("plutil -lint: %v: %s", err, out)
		}
		t.Logf("plutil -lint: %s", bytes.TrimSpace(out))
	} else {
		t.Log("no plutil here: the agent isn't linted")
	}

	if ans := loginCall(t, p, http.MethodPost, `{"on":true,"consent":true}`); !slices.Equal(ans.Commands, []string{bootout, bootstrap}) {
		t.Errorf("POST {on, consent} over its own agent: %+v; want the two commands that reload it", ans)
	}

	ans = loginCall(t, p, http.MethodPost, `{"on":false}`)
	if !ans.Written || ans.On || !slices.Equal(ans.Commands, []string{bootout}) {
		t.Errorf("POST {off}: %+v; want it removed, and the command %q", ans, bootout)
	}
	gone("after off")

	// The agent's path runs no command: the login and doctor files import no
	// os/exec. The page's one launch, Homebrew's brew services start
	// llm-bar on Start serve now, is login_brew.go's, where N8's rule holds
	// it (phase 6's D78, ADR 0026).
	for _, file := range []string{"login.go", "doctor.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if imp.Path.Value == `"os/exec"` {
				t.Errorf("internal/setup/%s imports os/exec; only login_brew.go runs a command", file)
			}
		}
	}
}

// TestSetupLoginNamesAnotherBinary (S2-2, a temp HOME; phase 3's 2.6, R8.4,
// D48): with an agent there that runs another binary, GET /api/login and
// POST /api/login without consent name it, and replace nothing; with
// consent, the page replaces it with this binary's, and answers the two
// commands that reload it.
func TestSetupLoginNamesAnotherBinary(t *testing.T) {
	p, agent, uid := loginPage(t)
	const other = "/tmp/llm-bar-test/old-llm-bar/build/llm-bar"
	tmpl, err := os.ReadFile(filepath.Join("..", "..", "contrib", "launchd", "dev.llm-bar.serve.plist"))
	if err != nil {
		t.Fatal(err)
	}
	home, _ := os.UserHomeDir()
	old := strings.NewReplacer("__REPO__", "/tmp/llm-bar-test/old-llm-bar", "__HOME__", xmlText(t, home)).Replace(string(tmpl))
	if err := os.MkdirAll(filepath.Dir(agent), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agent, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct{ method, body string }{{http.MethodGet, ""}, {http.MethodPost, `{"on":true,"consent":false}`}} {
		if ans := loginCall(t, p, c.method, c.body); !ans.On || !ans.Other || ans.Binary != other {
			t.Errorf("%s /api/login %s, over another binary's agent: %+v; want it named, %s", c.method, c.body, ans, other)
		}
	}
	if data, _ := os.ReadFile(agent); string(data) != old {
		t.Error("the other binary's agent was changed without consent")
	}

	ans := loginCall(t, p, http.MethodPost, `{"on":true,"consent":true}`)
	reload := []string{"launchctl bootout gui/" + uid + "/dev.llm-bar.serve", "launchctl bootstrap gui/" + uid + " " + quoted(agent)}
	if !ans.Written || ans.Other || !slices.Equal(ans.Commands, reload) {
		t.Errorf("POST {on, consent} over another binary's agent: %+v; want it replaced, and the commands %q", ans, reload)
	}
	if program, err := doctor.LaunchdProgram(agent); err != nil || program != ownBinary(t) {
		t.Errorf("the agent runs %q (%v); want this binary", program, err)
	}
}
