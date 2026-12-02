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
	p := r.startSetup(t, profile)
	r.app = serveApp
	line.page = p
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
	r.serve(t, "--profile", profile, "--clock", noon, "--llm-script", script)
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
