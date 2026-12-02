package e2e

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/surface"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// The host end-to-end tests (seam S1-13) drive llm-bar serve as a process:
// a real binary, with a temp HOME, the fixtures from fixturesrv, the fake LLM
// and a fake clock through --clock, and devsim as the pager over real SSH on
// loopback. They see only what a pager, the CLI and the files see.

// llmBar is the binary under test, built once by TestMain.
var llmBar string

// TestMain builds llm-bar, then runs the tests with a temp HOME (R13.2). It
// builds first, so the build uses the owner's Go cache.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "lbbin")
	if err != nil {
		panic(err)
	}
	llmBar = filepath.Join(dir, "llm-bar")
	build := exec.Command("go", "build", "-o", llmBar, "github.com/MaverickHQ/llm-bar/cmd/llm-bar")
	build.Stdout, build.Stderr = os.Stderr, os.Stderr
	if err := build.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "e2e: building llm-bar:", err)
		os.Exit(1)
	}
	home, err := os.MkdirTemp("", "lb")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.RemoveAll(dir)
	os.Exit(code)
}

// trackSources stats the module's sources once, from inside a test.
var trackSources sync.Once

// statSources stats every non-test Go file of the module, and go.mod and
// go.sum. go test caches a passing result by the files the test touched,
// and it can't see that the binary TestMain built comes from them: the stats
// make an edit to any of them run the tests again. (Only what a test touches
// counts, and only inside the module, so stating the binary wouldn't do.)
func statSources() {
	filepath.WalkDir("..", func(path string, e os.DirEntry, err error) error {
		switch {
		case err != nil:
			return nil
		case e.IsDir() && path != ".." && (strings.HasPrefix(e.Name(), ".") || e.Name() == "device" || e.Name() == "testdata"):
			return filepath.SkipDir
		case e.IsDir():
			return nil
		case strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go"), e.Name() == "go.mod", e.Name() == "go.sum":
			os.Stat(path)
		}
		return nil
	})
}

// The example's stop (apps/travel-bar, R13.3), its place's routes' board,
// and the paths the example app fetches.
//
// ltz1294 is the board row of the arrival the tests follow in
// tfl/arrivals_1.json: LTZ1294, a 453 to Marylebone expected at 23:22:05.
// The app's rows are keyed by their place on the board, soonest leave first
// (phase 2's R10.3, ADR 0012). Worked by hand at 23:14:00, with the walk of
// 4 m and the margin of 1 m: the 453's row is LTZ1294's (LTZ1849, at
// 23:15:58, is missed), leaving in ⌊8m05s − 5m⌋ = 3; the 88's is BD65EWS's,
// at 23:22:33, in ⌊8m33s − 5m⌋ = 3. On the tie, the bus expected first comes
// first: LTZ1294's is row 1. From 23:14:06 it leaves in 2, so it stays first;
// moved to Monday's commute (toMonday), at 08:16:30 it leaves in 0 and
// BD65EWS in 1.
const (
	stop        = "490000173RC"
	ltz1294     = "tfl:row:1"
	arrivalsURL = "/StopPoint/" + stop + "/Arrivals"
	// disruptionsURL is the example's lines, the place's routes 453 and 88,
	// then its tube lines (phase 2's R4.2).
	disruptionsURL = "/Line/453,88,victoria,central/Disruption"
	statusURL      = "/Line/victoria,central/Status"
)

// waitFor bounds each wait for serve or the pager.
const waitFor = 15 * time.Second

// A rig is one serve under test: its HOME, the fixtures it fetches from, the
// app it runs, and a pager paired with it.
type rig struct {
	home string
	root string // the fixtures fx serves
	fx   *fixturesrv.Server
	app  string // the app's path
	host ssh.PublicKey
	dev  ssh.Signer
	// addr is serve's SSH listener, once serve has said it.
	addr   string
	stderr *syncBuffer
	// stop interrupts serve and waits for it to exit; again, it does
	// nothing.
	stop func()
	// gate, if set, holds the arrivals polls (TestInterruptLatencyHost).
	gate *gate
	// pid is serve's process, once it has started.
	pid int
}

// newRig makes a temp HOME short enough for the control socket (macOS's
// 104 bytes), the host key and one pager paired in it, fixturesrv serving
// the example's stop, and the example app pointed at it.
func newRig(t *testing.T) *rig { return newRigShifted(t, 0) }

// newRigShifted is newRig with the recorded arrivals moved in time by
// shift: every timestamp in tfl/arrivals_1.json, and nothing else, so the
// example app can be served at another hour of another day.
func newRigShifted(t *testing.T, shift time.Duration) *rig {
	t.Helper()
	trackSources.Do(statSources)
	home, err := os.MkdirTemp("", "lb")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("HOME", home)
	root := shiftedFixtures(t, shift)
	fx, err := fixturesrv.Start(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fx.Close)
	fx.Script(arrivalsURL, fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	fx.Script(disruptionsURL, fixturesrv.Reply{File: "tfl/line_disruption.json"})
	fx.Script(statusURL, fixturesrv.Reply{File: "tfl/tube_status.json"})
	fx.Script("/v1/forecast", fixturesrv.Reply{File: "openmeteo/hourly.json"})

	dir := filepath.Join(home, ".config", "llm-bar")
	host, err := surface.HostKey(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dev, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	key := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(dev.PublicKey())))
	// The pager has the example's [surface] device name, so its caps are the
	// ones the guards use.
	if err := devices.Add(filepath.Join(dir, devices.File), devices.Device{Name: "pager-01", Key: key, PublicKey: dev.PublicKey(), Added: time.Now()}); err != nil {
		t.Fatal(err)
	}
	r := &rig{home: home, root: root, fx: fx, host: host.PublicKey(), dev: dev, stderr: &syncBuffer{}}
	r.app = r.writeApp(t, nil)
	return r
}

// writeApp writes the example app, apps/travel-bar/llm-bar.toml, as the tests
// run it, and gives its path. It's the app as shipped, every source and
// processor of it, but:
//   - serve listens on 127.0.0.1:0, not :2278 (R13.2);
//   - each tfl and weather source fetches from fixturesrv, through
//     base_url (R2.9, R13.1);
//   - the profile's default provider is claude, which the fake LLM stands
//     in for, where the shipped default is No AI (phase 3's R7.8);
//   - edit, if set, changes the text further.
func (r *rig) writeApp(t *testing.T, edit func(string) string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "apps", "travel-bar", "llm-bar.toml"))
	if err != nil {
		t.Fatal(err)
	}
	app := string(b)
	app = replaceOnce(t, app, `listen = "0.0.0.0:2278"`, `listen = "127.0.0.1:0"`)
	app = strings.Replace(app, `provider  = "none"`, `provider  = "claude"`, 1) // a no-op until lane ai's 5.1
	app = regexp.MustCompile(`(?m)^(pack\s*=\s*"(?:tfl|weather)\.[a-z_]+")$`).
		ReplaceAllString(app, "$1\nbase_url = \""+r.fx.URL+"\"")
	if edit != nil {
		app = edit(app)
	}
	path := filepath.Join(r.home, "travel-bar.toml")
	if err := os.WriteFile(path, []byte(app), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// testProfile is an owner's profile for the example app, in the form the user
// guide gives (docs/llm-bar.md, §The app and the profile). It holds the
// example's own values, so the fixtures' worked examples still hold; its stop
// is the example's, as repocheck asks.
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

// profile writes testProfile in the rig's HOME, and gives its path for
// serve's --profile.
func (r *rig) profile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(r.home, "profile.toml")
	if err := os.WriteFile(path, []byte(testProfile), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// shiftedFixtures is a fixtures root holding the files newRig serves:
// tfl/arrivals_1.json with its timestamp, expectedArrival and timeToLive
// each moved by shift, and the others as recorded.
func shiftedFixtures(t *testing.T, shift time.Duration) string {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join("..", "testdata")
	for _, rel := range []string{"tfl/line_disruption.json", "tfl/tube_status.json", "openmeteo/hourly.json", "tfl/arrivals_1.json"} {
		b, err := os.ReadFile(filepath.Join(src, rel))
		if err != nil {
			t.Fatal(err)
		}
		if rel == "tfl/arrivals_1.json" {
			b = shiftArrivals(t, b, shift)
		}
		if err := os.MkdirAll(filepath.Join(root, filepath.Dir(rel)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, rel), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// helloFirst holds fixturesrv's first reply at path, the file rel, for a
// second; later replies come at once. A test that checks the tone a card
// was sent with calls it before serve starts, so the pager's hello comes
// before the card is made: a card made before a hello comes after it
// without its tone (task 15.13).
func (r *rig) helloFirst(path, rel string) {
	r.fx.Script(path, fixturesrv.Reply{File: rel, Delay: time.Second}, fixturesrv.Reply{File: rel})
}

// fixture writes b at rel under the rig's fixtures root, to script.
func (r *rig) fixture(t *testing.T, rel string, b []byte) {
	t.Helper()
	path := filepath.Join(r.root, rel)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// llmScript writes a fake LLM script (internal/fakellm's JSONL) of lines,
// and gives its path for serve's --llm-script.
func (r *rig) llmScript(t *testing.T, lines ...string) string {
	t.Helper()
	return r.llmScriptAt(t, "llm.jsonl", lines...)
}

// llmScriptAt is llmScript, written to the file name in the rig's HOME.
func (r *rig) llmScriptAt(t *testing.T, name string, lines ...string) string {
	t.Helper()
	path := filepath.Join(r.home, name)
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// shiftArrivals moves each arrival's times by shift.
func shiftArrivals(t *testing.T, b []byte, shift time.Duration) []byte {
	t.Helper()
	var entries []map[string]any
	if err := json.Unmarshal(b, &entries); err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		for _, k := range []string{"timestamp", "expectedArrival", "timeToLive"} {
			s, _ := e[k].(string)
			at, err := time.Parse(time.RFC3339Nano, s)
			if err != nil {
				t.Fatalf("arrivals_1.json: %s %q: %v", k, s, err)
			}
			e[k] = at.Add(shift).Format(time.RFC3339Nano)
		}
	}
	out, err := json.Marshal(entries)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// replaceOnce is s with its one old replaced by new; the test fails if old
// isn't in s, so a change to the example shows here.
func replaceOnce(t *testing.T, s, old, new string) string {
	t.Helper()
	if strings.Count(s, old) != 1 {
		t.Fatalf("the example app doesn't hold, once:\n%s", old)
	}
	return strings.Replace(s, old, new, 1)
}

// listening is serve's line on stderr that says where its SSH listener is.
var listening = regexp.MustCompile(`listening on (127\.0\.0\.1:\d+)`)

// serve runs `llm-bar serve -c <app> args…` until the test ends, and waits
// until it says where it listens.
func (r *rig) serve(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command(llmBar, append([]string{"serve", "-c", r.app}, args...)...)
	cmd.Env = append(os.Environ(), "HOME="+r.home)
	pr, pw := io.Pipe()
	cmd.Stdout = r.stderr
	cmd.Stderr = io.MultiWriter(r.stderr, pw)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	r.pid = cmd.Process.Pid
	exited := make(chan struct{})
	var waitErr error
	go func() { waitErr = cmd.Wait(); pw.Close(); close(exited) }()
	r.stop = func() {
		cmd.Process.Signal(os.Interrupt)
		select {
		case <-exited:
		case <-time.After(waitFor):
			cmd.Process.Kill()
			<-exited
		}
	}
	t.Cleanup(func() {
		r.stop()
		if t.Failed() {
			t.Logf("serve's output:\n%s", r.stderr)
		}
	})
	addr := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(pr)
		for sc.Scan() {
			if m := listening.FindStringSubmatch(sc.Text()); m != nil {
				addr <- m[1]
				break
			}
		}
		io.Copy(io.Discard, pr)
	}()
	select {
	case r.addr = <-addr:
	case <-exited:
		t.Fatalf("serve exited (%v) before it listened:\n%s", waitErr, r.stderr)
	case <-time.After(waitFor):
		t.Fatalf("serve didn't say where it listens within %v:\n%s", waitFor, r.stderr)
	}
}

// pager connects the paired pager to serve and says hello, with the caps of
// the protocol fixture to-host/valid/hello-cells.ndjson: the firmware's
// since phase 2, which draws cells, so serve sends it cards' rows (R8.4).
func (r *rig) pager(t *testing.T) *devsim.Device {
	t.Helper()
	d, err := devsim.Dial(r.addr, r.dev, r.host)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	if err := d.Send(fixture(t, "to-host/valid/hello-board.ndjson")); err != nil {
		t.Fatal(err)
	}
	return d
}

// pagerOn connects the paired pager, as pager does, then starts a session
// of the app's session.default with `llm-bar on`: the example app is off
// until one runs (phase 2's R1.1), and its sources poll at once when it
// starts (R1.3). The pager's hello comes first, so the session's cards
// come after it with their tones (task 15.13).
func (r *rig) pagerOn(t *testing.T) *devsim.Device {
	t.Helper()
	d := r.pager(t)
	r.on(t)
	return d
}

// fixture is a protocol fixture's line, without its newline.
func fixture(t *testing.T, rel string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "protocol", rel))
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSuffix(string(b), "\n")
}

// next is the pager's next line, decoded.
func next(t *testing.T, d *devsim.Device) (string, protocol.Message) {
	t.Helper()
	line, err := d.Recv(waitFor)
	if err != nil {
		t.Fatalf("waiting for a line from serve: %v", err)
	}
	m, err := protocol.Decode([]byte(line))
	if err != nil {
		t.Fatalf("serve sent a line the protocol rejects: %v\n%s", err, line)
	}
	return line, m
}

// cardFor reads the pager's lines until the card with id comes, and gives
// it. It fails the test if none comes within waitFor.
func cardFor(t *testing.T, d *devsim.Device, id string) protocol.Card {
	t.Helper()
	return cardWhere(t, d, id, func(protocol.Card) bool { return true })
}

// cardWhere reads the pager's lines until a card with id for which ok holds
// comes, and gives it. id "" is any card.
func cardWhere(t *testing.T, d *devsim.Device, id string, ok func(protocol.Card) bool) protocol.Card {
	t.Helper()
	deadline := time.Now().Add(waitFor)
	var seen []string
	for time.Now().Before(deadline) {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		seen = append(seen, line)
		m, err := protocol.Decode([]byte(line))
		if err != nil {
			t.Fatalf("serve sent a line the protocol rejects: %v\n%s", err, line)
		}
		if c, isCard := m.(protocol.CardMsg); isCard && (id == "" || c.Card.ID == id) && ok(c.Card) {
			return c.Card
		}
	}
	t.Fatalf("no card %q that the test wants came within %v; the pager got:\n%s", id, waitFor, strings.Join(seen, "\n"))
	return protocol.Card{}
}

// cardsAll reads the pager's lines until, for each of wants, a card it holds
// for has come, in any order.
func cardsAll(t *testing.T, d *devsim.Device, wants ...func(protocol.Card) bool) {
	t.Helper()
	left := slices.Clone(wants)
	deadline := time.Now().Add(waitFor)
	var seen []string
	for len(left) > 0 && time.Now().Before(deadline) {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		seen = append(seen, line)
		if m, err := protocol.Decode([]byte(line)); err == nil {
			if c, ok := m.(protocol.CardMsg); ok {
				left = slices.DeleteFunc(left, func(w func(protocol.Card) bool) bool { return w(c.Card) })
			}
		}
	}
	if len(left) > 0 {
		t.Fatalf("%d of the cards the test wants didn't come within %v; the pager got:\n%s", len(left), waitFor, strings.Join(seen, "\n"))
	}
}

// withID is whether a card has id.
func withID(id string) func(protocol.Card) bool {
	return func(c protocol.Card) bool { return c.ID == id }
}

// waitLog waits until one line of serve's output holds every one of parts,
// and gives it.
func (r *rig) waitLog(t *testing.T, parts ...string) string {
	t.Helper()
	deadline := time.Now().Add(waitFor)
	for time.Now().Before(deadline) {
		for _, line := range strings.Split(r.stderr.String(), "\n") {
			if containsAll(line, parts) {
				return line
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("serve logged no line with %q within %v", parts, waitFor)
	return ""
}

func containsAll(s string, parts []string) bool {
	for _, p := range parts {
		if !strings.Contains(s, p) {
			return false
		}
	}
	return true
}

// drain reads the pager's lines until none comes for a second, and gives
// them.
func drain(d *devsim.Device) []string {
	var lines []string
	for {
		line, err := d.Recv(time.Second)
		if err != nil {
			return lines
		}
		lines = append(lines, line)
	}
}

// A syncBuffer is serve's output, written from its own goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
