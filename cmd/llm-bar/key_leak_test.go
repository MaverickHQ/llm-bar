package main

import (
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/internal/secrets"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// Keys never leak (phase 3's 3.4, N7): planted keys, set through the
// terminal and through the page, are found nowhere but the secrets file.

// keyLeakApp writes the example app with every service it calls on this
// Mac: TfL and the weather on fx, and each LLM provider on llm, a
// tripwire. So no route, live or not, reaches beyond loopback.
func keyLeakApp(t *testing.T, fx *fixturesrv.Server, llm string) string {
	t.Helper()
	b, err := os.ReadFile(exampleApp)
	if err != nil {
		t.Fatal(err)
	}
	app := string(b)
	for _, r := range []struct{ re, with string }{
		{`(?m)^(pack\s*=\s*"(?:tfl|weather)\.[a-z_]+")$`, "$1\nbase_url = \"" + fx.URL + "\""},
		{`(?m)^(\[llm\.providers\.claude\].*)$`, "$1\nbase_url = \"" + llm + "\""},
		{`(?m)^base_url\s*=\s*"https://api\.minimax\.io/anthropic"`, "base_url = \"" + llm + "\""},
	} {
		re := regexp.MustCompile(r.re)
		if !re.MatchString(app) {
			t.Fatalf("the example app has nothing for %s: keep every service it calls on loopback", r.re)
		}
		app = re.ReplaceAllString(app, r.with)
	}
	path := filepath.Join(t.TempDir(), "llm-bar.toml")
	if err := os.WriteFile(path, []byte(app), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A keyPageProc is llm-bar setup as a process, opened as the owner would:
// its address, cookie and key, and its own output.
type keyPageProc struct {
	t              *testing.T
	root, key      string
	cookie         *http.Cookie
	stdout, stderr lockedBuffer
	stop           func()
}

// keyStartPage runs llm-bar setup -c app --no-open, and spends its token.
func keyStartPage(t *testing.T, app string) *keyPageProc {
	t.Helper()
	p := &keyPageProc{t: t}
	cmd := exec.Command(os.Args[0], "setup", "-c", app, "--no-open")
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	cmd.Stdout, cmd.Stderr = &p.stdout, &p.stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	p.stop = func() {
		once.Do(func() {
			cmd.Process.Signal(os.Interrupt)
			exited := make(chan error, 1)
			go func() { exited <- cmd.Wait() }()
			select {
			case <-exited:
			case <-time.After(5 * time.Second):
				cmd.Process.Kill()
				t.Error("llm-bar setup didn't stop within 5 s of an interrupt")
			}
		})
	}
	t.Cleanup(p.stop)
	var line string
	for deadline := time.Now().Add(10 * time.Second); line == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if out, ok := strings.CutSuffix(p.stdout.String(), "\n"); ok {
			line, _, _ = strings.Cut(out, "\n")
		}
	}
	m := pageURL.FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("setup printed %q; want its address", line)
	}
	p.root, p.key = "http://127.0.0.1:"+m[1], m[3]
	for _, c := range get(t, line, nil).Cookies() {
		if c.Value != "" {
			p.cookie = c
		}
	}
	if p.cookie == nil {
		t.Fatal("spending the token gave no cookie")
	}
	return p
}

// call sends method path with body from the page, with its cookie and key,
// and gives the status and what came back, headers and body, within
// within: a stream's events until then.
func (p *keyPageProc) call(method, path, body string, within time.Duration) (int, string) {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, p.root+path, strings.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.AddCookie(p.cookie)
	req.Header.Set(setup.KeyHeader, p.key)
	if method == http.MethodPost {
		req.Header.Set("Origin", p.root)
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := noRedirects().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, ""
		}
		p.t.Fatalf("%s %s: %v", method, path, err)
	}
	b, _ := io.ReadAll(resp.Body) // a stream's, until within
	resp.Body.Close()
	seen := string(b)
	for name, values := range resp.Header {
		seen += "\n" + name + ": " + strings.Join(values, ", ")
	}
	return resp.StatusCode, seen
}

// keyLeakRoutes are every route in design §The page's API, phase 2's and
// phase 3's, as the page calls them, but the key routes, which the test
// calls itself; the streams are read for 2.5 s, an event's time and more.
var keyLeakRoutes = []struct{ method, path, body string }{
	{http.MethodGet, "/", ""},
	{http.MethodGet, "/app.js", ""},
	{http.MethodGet, "/nothing-here", ""},
	{http.MethodGet, "/api/state", ""},
	{http.MethodGet, "/api/stops?q=" + setup.TfLTestQuery, ""},
	{http.MethodGet, "/api/lines", ""},
	{http.MethodPost, "/api/check", `{}`},
	{http.MethodPost, "/api/save", `{}`},
	{http.MethodPost, "/api/session", `{}`},
	{http.MethodGet, "/api/preview?screen=board", ""},
	{http.MethodGet, "/api/setup", ""},
	{http.MethodGet, "/api/doctor", ""},
	{http.MethodPost, "/api/doctor/live", `{}`},
	{http.MethodGet, "/api/models", ""},
	{http.MethodPost, "/api/models/test", `{"provider":"claude","model":"claude-opus-5-5"}`},
	{http.MethodGet, "/api/ports", ""},
	{http.MethodPost, "/api/wifi/check", `{"ssids":["Home WiFi"]}`},
	{http.MethodPost, "/api/pair", `{}`},
	{http.MethodPost, "/api/pair/confirm", `{}`},
	{http.MethodPost, "/api/pair/cancel", `{}`},
	{http.MethodPost, "/api/pair/join", `{}`},
	{http.MethodGet, "/api/devices", ""},
	{http.MethodPost, "/api/devices/revoke", `{}`},
	{http.MethodGet, "/api/firmware", ""},
	{http.MethodGet, "/firmware/manifest.json", ""},
	{http.MethodGet, "/api/login", ""},
	{http.MethodPost, "/api/login", `{}`},
	{http.MethodGet, "/api/events", ""},
	{http.MethodGet, "/api/streams", ""},
}

// TestSecretsNeverLeak (S3-2, S2-2), N7: a TfL key and an LLM key, each set
// through the terminal and then through the page, are in no response,
// event, stream or header of any route in the API table, nor in setup's or
// key's output, nor in any file under HOME but the secrets file: the
// profile, devices.toml and the Mac's key among them.
func TestSecretsNeverLeak(t *testing.T) {
	home := newHome(t)
	pairTwo(t, home) // devices.toml, to scan
	fx, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fx.Close)
	fx.Script("/StopPoint/Search/"+setup.TfLTestQuery, fixturesrv.Reply{File: "tfl/stop_search_code.json"})
	llm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, http.StatusUnauthorized)
	}))
	t.Cleanup(llm.Close)
	app := keyLeakApp(t, fx, llm.URL)
	planted := map[string]string{
		"tfl by the terminal": "tfl-PLANTED-21", "claude by the terminal": "sk-ant-PLANTED-22",
		"tfl by the page": "tfl-PLANTED-23", "claude by the page": "sk-ant-PLANTED-24",
	}
	seen := map[string]string{} // what was seen, by where

	for _, name := range []string{"tfl", "claude"} {
		stdout, stderr, code := llmBarIn(t, planted[name+" by the terminal"]+"\n", "key", "set", "-c", app, name)
		if code != 0 {
			t.Fatalf("key set %s: exit %d, stderr %q", name, code, stderr)
		}
		seen["key set "+name] = stdout + stderr
	}
	stdout, stderr, _ := llmBar(t, "key", "list", "-c", app)
	seen["key list"] = stdout + stderr

	p := keyStartPage(t, app)
	for _, name := range []string{"tfl", "claude"} {
		body, _ := json.Marshal(setup.KeySetRequest{Name: name, Value: planted[name+" by the page"]})
		status, got := p.call(http.MethodPost, "/api/keys/set", string(body), 5*time.Second)
		if status != http.StatusOK {
			t.Fatalf("POST /api/keys/set %s: %d %q; want 200, a success path to scan", name, status, got)
		}
		seen["POST /api/keys/set "+name] = got
	}
	for _, c := range []struct{ method, path, body string }{
		{http.MethodGet, "/api/keys", ""},
		{http.MethodPost, "/api/keys/test", `{"name":"tfl"}`},
		{http.MethodPost, "/api/keys/test", `{"name":"claude"}`},
		{http.MethodPost, "/api/keys/remove", `{"name":"minimax"}`},
		{http.MethodPost, "/api/keys/set", `{"name":"tfl","value":""}`},
		{http.MethodPost, "/api/keys/set", `{"name":"nope","value":"tfl-PLANTED-25"}`},
		{http.MethodPost, "/api/keys/set", `{"name":"tfl","value":"tfl-PLANTED-26`},
	} {
		_, seen[c.method+" "+c.path+" "+c.body] = p.call(c.method, c.path, c.body, 5*time.Second)
	}
	for _, r := range keyLeakRoutes {
		_, seen[r.method+" "+r.path] = p.call(r.method, r.path, r.body, 2500*time.Millisecond)
	}
	p.stop()
	seen["setup's output"] = p.stdout.String()
	seen["setup's log"] = p.stderr.String()

	path := secrets.Path(home)
	err = filepath.WalkDir(home, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || file == path {
			return err
		}
		b, err := os.ReadFile(file)
		seen[strings.TrimPrefix(file, home)] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"/.config/llm-bar/devices.toml"} {
		if _, ok := seen[f]; !ok {
			t.Errorf("HOME has no %s to scan", f)
		}
	}
	if !strings.Contains(seen["GET /api/events"], "data: ") {
		t.Errorf("GET /api/events gave no event to scan: %.300q", seen["GET /api/events"])
	}

	for where, text := range seen {
		for _, part := range []string{"PLANTED", "tfl-PLANT", "sk-ant-PLANT"} {
			if strings.Contains(text, part) {
				t.Errorf("%s holds %q: %.300q", where, part, text)
			}
		}
	}
	// The keys are in their own file, as the page set them last: the success
	// paths were reached.
	if got := keyLoadSecrets(t, home); got["tfl"]["app_key"] != planted["tfl by the page"] || got["llm"]["anthropic_api_key"] != planted["claude by the page"] {
		t.Errorf("the loader doesn't read the page's two keys in the secrets file")
	}
}
