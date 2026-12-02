package measure

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// serveSHA256 is the fixed llm-bar binary's hash (design D11): the one
// binary the owner allows through the Mac's firewall. It's never built here.
// This is phase 4's task 11.4 binary (1.0.0): `go build ./cmd/llm-bar` in
// the main checkout on phase-4 at c480fb4, after group 11 fixed the phase 4
// reviews' findings (11.1 and 11.3), so it has their fixes on top of 8.0's.
// It replaced phase 4's task 8.0 binary (1.0.0), 68eb10df…82d3 (built at
// 9e9d4b2, and kept beside it), which replaced phase 3's task 9.0 binary
// (0.3.0), 4a59c218…230b, which replaced phase 2's task 10.0 binary,
// 295a6ac1…9305, which replaced phase 1's task 17.4m binary, 4d5f7db0…5a25,
// which replaced 17.0h's, 3e994ab2…8363, and 16.0's, 70ad57d9…1c7e. The
// earlier phases' binaries were removed on 2026-12-02. The owner allows each
// one through the Mac's firewall at its task: phase 4's 8.0 at 8.0
// (2026-11-30), this one at phase 4's 11.4.
const serveSHA256 = "39e320eb65996383fa1c733093bc1d7732b3d7b821b8be2b762a7c8bad3895e1"

// ServeBin is LLMBAR_SERVE_BIN, which must be the binary serveSHA256 pins. It
// has no default (phase 4's D72): Require fails a board check without it.
func ServeBin(t testing.TB) string {
	t.Helper()
	bin := os.Getenv("LLMBAR_SERVE_BIN")
	if bin == "" {
		t.Fatal("LLMBAR_SERVE_BIN isn't set: name the fixed llm-bar binary the firewall allows, whose sha256 serveSHA256 pins")
	}
	f, err := os.Open(bin)
	if err != nil {
		t.Fatalf("the fixed binary (phase 4's task 11.4, D11): %v", err)
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	if sum := hex.EncodeToString(h.Sum(nil)); sum != serveSHA256 {
		t.Fatalf("%s has sha256 %s, not phase 4's task 11.4 binary's %s: the firewall allows only that one (the owner allows it at 11.4; a rebuilt binary is blocked until the owner allows it again)", bin, sum, serveSHA256)
	}
	return bin
}

// syncBuf is a buffer two processes' output can share.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.String()
}

// fixtureTime is when tfl/arrivals_1.json was recorded, as e2e's rig has it:
// LTZ1294, a 453 to Marylebone, is expected at 23:22:05.
const fixtureTime = "2026-10-31T23:14:00Z"

// testProfile is e2e's: the example's own values, its stop the example's
// (R13.3), so the fixtures' worked examples hold.
const testProfile = `timezone    = "Europe/London"
quiet_hours = "22:30-06:45"
lines       = ["453", "88"]

[windows.commute]
days = "Mon-Fri"
at   = "07:30-09:00"

[places.home]
tfl_stop  = "490000173RC"
walk      = "4m"
direction = "towards Marylebone"
`

// A Rig is the fixed llm-bar with its own HOME, a temp directory, so
// nothing reaches the owner's config: the shipped app with every tfl and
// weather source pointed at fixturesrv on 127.0.0.1, serve on the app's
// 0.0.0.0:2278 (the board dials it over the LAN), and the fake LLM, so no
// request leaves the Mac (R13.1).
type Rig struct {
	Home, App, Profile, Script string
	Fx                         *fixturesrv.Server
	Log                        *syncBuf // serve's and provision's output, every run in order

	t       testing.TB
	bin     string
	root    string // fixturesrv's files
	serve   *exec.Cmd
	started time.Time // when StartServe started serve, its clock at the clock it was given
	nets    []Network
}

// ClockNow is about what serve's clock reads now, given the clock StartServe
// started it at: serve's clock runs at the real rate from its start
// (`--clock`). It reads a little ahead, by serve's own start-up.
func (r *Rig) ClockNow(clock time.Time) time.Time { return clock.Add(time.Since(r.started)) }

// Fixture writes b at rel under fixturesrv's root, for Fx.Script.
func (r *Rig) Fixture(rel string, b []byte) {
	r.t.Helper()
	path := filepath.Join(r.root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// EditApp replaces old, which must be in the rig's app once, with new.
func (r *Rig) EditApp(old, new string) {
	r.t.Helper()
	b, err := os.ReadFile(r.App)
	if err != nil {
		r.t.Fatal(err)
	}
	if strings.Count(string(b), old) != 1 {
		r.t.Fatalf("the shipped app doesn't hold, once: %s", old)
	}
	r.WriteFile(filepath.Base(r.App), strings.Replace(string(b), old, new, 1))
}

// NewRig sets the rig up; serve starts with StartServe. Its log goes to
// OutDir/<test>.serve.log, masked, when t ends.
func NewRig(t testing.TB, nets []Network) *Rig {
	t.Helper()
	r := &Rig{t: t, bin: ServeBin(t), Log: &syncBuf{}, nets: nets}
	home, err := os.MkdirTemp("", "lbb") // short: macOS limits socket paths to 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	r.Home = home
	// The fixtures root: the recorded files the app fetches, copied, so a check can add its own.
	r.root = t.TempDir()
	for _, rel := range []string{"tfl/arrivals_1.json", "tfl/line_disruption.json", "tfl/tube_status.json", "openmeteo/hourly.json"} {
		b, err := os.ReadFile(filepath.Join(RepoDir(), "testdata", rel))
		if err != nil {
			t.Fatal(err)
		}
		r.Fixture(rel, b)
	}
	fx, err := fixturesrv.Start(r.root)
	if err != nil {
		t.Fatal(err)
	}
	r.Fx = fx
	fx.Script("/StopPoint/490000173RC/Arrivals", fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	// Phase 2's app also asks for the tube lines it has by default, Victoria and Central (its
	// R4), as e2e's rig does (e2e/host_rig_test.go).
	fx.Script("/Line/453,88,victoria,central/Disruption", fixturesrv.Reply{File: "tfl/line_disruption.json"})
	fx.Script("/Line/victoria,central/Status", fixturesrv.Reply{File: "tfl/tube_status.json"})
	fx.Script("/v1/forecast", fixturesrv.Reply{File: "openmeteo/hourly.json"})

	b, err := os.ReadFile(filepath.Join(RepoDir(), "apps", "travel-bar", "llm-bar.toml"))
	if err != nil {
		t.Fatal(err)
	}
	app := regexp.MustCompile(`(?m)^(pack\s*=\s*"(?:tfl|weather)\.[a-z_]+")$`).ReplaceAllString(string(b), "$1\nbase_url = \""+fx.URL+"\"")
	if !strings.Contains(app, `listen = "0.0.0.0:2278"`) {
		t.Fatal(`the shipped app doesn't listen on "0.0.0.0:2278"`)
	}
	r.App = r.WriteFile("travel-bar.toml", app)
	r.Profile = r.WriteFile("profile.toml", testProfile)
	r.Script = r.WriteFile("llm.jsonl", `{"op":"triage","input_sha256":"*","output":{"affects_me":false,"severity":"minor","line":"Not on your route"}}`+"\n")
	t.Cleanup(func() {
		r.StopServe()
		fx.Close()
		os.WriteFile(filepath.Join(OutDir(t), strings.ReplaceAll(t.Name(), "/", "_")+".serve.log"), []byte(mask(r.Log.String(), secrets(nets))), 0o644)
		os.RemoveAll(home)
	})
	return r
}

// WriteFile writes data at name in the rig's HOME, and gives its path.
func (r *Rig) WriteFile(name, data string) string {
	r.t.Helper()
	path := filepath.Join(r.Home, name)
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		r.t.Fatal(err)
	}
	return path
}

// Command is the fixed llm-bar with args, with the rig's HOME and no
// Anthropic key in its environment.
func (r *Rig) Command(args ...string) *exec.Cmd {
	cmd := exec.Command(r.bin, args...)
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "HOME=") && !strings.HasPrefix(kv, "ANTHROPIC_") {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+r.Home)
	return cmd
}

var listening = regexp.MustCompile(`llm-bar serve: listening on \S+:2278`)

// StartServe starts serve on the app, the profile and the fake LLM, its
// clock starting at clock, and waits until it listens.
func (r *Rig) StartServe(clock string) {
	r.t.Helper()
	before := len(listening.FindAllString(r.Log.String(), -1))
	r.serve = r.Command("serve", "-c", r.App, "--profile", r.Profile, "--llm-script", r.Script, "--clock", clock)
	r.serve.Stdout, r.serve.Stderr = r.Log, r.Log
	r.started = time.Now()
	if err := r.serve.Start(); err != nil {
		r.t.Fatal(err)
	}
	for deadline := time.Now().Add(15 * time.Second); len(listening.FindAllString(r.Log.String(), -1)) == before; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			r.t.Fatalf("serve didn't listen on :2278 within 15 s:\n%s", mask(r.Log.String(), secrets(r.nets)))
		}
	}
}

// Session runs `llm-bar on` or `llm-bar off` with args (phase 2's R1.2)
// against the rig's serve, through the control socket in the rig's HOME, and
// fails t unless it exits 0.
func (r *Rig) Session(args ...string) {
	r.t.Helper()
	out, err := r.Command(args...).CombinedOutput()
	if err != nil {
		r.t.Fatalf("llm-bar %s: %v: %s", strings.Join(args, " "), err, out)
	}
}

// StopServe interrupts serve and waits for it to exit.
func (r *Rig) StopServe() {
	cmd := r.serve
	r.serve = nil
	if cmd == nil || cmd.Process == nil {
		return
	}
	cmd.Process.Signal(os.Interrupt)
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		<-done
	}
}

// Provision runs llm-bar provision on port (Serial.Proxy's pty) for the
// networks, their passwords on its stdin, dialling its default host, this
// Mac's <LocalHostName>.local. It pairs in two steps (tasks 17.0g, 17.0h):
// provision sends the prov_offer, with nothing secret; BOOT held on the
// board confirms it; and only then, on the board's confirmed prov_hello,
// does provision send the prov_set with the networks. --yes skips only the
// question on the Mac's terminal, which these checks have none of: the hold
// is still needed. It returns how provision ended, failing t if it ran past
// timeout; confirm runs once provision has started, to give the BOOT hold.
func (r *Rig) Provision(port, name string, timeout time.Duration, confirm func()) error {
	r.t.Helper()
	args := []string{"provision", "--yes", "--port", port, "--name", name, "--wifi-pass-stdin"}
	var stdin strings.Builder
	for _, n := range r.nets {
		args = append(args, "--wifi-ssid", n.SSID)
		stdin.WriteString(n.Pass + "\n")
	}
	cmd := r.Command(args...)
	cmd.Stdin = strings.NewReader(stdin.String())
	cmd.Stdout, cmd.Stderr = r.Log, r.Log
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	r.t.Cleanup(func() { cmd.Process.Kill() }) // if confirm fails t
	confirm()
	select {
	case err := <-done:
		return err
	case <-time.After(timeout):
		cmd.Process.Kill()
		<-done
		r.t.Fatalf("provision didn't end within %v:\n%s", timeout, mask(r.Log.String(), secrets(r.nets)))
		return nil
	}
}
