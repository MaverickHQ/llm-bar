package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/device"
	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/share"
	"github.com/MaverickHQ/llm-bar/internal/surface"
	"github.com/MaverickHQ/llm-bar/kit"
)

// The checks' ids, in the order Run reports them (design §llm-bar doctor
// --json).
const (
	CheckFolder      = "folder"       // llm-bar's folder, ~/.config/llm-bar, mode 0700
	CheckHostKey     = "host_key"     // the Mac's key for the bar's link
	CheckApp         = "app"          // the app: -c's, or the share folder's
	CheckShipped     = "firmware"     // the firmware the share folder ships, which the setup page flashes
	CheckProfile     = "profile"      // the owner's profile
	CheckSecretsMode = "secrets_mode" // the secrets file's mode
	CheckPort        = "port"         // serve's port, 2278: free, or held by serve
	CheckFirewall    = "firewall"     // the macOS firewall: off, or on and not blocking this llm-bar
	CheckLogin       = "login"        // run at login: the launchd agent runs this llm-bar, loaded
	CheckStarters    = "starters"     // a warning, only when both the agent and Homebrew's service start serve (phase 4's R8.7)
	CheckServe       = "serve"        // whether serve runs: its control socket answers
)

// Env is what the checks read, passed in so that tests never reach the
// owner's home.
type Env struct {
	// Home is the user's home: llm-bar's folder is under it.
	Home string
	// App is the app's TOML file from -c; "" for none.
	App string
	// Share is the share folder (share.Dir(): $LLMBAR_SHARE, or beside the
	// binary; D47), whose app is taken when App is ""; "" for none.
	Share string
	// Registry holds the packs the binary has, which the app is loaded with.
	Registry *kit.Registry
	// Getenv reads the environment, for an env: key; nil reads none.
	Getenv func(string) string
	// Profile is the owner's profile, --profile's; "" for the one ProfileOf
	// names for the app.
	Profile string
	// ProfileOf is where the owner's profile of the app at path is kept,
	// ~/.config/llm-bar/<the app's name>.toml (phase 2's D9); nil, or an
	// error, for none.
	ProfileOf func(app string) (string, error)
	// Secrets is the secrets file; "" for its place under Home,
	// ~/.config/llm-bar/secrets.toml (D14).
	Secrets string
	// Ctl is serve's control socket; "" for its place under Home,
	// ~/.local/state/llm-bar/ctl.sock (internal/ctl).
	Ctl string
	// Dial connects to serve's port, to see whether something holds it; nil
	// is net.DialTimeout with a 1 s limit. It dials, never binds, so it never
	// takes the port from a serve that's starting.
	Dial func(network, address string) (net.Conn, error)
	// Executable is this llm-bar's own real path, which the firewall is asked
	// about and the launchd agent's program is compared with; "" for ownPath
	// to find it (os.Executable, its symlinks resolved). Tests set it.
	Executable string
	// Live is --live's: test each key that's set, with one call to its
	// service (R2.2). Without it, doctor makes no network call (R2.3).
	Live bool
}

// A Probe runs one of the Mac's probes, the command argv, whose words are
// constants (internal/repocheck's N8 rule) but for one: the firewall's
// question about this binary ends with ownPath's result (ADR 0023). It gives
// what the command printed on stdout. Tests fake it with recorded output
// (S3-1).
type Probe func(argv ...string) ([]byte, error)

// A Check is one check's verdict: the fields of design §llm-bar doctor
// --json, which internal/setup's DoctorCheck has too.
type Check struct {
	ID     string `json:"id"`            // one of the Check constants
	Name   string `json:"name"`          // what it checks, for people
	OK     bool   `json:"ok"`            // whether it passed
	Detail string `json:"detail"`        // what it found, for people
	Fix    string `json:"fix,omitempty"` // what to do, in plain words, when it fails, or when it passes with a warning
}

// warns is whether c is a warning: it passes, with a fix (CheckStarters).
func (c Check) warns() bool { return c.OK && c.Fix != "" }

// A Report is every check, in order, and whether all passed. A warning
// passes.
type Report struct {
	OK     bool    `json:"ok"`
	Checks []Check `json:"checks"`
}

// quick is how long doctor waits, in all, for the Mac's probes and serve's
// answer, so that without --live it answers within N2's 2 s, with room to
// read its files. A probe or a serve that hasn't answered by then is
// reported as not answering.
const quick = 1500 * time.Millisecond

// errSlow is a probe's error when doctor stopped waiting for it.
var errSlow = fmt.Errorf("no answer within %v", quick)

// Run runs every check in env, with the Mac's real probes, each ended when
// doctor stops waiting for it.
func Run(env Env) Report {
	return RunWith(env, func(argv ...string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), quick)
		defer cancel()
		return exec.CommandContext(ctx, argv[0], argv[1:]...).Output()
	})
}

// within is call's answer, or errSlow if it hasn't answered by deadline:
// doctor stops waiting for it, so a probe that hangs can't hold doctor
// past N2 (the real runner's own timeout then ends its process).
func within(deadline time.Time, call func() ([]byte, error)) ([]byte, error) {
	wait := time.Until(deadline)
	if wait <= 0 {
		return nil, errSlow
	}
	type answer struct {
		out []byte
		err error
	}
	ch := make(chan answer, 1)
	go func() {
		out, err := call()
		ch <- answer{out, err}
	}()
	t := time.NewTimer(wait)
	defer t.Stop()
	select {
	case a := <-ch:
		return a.out, a.err
	case <-t.C:
		return nil, errSlow
	}
}

// RunWith runs every check in env, with probe for the Mac's probes. Every
// probe is called here, in this function's body, with constant words, so
// internal/repocheck sees each one. The Mac's probes and serve's answer
// share one deadline, quick (N2); --live's calls come after, with their own.
func RunWith(env Env, probe Probe) Report {
	deadline := time.Now().Add(quick)
	dir := filepath.Join(env.Home, ".config", "llm-bar")
	_, err := os.Stat(filepath.Join(dir, surface.HostKeyFile))
	hadKey := err == nil
	// As serve makes them: the folder, mode 0700, and the key in it.
	signer, keyErr := surface.HostKey(dir)
	if env.Secrets == "" {
		env.Secrets = filepath.Join(dir, "secrets.toml")
	}
	if env.Getenv == nil {
		env.Getenv = func(string) string { return "" }
	}
	if env.Ctl == "" {
		env.Ctl = filepath.Join(env.Home, ".local", "state", "llm-bar", "ctl.sock")
	}
	if env.Dial == nil {
		env.Dial = func(network, address string) (net.Conn, error) {
			wait := min(time.Second, time.Until(deadline))
			if wait <= 0 {
				return nil, errSlow
			}
			return net.DialTimeout(network, address, wait)
		}
	}
	env.Executable = ownPath(env)

	// The firewall, asked while serve is: its state; then, while it's on,
	// whether it blocks all incoming connections, and its verdict on this
	// llm-bar's own path, the one word of a launch that isn't a constant
	// (ADR 0023).
	var fw firewall
	asked := make(chan struct{})
	go func() {
		defer close(asked)
		fw.state, fw.stateErr = within(deadline, func() ([]byte, error) { return probe(FirewallTool, "--getglobalstate") })
		if globalState(fw.state, fw.stateErr) != 1 {
			return
		}
		fw.blockAll, fw.blockAllErr = within(deadline, func() ([]byte, error) { return probe(FirewallTool, "--getblockall") })
		if env.Executable != "" {
			fw.app, fw.appErr = within(deadline, func() ([]byte, error) { return probe(FirewallTool, "--getappblocked", ownPath(env)) })
		}
	}()

	app := checkApp(env)
	prof := checkProfile(env, app)
	st, serveErr := serveStatus(env.Ctl, deadline)
	port := dialPort(env, app.listen)
	// Who holds the port, when serve doesn't: every TCP listener, since the
	// port can't be one of lsof's words.
	var lsof []byte
	if port.held && serveErr != nil {
		lsof, _ = within(deadline, func() ([]byte, error) { return probe("lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fpcn") })
	}
	<-asked

	r := Report{Checks: []Check{
		checkFolder(env.Home, dir),
		checkHostKey(env.Home, dir, signer, hadKey, keyErr),
		app.Check,
	}}
	if env.Share != "" {
		r.Checks = append(r.Checks, checkShipped(env))
	}
	r.Checks = append(r.Checks, []Check{
		prof.Check,
		checkSecretsMode(env.Home, env.Secrets, secretsProblem(env, app)),
	}...)
	r.Checks = append(r.Checks, checkKeys(env, app, prof.path)...)
	r.Checks = append(r.Checks, checkPort(port, serveErr == nil, lsof), checkFirewall(fw, env.Executable),
		checkLogin(env.Home, env.Executable, serveErr == nil))
	if c, ok := checkStarters(env.Home); ok {
		r.Checks = append(r.Checks, c)
	}
	devs, devsErr := devices.Load(filepath.Join(dir, devices.File))
	r.Checks = append(r.Checks, checkServe(env.Home, env.Ctl, serveErr, len(devs)))
	r.Checks = append(r.Checks, checkBars(env, devs, devsErr, st)...)
	r.OK = !slices.ContainsFunc(r.Checks, func(c Check) bool { return !c.OK })
	return r
}

// maxSocketPath is the longest path macOS takes for a Unix socket: its
// sockaddr_un's sun_path is 104 bytes, the closing NUL included.
const maxSocketPath = 103

// checkServe checks that serve runs: its control socket, at path, answered
// status, or err says why not. paired is how many bars devices.toml holds.
func checkServe(home, path string, err error, paired int) Check {
	c := Check{ID: CheckServe, Name: "llm-bar serve"}
	start := "Start it: turn on Run at login on the setup page (llm-bar setup), or run llm-bar serve in a Terminal."
	switch {
	case len(path) > maxSocketPath:
		// The dial's own words would be "connect: invalid argument".
		return fail(c, fmt.Sprintf("its control socket's path, %s, is too long: %d bytes, and macOS takes at most %d for a socket, so serve can't listen there", tilde(home, path), len(path), maxSocketPath),
			"Run llm-bar as a user whose home folder has a shorter path, or with HOME set to a shorter folder.")
	case errors.Is(err, ctl.ErrNotRunning):
		return fail(c, "not running: nothing answers on its control socket, "+tilde(home, path), start)
	case err != nil:
		return fail(c, fmt.Sprintf("its control socket, %s, didn't answer: %v", tilde(home, path), err),
			"Stop it, then start it again. "+start)
	case paired == 0:
		return pass(c, "running; no bar is paired yet: pair one on the setup page (llm-bar setup)")
	}
	return pass(c, "running: it answers on its control socket")
}

// checkBars checks each bar devices.toml holds, devs (or devsErr, why it
// won't load): whether it's linked to serve, by serve's status st (nil when
// serve doesn't answer), and, for each linked one, its firmware against the
// version this llm-bar ships.
func checkBars(env Env, devs []devices.Device, devsErr error, st *ctl.Status) []Check {
	file := tilde(env.Home, filepath.Join(env.Home, ".config", "llm-bar", devices.File))
	if devsErr != nil {
		return []Check{fail(Check{ID: "bar:" + devices.File, Name: "The paired bars"}, devsErr.Error(),
			"Fix that line of "+file+", or revoke the bar and pair it again on the setup page (llm-bar setup).")}
	}
	shipped, from := shippedVersion(env.Share)
	var out, fws []Check
	for _, d := range devs {
		c := Check{ID: "bar:" + d.Name, Name: d.Name}
		if st == nil {
			out = append(out, fail(c, "paired; not linked, since serve isn't running", "Start serve first: the serve check says how."))
			continue
		}
		i := slices.IndexFunc(st.Devices, func(s ctl.DeviceStatus) bool { return s.Name == d.Name })
		if i < 0 || !st.Devices[i].Connected {
			out = append(out, fail(c, "paired; not linked to serve",
				"Check that the bar is on and has Wi-Fi: its screen says why it can't link. If the firewall check fails, fix that first."))
			continue
		}
		out = append(out, pass(c, "linked to serve"))
		fws = append(fws, checkFirmware(d.Name, st.Devices[i].FW, shipped, from))
	}
	return append(out, fws...)
}

// checkFirmware checks that bar name's firmware, fw from its hello, is the
// version this llm-bar ships, shipped, from where from says.
func checkFirmware(name, fw, shipped, from string) Check {
	c := Check{ID: "firmware:" + name, Name: name + "'s firmware"}
	update := "Update it on the setup page (llm-bar setup): Manage, The bar, Update, and keep its settings when it asks."
	switch fw {
	case "":
		return fail(c, fmt.Sprintf("the bar didn't say its version; %s ships %s", from, shipped), update)
	case shipped:
		return pass(c, fmt.Sprintf("%s, as %s ships", fw, from))
	}
	return fail(c, fmt.Sprintf("the bar runs %s; %s ships %s", fw, from, shipped), update)
}

// checkShipped checks the firmware the share folder ships (D45, D47), which
// the setup page flashes: its folder and its manifest's version. Run from
// source there's no share folder, and `setup --firmware` names the firmware.
func checkShipped(env Env) Check {
	c := Check{ID: CheckShipped, Name: "The firmware to flash"}
	dir := share.Firmware(env.Share)
	shipped, from := shippedVersion(env.Share)
	if from != fromShare {
		return fail(c, "no firmware manifest in "+tilde(env.Home, dir),
			"Unpack llm-bar's release archive again: its share/llm-bar/firmware holds the firmware the setup page flashes.")
	}
	return pass(c, fmt.Sprintf("%s, in %s", shipped, tilde(env.Home, dir)))
}

// fromShare is shippedVersion's word for a version from the share folder.
const fromShare = "the share folder's firmware"

// shippedVersion is the firmware's version this llm-bar ships, and where it
// says so: the share folder's firmware manifest (D45, D47), or else this
// binary's own version, which is the firmware's it was built with.
func shippedVersion(dir string) (version, from string) {
	if dir != "" {
		var m struct {
			Version string `json:"version"`
		}
		data, err := os.ReadFile(filepath.Join(share.Firmware(dir), "manifest.json"))
		if err == nil && json.Unmarshal(data, &m) == nil && m.Version != "" {
			return m.Version, fromShare
		}
	}
	return device.Version(), "this llm-bar"
}

// DefaultListen is serve's listener when the app's server.listen doesn't
// set one, as cmd/llm-bar's serve has it: :2278 (phase 1's D11).
const DefaultListen = "0.0.0.0:2278"

// ctlTimeout bounds the call to serve's control socket.
const ctlTimeout = time.Second

// serveStatus asks serve, on its control socket at path, for its status,
// waiting at most ctlTimeout and not past deadline: an error when it doesn't
// answer (ctl.ErrNotRunning when nothing listens).
func serveStatus(path string, deadline time.Time) (*ctl.Status, error) {
	if limit := time.Now().Add(ctlTimeout); limit.Before(deadline) {
		deadline = limit
	}
	ctx, cancel := context.WithDeadline(context.Background(), deadline)
	defer cancel()
	reply, err := ctl.Call(ctx, path, ctl.Request{T: ctl.TypeStatus})
	switch {
	case err != nil:
		return nil, err
	case !reply.OK || reply.Status == nil:
		return nil, fmt.Errorf("serve answered status with %q", reply.Error)
	}
	return reply.Status, nil
}

// A port is what a dial to serve's port found: held (it answered), free
// (refused), or neither, with err.
type port struct {
	listen, number string
	held           bool
	err            error
}

// dialPort dials serve's port, listen's (DefaultListen's when ""), on
// 127.0.0.1 when it listens on every address. It dials rather than binds,
// so it never takes the port from a serve that's starting, nor makes the
// firewall ask about doctor.
func dialPort(env Env, listen string) port {
	if listen == "" {
		listen = DefaultListen
	}
	host, number, err := net.SplitHostPort(listen)
	if err != nil { // the app's check refuses it; the default is good
		host, number = "", "2278"
	}
	// Never a name: doctor makes no lookup without --live (R2.3). serve on
	// a name listens on this Mac, which 127.0.0.1 reaches too.
	if ip := net.ParseIP(host); host == "" || ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	p := port{listen: listen, number: number}
	conn, err := env.Dial("tcp", net.JoinHostPort(host, number))
	switch {
	case err == nil:
		conn.Close()
		p.held = true
	case !errors.Is(err, syscall.ECONNREFUSED):
		p.err = err
	}
	return p
}

// checkPort checks that serve can have its port, p: free, or held by serve,
// which answers on its control socket (serving). lsof is lsof's list of TCP
// listeners when something else holds it, to name it.
func checkPort(p port, serving bool, lsof []byte) Check {
	c := Check{ID: CheckPort, Name: "Port " + p.number}
	find := "lsof -nP -iTCP:" + p.number + " -sTCP:LISTEN"
	another := " If it's another llm-bar serve, started in a Terminal, stop that one: one serve serves every bar."
	switch {
	case p.held && serving:
		return pass(c, "held by llm-bar serve, which answers on its control socket")
	case p.held:
		if who := holder(lsof, p.number); who != "" {
			return fail(c, fmt.Sprintf("held by %s, so serve can't listen on it (%s)", who, p.listen),
				"Stop "+who+", then start serve."+another)
		}
		return fail(c, fmt.Sprintf("held by another program, so serve can't listen on it (%s)", p.listen),
			"Stop it, then start serve."+another+" To find it, run: "+find)
	case p.err != nil:
		return fail(c, fmt.Sprintf("couldn't tell whether port %s is free: %v", p.number, p.err),
			"See whether a program listens on it with: "+find)
	}
	return pass(c, fmt.Sprintf("free for serve (%s): nothing listens on it", p.listen))
}

// holder is who holds TCP port number, from lsof's field output (-Fpcn):
// "nc (pid 4242)", or "" if no listener there has it.
func holder(lsof []byte, number string) string {
	var pid, command string
	for line := range strings.Lines(string(lsof)) {
		line = strings.TrimRight(line, "\r\n")
		if line == "" {
			continue
		}
		switch v := line[1:]; line[0] {
		case 'p':
			pid, command = v, ""
		case 'c':
			command = v
		case 'n':
			if i := strings.LastIndex(v, ":"); i >= 0 && v[i+1:] == number && pid != "" {
				if command == "" {
					return "pid " + pid
				}
				return command + " (pid " + pid + ")"
			}
		}
	}
	return ""
}

func pass(c Check, detail string) Check {
	c.OK, c.Detail = true, detail
	return c
}

func fail(c Check, detail, fix string) Check {
	c.OK, c.Detail, c.Fix = false, detail, fix
	return c
}

// tilde is path with home written as ~, as people read it.
func tilde(home, path string) string {
	if rel, err := filepath.Rel(home, path); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
		if rel == "." {
			return "~"
		}
		return "~/" + rel
	}
	return path
}

// checkFolder checks that llm-bar's folder, dir, is a folder only its owner
// can open: mode 0700.
func checkFolder(home, dir string) Check {
	c := Check{ID: CheckFolder, Name: "llm-bar's folder"}
	info, err := os.Stat(dir)
	switch {
	case err != nil:
		return fail(c, fmt.Sprintf("couldn't make %s: %v", tilde(home, dir), err),
			"Check that your home folder is yours and has room, then run llm-bar doctor again: it makes the folder.")
	case !info.IsDir():
		return fail(c, tilde(home, dir)+" isn't a folder",
			"Move "+tilde(home, dir)+" aside, then run llm-bar doctor again: it makes the folder.")
	case info.Mode().Perm() != 0o700:
		return fail(c, fmt.Sprintf("%s has mode %04o, so others can read it", tilde(home, dir), info.Mode().Perm()),
			"Make it yours alone: run chmod 700 "+tilde(home, dir))
	}
	return pass(c, tilde(home, dir)+", mode 0700")
}

// checkHostKey checks the Mac's key for the bar's link: what surface.HostKey
// gave, signer or err. hadKey is whether it was there before.
func checkHostKey(home, dir string, signer ssh.Signer, hadKey bool, err error) Check {
	c := Check{ID: CheckHostKey, Name: "The Mac's key"}
	path := tilde(home, filepath.Join(dir, surface.HostKeyFile))
	if err != nil {
		if hadKey {
			return fail(c, fmt.Sprintf("%s won't load: %v", path, err),
				"Move "+path+" aside, and run llm-bar doctor again for a new key. Then pair each bar again on the setup page (llm-bar setup): each knows the Mac by its key.")
		}
		return fail(c, fmt.Sprintf("couldn't make %s: %v", path, err),
			"Fix llm-bar's folder first (the check above), then run llm-bar doctor again: it makes the key.")
	}
	made := ""
	if !hadKey {
		made = ", made now"
	}
	return pass(c, fmt.Sprintf("%s, %s%s", ssh.FingerprintSHA256(signer.PublicKey()), path, made))
}

// An app is the app check, and the app it found: its path, "" for none.
type app struct {
	Check
	path   string
	listen string // its server.listen, "" if unset
}

// checkApp finds the app, -c's or else the share folder's (D47), and loads
// it alone, as check would with no profile.
func checkApp(env Env) app {
	c := Check{ID: CheckApp, Name: "The app"}
	path, from := env.App, "from -c"
	again := "Give -c the path of the app's llm-bar.toml."
	if path == "" && env.Share != "" {
		path, from = share.App(env.Share), "from the share folder"
		again = "The share folder has lost its app: unpack llm-bar's archive again, and run the llm-bar in it."
	}
	if path == "" {
		return app{Check: fail(c, "no app: no -c, and no share folder beside this llm-bar",
			"Run the llm-bar in the unpacked archive (its bin/llm-bar), whose share/llm-bar folder holds the app. In a checkout, give the app with -c apps/travel-bar/llm-bar.toml.")}
	}
	if _, err := os.Stat(path); err != nil {
		return app{Check: fail(c, fmt.Sprintf("%s, %s, isn't there: %v", path, from, err), again)}
	}
	loaded, problems := config.Load(path, "", "", config.WithRegistry(env.Registry))
	if problems = slices.DeleteFunc(problems, keyProblem); len(problems) > 0 {
		return app{Check: fail(c, fmt.Sprintf("%s, %s, doesn't load: %s", path, from, problems[0]),
			"Fix that line of the app, or unpack llm-bar's archive again, for the app it ships. To list every problem, run: llm-bar check -c "+ShellQuote(path))}
	}
	return app{Check: pass(c, fmt.Sprintf("%s, %s: it loads", path, from)), path: path, listen: loaded.Listen}
}

// checkProfile checks the owner's profile of the app a found.
func checkProfile(env Env, a app) profile {
	c := Check{ID: CheckProfile, Name: "Your profile"}
	setup := "Make it on the setup page: run llm-bar setup, and follow the Setup line."
	path := env.Profile
	if path == "" {
		if a.path == "" {
			return profile{Check: fail(c, "no app, so no profile to look for",
				"Fix the app check first. Then make your profile on the setup page: run llm-bar setup.")}
		}
		var err error
		if env.ProfileOf == nil {
			err = errors.New("no place for it")
		} else {
			path, err = env.ProfileOf(a.path)
		}
		if err != nil {
			return profile{Check: fail(c, fmt.Sprintf("couldn't tell where the app's profile is: %v", err), setup)}
		}
	}
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		return profile{Check: fail(c, "no profile at "+tilde(env.Home, path), setup)}
	} else if err != nil {
		return profile{Check: fail(c, fmt.Sprintf("couldn't read %s: %v", tilde(env.Home, path), err), setup)}
	}
	if a.path == "" {
		return profile{Check: fail(c, tilde(env.Home, path)+" is there, but with no app to check it against",
			"Fix the app check first, then run llm-bar doctor again."), path: path}
	}
	// As check loads it, with the secrets file. A problem with that file
	// itself is the secrets_mode check's, and a missing key is the keys'.
	_, problems := config.Load(a.path, path, env.Secrets, config.WithRegistry(env.Registry))
	problems = slices.DeleteFunc(problems, func(p config.Problem) bool { return p.File == env.Secrets || keyProblem(p) })
	if len(problems) > 0 {
		return profile{Check: fail(c, fmt.Sprintf("%s doesn't pass check: %s", tilde(env.Home, path), problems[0]),
			"Fix it on the setup page (llm-bar setup), or fix that line by hand. To list every problem, run: llm-bar check -c "+ShellQuote(a.path)+" --profile "+ShellQuote(path)), path: path}
	}
	return profile{Check: pass(c, tilde(env.Home, path)+": check passes"), path: path}
}

// A profile is the profile check, and the profile it found: its path, ""
// for none.
type profile struct {
	Check
	path string
}

// keyProblem is whether p is check's problem of a provider an op calls
// whose key isn't set ("llm.providers.<name>.key: no key: …"): the keys'
// checks report that, so the app and profile checks don't.
func keyProblem(p config.Problem) bool {
	// A provider with its own base_url and no key line is the app's to fix,
	// not a key to set: the keys' checks skip a provider with no key named.
	return strings.HasPrefix(p.Field, "llm.providers.") && strings.HasSuffix(p.Field, ".key") && strings.HasPrefix(p.What, "no key") &&
		!strings.Contains(p.What, "base_url")
}

// packKeys are the keys a pack's sources read from the pack's own table of
// the secrets file, by pack (D14, D40): TfL's app_key (packs/tfl), where to
// get it (R6.1), and --live's test of it (R6.4). The other packs read none.
var packKeys = map[string]struct {
	key, name, get string
	test           func(*kit.Registry, config.App) tested
}{
	"tfl": {"app_key", "The TfL key", "Get a free key from TfL's API portal, api-portal.tfl.gov.uk", testTfL},
}

// checkKeys checks each key the app at a names, as loaded with the profile
// (which picks the ops' provider) and the secrets file: each source pack's
// key, then each provider's, by name. A provider no op calls has its key
// reported unused, which passes (D43). It says whether each is set, never
// what it is. With --live, each key that's set is tested with one call
// (R2.2), except a provider's whose terms the owner hasn't accepted, which
// gets none (R7.5, config.NeedsOwner).
func checkKeys(env Env, a app, profile string) []Check {
	if a.path == "" {
		return nil // the app check says why
	}
	opts := config.WithRegistry(env.Registry)
	loaded, problems := config.Load(a.path, profile, env.Secrets, opts)
	if loaded.Providers == nil { // the profile wouldn't parse: the profile check says so
		loaded, problems = config.Load(a.path, "", env.Secrets, opts)
	}
	refused := slices.ContainsFunc(problems, func(p config.Problem) bool { return p.File == env.Secrets })
	file := tilde(env.Home, env.Secrets)
	keySet := "llm-bar key set "
	if env.App != "" { // key set knows a provider's key only from the app: -c's
		keySet += "-c " + ShellQuote(env.App) + " "
	}
	page := "on the setup page (llm-bar setup), or in Terminal: " + keySet
	secret := func(c Check, table, key, fix string) Check {
		where := fmt.Sprintf("[%s] %s in %s", table, key, file)
		switch {
		case refused:
			return fail(c, "can't tell: llm-bar won't read "+file+" until the secrets file's check passes",
				"Fix the secrets file first: the secrets file's check says how.")
		case loaded.Secrets[table][key] != "":
			return pass(c, "set, as "+where)
		}
		return fail(c, "not set: no "+where, fix)
	}

	var out []Check
	seen := map[string]bool{}
	for _, s := range loaded.Sources {
		pack, _, _ := strings.Cut(s.Pack, ".")
		k, ok := packKeys[pack]
		if !ok || seen[pack] {
			continue
		}
		seen[pack] = true
		fix := k.get + ", then set it " + page + pack
		c := secret(Check{ID: "key:" + pack, Name: k.name}, pack, k.key, fix)
		if env.Live && c.OK && k.test != nil {
			c = liveCheck(c, k.test(env.Registry, loaded), "TfL doesn't take this key. "+fix)
		}
		out = append(out, c)
	}

	models := map[string]string{} // by provider: the model its first op calls, as check --live's
	for _, op := range loaded.Ops {
		if _, ok := models[op.Provider]; !ok {
			models[op.Provider], _ = op.Params.String("model")
		}
	}
	needsOwner := config.NeedsOwner(loaded)
	for _, name := range slices.Sorted(maps.Keys(loaded.Providers)) {
		p := loaded.Providers[name]
		if p.KeyFrom == "" {
			continue // the app names no key: the SDK's own, as check allows
		}
		c := Check{ID: "key:" + name, Name: name + "'s key"}
		kind, ref, _ := strings.Cut(p.KeyFrom, ":")
		model, used := models[name]
		fix := "Get a key from " + name + "'s console, then set it on the setup page's AI station (llm-bar setup), or in Terminal: " + keySet + name
		switch {
		case !used:
			out = append(out, pass(c, "unused: no op calls "+name))
			continue
		case kind == "env" && env.Getenv(ref) != "":
			c = pass(c, "set, from the environment's "+ref)
			fix = "Set a key " + name + " takes as " + ref + " in the environment llm-bar runs in."
		case kind == "env":
			out = append(out, fail(c, "not set: the environment has no "+ref,
				"Set "+ref+" in the environment llm-bar runs in: the setup page can't, and serve at login doesn't see your shell's. (A key the app names as secret:<name> is kept in "+file+" instead, by llm-bar key set.)"))
			continue
		default:
			c = secret(c, "llm", ref, fix)
		}
		switch {
		case !env.Live || !c.OK:
		case slices.Contains(needsOwner, name):
			c = pass(c, c.Detail+"; not tested: you haven't accepted "+name+"'s terms yet, so nothing calls it. The setup page's AI station shows them (llm-bar setup)")
		default:
			c = liveCheck(c, testProvider(name, p, model), name+" doesn't take this key. "+fix)
		}
		out = append(out, c)
	}
	return out
}

// secretsProblem is config's first problem with the secrets file, loaded
// beside the app a found, or nil; nil too with no app.
func secretsProblem(env Env, a app) *config.Problem {
	if a.path == "" {
		return nil
	}
	_, problems := config.Load(a.path, "", env.Secrets, config.WithRegistry(env.Registry))
	for _, p := range problems {
		if p.File == env.Secrets {
			return &p
		}
	}
	return nil
}

// checkSecretsMode checks that the secrets file, at path, is its owner's
// alone, as config's loader needs: mode 0600; and that it loads (problem is
// config's, if not). A file that isn't there yet passes: the keys' checks
// say what's missing. The loader's words aren't passed on, since a TOML
// error can quote the file, which holds keys: only the line is.
func checkSecretsMode(home, path string, problem *config.Problem) Check {
	c := Check{ID: CheckSecretsMode, Name: "The secrets file"}
	info, err := os.Stat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return pass(c, "none yet at "+tilde(home, path)+": setting a key makes it, mode 0600")
	case err != nil:
		return fail(c, fmt.Sprintf("couldn't read %s: %v", tilde(home, path), err),
			"Check that the file is yours: run ls -l "+tilde(home, path))
	case info.Mode().Perm()&0o077 != 0:
		return fail(c, fmt.Sprintf("%s has mode %04o, so others can read your keys: llm-bar won't use it until it's 0600", tilde(home, path), info.Mode().Perm()),
			"Make it yours alone: run chmod 600 "+tilde(home, path))
	case problem != nil:
		where := "it isn't TOML llm-bar can read"
		if problem.Line > 0 {
			where = fmt.Sprintf("line %d isn't TOML llm-bar can read", problem.Line)
		}
		return fail(c, fmt.Sprintf("%s won't load: %s, so llm-bar uses none of its keys", tilde(home, path), where),
			"Fix that line by hand (the file holds your keys: never share it). Or move the file aside, and set each key again on the setup page (llm-bar setup).")
	}
	return pass(c, fmt.Sprintf("%s, mode %04o", tilde(home, path), info.Mode().Perm()))
}

// WriteText prints r for people: each check's verdict and what it found,
// each failing check's and each warning's fix, and how many fail.
func (r Report) WriteText(w io.Writer) error {
	width := 0
	for _, c := range r.Checks {
		width = max(width, len(c.Name))
	}
	var b strings.Builder
	failed, warned := 0, 0
	for _, c := range r.Checks {
		verdict := "ok  "
		switch {
		case !c.OK:
			verdict = "FAIL"
			failed++
		case c.warns():
			verdict = "warn"
			warned++
		}
		fmt.Fprintf(&b, "%s  %-*s  %s\n", verdict, width, c.Name, c.Detail)
		if c.Fix != "" {
			fmt.Fprintf(&b, "      Fix: %s\n", c.Fix)
		}
	}
	switch {
	case failed == 0 && warned == 0:
		fmt.Fprintf(&b, "\nEvery check passes.\n")
	case failed == 0:
		fmt.Fprintf(&b, "\nEvery check passes, %d with a warning.\n", warned)
	case failed == 1:
		fmt.Fprintf(&b, "\n1 check of %d fails.\n", len(r.Checks))
	default:
		fmt.Fprintf(&b, "\n%d checks of %d fail.\n", failed, len(r.Checks))
	}
	_, err := io.WriteString(w, b.String())
	return err
}
