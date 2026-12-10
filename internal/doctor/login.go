package doctor

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// LaunchdLabel is the launchd agent's label: the agent that runs serve at
// login (D48, contrib/launchd).
const LaunchdLabel = "dev.llm-bar.serve"

// AgentPath is the launchd agent's plist in home:
// ~/Library/LaunchAgents/dev.llm-bar.serve.plist (R8.1).
func AgentPath(home string) string {
	return filepath.Join(home, "Library", "LaunchAgents", LaunchdLabel+".plist")
}

// BrewServicePaths are the places of Homebrew's service file for llm-bar in
// home, as brew services start writes it, beside the agent: the formula's
// service block runs serve (phase 4's R8.4, design §Homebrew's service and
// the page's agent). Today's Homebrew names it sh.brew.llm-bar.plist, an
// older one homebrew.mxcl.llm-bar.plist; in that order (phase 6's D79).
func BrewServicePaths(home string) []string {
	dir := filepath.Join(home, "Library", "LaunchAgents")
	return []string{filepath.Join(dir, "sh.brew.llm-bar.plist"), filepath.Join(dir, "homebrew.mxcl.llm-bar.plist")}
}

// brewServiceFile is the first of BrewServicePaths(home) that's there, as a
// file or a link to one; "" when neither is (D79).
func brewServiceFile(home string) string {
	for _, path := range BrewServicePaths(home) {
		if isFile(path) {
			return path
		}
	}
	return ""
}

// checkStarters warns when two things start serve at login: the setup
// page's launch agent and Homebrew's service (phase 4's R8.7). It's a check
// only when both files are in home, and then a warning: it passes, with a
// fix that says how to remove either. It reads whether the files are there,
// nothing more, and runs no launchctl or brew (ADR 0023).
func checkStarters(home string) (Check, bool) {
	agent, brew := AgentPath(home), brewServiceFile(home)
	if !isFile(agent) || brew == "" {
		return Check{}, false
	}
	shown := tilde(home, agent)
	c := pass(Check{ID: CheckStarters, Name: "Starters of serve"}, fmt.Sprintf(
		"two things start serve at login: the setup page's launch agent, %s, and Homebrew's service, %s. Keep one", shown, tilde(home, brew)))
	c.Fix = "Keep Homebrew's: the setup page's agent names this llm-bar's versioned folder, which brew upgrade removes. " +
		"To remove the agent, run in Terminal: launchctl bootout gui/$(id -u) " + shown + ", then rm " + shown + ". " +
		"Or keep the agent, and remove Homebrew's service: brew services stop llm-bar."
	return c, true
}

// Homebrewed is whether exe, an llm-bar's resolved path, is one Homebrew
// installed: in llm-bar's versioned folder in Homebrew's Cellar, which brew
// upgrade removes, so no agent may name it (phase 4's D74; brew --prefix
// isn't run). The setup page asks it too, so the page and doctor agree
// (phase 6's D79).
func Homebrewed(exe string) bool {
	return strings.Contains(exe, "/Cellar/llm-bar/")
}

// isFile is whether path is there, as a file or a link to one.
func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}

// checkLogin checks that serve runs at login: the launchd agent in home
// runs this llm-bar, exe, and is loaded, which doctor counts from serve
// answering on its control socket (serving). With no agent, Homebrew's
// service file, by either name, counts instead (checkBrewService). It runs
// no launchctl (ADR 0023), so it can't tell a serve started by hand from
// launchd's.
func checkLogin(home, exe string, serving bool) Check {
	c := Check{ID: CheckLogin, Name: "Run at login"}
	plist := AgentPath(home)
	shown := tilde(home, plist)
	switchFix := "Switch to this llm-bar with Run at login on the setup page (llm-bar setup): it rewrites the agent to run this one, " +
		"and gives the commands that reload it."
	if _, err := os.Stat(plist); errors.Is(err, fs.ErrNotExist) {
		if brew := brewServiceFile(home); brew != "" {
			return checkBrewService(c, home, brew, exe, serving)
		}
		if Homebrewed(exe) { // Homebrew's service runs it at login, not the page's agent (D79)
			return fail(c, "off: Homebrew's service for llm-bar isn't there, and no launchd agent at "+shown,
				"Run in Terminal: brew services start llm-bar. It starts serve now and at each login, from a path brew upgrade keeps.")
		}
		return fail(c, "off: no launchd agent at "+shown,
			"Turn on Run at login on the setup page (llm-bar setup): it writes the agent, and gives the one command that loads it.")
	}
	program, err := LaunchdProgram(plist)
	switch {
	case err != nil:
		return fail(c, fmt.Sprintf("couldn't read which program the launchd agent %s runs: %v", shown, err), switchFix)
	case exe != "" && !SameProgram(program, exe):
		return fail(c, fmt.Sprintf("the launchd agent %s runs another llm-bar at login: %s, not this one (%s)", shown, program, exe), switchFix)
	}
	runs := "this llm-bar, " + exe
	if exe == "" {
		runs = program
	}
	if serving {
		return pass(c, fmt.Sprintf("on: the launchd agent %s runs %s at login, and serve answers", LaunchdLabel, runs))
	}
	return fail(c, fmt.Sprintf("the launchd agent %s runs %s at login, but serve doesn't answer: the agent isn't loaded yet, or serve has stopped", LaunchdLabel, runs),
		"Load it now, as below. If that says it's loaded already, serve has stopped: its log, ~/.local/state/llm-bar/log/serve.log, says why. "+
			"To load it, run in Terminal: launchctl bootstrap gui/$(id -u) "+shown)
}

// checkBrewService is checkLogin for a Homebrew install, whose service file
// (brew services start), at path, runs serve at login in place of the
// page's agent: by the same rules, it runs this llm-bar, exe (through the
// formula's opt_bin symlink), and is loaded, which serve answering shows.
// It reads the file only, and runs no brew or launchctl (ADR 0023).
func checkBrewService(c Check, home, path, exe string, serving bool) Check {
	shown := tilde(home, path)
	program, err := LaunchdProgram(path)
	switch {
	case err != nil:
		return fail(c, fmt.Sprintf("couldn't read which program Homebrew's service %s runs: %v", shown, err),
			"Start it again, which rewrites the file: brew services restart llm-bar.")
	case exe != "" && !SameProgram(program, exe):
		return fail(c, fmt.Sprintf("Homebrew's service %s runs another llm-bar at login: %s, not this one (%s)", shown, program, exe),
			"Run the llm-bar Homebrew installed, $(brew --prefix)/bin/llm-bar. Or, to run this one at login, stop Homebrew's service "+
				"(brew services stop llm-bar), then turn on Run at login on the setup page (llm-bar setup).")
	}
	runs := "this llm-bar, " + exe
	if exe == "" {
		runs = program
	}
	if serving {
		return pass(c, fmt.Sprintf("on: Homebrew's service %s runs %s at login, and serve answers", shown, runs))
	}
	return fail(c, fmt.Sprintf("Homebrew's service %s runs %s at login, but serve doesn't answer: the service isn't started, or serve has stopped", shown, runs),
		"Run in Terminal: brew services restart llm-bar. If serve still doesn't answer, its log, $(brew --prefix)/var/log/llm-bar.log, says why.")
}

// LaunchdProgram is the program the launchd agent's plist, at path, runs:
// its Program, or else the first of its ProgramArguments (launchd.plist(5)),
// from the plist's top-level dict. It reads XML plists, as contrib/launchd's
// and the setup page's are. Adapted from herdr-pager's.
func LaunchdProgram(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	type node struct {
		XMLName xml.Name
		Text    string `xml:",chardata"`
		Nodes   []node `xml:",any"`
	}
	var p struct {
		Dict node `xml:"dict"`
	}
	if err := xml.Unmarshal(data, &p); err != nil {
		return "", fmt.Errorf("it isn't an XML plist: %w", err)
	}
	var program, args string
	kids := p.Dict.Nodes
	for i := 0; i+1 < len(kids); i++ {
		k, v := kids[i], kids[i+1]
		if k.XMLName.Local != "key" {
			continue
		}
		switch strings.TrimSpace(k.Text) {
		case "Program":
			if v.XMLName.Local == "string" {
				program = v.Text
			}
		case "ProgramArguments":
			if v.XMLName.Local == "array" && len(v.Nodes) > 0 && v.Nodes[0].XMLName.Local == "string" {
				args = v.Nodes[0].Text
			}
		}
	}
	if program == "" {
		program = args
	}
	if program == "" {
		return "", errors.New("it names no program")
	}
	return program, nil
}

// SameProgram is whether program, as a launchd agent names it, is exe, this
// llm-bar's own path with its symlinks resolved: the same path, or a symlink
// to it.
func SameProgram(program, exe string) bool {
	if program == exe {
		return true
	}
	resolved, err := filepath.EvalSymlinks(program)
	return err == nil && resolved == exe
}
