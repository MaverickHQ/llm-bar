package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// serveApp is the smallest app serve runs: the test pack's private push
// source, and nothing that reaches a network but its own listener on
// 127.0.0.1.
const serveApp = `[app]
name = "demo"

[server]
listen = "127.0.0.1:0"

[profile]
timezone = "Europe/London"

[sources.notes]
pack = "demo.notes"

[policy]
expire = { default = "15m" }

[budget]
daily_usd = 1.00

[surface]
device  = "bar-01"
screens = ["notice"]
buttons = { "PWR.short" = "next" }
`

// llmBarWithin runs the CLI as llmBar does, but kills it after d, and then
// gives code -1.
func llmBarWithin(t *testing.T, d time.Duration, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], args...)
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case ctx.Err() != nil:
		code = -1
	case errors.As(err, &exit):
		code = exit.ExitCode()
	case err != nil:
		t.Fatal(err)
	}
	return out.String(), errOut.String(), code
}

// lockedBuf is a buffer safe for a process's output and a test's reads.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *lockedBuf) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *lockedBuf) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

var listeningLine = regexp.MustCompile(`llm-bar serve: listening on (\S+)`)

// A served is a running serve process.
type served struct {
	stderr *lockedBuf
	exited chan struct{}
	code   int
	cmd    *exec.Cmd
}

// startServe runs `llm-bar serve args…` as a process and waits up to 10 s
// for it to listen, failing the test if it doesn't. It's stopped when the
// test ends.
func startServe(t *testing.T, args ...string) *served {
	t.Helper()
	s := &served{stderr: &lockedBuf{}, exited: make(chan struct{})}
	s.cmd = exec.Command(os.Args[0], append([]string{"serve"}, args...)...)
	s.cmd.Env = append(os.Environ(), runMainEnv+"=1")
	pr, pw := io.Pipe()
	s.cmd.Stdout = s.stderr
	s.cmd.Stderr = io.MultiWriter(s.stderr, pw)
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() {
		err := s.cmd.Wait()
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			s.code = exit.ExitCode()
		}
		pw.Close()
		close(s.exited)
	}()
	t.Cleanup(func() { s.stop(t) })
	up := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(pr)
		found := false
		for sc.Scan() {
			if !found && listeningLine.MatchString(sc.Text()) {
				found = true
				up <- true
			}
		}
		if !found {
			up <- false
		}
	}()
	select {
	case ok := <-up:
		if !ok {
			<-s.exited
			t.Fatalf("serve exited %d before it listened:\n%s", s.code, s.stderr)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("serve didn't listen within 10 s:\n%s", s.stderr)
	}
	return s
}

// stop interrupts serve and waits up to 5 s for it to exit, then kills it.
func (s *served) stop(t *testing.T) {
	t.Helper()
	select {
	case <-s.exited:
		return
	default:
	}
	s.cmd.Process.Signal(os.Interrupt)
	select {
	case <-s.exited:
	case <-time.After(5 * time.Second):
		s.cmd.Process.Kill()
		<-s.exited
		t.Errorf("serve didn't exit within 5 s of an interrupt:\n%s", s.stderr)
	}
}

// TestRecordRefusesAUsedDirectory (S1-1, F28): serve --record wants a new or
// empty directory. Given one that holds an earlier recording, mode 0755,
// serve exits 2 saying so, and leaves the directory's mode and the earlier
// recording as they were. Given a new one, it makes it, mode 0700, and
// records.
func TestRecordRefusesAUsedDirectory(t *testing.T) {
	shortHome(t)
	app := writeApp(t, serveApp)
	used := filepath.Join(t.TempDir(), "rec")
	if err := os.Mkdir(used, 0o755); err != nil {
		t.Fatal(err)
	}
	earlier := filepath.Join(used, "events.jsonl")
	if err := os.WriteFile(earlier, []byte("earlier\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(used, 0o755); err != nil {
		t.Fatal(err)
	}

	_, stderr, code := llmBarWithin(t, 10*time.Second, "serve", "-c", app, "--record", used)
	if code != 2 || !strings.Contains(stderr, "--record") || !strings.Contains(stderr, "empty") {
		t.Errorf("serve --record on a used directory: exit %d, stderr %q; want exit 2 and a line saying --record wants a new or empty directory", code, stderr)
	}
	if fi, err := os.Stat(used); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("the used directory is now %v (%v); want it left at 0755", fi.Mode().Perm(), err)
	}
	if b, err := os.ReadFile(earlier); err != nil || string(b) != "earlier\n" {
		t.Errorf("the earlier recording is now %q (%v); want it left as it was", b, err)
	}

	fresh := filepath.Join(t.TempDir(), "rec")
	s := startServe(t, "-c", app, "--record", fresh)
	s.stop(t)
	if fi, err := os.Stat(fresh); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("serve --record on a new directory made it %v (%v); want mode 0700", fi.Mode().Perm(), err)
	}
	if _, err := os.Stat(filepath.Join(fresh, "events.jsonl")); err != nil {
		t.Errorf("serve --record on a new directory recorded nothing: %v", err)
	}
}

// TestServeWarnsTheAppsPagerIsntPaired (S1-1, R8.2, task 18.1's review, K2):
// the ops fit lines to the caps of the app's surface.device. When no paired
// pager has that name, as when the owner pairs as bar-01 and the app says
// pager-01, serve says so in its log, naming the device, rather than fit to
// no caps without a word.
func TestServeWarnsTheAppsPagerIsntPaired(t *testing.T) {
	shortHome(t)
	s := startServe(t, "-c", writeApp(t, serveApp))
	s.stop(t)
	if log := s.stderr.String(); !strings.Contains(log, "surface.device") || !strings.Contains(log, "bar-01") {
		t.Errorf("serve with no pager paired as the app's bar-01 logged:\n%s\nwant a warning naming surface.device and bar-01", log)
	}
}

// staleSocket leaves a socket file at path with nothing listening, as a
// serve that crashed does.
func staleSocket(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	l, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	l.SetUnlinkOnClose(false)
	l.Close()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("the stale socket isn't there: %v", err)
	}
}

// TestServeStartsOverAStaleSocket (S1-1, D3): a crashed serve leaves its
// control socket behind. The next serve sees nothing answers it, removes it
// and starts, so launchd doesn't restart it in a loop; status then reaches
// it. A third serve, while that one runs, exits 1 saying serve is already
// running, and the running one's socket still answers.
func TestServeStartsOverAStaleSocket(t *testing.T) {
	home := shortHome(t)
	app := writeApp(t, serveApp)
	staleSocket(t, ctlSock(home))

	startServe(t, "-c", app)
	if out, stderr, code := llmBar(t, "status", "--json"); code != 0 {
		t.Fatalf("status with serve running: exit %d, stdout %q, stderr %q; want 0", code, out, stderr)
	}

	_, stderr, code := llmBarWithin(t, 10*time.Second, "serve", "-c", app)
	if code != 1 || !strings.Contains(stderr, "already running") {
		t.Errorf("a second serve: exit %d, stderr %q; want exit 1 saying serve is already running", code, stderr)
	}
	if out, stderr, code := llmBar(t, "status", "--json"); code != 0 {
		t.Errorf("status after a second serve was refused: exit %d, stdout %q, stderr %q; want 0", code, out, stderr)
	}
}

// TestServeExitsWhenASourceCantStart (S1-1, D3, lane e2e's bug 1): an app
// whose source can't be made (the test pack's poll refuses lines that
// aren't a list) makes serve exit 1 within 10 s, naming the source, and
// leaves no control socket behind. Since 17.0c's F20, config.Load makes
// each source too, so it's refused before anything starts.
func TestServeExitsWhenASourceCantStart(t *testing.T) {
	home := shortHome(t)
	app := writeApp(t, serveApp+"\n[sources.feed]\npack  = \"demo.feed\"\nlines = 7\n")
	_, stderr, code := llmBarWithin(t, 10*time.Second, "serve", "-c", app)
	if code != 1 || !strings.Contains(stderr, "sources.feed") {
		t.Errorf("serve with a source that can't start: exit %d, stderr %q; want exit 1 naming sources.feed", code, stderr)
	}
	if _, err := os.Stat(ctlSock(home)); err == nil {
		t.Error("serve left its control socket behind")
	}
}

// appStop is the stop the tests put in the example app's [profile] in place
// of the docs' example stop, so that a poll of it is told apart from a poll
// of the owner's file's, which holds the example stop.
const appStop = "STOPAPP1"

// travelBarApp writes the example app, apps/travel-bar/llm-bar.toml, as
// these tests run it, and gives its path. It's the app as shipped, named
// travel-bar, but serve listens on 127.0.0.1:0, not :2278 (R13.2), each tfl
// and weather source fetches from base, and its [profile]'s home stop is
// appStop.
func travelBarApp(t *testing.T, base string) string {
	t.Helper()
	b, err := os.ReadFile(travelBar)
	if err != nil {
		t.Fatal(err)
	}
	app := string(b)
	for _, r := range [][2]string{
		{`listen = "0.0.0.0:2278"`, `listen = "127.0.0.1:0"`},
		{`tfl_stop  = "490000173RC"`, `tfl_stop  = "` + appStop + `"`},
	} {
		if strings.Count(app, r[0]) != 1 {
			t.Fatalf("the example app holds %q %d times; want once", r[0], strings.Count(app, r[0]))
		}
		app = strings.Replace(app, r[0], r[1], 1)
	}
	app = regexp.MustCompile(`(?m)^(pack\s*=\s*"(?:tfl|weather)\.[a-z_]+")$`).
		ReplaceAllString(app, "$1\nbase_url = \""+base+"\"")
	return writeApp(t, app)
}

// ownProfile writes text as the owner's profile for travel-bar where setup
// writes it, ~/.config/llm-bar/travel-bar.toml under home, and gives its
// path.
func ownProfile(t *testing.T, home, text string) string {
	t.Helper()
	dir := filepath.Join(home, ".config", "llm-bar")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "travel-bar.toml")
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// arrivalsPolled waits up to 10 s for fx to see a poll of stop's arrivals,
// and gives every stop whose arrivals it saw polled by then.
func arrivalsPolled(t *testing.T, fx *fixturesrv.Server, stop string) []string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var stops []string
		for _, r := range fx.Requests() {
			if s, ok := strings.CutPrefix(r.Path, "/StopPoint/"); ok {
				if s, ok := strings.CutSuffix(s, "/Arrivals"); ok {
					stops = append(stops, s)
				}
			}
		}
		if slices.Contains(stops, stop) || time.Now().After(deadline) {
			return stops
		}
	}
}

// TestServeUsesTheProfileSetupWrites (S1-1; R11.1, R11.2, D64): in a HOME
// holding ~/.config/llm-bar/travel-bar.toml, the profile llm-bar setup
// writes, with the docs' example stop, serve -c on the example app with no
// --profile runs that file: once a session is on, it polls the file's stop,
// not the app's example's, and its log names the file's path. With
// --profile, the file named there wins, as before.
func TestServeUsesTheProfileSetupWrites(t *testing.T) {
	home := shortHome(t)
	fx, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	defer fx.Close()
	fx.Script("/StopPoint/490000173RC/Arrivals", fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	app := travelBarApp(t, fx.URL)
	own := ownProfile(t, home, "[places.home]\ntfl_stop  = \"490000173RC\"\nwalk      = \"4m\"\ndirection = \"towards Marylebone\"\n")

	s := startServe(t, "-c", app)
	if _, stderr, code := llmBar(t, "on"); code != 0 {
		t.Fatalf("on: exit %d, stderr %q; want 0", code, stderr)
	}
	stops := arrivalsPolled(t, fx, "490000173RC")
	s.stop(t)
	if !slices.Contains(stops, "490000173RC") || slices.Contains(stops, appStop) {
		t.Errorf("serve with no --profile polled the arrivals of %q; want the file's stop 490000173RC, never the app's example's %s", stops, appStop)
	}
	if log := s.stderr.String(); !strings.Contains(log, "llm-bar serve: profile "+own+"\n") {
		t.Errorf("serve with no --profile logged:\n%s\nwant the line llm-bar serve: profile %s", log, own)
	}

	// --profile still overrides the file.
	flagged := filepath.Join(t.TempDir(), "profile.toml")
	if err := os.WriteFile(flagged, []byte("[places.home]\ntfl_stop = \"STOPFLAG1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := len(fx.Requests())
	s = startServe(t, "-c", app, "--profile", flagged)
	if _, stderr, code := llmBar(t, "on"); code != 0 {
		t.Fatalf("on: exit %d, stderr %q; want 0", code, stderr)
	}
	stops = arrivalsPolled(t, fx, "STOPFLAG1")
	s.stop(t)
	var since []string
	for _, r := range fx.Requests()[before:] {
		since = append(since, r.Path)
	}
	if !slices.Contains(stops, "STOPFLAG1") || slices.ContainsFunc(since, func(p string) bool { return strings.Contains(p, "490000173RC") }) {
		t.Errorf("serve --profile polled %q; want --profile's stop STOPFLAG1, not the file's", since)
	}
	if log := s.stderr.String(); !strings.Contains(log, "llm-bar serve: profile "+flagged+"\n") {
		t.Errorf("serve --profile logged:\n%s\nwant the line llm-bar serve: profile %s", log, flagged)
	}
}

// TestServeReloadFindsTheProfileSetupWrites (S1-1; R11.1, D64, phase 2's
// R12.9): serve started with no --profile and no profile file runs the
// app's example. Once llm-bar setup has written ~/.config/llm-bar/
// travel-bar.toml and asked serve to reload, as its save does
// (internal/setup's reload), serve runs that file: its sources fetch at
// once, at the file's stop. A serve started with --profile keeps it on a
// reload, as before (this test's second half).
func TestServeReloadFindsTheProfileSetupWrites(t *testing.T) {
	home := shortHome(t)
	fx, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	defer fx.Close()
	fx.Script("/StopPoint/490000173RC/Arrivals", fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	app := travelBarApp(t, fx.URL)
	reload := func() {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if reply, err := ctl.Call(ctx, ctlSock(home), ctl.Request{T: ctl.TypeReload}); err != nil || !reply.OK {
			t.Fatalf("reload: %+v, %v; want it done", reply, err)
		}
	}

	s := startServe(t, "-c", app)
	if _, stderr, code := llmBar(t, "on"); code != 0 {
		t.Fatalf("on: exit %d, stderr %q; want 0", code, stderr)
	}
	if stops := arrivalsPolled(t, fx, appStop); !slices.Contains(stops, appStop) {
		t.Fatalf("serve with no profile file polled %q; want the app's example's stop %s", stops, appStop)
	}
	ownProfile(t, home, "[places.home]\ntfl_stop  = \"490000173RC\"\nwalk      = \"4m\"\ndirection = \"towards Marylebone\"\n")
	before := len(fx.Requests())
	reload()
	stops := arrivalsPolled(t, fx, "490000173RC")
	s.stop(t)
	if !slices.Contains(stops, "490000173RC") {
		t.Errorf("serve, reloaded once setup had written the profile, polled %q (%d requests before the reload); want the file's stop 490000173RC", stops, before)
	}

	// Started with --profile, a reload keeps it, though the file is there.
	flagged := filepath.Join(t.TempDir(), "profile.toml")
	if err := os.WriteFile(flagged, []byte("[places.home]\ntfl_stop = \"STOPFLAG1\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s = startServe(t, "-c", app, "--profile", flagged)
	if _, stderr, code := llmBar(t, "on"); code != 0 {
		t.Fatalf("on: exit %d, stderr %q; want 0", code, stderr)
	}
	arrivalsPolled(t, fx, "STOPFLAG1")
	before = len(fx.Requests())
	reload()
	arrivalsPolled(t, fx, "STOPFLAG1")
	s.stop(t)
	for _, r := range fx.Requests()[before:] {
		if strings.Contains(r.Path, "490000173RC") {
			t.Errorf("serve --profile, reloaded, fetched %s; want --profile's stop still, never the file's", r.Path)
		}
	}
}

// TestServeSaysWhenItRunsTheExample (S1-1; R11.2, R11.3, D64): with no
// profile where setup writes it and no --profile, serve runs the app's own
// [profile], the example, and its log says so, naming the app and llm-bar
// setup, which makes the owner's own.
func TestServeSaysWhenItRunsTheExample(t *testing.T) {
	shortHome(t)
	app := travelBarApp(t, "http://127.0.0.1:9")
	s := startServe(t, "-c", app)
	s.stop(t)
	want := "llm-bar serve: profile: the app's example ([profile] in " + app + "); run llm-bar setup to make your own\n"
	if log := s.stderr.String(); !strings.Contains(log, want) {
		t.Errorf("serve with no profile file logged:\n%s\nwant the line %q", log, want)
	}
}
