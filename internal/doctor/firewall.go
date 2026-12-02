package doctor

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// FirewallTool is macOS's firewall's command-line tool, which doctor asks
// and the firewall check's fix names.
const FirewallTool = "/usr/libexec/ApplicationFirewall/socketfilterfw"

// A firewall is what socketfilterfw said: its global state, and, while it's
// on, its block all state and its verdict on this llm-bar's own path. It
// isn't asked for its list of apps: that never lists an unsigned binary
// allowed with --add and --unblockapp (herdr-pager's checkpoint 7.2, macOS
// 26.6.2), so the question has to name this one (ADR 0023).
type firewall struct {
	state, blockAll, app          []byte
	stateErr, blockAllErr, appErr error
}

// ownPath is this llm-bar's own real path: env.Executable when set (a
// test's), else os.Executable with its symlinks resolved; "" when neither
// says. It's the one word of a launch that isn't a constant, the firewall's
// question about this binary: internal/repocheck's N8 rule allows it only as
// the direct result of this function, in this package (ADR 0023).
func ownPath(env Env) string {
	if env.Executable != "" {
		return env.Executable
	}
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	real, err := filepath.EvalSymlinks(exe)
	if err != nil {
		return ""
	}
	return real
}

// Executable is this llm-bar's own real path, as doctor asks the firewall
// about it and compares the launchd agent's program with it; "" when it
// can't tell. The setup page's agent runs it (D48).
func Executable() string { return ownPath(Env{}) }

// The firewall's global state, as `socketfilterfw --getglobalstate` prints
// it: "Firewall is enabled. (State = 1)".
var stateRE = regexp.MustCompile(`State = (\d+)`)

// globalState is the firewall's state from what --getglobalstate printed:
// 0 off, 1 on, 2 blocking every incoming connection (as older macOS says
// it), or -1 unknown.
func globalState(out []byte, err error) int {
	if err != nil {
		return -1
	}
	text := string(out)
	if m := stateRE.FindStringSubmatch(text); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	switch {
	case strings.Contains(text, "disabled"):
		return 0
	case strings.Contains(text, "block all"):
		return 2
	case strings.Contains(text, "enabled"):
		return 1
	}
	return -1
}

// verdict is what `socketfilterfw --getappblocked <exe>` printed, out, says
// of exe: "allow" for "Incoming connection to <exe> is permitted.", "block"
// for "… is blocked.", or "" for anything else.
func verdict(out []byte, exe string) string {
	switch firstLine(out) {
	case "Incoming connection to " + exe + " is permitted.":
		return "allow"
	case "Incoming connection to " + exe + " is blocked.":
		return "block"
	}
	return ""
}

// checkFirewall checks that the macOS firewall, fw, is off, or on and
// letting this llm-bar, exe, take the bars' connections.
func checkFirewall(fw firewall, exe string) Check {
	c := Check{ID: CheckFirewall, Name: "The firewall"}
	settings := "System Settings → Network → Firewall"
	unknown := func(detail string) Check {
		return fail(c, detail, "Look in "+settings+". If it's on, allow llm-bar in its Options, and turn off Block all incoming connections. Then run llm-bar doctor again.")
	}
	blockAll := fail(c, "on, and blocking all incoming connections, so the bars can't link to serve",
		"In "+settings+" → Options, turn off Block all incoming connections. Then run llm-bar doctor again: llm-bar may still need allowing.")
	switch globalState(fw.state, fw.stateErr) {
	case 0:
		return pass(c, "off: it lets the bars link to serve")
	case 1:
	case 2:
		return blockAll
	default:
		if fw.stateErr != nil {
			return unknown(fmt.Sprintf("couldn't read the firewall's state: %v", fw.stateErr))
		}
		return unknown(fmt.Sprintf("couldn't read the firewall's state from %q", firstLine(fw.state)))
	}

	if fw.blockAllErr == nil && strings.Contains(string(fw.blockAll), "block all state set to enabled") {
		return blockAll
	}
	switch {
	case exe == "":
		return unknown("on, and this llm-bar's own path is unknown, so doctor couldn't ask whether it's allowed")
	case fw.appErr != nil:
		return unknown(fmt.Sprintf("on; couldn't ask it about this llm-bar, %s: %v", exe, fw.appErr))
	}
	q := ShellQuote(exe)
	fix := settings + " → Options: allow llm-bar. A new llm-bar, from an update or a rebuild, needs allowing again. " +
		"Or, as an administrator, run this in Terminal (it asks for your password): " +
		"sudo " + FirewallTool + " --add " + q + " && sudo " + FirewallTool + " --unblockapp " + q
	switch verdict(fw.app, exe) {
	case "allow":
		// "permitted" is the firewall's word for every path it doesn't
		// block, one it was never asked about included, so this can't say
		// llm-bar is allowed: macOS may still ask, the first time serve
		// listens (the checkpoint's stand-in, finding 1).
		return pass(c, "on, and not blocking llm-bar, "+exe+". If macOS hasn't asked about this llm-bar yet, it asks the first time serve listens: choose Allow")
	case "block":
		return fail(c, fmt.Sprintf("on, and blocking llm-bar, %s, so the bars can't link to serve", exe), fix)
	}
	return fail(c, fmt.Sprintf("on, and it doesn't say it allows llm-bar, %s (it says %q), so the bars may not link to serve", exe, firstLine(fw.app)), fix)
}

// ShellQuote is s as one word for a shell: as it is if that's safe, else in
// single quotes. The commands doctor and the setup page show, to be copied
// into Terminal, quote their paths with it.
func ShellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789@%_+=:,./-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// firstLine is out's first line, trimmed.
func firstLine(out []byte) string {
	line, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	return strings.TrimSpace(line)
}
