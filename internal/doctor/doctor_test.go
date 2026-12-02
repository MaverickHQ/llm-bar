package doctor_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/proc"
	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/doctor"
	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/internal/setup"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/agents"
	"github.com/MaverickHQ/llm-bar/packs/tfl"
	"github.com/MaverickHQ/llm-bar/packs/weather"
)

// travelBar is the example app, from this package's folder.
const travelBar = "../../apps/travel-bar/llm-bar.toml"

// registry holds the packs the binary has (cmd/llm-bar/packs.go).
func registry() *kit.Registry {
	r := &kit.Registry{}
	for _, register := range []func(*kit.Registry){proc.Register, tfl.Register, weather.Register, agents.Register} {
		register(r)
	}
	return r
}

// binary is this llm-bar's own real path in the tests: the one testdata/mac's
// firewall recordings name (testdata/README.md: the recorded path is replaced
// by one under /tmp/, as made-up paths are, phase 4's task 1.8).
const binary = "/tmp/llm-bar-test/llm-bar/build/llm-bar"

// newEnv is an Env on a new, empty HOME, with the binary's packs, no app,
// no share folder, an empty environment, no serve, every port free (its
// dial is refused), and binary as this llm-bar's path.
func newEnv(t *testing.T) doctor.Env {
	t.Helper()
	home := t.TempDir()
	return doctor.Env{
		Home:       home,
		Executable: binary,
		Registry:   registry(),
		Getenv:     func(string) string { return "" },
		ProfileOf: func(string) (string, error) {
			return filepath.Join(home, ".config", "llm-bar", "travel-bar.toml"), nil
		},
		Ctl: "/nonexistent-llm-bar-doctor/ctl.sock",
		Dial: func(network, address string) (net.Conn, error) {
			return nil, &net.OpError{Op: "dial", Net: network, Err: syscall.ECONNREFUSED}
		},
	}
}

// A probes fakes the Mac's probes at the process boundary (S3-1): each
// command, its words joined by spaces, prints the fixture file it names; any
// other isn't there. Each answers after delay. It records the commands run.
type probes struct {
	files map[string]string
	delay time.Duration
	mu    sync.Mutex
	ran   []string
}

func (p *probes) run(argv ...string) ([]byte, error) {
	cmd := strings.Join(argv, " ")
	p.mu.Lock()
	p.ran = append(p.ran, cmd)
	p.mu.Unlock()
	time.Sleep(p.delay)
	file, ok := p.files[cmd]
	if !ok {
		return nil, fmt.Errorf("%s: %w", argv[0], exec.ErrNotFound)
	}
	return os.ReadFile(file)
}

// run is doctor.RunWith on env, with p's probes, or none if p is nil.
func run(env doctor.Env, p *probes) doctor.Report {
	if p == nil {
		p = &probes{}
	}
	return doctor.RunWith(env, p.run)
}

// fakeServe is a fake serve's control socket, answering status with st; its
// path is short, as a socket's must be.
func fakeServe(t *testing.T, st ctl.Status) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "ctl.sock")
	srv, err := ctl.Listen(path, map[string]ctl.Handler{
		ctl.TypeStatus: func(context.Context, ctl.Request) ctl.Reply { return ctl.Reply{OK: true, Status: &st} },
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return path
}

// held is a dial that answers on every address: a port something holds.
func held(network, address string) (net.Conn, error) {
	c, s := net.Pipe()
	s.Close()
	return c, nil
}

// find is r's check id, failing the test if it has none.
func find(t *testing.T, r doctor.Report, id string) doctor.Check {
	t.Helper()
	for _, c := range r.Checks {
		if c.ID == id {
			return c
		}
	}
	t.Fatalf("the report has no check %q: %+v", id, r.Checks)
	return doctor.Check{}
}

// write writes content to path, making its folder.
func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// readApp is the example app's text.
func readApp(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(travelBar)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestDoctorApp checks the app check (S3-1; phase 3's 2.2, R2.1, D47): it
// finds the app from -c, or else from the share folder ($LLMBAR_SHARE, or
// beside the binary), and says where and that it loads; an app that doesn't
// load fails with its first problem; and with neither, it fails with a fix.
func TestDoctorApp(t *testing.T) {
	t.Run("from -c", func(t *testing.T) {
		env := newEnv(t)
		env.App = travelBar
		env.Share = t.TempDir() // -c comes first
		c := find(t, run(env, nil), doctor.CheckApp)
		if !c.OK || !strings.Contains(c.Detail, travelBar) || !strings.Contains(c.Detail, "-c") {
			t.Errorf("app: %+v; want ok, naming %s and -c", c, travelBar)
		}
	})

	t.Run("from the share folder", func(t *testing.T) {
		env := newEnv(t)
		env.Share = filepath.Join(t.TempDir(), "share", "llm-bar")
		app := filepath.Join(env.Share, "apps", "travel-bar", "llm-bar.toml")
		write(t, app, readApp(t), 0o644)
		c := find(t, run(env, nil), doctor.CheckApp)
		if !c.OK || !strings.Contains(c.Detail, app) || !strings.Contains(c.Detail, "share folder") {
			t.Errorf("app: %+v; want ok, naming %s and the share folder", c, app)
		}
	})

	t.Run("one that doesn't load", func(t *testing.T) {
		env := newEnv(t)
		env.App = filepath.Join(t.TempDir(), "llm-bar.toml")
		write(t, env.App, readApp(t)+"\n[sources.nowhere]\npack = \"tfl.nowhere\"\n", 0o644)
		c := find(t, run(env, nil), doctor.CheckApp)
		if c.OK || !strings.Contains(c.Detail, "sources.nowhere") || c.Fix == "" {
			t.Errorf("app: %+v; want it to fail on sources.nowhere, with a fix", c)
		}
	})

	t.Run("a provider with its own base_url and no key", func(t *testing.T) { // 2.7's review
		env := newEnv(t)
		env.App = filepath.Join(t.TempDir(), "llm-bar.toml")
		app := strings.Replace(readApp(t), `key = "secret:anthropic_api_key"`, `base_url = "https://llm.example/anthropic"`, 1)
		app = strings.Replace(app, `provider  = "none"`, `provider  = "claude"`, 1) // the shipped default is No AI (R7.8)
		write(t, env.App, app, 0o644)
		if c := find(t, run(env, nil), doctor.CheckApp); c.OK || !strings.Contains(c.Detail, "base_url") {
			t.Errorf("app: %+v; want it to fail, as check does, on claude's base_url with no key", c)
		}
	})

	t.Run("neither", func(t *testing.T) {
		c := find(t, run(newEnv(t), nil), doctor.CheckApp)
		if c.OK || !strings.Contains(c.Fix, "-c") {
			t.Errorf("app: %+v; want it to fail, with a fix that names -c", c)
		}
	})
}

// profilePath is the profile's place in env's HOME, as newEnv's ProfileOf
// names it.
func profilePath(env doctor.Env) string {
	return filepath.Join(env.Home, ".config", "llm-bar", "travel-bar.toml")
}

// secretsPath is the secrets file's place in env's HOME (D14).
func secretsPath(env doctor.Env) string {
	return filepath.Join(env.Home, ".config", "llm-bar", "secrets.toml")
}

// TestDoctorProfileAndSecrets checks the profile and secrets_mode checks
// (S3-1; phase 3's 2.2, R2.1): a profile that fails check is reported with
// check's first problem, and one that passes is ok; a secrets file at 0644
// fails, with chmod 600 as its fix, and one at 0600 is ok.
func TestDoctorProfileAndSecrets(t *testing.T) {
	t.Run("a profile that fails check", func(t *testing.T) {
		env := newEnv(t)
		env.App = travelBar
		write(t, profilePath(env), "[display]\ntheme = \"neon\"\n", 0o600)
		// check's first problem, by check's own loader.
		_, problems := config.Load(travelBar, profilePath(env), "", config.WithRegistry(registry()))
		if len(problems) == 0 {
			t.Fatal("check finds nothing wrong with theme = \"neon\"")
		}
		c := find(t, run(env, nil), doctor.CheckProfile)
		if c.OK || !strings.Contains(c.Detail, problems[0].String()) || c.Fix == "" {
			t.Errorf("profile: %+v; want it to fail with check's first problem, %q, and a fix", c, problems[0])
		}
	})

	t.Run("a profile that passes", func(t *testing.T) {
		env := newEnv(t)
		env.App = travelBar
		write(t, profilePath(env), "[display]\ntheme = \"map\"\n", 0o600)
		if c := find(t, run(env, nil), doctor.CheckProfile); !c.OK {
			t.Errorf("profile: %+v; want ok", c)
		}
	})

	for _, tc := range []struct {
		mode os.FileMode
		ok   bool
	}{{0o644, false}, {0o600, true}} {
		t.Run(fmt.Sprintf("a secrets file at %04o", tc.mode), func(t *testing.T) {
			env := newEnv(t)
			env.App = travelBar
			write(t, secretsPath(env), "[tfl]\napp_key = \"tfl-PLANTED-3\"\n", tc.mode)
			c := find(t, run(env, nil), doctor.CheckSecretsMode)
			if c.OK != tc.ok {
				t.Errorf("secrets_mode at %04o: %+v; want ok %v", tc.mode, c, tc.ok)
			}
			if !tc.ok && !strings.Contains(c.Fix, "chmod 600") {
				t.Errorf("secrets_mode's fix %q doesn't say chmod 600", c.Fix)
			}
		})
	}

	t.Run("a secrets file that won't load", func(t *testing.T) { // 2.7's review
		env := newEnv(t)
		env.App = travelBar
		write(t, secretsPath(env), "[tfl\napp_key = \"tfl-PLANTED-12\"\n", 0o600)
		r := run(env, nil)
		c := find(t, r, doctor.CheckSecretsMode)
		if c.OK || c.Fix == "" || strings.Contains(c.Detail+c.Fix, "PLANTED") {
			t.Errorf("secrets_mode, a file that won't load: %+v; want it to fail, with a fix, holding no key", c)
		}
		if k := find(t, r, "key:tfl"); k.OK || strings.Contains(k.Detail, "0600") {
			t.Errorf("key:tfl beside a file that won't load: %+v; want it to fail, not blaming the mode", k)
		}
	})
}

// TestDoctorKeys checks the keys' checks (S3-1; phase 3's 2.2, R2.1, R6.5,
// D43): each key the app's sources and ops name is reported set or missing,
// not whether it works; an env: key names its variable; a key no op uses is
// unused, which isn't a failure; and no answer holds a key's value. The keys
// are planted, then hunted in the report, as JSON and as text.
func TestDoctorKeys(t *testing.T) {
	planted := []string{"tfl-PLANTED-4", "sk-ant-PLANTED-5", "env-PLANTED-6"}
	// hunt fails the test if r, as JSON or as text, holds a planted key.
	hunt := func(t *testing.T, r doctor.Report) {
		t.Helper()
		js, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		if err := r.WriteText(&text); err != nil {
			t.Fatal(err)
		}
		for _, key := range planted {
			if strings.Contains(string(js), key) || strings.Contains(text.String(), key) {
				t.Errorf("the report holds the key %q:\n%s\n%s", key, js, text.String())
			}
		}
	}

	t.Run("set", func(t *testing.T) {
		env := newEnv(t)
		env.App = travelBar
		write(t, profilePath(env), chooseClaude, 0o600)
		write(t, secretsPath(env), "[tfl]\napp_key = \"tfl-PLANTED-4\"\n[llm]\nanthropic_api_key = \"sk-ant-PLANTED-5\"\n", 0o600)
		r := run(env, nil)
		for _, id := range []string{"key:tfl", "key:claude"} {
			if c := find(t, r, id); !c.OK || !strings.Contains(c.Detail, "set") {
				t.Errorf("%s: %+v; want ok, set", id, c)
			}
		}
		// No op calls minimax: travel-bar's profile picks claude.
		if c := find(t, r, "key:minimax"); !c.OK || !strings.Contains(c.Detail, "unused") {
			t.Errorf("key:minimax: %+v; want ok, unused", c)
		}
		hunt(t, r)
	})

	t.Run("missing", func(t *testing.T) {
		env := newEnv(t)
		env.App = travelBar
		write(t, profilePath(env), chooseClaude, 0o600)
		r := run(env, nil)
		for _, id := range []string{"key:tfl", "key:claude"} {
			if c := find(t, r, id); c.OK || !strings.Contains(c.Fix, "llm-bar key set") {
				t.Errorf("%s: %+v; want it to fail, with a fix that names llm-bar key set", id, c)
			}
		}
		if c := find(t, r, "key:minimax"); !c.OK || !strings.Contains(c.Detail, "unused") {
			t.Errorf("key:minimax: %+v; want ok, unused, set or not", c)
		}
		// key set knows a provider's key only from the app: -c's (2.7's review).
		if c := find(t, r, "key:claude"); !strings.Contains(c.Fix, "llm-bar key set -c "+travelBar+" claude") {
			t.Errorf("key:claude's fix %q doesn't give key set the app, -c %s", c.Fix, travelBar)
		}
		if r.OK {
			t.Error("the report is ok with no keys set")
		}
	})

	t.Run("from the environment", func(t *testing.T) {
		app := strings.Replace(readApp(t), `key = "secret:anthropic_api_key"`, `key = "env:LLMBAR_PLANTED_KEY"`, 1)
		if !strings.Contains(app, "env:LLMBAR_PLANTED_KEY") {
			t.Fatal("travel-bar's claude key isn't secret:anthropic_api_key any more")
		}
		for _, value := range []string{"env-PLANTED-6", ""} {
			env := newEnv(t)
			env.App = filepath.Join(t.TempDir(), "llm-bar.toml")
			write(t, env.App, app, 0o644)
			write(t, profilePath(env), chooseClaude, 0o600)
			env.Getenv = func(name string) string {
				if name == "LLMBAR_PLANTED_KEY" {
					return value
				}
				return ""
			}
			r := run(env, nil)
			c := find(t, r, "key:claude")
			if c.OK != (value != "") || !strings.Contains(c.Detail, "LLMBAR_PLANTED_KEY") {
				t.Errorf("key:claude with LLMBAR_PLANTED_KEY=%q: %+v; want ok %v, naming the variable", value, c, value != "")
			}
			hunt(t, r)
		}
	})
}

// chooseClaude is an owner's profile that picks claude for the ops: the
// shipped default is No AI (phase 3's R7.8), whose ops need no key.
const chooseClaude = "[llm]\nprovider = \"claude\"\n"

// lsofListen is the hand-made lsof fixture (testdata/README.md): nc, pid
// 4242, holds *:2278.
const lsofListen = "lsof -nP -iTCP -sTCP:LISTEN -Fpcn"

// TestDoctorPort checks the port check (S3-1; phase 3's 2.3, R2.1): port
// 2278 free is ok; held by serve, whose control socket answers, is ok; held
// by something else fails, naming it when lsof's recorded output can, and
// saying how to find it when it can't. The dial is faked at the boundary,
// then a real listener holds a port the app names.
func TestDoctorPort(t *testing.T) {
	t.Run("free", func(t *testing.T) {
		env := newEnv(t)
		env.App = travelBar
		if c := find(t, run(env, nil), doctor.CheckPort); !c.OK || !strings.Contains(c.Detail, "free") {
			t.Errorf("port: %+v; want ok, free", c)
		}
	})

	t.Run("held by serve", func(t *testing.T) {
		env := newEnv(t)
		env.App = travelBar
		env.Dial = held
		env.Ctl = fakeServe(t, ctl.Status{})
		p := &probes{files: map[string]string{lsofListen: "testdata/lsof-listen.txt"}}
		if c := find(t, run(env, p), doctor.CheckPort); !c.OK || !strings.Contains(c.Detail, "llm-bar serve") {
			t.Errorf("port: %+v; want ok, held by llm-bar serve", c)
		}
	})

	t.Run("held by something else", func(t *testing.T) {
		env := newEnv(t)
		env.App = travelBar
		env.Dial = held
		p := &probes{files: map[string]string{lsofListen: "testdata/lsof-listen.txt"}}
		c := find(t, run(env, p), doctor.CheckPort)
		if c.OK || !strings.Contains(c.Detail, "nc") || !strings.Contains(c.Detail, "4242") || c.Fix == "" {
			t.Errorf("port: %+v; want it to fail, naming nc (pid 4242), with a fix", c)
		}
	})

	t.Run("held by something lsof can't name", func(t *testing.T) {
		env := newEnv(t)
		env.App = travelBar
		env.Dial = held
		c := find(t, run(env, nil), doctor.CheckPort)
		if c.OK || !strings.Contains(c.Fix, "lsof -nP -iTCP:2278 -sTCP:LISTEN") {
			t.Errorf("port: %+v; want it to fail, with the lsof command that finds it", c)
		}
	})

	t.Run("a real listener on the app's port", func(t *testing.T) {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer l.Close()
		app := strings.Replace(readApp(t), `listen = "0.0.0.0:2278"`, `listen = "`+l.Addr().String()+`"`, 1)
		env := newEnv(t)
		env.App = filepath.Join(t.TempDir(), "llm-bar.toml")
		write(t, env.App, app, 0o644)
		env.Dial = nil // the real dial
		if c := find(t, run(env, nil), doctor.CheckPort); c.OK {
			t.Errorf("port %s, held by the test: %+v; want it to fail", l.Addr(), c)
		}
		l.Close()
		if c := find(t, run(env, nil), doctor.CheckPort); !c.OK {
			t.Errorf("port %s, freed: %+v; want ok", l.Addr(), c)
		}
	})
}

// pairTwo writes the link's fixture devices.toml, pager-01 and pager-02,
// into env's HOME.
func pairTwo(t *testing.T, env doctor.Env) {
	t.Helper()
	data, err := os.ReadFile("../../internal/link/testdata/config/devices.toml")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(env.Home, ".config", "llm-bar", "devices.toml"), string(data), 0o600)
}

// helloFW is the firmware's version in the protocol's hello fixture.
func helloFW(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../testdata/protocol/to-host/valid/hello-board.ndjson")
	if err != nil {
		t.Fatal(err)
	}
	var hello struct {
		FW string `json:"fw"`
	}
	if err := json.Unmarshal(data, &hello); err != nil || hello.FW == "" {
		t.Fatalf("hello-board.ndjson has no fw: %v", err)
	}
	return hello.FW
}

// shipping is a share folder whose firmware's manifest, as ESP Web Tools
// reads it (D45), says version; it holds the example app too.
func shipping(t *testing.T, version string) string {
	t.Helper()
	share := filepath.Join(t.TempDir(), "share", "llm-bar")
	write(t, filepath.Join(share, "firmware", "manifest.json"),
		`{"name": "llm-bar", "version": "`+version+`", "builds": [{"chipFamily": "ESP32-S3", "parts": []}]}`, 0o644)
	write(t, filepath.Join(share, "apps", "travel-bar", "llm-bar.toml"), readApp(t), 0o644)
	return share
}

// absent fails the test if r has a check id.
func absent(t *testing.T, r doctor.Report, id string) {
	t.Helper()
	for _, c := range r.Checks {
		if c.ID == id {
			t.Errorf("the report has %s: %+v; want none", id, c)
		}
	}
}

// TestDoctorServeAndBars checks the serve, bar and firmware checks (S3-1,
// with a fake control socket; phase 3's 2.3, R2.1): whether serve runs; each
// bar devices.toml holds, linked or not; and each linked bar's firmware, from
// its hello, against the version the share folder ships ($LLMBAR_SHARE's
// firmware/manifest.json, 1.0.0: phase 4's D72).
func TestDoctorServeAndBars(t *testing.T) {
	const shipped = "1.0.0"
	old := helloFW(t) // 0.1.0: phase 1's

	t.Run("serve isn't running", func(t *testing.T) {
		env := newEnv(t)
		env.Share = shipping(t, shipped)
		pairTwo(t, env)
		r := run(env, nil)
		if c := find(t, r, doctor.CheckServe); c.OK || c.Fix == "" {
			t.Errorf("serve: %+v; want it to fail, with a fix", c)
		}
		for _, id := range []string{"bar:pager-01", "bar:pager-02"} {
			if c := find(t, r, id); c.OK || !strings.Contains(c.Detail, "serve") {
				t.Errorf("%s: %+v; want it to fail, as serve isn't running", id, c)
			}
		}
		absent(t, r, "firmware:pager-01")
		absent(t, r, "firmware:pager-02")
	})

	// A control socket's path over macOS's 104 bytes (sun_path, its NUL
	// included) can't be dialled or listened on: the dial's own words are
	// "connect: invalid argument" (the checkpoint's stand-in, finding 2,
	// in a temporary HOME), so the check says the path is too long.
	t.Run("its control socket's path is too long", func(t *testing.T) {
		env := newEnv(t)
		env.Ctl = filepath.Join(t.TempDir(), strings.Repeat("long-home-", 10), ".local", "state", "llm-bar", "ctl.sock")
		c := find(t, run(env, nil), doctor.CheckServe)
		n := strconv.Itoa(len(env.Ctl))
		if c.OK || !strings.Contains(c.Detail, "too long") || !strings.Contains(c.Detail, n+" bytes") || strings.Contains(c.Detail, "invalid argument") {
			t.Errorf("serve with a %s-byte control socket path: %+v; want it to fail, saying the path is too long, %s bytes", n, c, n)
		}
		if !strings.Contains(c.Fix, "shorter") {
			t.Errorf("serve's fix %q doesn't say to use a shorter home folder", c.Fix)
		}
	})

	for _, tc := range []struct {
		name, fw string
		ok       bool
	}{{"an older firmware", old, false}, {"the shipped firmware", shipped, true}} {
		t.Run("serve is running, a bar with "+tc.name, func(t *testing.T) {
			env := newEnv(t)
			env.Share = shipping(t, shipped)
			pairTwo(t, env)
			env.Ctl = fakeServe(t, ctl.Status{NeedsOwner: []string{}, Devices: []ctl.DeviceStatus{
				{Name: "pager-01", Connected: true, FW: tc.fw},
				{Name: "pager-02", Connected: false},
			}})
			r := run(env, nil)
			if c := find(t, r, doctor.CheckServe); !c.OK {
				t.Errorf("serve: %+v; want ok", c)
			}
			if c := find(t, r, "bar:pager-01"); !c.OK {
				t.Errorf("bar:pager-01, linked: %+v; want ok", c)
			}
			if c := find(t, r, "bar:pager-02"); c.OK || c.Fix == "" {
				t.Errorf("bar:pager-02, not linked: %+v; want it to fail, with a fix", c)
			}
			c := find(t, r, "firmware:pager-01")
			if c.OK != tc.ok || !strings.Contains(c.Detail, tc.fw) || !strings.Contains(c.Detail, shipped) {
				t.Errorf("firmware:pager-01 at %s: %+v; want ok %v, naming %s and the shipped %s", tc.fw, c, tc.ok, tc.fw, shipped)
			}
			if !tc.ok && c.Fix == "" {
				t.Errorf("firmware:pager-01 at %s fails with no fix", tc.fw)
			}
			absent(t, r, "firmware:pager-02") // not linked: its version is unknown
		})
	}
}

// The firewall's probes, as doctor asks them (ADR 0023): its state, its
// block all state, and its verdict on this llm-bar's own path, binary.
const (
	fwState    = "/usr/libexec/ApplicationFirewall/socketfilterfw --getglobalstate"
	fwBlockAll = "/usr/libexec/ApplicationFirewall/socketfilterfw --getblockall"
	fwAsk      = "/usr/libexec/ApplicationFirewall/socketfilterfw --getappblocked " + binary
)

// mac is a recording in testdata/mac/ (phase 3's 1.4).
func mac(name string) string { return filepath.Join("..", "..", "testdata", "mac", name) }

// TestDoctorFirewall checks the firewall check (S3-1, from testdata/mac/'s
// recordings; phase 3's 2.4, R2.1, ADR 0023): off is ok; on and allowing
// this llm-bar is ok; on and blocking it fails, with design §llm-bar doctor
// --json's fix, System Settings or socketfilterfw --unblockapp on its own
// path. It asks the firewall about this llm-bar's own path, and nothing else.
// On, blocking all incoming connections (herdr-pager's doctor, the model),
// and a state it can't read, fail with a fix too.
func TestDoctorFirewall(t *testing.T) {
	settings := "System Settings → Network → Firewall → Options"
	unblock := "sudo /usr/libexec/ApplicationFirewall/socketfilterfw --unblockapp " + binary
	for _, tc := range []struct {
		name   string
		files  map[string]string
		ok     bool
		detail string   // in its detail
		says   []string // also in its detail
		never  string   // not in its detail
		fix    []string
		asks   bool // whether it asks about binary
	}{
		{name: "off", files: map[string]string{fwState: mac("firewall-off.txt")}, ok: true, detail: "off"},
		// "permitted" is what the firewall says of every path it doesn't
		// block, one it never asked about included (testdata/mac/'s
		// README; the checkpoint's stand-in, finding 1), so the detail says
		// not blocked, and that macOS asks at serve's first listen.
		{name: "on, not blocking llm-bar", files: map[string]string{
			fwState: mac("firewall-on.txt"), fwBlockAll: "testdata/blockall-off.txt", fwAsk: mac("firewall-allowed.txt"),
		}, ok: true, detail: "not blocking llm-bar, " + binary, says: []string{"the first time serve listens", "Allow"}, never: "allowing", asks: true},
		{name: "on, blocking llm-bar", files: map[string]string{
			fwState: mac("firewall-on.txt"), fwBlockAll: "testdata/blockall-off.txt", fwAsk: mac("firewall-blocked.txt"),
		}, detail: binary, fix: []string{settings, "allow llm-bar", unblock}, asks: true},
		{name: "on, blocking all incoming connections", files: map[string]string{
			fwState: mac("firewall-on.txt"), fwBlockAll: "testdata/blockall-on.txt", fwAsk: mac("firewall-allowed.txt"),
		}, detail: "all incoming connections", fix: []string{"Block all incoming connections"}},
		{name: "a state it can't read", files: map[string]string{}, detail: "couldn't", fix: []string{"System Settings → Network → Firewall"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &probes{files: tc.files}
			c := find(t, run(newEnv(t), p), doctor.CheckFirewall)
			if c.OK != tc.ok || !strings.Contains(c.Detail, tc.detail) {
				t.Errorf("firewall: %+v; want ok %v, its detail naming %q", c, tc.ok, tc.detail)
			}
			for _, want := range tc.says {
				if !strings.Contains(c.Detail, want) {
					t.Errorf("firewall's detail %q doesn't say %q", c.Detail, want)
				}
			}
			if tc.never != "" && strings.Contains(c.Detail, tc.never) {
				t.Errorf("firewall's detail %q says %q", c.Detail, tc.never)
			}
			if !tc.ok && c.Fix == "" {
				t.Errorf("firewall fails with no fix: %+v", c)
			}
			for _, want := range tc.fix {
				if !strings.Contains(c.Fix, want) {
					t.Errorf("firewall's fix %q doesn't say %q", c.Fix, want)
				}
			}
			for _, cmd := range p.ran {
				if strings.Contains(cmd, "--getappblocked") && cmd != fwAsk {
					t.Errorf("doctor asked the firewall %q; want only %q", cmd, fwAsk)
				}
			}
			if tc.asks && !slices.Contains(p.ran, fwAsk) {
				t.Errorf("doctor ran %q; want it to ask %q", p.ran, fwAsk)
			}
		})
	}
}

// agentPath is the launchd agent's plist in env's HOME (D48).
func agentPath(env doctor.Env) string {
	return filepath.Join(env.Home, "Library", "LaunchAgents", "dev.llm-bar.serve.plist")
}

// agent writes the launchd agent into env's HOME from contrib/launchd's
// template, as its install does: its program is repo's build/llm-bar.
func agent(t *testing.T, env doctor.Env, repo string) {
	t.Helper()
	data, err := os.ReadFile("../../contrib/launchd/dev.llm-bar.serve.plist")
	if err != nil {
		t.Fatal(err)
	}
	plist := strings.ReplaceAll(strings.ReplaceAll(string(data), "__REPO__", repo), "__HOME__", env.Home)
	write(t, agentPath(env), plist, 0o644)
}

// programAgent is a launchd agent whose Program is binary, and whose
// ProgramArguments start with another word: launchd runs its Program.
const programAgent = `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>dev.llm-bar.serve</string>
	<key>Program</key>
	<string>` + binary + `</string>
	<key>ProgramArguments</key>
	<array>
		<string>llm-bar</string>
		<string>serve</string>
	</array>
</dict>
</plist>
`

// TestDoctorLogin checks the login check (S3-1, on a temp HOME; phase 3's
// 2.4, R2.1, R8.4, R8.5, ADR 0023): it reads the launchd agent's plist and
// compares its program with this llm-bar's own path, and counts it loaded
// when serve answers on its control socket. No agent fails, with a fix; an
// agent for this llm-bar is ok while serve answers, and fails with the
// command that loads it while it doesn't; an agent for another binary fails,
// naming it. It runs no launchctl.
func TestDoctorLogin(t *testing.T) {
	setup := "llm-bar setup"
	for _, tc := range []struct {
		name   string
		write  func(t *testing.T, env *doctor.Env)
		serve  bool
		ok     bool
		detail string // in its detail
		fix    string // in its fix
	}{
		{name: "no agent", fix: setup},
		{name: "an agent for this llm-bar, serve answering", serve: true, ok: true, detail: binary,
			write: func(t *testing.T, env *doctor.Env) { agent(t, *env, "/tmp/llm-bar-test/llm-bar") }},
		{name: "an agent for this llm-bar, serve not answering", detail: binary, fix: "launchctl bootstrap gui/",
			write: func(t *testing.T, env *doctor.Env) { agent(t, *env, "/tmp/llm-bar-test/llm-bar") }},
		{name: "an agent for another binary", serve: true, detail: "/tmp/llm-bar-test/old-llm-bar/build/llm-bar", fix: setup,
			write: func(t *testing.T, env *doctor.Env) { agent(t, *env, "/tmp/llm-bar-test/old-llm-bar") }},
		{name: "an agent naming a symlink to this llm-bar", serve: true, ok: true,
			write: func(t *testing.T, env *doctor.Env) {
				dir := t.TempDir()
				real := filepath.Join(dir, "bin", "llm-bar")
				write(t, real, "#!/bin/sh\n", 0o755)
				if err := os.MkdirAll(filepath.Join(dir, "build"), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(real, filepath.Join(dir, "build", "llm-bar")); err != nil {
					t.Fatal(err)
				}
				resolved, err := filepath.EvalSymlinks(real)
				if err != nil {
					t.Fatal(err)
				}
				env.Executable = resolved
				agent(t, *env, dir)
			}},
		{name: "an agent whose Program is this llm-bar", serve: true, ok: true, detail: binary,
			write: func(t *testing.T, env *doctor.Env) { write(t, agentPath(*env), programAgent, 0o644) }},
		{name: "an agent it can't read", serve: true, detail: "couldn't", fix: setup,
			write: func(t *testing.T, env *doctor.Env) { write(t, agentPath(*env), "bplist00", 0o644) }},
		// Homebrew's service and no page agent (lane docs' review, finding 1;
		// decided at 12.3): brew services start is how a Homebrew install runs
		// serve at login, so it counts, by the same rules as the agent.
		{name: "Homebrew's service for this llm-bar, serve answering", serve: true, ok: true, detail: "Homebrew's service",
			write: func(t *testing.T, env *doctor.Env) { brewServiceFor(t, *env, brewInstall(t, env)) }},
		{name: "Homebrew's service for this llm-bar, serve not answering", detail: "Homebrew's service", fix: "brew services restart llm-bar",
			write: func(t *testing.T, env *doctor.Env) { brewServiceFor(t, *env, brewInstall(t, env)) }},
		{name: "Homebrew's service for another llm-bar", serve: true, detail: "/tmp/llm-bar-test/homebrew/opt/llm-bar/bin/llm-bar", fix: "brew services stop llm-bar",
			write: func(t *testing.T, env *doctor.Env) { brewService(t, *env) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t)
			if tc.write != nil {
				tc.write(t, &env)
			}
			if tc.serve {
				env.Ctl = fakeServe(t, ctl.Status{})
			}
			p := &probes{}
			c := find(t, run(env, p), doctor.CheckLogin)
			if c.OK != tc.ok || !strings.Contains(c.Detail, tc.detail) {
				t.Errorf("login: %+v; want ok %v, its detail naming %q", c, tc.ok, tc.detail)
			}
			if !tc.ok && (c.Fix == "" || !strings.Contains(c.Fix, tc.fix)) {
				t.Errorf("login: %+v; want a fix that says %q", c, tc.fix)
			}
			for _, cmd := range p.ran {
				if strings.Contains(cmd, "launchctl") {
					t.Errorf("doctor ran %q; it runs no launchctl", cmd)
				}
			}
		})
	}
}

// brewInstall lays out a Homebrew install of llm-bar 1.0.0 in a temp dir,
// as brew does: the binary in the versioned Cellar folder, and opt/llm-bar a
// symlink to that folder. This llm-bar, env's Executable, is the Cellar's
// binary with its symlinks resolved; it returns the opt_bin path that
// Homebrew's service file names.
func brewInstall(t *testing.T, env *doctor.Env) string {
	t.Helper()
	prefix := t.TempDir()
	keg := filepath.Join(prefix, "Cellar", "llm-bar", "1.0.0")
	write(t, filepath.Join(keg, "bin", "llm-bar"), "#!/bin/sh\n", 0o755)
	if err := os.MkdirAll(filepath.Join(prefix, "opt"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(keg, filepath.Join(prefix, "opt", "llm-bar")); err != nil {
		t.Fatal(err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(keg, "bin", "llm-bar"))
	if err != nil {
		t.Fatal(err)
	}
	env.Executable = resolved
	return filepath.Join(prefix, "opt", "llm-bar", "bin", "llm-bar")
}

// brewService is Homebrew's service file for llm-bar, as brew services
// start writes it into env's HOME: the formula's service block runs serve
// (phase 4's R8.4). Its program is a made-up path under /tmp/.
func brewService(t *testing.T, env doctor.Env) {
	t.Helper()
	brewServiceFor(t, env, "/tmp/llm-bar-test/homebrew/opt/llm-bar/bin/llm-bar")
}

// brewServiceFor is brewService with its program, which Homebrew writes as
// the formula's opt_bin path: a symlink into the versioned Cellar folder.
func brewServiceFor(t *testing.T, env doctor.Env, program string) {
	t.Helper()
	write(t, filepath.Join(env.Home, "Library", "LaunchAgents", "homebrew.mxcl.llm-bar.plist"), `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>homebrew.mxcl.llm-bar</string>
	<key>ProgramArguments</key>
	<array>
		<string>`+program+`</string>
		<string>serve</string>
	</array>
	<key>RunAtLoad</key>
	<true/>
</dict>
</plist>
`, 0o644)
}

// TestDoctorWarnsOfTwoStarters (S3-1, on a temp HOME; phase 4's R8.7, design
// §Homebrew's service and the page's agent): with both the setup page's
// launch agent, dev.llm-bar.serve.plist, and Homebrew's service file,
// homebrew.mxcl.llm-bar.plist, in ~/Library/LaunchAgents, two things start
// serve at login, and doctor warns: a check that names both files and, in
// its fix, how to remove either. A warning doesn't fail doctor: the check
// passes, and doctor's text marks it warn. With either file alone, or
// neither, there's no such check. It runs no launchctl (ADR 0023).
func TestDoctorWarnsOfTwoStarters(t *testing.T) {
	for _, tc := range []struct {
		name        string
		page, brew  bool
		wantWarning bool
	}{
		{name: "both", page: true, brew: true, wantWarning: true},
		{name: "the page's agent alone", page: true},
		{name: "Homebrew's service alone", brew: true},
		{name: "neither"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newEnv(t)
			if tc.page {
				agent(t, env, "/tmp/llm-bar-test/llm-bar")
			}
			if tc.brew {
				brewService(t, env)
			}
			p := &probes{}
			r := run(env, p)
			for _, cmd := range p.ran {
				if strings.Contains(cmd, "launchctl") || strings.Contains(cmd, "brew") {
					t.Errorf("doctor ran %q; it reads the files only", cmd)
				}
			}
			if !tc.wantWarning {
				absent(t, r, doctor.CheckStarters)
				return
			}
			c := find(t, r, doctor.CheckStarters)
			if !c.OK || !strings.Contains(c.Detail, "~/Library/LaunchAgents/dev.llm-bar.serve.plist") || !strings.Contains(c.Detail, "~/Library/LaunchAgents/homebrew.mxcl.llm-bar.plist") {
				t.Errorf("starters: %+v; want it to pass, as a warning, naming both files", c)
			}
			if !strings.Contains(c.Fix, "brew services stop llm-bar") || !strings.Contains(c.Fix, "rm ~/Library/LaunchAgents/dev.llm-bar.serve.plist") {
				t.Errorf("starters' fix: %q; want how to remove either: brew services stop llm-bar, or the agent's bootout and rm", c.Fix)
			}
			var text strings.Builder
			if err := r.WriteText(&text); err != nil {
				t.Fatal(err)
			}
			if !regexp.MustCompile(`(?m)^warn\s+` + regexp.QuoteMeta(c.Name) + `\s`).MatchString(text.String()) {
				t.Errorf("doctor's text:\n%s\nwant the starters check marked warn", text.String())
			}
		})
	}
}

// A messages is a fake Messages API on 127.0.0.1, at the providers'
// boundary: it answers every call with a testdata/anthropic fixture, at the
// fixture's status, after fakellm's check of the request's schemas, and
// keeps each request's body.
type messages struct {
	*httptest.Server
	mu  sync.Mutex
	got []string
}

func fakeMessages(t *testing.T, fixture string) *messages {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "anthropic", fixture))
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &fx); err != nil || fx.Status == 0 {
		t.Fatalf("%s: no status and body: %v", fixture, err)
	}
	m := &messages{}
	m.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		m.got = append(m.got, string(b))
		m.mu.Unlock()
		if fakellm.RefuseSchema(w, b) {
			return
		}
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(fx.Status)
		w.Write(fx.Body)
	}))
	t.Cleanup(m.Close)
	return m
}

func (m *messages) calls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.got...)
}

// liveApp writes the example app with its TfL sources fetching from tfl,
// claude's calls going to claude, and minimax's to minimax, and gives its
// path.
func liveApp(t *testing.T, tfl, claude, minimax string) string {
	t.Helper()
	app := regexp.MustCompile(`(?m)^(pack\s*=\s*"tfl\.[a-z_]+")$`).ReplaceAllString(readApp(t), "$1\nbase_url = \""+tfl+"\"")
	app = strings.Replace(app, "[llm.providers.claude]", "[llm.providers.claude]\nbase_url = \""+claude+"\"", 1)
	app = regexp.MustCompile(`(?m)^base_url\s*=\s*"https://api\.minimax\.io/anthropic"`).ReplaceAllString(app, `base_url = "`+minimax+`"`)
	if strings.Count(app, tfl) < 4 || !strings.Contains(app, claude) || !strings.Contains(app, minimax) {
		t.Fatalf("the example app's sources or providers aren't where the test expects:\n%s", app)
	}
	path := filepath.Join(t.TempDir(), "llm-bar.toml")
	write(t, path, app, 0o644)
	return path
}

// TestDoctorLive checks --live (S3-1, with fixturesrv for TfL and a fake
// Messages API for the providers; phase 3's 2.5, R2.2, R2.3): it makes one
// stop search with TfL's key, the setup page's Test's (R6.4), and one call
// to each provider the ops use, and none to a provider they don't (R7.4),
// and reports each key as working or refused. Without --live, neither fake
// sees anything. No answer holds a key.
func TestDoctorLive(t *testing.T) {
	search := "/StopPoint/Search/" + setup.TfLTestQuery
	planted := []string{"tfl-PLANTED-8", "sk-ant-PLANTED-9"}
	for _, tc := range []struct {
		name   string
		live   bool
		tfl    fixturesrv.Reply
		claude string // its fixture
		ok     bool
		detail string // in each key's detail, with --live
	}{
		{name: "works", live: true, tfl: fixturesrv.Reply{File: "tfl/stop_search_code.json"}, claude: "triage.json", ok: true, detail: "works"},
		{name: "refused", live: true, tfl: fixturesrv.Reply{File: "tfl/stop_search_401.json", Status: http.StatusUnauthorized}, claude: "error_401.json", detail: "refused"},
		{name: "without --live", tfl: fixturesrv.Reply{File: "tfl/stop_search_code.json"}, claude: "triage.json", ok: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx, err := fixturesrv.Start("")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(fx.Close)
			fx.Script(search, tc.tfl)
			claude, minimax := fakeMessages(t, tc.claude), fakeMessages(t, "triage.json")
			env := newEnv(t)
			env.App = liveApp(t, fx.URL, claude.URL, minimax.URL)
			env.Live = tc.live
			write(t, profilePath(env), chooseClaude+"accepted = [\"claude 2026-11-29\"]\n", 0o600) // R7.5: only accepted terms get a call
			write(t, secretsPath(env), "[tfl]\napp_key = \""+planted[0]+"\"\n[llm]\nanthropic_api_key = \""+planted[1]+"\"\n", 0o600)

			r := run(env, nil)
			reqs, calls := fx.Requests(), claude.calls()
			if !tc.live {
				if len(reqs) != 0 || len(calls) != 0 || len(minimax.calls()) != 0 {
					t.Errorf("without --live, TfL saw %+v, claude %q and minimax %q; want nothing", reqs, calls, minimax.calls())
				}
				return
			}
			if len(reqs) != 1 || reqs[0].Path != search {
				t.Errorf("TfL saw %+v; want one stop search, %s", reqs, search)
			}
			if len(calls) != 1 {
				t.Errorf("claude got %d calls; want 1", len(calls))
			}
			if n := len(minimax.calls()); n != 0 {
				t.Errorf("minimax, which no op uses, got %d calls; want none", n)
			}
			for _, id := range []string{"key:tfl", "key:claude"} {
				c := find(t, r, id)
				if c.OK != tc.ok || !strings.Contains(c.Detail, tc.detail) {
					t.Errorf("%s with --live: %+v; want ok %v, its detail saying %q", id, c, tc.ok, tc.detail)
				}
				if !tc.ok && c.Fix == "" {
					t.Errorf("%s fails with no fix: %+v", id, c)
				}
			}
			js, _ := json.Marshal(r)
			for _, key := range planted {
				if strings.Contains(string(js), key) {
					t.Errorf("the report holds the key %q: %s", key, js)
				}
			}
		})
	}
}

// hungServe is a control socket that takes each connection and never
// answers: a serve that has hung. Its path is short, as a socket's must be.
func hungServe(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "dr")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ctl.sock")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, c)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		l.Close()
		mu.Lock()
		for _, c := range conns {
			c.Close()
		}
		mu.Unlock()
		os.RemoveAll(dir)
	})
	return path
}

// TestDoctorIsQuick checks N2 (S3-1; phase 3's 2.5, R2.3): without --live,
// doctor answers within 2 s, every check in its report, even on a Mac where
// serve has hung, holding its port and taking its control socket's calls
// without answering, and each of the Mac's probes takes 3 s to answer.
func TestDoctorIsQuick(t *testing.T) {
	env := newEnv(t)
	env.App = travelBar
	env.Share = shipping(t, "1.0.0")
	pairTwo(t, env)
	write(t, profilePath(env), "[llm]\nprovider = \"claude\"\n", 0o600)
	write(t, secretsPath(env), "[tfl]\napp_key = \"tfl-PLANTED-10\"\n", 0o600)
	agent(t, env, "/tmp/llm-bar-test/llm-bar")
	env.Dial = held
	env.Ctl = hungServe(t)
	p := &probes{delay: 3 * time.Second, files: map[string]string{
		lsofListen: "testdata/lsof-listen.txt",
		fwState:    mac("firewall-on.txt"), fwBlockAll: "testdata/blockall-off.txt", fwAsk: mac("firewall-allowed.txt"),
	}}
	start := time.Now()
	r := run(env, p)
	if took := time.Since(start); took >= 2*time.Second {
		t.Errorf("doctor took %v; want under 2 s (N2)", took.Round(time.Millisecond))
	}
	for _, id := range []string{
		doctor.CheckFolder, doctor.CheckHostKey, doctor.CheckApp, doctor.CheckProfile, doctor.CheckSecretsMode, "key:tfl", "key:claude",
		doctor.CheckPort, doctor.CheckFirewall, doctor.CheckLogin, doctor.CheckServe, "bar:pager-01", "bar:pager-02",
	} {
		find(t, r, id)
	}
	if c := find(t, r, doctor.CheckServe); c.OK || c.Fix == "" {
		t.Errorf("serve, hung: %+v; want it to fail, with a fix", c)
	}
}

// TestDoctorShippedFirmware checks the firmware the setup page flashes
// (S3-1, S3-5's "doctor --json finds its app and firmware"; lane flash's
// TestArchive): with a share folder, a check names its firmware folder and
// version, or fails when the folder has none; run from source, with no
// share folder, there's no such check, since `setup --firmware` names one.
func TestDoctorShippedFirmware(t *testing.T) {
	t.Run("in the share folder", func(t *testing.T) {
		env := newEnv(t)
		env.Share = shipping(t, "1.0.0")
		c := find(t, run(env, nil), "firmware")
		if fw := filepath.Join(env.Share, "firmware"); !c.OK || !strings.Contains(c.Detail, fw) || !strings.Contains(c.Detail, "1.0.0") {
			t.Errorf("firmware: %+v; want ok, naming %s and 1.0.0", c, fw)
		}
	})

	t.Run("a share folder without it", func(t *testing.T) {
		env := newEnv(t)
		env.Share = filepath.Join(t.TempDir(), "share", "llm-bar")
		write(t, filepath.Join(env.Share, "apps", "travel-bar", "llm-bar.toml"), readApp(t), 0o644)
		c := find(t, run(env, nil), "firmware")
		if c.OK || !strings.Contains(c.Detail, filepath.Join(env.Share, "firmware")) || c.Fix == "" {
			t.Errorf("firmware: %+v; want it to fail, naming the folder, with a fix", c)
		}
	})

	t.Run("no share folder", func(t *testing.T) {
		absent(t, run(newEnv(t), nil), "firmware")
	})
}
