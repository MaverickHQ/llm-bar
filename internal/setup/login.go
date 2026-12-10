package setup

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/MaverickHQ/llm-bar/contrib/launchd"
	"github.com/MaverickHQ/llm-bar/internal/doctor"
)

// Run at login (D48): lane mac's (phase 3, design §Lanes; task 2.6). With
// the newcomer's consent the page writes the launchd agent that runs this
// binary's serve at login, ~/Library/LaunchAgents/dev.llm-bar.serve.plist,
// from contrib/launchd's template, and answers the one command that loads
// it now. Off removes it, and answers the command that stops it. The page
// shows each command to copy into Terminal, and runs none of them (R8.2,
// decision 8): this file starts no process. Which binary an agent runs is
// doctor's reading of it (doctor.LaunchdProgram), so the page and doctor
// agree. An llm-bar Homebrew installed gets no agent: the page gives brew
// services' commands instead (phase 4's R8.6, D74), and its Start serve now
// runs brew services start llm-bar, the page's one launch, in
// login_brew.go (phase 6's D78, ADR 0026).

// maxLoginBody bounds POST /api/login's body: two booleans.
const maxLoginBody = 1 << 10

// executable is this llm-bar's resolved path, doctor's, or "": the seam a
// test fakes (SetExecutable).
var executable = doctor.Executable

// Homebrew's service for llm-bar (phase 4's R8.6, D74): for an llm-bar
// Homebrew installed, these start and stop serve at login, from Homebrew's
// stable path, in place of the page's agent.
const (
	brewStart = "brew services start llm-bar"
	brewStop  = "brew services stop llm-bar"
)

// homebrewed is whether exe, an llm-bar's resolved path, is one Homebrew
// installed, as doctor judges it (doctor.Homebrewed; phase 6's D79).
func homebrewed(exe string) bool {
	return doctor.Homebrewed(exe)
}

// A loginAnswer is /api/login's answer: the LoginAnswer, and whether
// Homebrew installed this llm-bar, for which the page writes no agent and
// shows Homebrew's commands (D74).
type loginAnswer struct {
	LoginAnswer
	Homebrew bool `json:"homebrew,omitempty"`
}

// login answers GET /api/login: the agent, as a LoginAnswer, and whether
// Homebrew installed this llm-bar.
func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	ans, _, err := s.loginNow()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, loginAnswer{ans, homebrewed(executable())})
}

// loginSet answers POST /api/login, a LoginRequest: it writes or removes
// the agent, and answers the commands to run. It runs none.
func (s *Server) loginSet(w http.ResponseWriter, r *http.Request) {
	var req LoginRequest
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeError(w, http.StatusBadRequest, errors.New("POST /api/login takes a JSON body, as application/json"))
		return
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxLoginBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, errors.New("the body isn't {on, consent}"))
		return
	}
	ans, home, err := s.loginNow()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	uid := strconv.Itoa(os.Getuid())
	bootout := "launchctl bootout gui/" + uid + "/" + doctor.LaunchdLabel
	exe := executable()
	brew := homebrewed(exe)
	if !req.On {
		err := os.Remove(ans.Agent)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			writeError(w, http.StatusInternalServerError, fmt.Errorf("couldn't remove the agent: %w", err))
			return
		}
		removed := err == nil
		ans.Written, ans.On, ans.Binary, ans.Other = removed, false, "", false
		ans.Commands = []string{bootout}
		step := "Run at login is off: removed " + tilde(ans.Agent) + "."
		if brew { // Homebrew's service runs it: stop that, and unload the page's agent only if one was there
			ans.Commands = []string{brewStop}
			if removed {
				ans.Commands = []string{bootout, brewStop}
			} else {
				step = "Run at login is off here."
			}
		}
		s.say(chanSteps, step+" To stop serve now, run in Terminal: "+strings.Join(ans.Commands, " && "))
		writeJSON(w, http.StatusOK, loginAnswer{ans, brew})
		return
	}
	if brew {
		// Homebrew installed this llm-bar: an agent would name its versioned
		// folder, which brew upgrade removes, so the page writes none, with
		// consent or without, and gives Homebrew's command (D74), which Start
		// serve now runs (phase 6's D78).
		ans.Plist, ans.Written, ans.Commands = "", false, []string{brewStart}
		s.say(chanSteps, "Homebrew installed this llm-bar, so Homebrew's service runs it at login, from a path brew upgrade keeps. "+
			"This page writes no file. Start serve now runs it for you, or run in Terminal: "+brewStart)
		writeJSON(w, http.StatusOK, loginAnswer{ans, true})
		return
	}
	if exe == "" {
		writeError(w, http.StatusInternalServerError, errors.New("couldn't tell where this llm-bar is, so there's no binary to run at login"))
		return
	}
	plist, err := s.agentPlist(exe, home)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !req.Consent {
		ans.Plist = plist // and, from loginNow, which binary an agent there runs
		writeJSON(w, http.StatusOK, ans)
		return
	}
	if err := writeAgent(ans.Agent, plist, home); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	bootstrap := "launchctl bootstrap gui/" + uid + " " + doctor.ShellQuote(ans.Agent)
	ans.Commands = []string{bootstrap}
	if ans.On { // an agent was there, maybe loaded: unload it, then load this one
		ans.Commands = []string{bootout, bootstrap}
	}
	ans.On, ans.Binary, ans.Other, ans.Written = true, exe, false, true
	s.say(chanSteps, "Wrote "+tilde(ans.Agent)+": it runs "+exe+" serve at login. This page doesn't run launchctl: to start it now, run in Terminal: "+strings.Join(ans.Commands, " && "))
	writeJSON(w, http.StatusOK, ans)
}

// loginNow is the agent as it is now, and the HOME it's in: whether it's
// there, and which binary it runs, if it can tell.
func (s *Server) loginNow() (LoginAnswer, string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return LoginAnswer{}, "", err
	}
	ans := LoginAnswer{Agent: doctor.AgentPath(home)}
	if _, err := os.Stat(ans.Agent); err != nil {
		return ans, home, nil
	}
	ans.On, ans.Other = true, true
	if program, err := doctor.LaunchdProgram(ans.Agent); err == nil {
		ans.Binary = program
		ans.Other = !doctor.SameProgram(program, executable())
	}
	return ans, home, nil
}

// agentPlist is contrib/launchd's template filled in for this binary, exe:
// it runs exe serve with the page's app and profile, in home, each path
// absolute and XML-escaped. The template's notes, a comment on installing
// it by hand, are left out, so that no path lands in an XML comment.
func (s *Server) agentPlist(exe, home string) (string, error) {
	app, err := filepath.Abs(s.cfg.App)
	if err != nil {
		return "", err
	}
	profile, err := filepath.Abs(s.cfg.Profile)
	if err != nil {
		return "", err
	}
	text := launchd.Template
	if i, j := strings.Index(text, "<!--"), strings.Index(text, "-->"); i >= 0 && j > i {
		text = text[:i] + strings.TrimLeft(text[j+len("-->"):], "\n")
	}
	text = strings.NewReplacer(
		"__REPO__/build/llm-bar", xmlText(exe),
		"__REPO__/apps/travel-bar/llm-bar.toml", xmlText(app),
		"__HOME__/.config/llm-bar/travel-bar.toml", xmlText(profile),
		"__HOME__", xmlText(home),
	).Replace(text)
	if strings.Contains(text, "__REPO__") || strings.Contains(text, "__HOME__") {
		return "", errors.New("contrib/launchd's template has a place the page doesn't fill")
	}
	return text, nil
}

// xmlText is s as XML text.
func xmlText(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s)) // a bytes.Buffer never fails
	return b.String()
}

// writeAgent writes the agent, plist, at path, mode 0644, by a rename, so
// launchd never reads half of it; and makes the folder for serve's log, in
// home, which launchd opens but doesn't make.
func writeAgent(path, plist, home string) error {
	if err := os.MkdirAll(filepath.Join(home, ".local", "state", "llm-bar", "log"), 0o700); err != nil {
		return fmt.Errorf("couldn't make the folder for serve's log: %w", err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("couldn't make %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".dev.llm-bar.serve-*.plist")
	if err != nil {
		return fmt.Errorf("couldn't write the agent: %w", err)
	}
	defer os.Remove(tmp.Name()) // gone after the rename
	if _, err := tmp.WriteString(plist); err != nil {
		tmp.Close()
		return fmt.Errorf("couldn't write the agent: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("couldn't write the agent: %w", err)
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return fmt.Errorf("couldn't write the agent: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("couldn't write the agent: %w", err)
	}
	return nil
}
