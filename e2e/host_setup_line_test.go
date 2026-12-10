package e2e

import (
	"crypto/ed25519"
	"crypto/rand"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/link/provision"
	"github.com/MaverickHQ/llm-bar/internal/surface"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// Lane page's 7.7 (S1-13; phase 3's R1, R9, R12.2): the whole Setup line,
// from an empty HOME to the first board, through the page's API as its
// script calls it, with llm-bar setup, serve and devsim each running as on
// the Mac: fixturesrv for TfL, the fake LLM for Claude, and devsim pairing
// over a pty, then dialling serve.

// The planted secrets: each must reach only its own place (N7).
const (
	lineTfLKey    = "tfl-" + "PLANTED-77"
	lineClaudeKey = "sk-ant-" + "PLANTED-77"
	linePassword  = "wifi-" + "PLANTED-77"
)

// A setupLine is the Setup line's run: the rig, the page, the bar linked to
// serve, and the files the test had put in HOME before the page started.
type setupLine struct {
	r      *rig
	page   *setupPage
	bar    *devsim.Device
	before map[string]bool
	// profile is the profile's path, script the fake LLM's script for
	// serve, and dir llm-bar's folder in HOME.
	profile, script, dir string
}

// pageApp writes a copy of the rig's app beside it, listening on serve's
// default port, 2278, in place of the rig's free port, and returns its path:
// the port the setup page offers the bar. Nothing listens there in the test.
func pageApp(t *testing.T, app string) string {
	t.Helper()
	b, err := os.ReadFile(app)
	if err != nil {
		t.Fatal(err)
	}
	page := replaceOnce(t, string(b), `listen = "127.0.0.1:0"`, `listen = "127.0.0.1:2278"`)
	path := filepath.Join(filepath.Dir(app), "travel-bar-page.toml")
	if err := os.WriteFile(path, []byte(page), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// filesIn are the files under dir, by their paths from it.
func filesIn(t *testing.T, dir string) map[string]bool {
	t.Helper()
	out := map[string]bool{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			rel, _ := filepath.Rel(dir, path)
			out[filepath.ToSlash(rel)] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// setupStation saves one station's part of the draft (R1.8), as the page's
// save box does, and fails the test unless it's saved.
func (p *setupPage) setupStation(t *testing.T, station string, edit func(draft map[string]any)) {
	t.Helper()
	var state struct {
		Hash    string         `json:"hash"`
		Profile map[string]any `json:"profile"`
	}
	if code := p.call(t, http.MethodGet, "/api/state", nil, &state); code != http.StatusOK {
		t.Fatalf("GET /api/state: %d", code)
	}
	if edit != nil {
		edit(state.Profile)
	}
	var saved struct {
		Problems []string `json:"problems"`
		Error    string   `json:"error"`
	}
	if code := p.call(t, http.MethodPost, "/api/save", map[string]any{"draft": state.Profile, "base": state.Hash, "station": station}, &saved); code != http.StatusOK {
		t.Fatalf("saving the %s station: %d %+v", station, code, saved)
	}
}

// runSetupLine runs the whole Setup line through the page's API (R1.2):
// This Mac; the TfL key; Claude Opus 5.5 with Anthropic's terms; its key; a
// stop; two tube lines; the defaults; Wi-Fi, held by the page until Pair;
// pair, with BOOT on devsim; and run at login, with consent. The test then
// starts serve itself, in place of the command the page gives, and the bar
// dials it. A session starts, so serve sends the board.
//
// devsim's USB side pairs with the provisioning fixtures' key, whose private
// half isn't in the repository, so the bar that dials serve is bar-01 with a
// key the test makes and puts in its entry, as a bar's own would be.
func runSetupLine(t *testing.T) *setupLine {
	t.Helper()
	line := startSetupLine(t, llmBar)
	r, p, dir, profile := line.r, line.page, line.dir, line.profile
	ok := func(what string, code int) {
		t.Helper()
		if code != http.StatusOK {
			t.Fatalf("%s: %d; want 200", what, code)
		}
	}
	// Run at login, with consent: the page writes the agent, and gives the command.
	var login struct {
		Written  bool     `json:"written"`
		Commands []string `json:"commands"`
	}
	ok("POST /api/login", p.call(t, http.MethodPost, "/api/login", map[string]bool{"on": true, "consent": true}, &login))
	if !login.Written || len(login.Commands) == 0 {
		t.Fatalf("run at login: %+v; want the agent written and its command", login)
	}

	// In place of the command: serve, on the profile the page wrote.
	r.serve(t, "--profile", profile, "--clock", noon, "--llm-script", line.script)
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	r.dev, err = ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(r.dev.PublicKey())))
	if err := devices.Replace(filepath.Join(dir, devices.File), devices.Device{Name: "bar-01", Key: key, PublicKey: r.dev.PublicKey(), Added: time.Now()}); err != nil {
		t.Fatal(err)
	}
	host, err := surface.HostKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	r.host = host.PublicKey()
	line.bar = r.pager(t)
	r.on(t)
	return line
}

// startSetupLine runs the Setup line through the page's API up to Run at
// login (R1.2), with bin as the llm-bar that runs setup, and extra after
// setup's flags: This Mac; the TfL key; Claude Opus 5.5 with Anthropic's
// terms; its key; a stop; two tube lines; the defaults; Wi-Fi, held by the
// page until Pair; and pair, with BOOT on devsim.
func startSetupLine(t *testing.T, bin string, extra ...string) *setupLine {
	t.Helper()
	needPairableName(t)
	home, err := os.MkdirTemp("", "lb") // short: macOS's socket paths are at most 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	root := shiftedFixtures(t, 0)
	fx, err := fixturesrv.Start(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fx.Close)
	r := &rig{home: home, root: root, fx: fx, stderr: &syncBuffer{}}
	r.fixture(t, "tfl/arrivals_home.json", arrivalsJSON(t,
		prediction{"V453", stop, "453", "Marylebone", "12:15:30"}, prediction{"V88", stop, "88", "Camden Town", "12:07:30"}))
	fx.Script(arrivalsURL, fixturesrv.Reply{File: "tfl/arrivals_home.json"})
	fx.Script(disruptionsURL, fixturesrv.Reply{File: "tfl/line_disruption.json"})
	fx.Script(statusURL, fixturesrv.Reply{File: "tfl/tube_status.json"})
	fx.Script("/v1/forecast", fixturesrv.Reply{File: "openmeteo/hourly.json"})
	r.app = r.writeApp(t, nil)
	// The page offers the bar the port in the app's server.listen (phase 4's
	// code review, C14). The rig's serve listens on a free port, 0, which no
	// bar can be told, so the page runs on the same app at serve's own port;
	// devsim dials the rig's serve itself.
	serveApp := r.app
	r.app = pageApp(t, serveApp)
	script := r.llmScript(t, fakeBrief) // Claude, as the fake LLM stands in for it
	line := &setupLine{r: r, before: filesIn(t, home)}

	dir := filepath.Join(home, ".config", "llm-bar")
	profile := filepath.Join(dir, "travel-bar.toml")
	p := r.startSetupWith(t, bin, profile, extra...)
	r.app = serveApp
	line.page, line.profile, line.script, line.dir = p, profile, script, dir
	ok := func(what string, code int) {
		t.Helper()
		if code != http.StatusOK {
			t.Fatalf("%s: %d; want 200", what, code)
		}
	}

	// This Mac: doctor makes llm-bar's folder and the Mac's key.
	ok("GET /api/doctor", p.call(t, http.MethodGet, "/api/doctor", nil, nil))
	// The TfL key.
	ok("the TfL key", p.call(t, http.MethodPost, "/api/keys/set", map[string]string{"name": "tfl", "value": lineTfLKey}, nil))
	// The AI: Claude Opus 5.5, one model for all three, Anthropic's terms accepted.
	p.setupStation(t, "ai", func(d map[string]any) {
		llm, _ := d["llm"].(map[string]any)
		if llm == nil {
			llm = map[string]any{}
		}
		llm["provider"] = "claude"
		llm["models"] = map[string]any{"triage": "claude-opus-5-5", "brief": "claude-opus-5-5", "ask": "claude-opus-5-5"}
		llm["accepted"] = []any{"claude 2026-11-25"}
		d["llm"] = llm
	})
	// Its key.
	ok("Claude's key", p.call(t, http.MethodPost, "/api/keys/set", map[string]string{"name": "claude", "value": lineClaudeKey}, nil))
	// A stop.
	p.setupStation(t, "stops", func(d map[string]any) {
		d["places"] = []any{map[string]any{"name": "home", "tfl_stop": stop, "walk": "4m", "direction": "towards Marylebone", "routes": []any{"453", "88"}}}
	})
	// Two tube lines.
	p.setupStation(t, "lines", func(d map[string]any) {
		d["tube_lines"] = []any{"victoria", "central"}
		d["tube_station"] = "Oxford Circus"
	})
	// The defaults.
	p.setupStation(t, "look", nil)
	// Wi-Fi, then Pair: the offer, BOOT held on the bar at once, and the confirm with the networks.
	usb, err := devsim.OpenUSB(devsim.USBOptions{AutoBoot: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { usb.Close() })
	var offer struct {
		BarFingerprint string `json:"bar_fingerprint"`
	}
	ok("POST /api/pair", p.call(t, http.MethodPost, "/api/pair", map[string]any{"port": usb.Port, "name": "bar-01"}, &offer))
	var result struct {
		Result string `json:"result"`
	}
	ok("POST /api/pair/confirm", p.call(t, http.MethodPost, "/api/pair/confirm", map[string]any{
		"fingerprint": offer.BarFingerprint, "wifi": []map[string]string{{"ssid": "HomeNet-2G", "password": linePassword}},
	}, &result))
	if result.Result != "ok" {
		t.Fatalf("the pairing: %q; want ok", result.Result)
	}
	return line
}

// TestSetupLineEndToEnd (S1-13; R1, R9.1): after the whole Setup line,
// devsim holds a board card, and First board answers board sent, done.
func TestSetupLineEndToEnd(t *testing.T) {
	line := runSetupLine(t)
	var seen []string
	board := false
	for deadline := time.Now().Add(waitFor); !board && time.Now().Before(deadline); {
		l, err := line.bar.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		seen = append(seen, l)
		if m, err := protocol.Decode([]byte(l)); err == nil {
			if c, ok := m.(protocol.CardMsg); ok && isBusRow(c.Card) {
				board = true
			}
		}
	}
	if !board {
		t.Fatalf("devsim got no board card within %v; it got:\n%s", waitFor, strings.Join(seen, "\n"))
	}
	var got struct {
		Stations []struct {
			ID    string         `json:"id"`
			State string         `json:"state"`
			Facts map[string]any `json:"facts"`
		} `json:"stations"`
	}
	var st struct {
		state string
		facts map[string]any
	}
	for deadline := time.Now().Add(waitFor); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if code := line.page.call(t, http.MethodGet, "/api/setup", nil, &got); code != http.StatusOK {
			t.Fatalf("GET /api/setup: %d", code)
		}
		for _, s := range got.Stations {
			if s.ID == "board" {
				st.state, st.facts = s.State, s.Facts
			}
		}
		if st.state == "done" {
			break
		}
	}
	if st.state != "done" || st.facts["progress"] != "board_sent" {
		t.Errorf("First board after the whole line: %s %v; want done, board sent (R9.1)", st.state, st.facts)
	}
}

// TestPageWritesOnlyItsFiles (S1-13; R12.2): the files the whole Setup line
// wrote under HOME, beside those the test put there, are the profile, the
// secrets file, devices.toml and the agent, and serve's own: its key and
// what it keeps under ~/.local/state/llm-bar. Nothing else.
func TestPageWritesOnlyItsFiles(t *testing.T) {
	line := runSetupLine(t)
	allowed := []string{
		".config/llm-bar/travel-bar.toml", ".config/llm-bar/secrets.toml", ".config/llm-bar/devices.toml",
		"Library/LaunchAgents/dev.llm-bar.serve.plist",
		".config/llm-bar/" + surface.HostKeyFile, ".config/llm-bar/" + surface.HostKeyFile + ".pub",
	}
	var wrote []string
	for f := range filesIn(t, line.r.home) {
		if line.before[f] {
			continue
		}
		wrote = append(wrote, f)
		if !slices.Contains(allowed, f) && !strings.HasPrefix(f, ".local/state/llm-bar/") {
			t.Errorf("the Setup line wrote %s; want only the profile, the secrets file, devices.toml, the agent and serve's own (R12.2)", f)
		}
	}
	for _, f := range allowed[:4] {
		if !slices.Contains(wrote, f) {
			t.Errorf("the Setup line didn't write %s", f)
		}
	}
	for f := range filesIn(t, line.r.home) {
		if strings.HasSuffix(f, "secrets.toml") || line.before[f] {
			continue
		}
		b, err := os.ReadFile(filepath.Join(line.r.home, f))
		if err != nil {
			continue // a socket
		}
		for _, secret := range []string{lineTfLKey, lineClaudeKey, linePassword} {
			if strings.Contains(string(b), secret) {
				t.Errorf("%s holds a planted secret, %s (N7)", f, secret)
			}
		}
	}
}

// brewArgsScript is a fake brew for a Homebrew-shaped install: it adds its
// arguments, one a line, to brew-args in the folder above its own, and
// exits 0. It starts nothing: the test starts serve, and writes the service
// file, as brew services start would.
const brewArgsScript = "#!/bin/sh\nprintf '%s\\n' \"$@\" >> \"$(dirname \"$0\")/../brew-args\"\n"

// homebrewInstall lays out a Homebrew install of llm-bar 1.0.1 in a new
// temp prefix, as brew does: the test's llm-bar in the versioned folder
// Cellar/llm-bar/1.0.1/bin/ (a hard link, or a copy), opt/llm-bar a symlink
// to that folder, and bin/brew, brewArgsScript. It gives the prefix, the
// Cellar's llm-bar, and the opt_bin path Homebrew's service file names.
func homebrewInstall(t *testing.T) (prefix, exe, optBin string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "lbbrew")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if prefix, err = filepath.EvalSymlinks(dir); err != nil {
		t.Fatal(err)
	}
	keg := filepath.Join(prefix, "Cellar", "llm-bar", "1.0.1")
	exe = filepath.Join(keg, "bin", "llm-bar")
	for _, d := range []string{filepath.Dir(exe), filepath.Join(prefix, "opt"), filepath.Join(prefix, "bin")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Link(llmBar, exe); err != nil {
		b, err := os.ReadFile(llmBar)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(exe, b, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(keg, filepath.Join(prefix, "opt", "llm-bar")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prefix, "bin", "brew"), []byte(brewArgsScript), 0o755); err != nil {
		t.Fatal(err)
	}
	return prefix, exe, filepath.Join(prefix, "opt", "llm-bar", "bin", "llm-bar")
}

// firmwareOf writes a release's firmware folder, as the archive's
// share/llm-bar/firmware is, whose manifest says version, with three small
// images, and gives the folder.
func firmwareOf(t *testing.T, version string) string {
	t.Helper()
	dir := t.TempDir()
	manifest := `{"name": "llm-bar", "version": "` + version + `", "builds": [{"chipFamily": "ESP32-S3", "parts": [` +
		`{"path": "bootloader.bin", "offset": 0}, {"path": "partition-table.bin", "offset": 32768}, {"path": "llm-bar.bin", "offset": 65536}]}]}`
	files := map[string]string{"manifest.json": manifest, "bootloader.bin": "bootloader image", "partition-table.bin": "partition table", "llm-bar.bin": "llm-bar app image"}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// A lineStation is one station of GET /api/setup's answer.
type lineStation struct {
	ID    string         `json:"id"`
	State string         `json:"state"`
	Facts map[string]any `json:"facts"`
}

// stationsNow is GET /api/setup's stations, by id.
func stationsNow(t *testing.T, p *setupPage) map[string]lineStation {
	t.Helper()
	var got struct {
		Stations []lineStation `json:"stations"`
	}
	if code := p.call(t, http.MethodGet, "/api/setup", nil, &got); code != http.StatusOK {
		t.Fatalf("GET /api/setup: %d", code)
	}
	out := map[string]lineStation{}
	for _, s := range got.Stations {
		out[s.ID] = s
	}
	return out
}

// TestSetupLineHomebrew (S6-6; phase 6's R2.3, R2.4, R2.6, R2.9): the Setup
// line on a Homebrew-shaped install, llm-bar setup running from a temp
// prefix's Cellar/llm-bar/1.0.1/bin/, through the page's API, up to Pair.
// Run at login isn't done while serve is down. POST /api/login/brew runs the
// prefix's bin/brew, a fake, once, with services start llm-bar. Once
// Homebrew's service file, sh.brew.llm-bar.plist, is in HOME (as brew would
// write it) and serve answers, Run at login is done within 5 s; and First
// board then waits only for the link: every other station is done, and the
// paired bar is waited for.
func TestSetupLineHomebrew(t *testing.T) {
	prefix, _, optBin := homebrewInstall(t)
	// devsim's USB side says firmware 0.1.0 (the provisioning fixtures), so a
	// release of 0.1.0 makes Flash done once it pairs.
	line := startSetupLine(t, filepath.Join(prefix, "Cellar", "llm-bar", "1.0.1", "bin", "llm-bar"), "--firmware", firmwareOf(t, "0.1.0"))
	r, p := line.r, line.page

	if st := stationsNow(t, p)["login"]; st.State == "done" {
		t.Fatalf("Run at login before serve runs: %+v; want it not done", st)
	}
	var brew struct {
		OK   bool   `json:"ok"`
		Last string `json:"last"`
	}
	if code := p.call(t, http.MethodPost, "/api/login/brew", map[string]any{}, &brew); code != http.StatusOK || !brew.OK {
		t.Fatalf("POST /api/login/brew: %d %+v; want 200 and ok", code, brew)
	}
	args, err := os.ReadFile(filepath.Join(prefix, "brew-args"))
	if err != nil || string(args) != "services\nstart\nllm-bar\n" {
		t.Fatalf("the prefix's bin/brew ran with %q (%v); want once, with services start llm-bar", args, err)
	}

	// What brew services start does: Homebrew's service file, then serve.
	writeAt(t, filepath.Join(r.home, "Library", "LaunchAgents", "sh.brew.llm-bar.plist"), `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>homebrew.mxcl.llm-bar</string>
	<key>ProgramArguments</key>
	<array>
		<string>`+optBin+`</string>
		<string>serve</string>
	</array>
</dict>
</plist>
`)
	if st := stationsNow(t, p)["login"]; st.State == "done" {
		t.Fatalf("Run at login with the service file and serve down: %+v; want it not done", st)
	}
	r.serve(t, "--profile", line.profile, "--clock", noon, "--llm-script", line.script)
	answered := time.Now()
	var now map[string]lineStation
	for {
		now = stationsNow(t, p)
		if now["login"].State == "done" || time.Since(answered) > 5*time.Second {
			break
		}
		time.Sleep(200 * time.Millisecond)
	}
	if now["login"].State != "done" {
		t.Fatalf("Run at login 5 s after serve answered, under Homebrew's service: %+v; want done", now["login"])
	}
	t.Logf("Run at login done %v after serve answered", time.Since(answered).Round(time.Millisecond))

	for id, st := range now {
		if id != "board" && id != "firewall" && st.State != "done" {
			t.Errorf("%s: %+v; want done, so First board waits only for the link", id, st)
		}
	}
	if b := now["board"]; b.State == "done" || b.Facts["progress"] != "waiting" {
		t.Errorf("First board: %+v; want it waiting for the paired bar to link", b)
	}
	if fw, ok := now["firewall"]; ok {
		t.Logf("this Mac's firewall check fails, so the line lists Firewall: %+v", fw)
	}
}

// writeAt writes content to path, mode 0644, making its folders.
func writeAt(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// needPairableName skips t on a machine whose own name makes a host the bar
// refuses, as on GitHub's macOS runners (13.3): `llm-bar setup` pairs with
// the Mac's own name, <LocalHostName>.local. The Mac's release gate runs
// these tests (13.1), and the page's own tests give a name of their own.
func needPairableName(t *testing.T) {
	t.Helper()
	name, err := provision.LocalHostName()
	if err != nil || !provision.HostAllowed(name+".local") {
		t.Skipf("this machine's name, %q (%v), makes no host the bar accepts; the Mac's gate runs this test", name, err)
	}
}
