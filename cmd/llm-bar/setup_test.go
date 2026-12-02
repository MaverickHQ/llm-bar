package main

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// The setup page's tests that drive llm-bar setup as a process (seam S2-2,
// through the CLI): its address and token, as the owner would open them.

// pageURL is the line setup prints: the page's address with its one-time
// token (phase 2's R12.1), and the page's key in its fragment (phase 3's
// D53): 32 random bytes in base64url.
var pageURL = regexp.MustCompile(`^http://127\.0\.0\.1:([0-9]+)/\?t=([A-Za-z0-9_-]+)#k=([A-Za-z0-9_-]{43})$`)

// startSetup runs llm-bar setup as a process with args, and gives the first
// line it prints. The process is interrupted, as Ctrl-C would, when the test
// ends.
func startSetup(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"setup"}, args...)...)
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	cmd.Stderr = os.Stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	t.Cleanup(func() {
		cmd.Process.Signal(os.Interrupt)
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			t.Error("llm-bar setup didn't stop within 5 s of an interrupt")
		}
	})
	lines := make(chan string, 1)
	go func() {
		r := bufio.NewReader(out)
		line, _ := r.ReadString('\n')
		lines <- line
		// Drain the rest, so the process never blocks on a full pipe.
		for {
			if _, err := r.ReadString('\n'); err != nil {
				break
			}
		}
		exited <- cmd.Wait()
	}()
	select {
	case line := <-lines:
		if line == "" {
			t.Fatal("llm-bar setup printed nothing")
		}
		return line[:len(line)-1]
	case <-time.After(10 * time.Second):
		t.Fatal("llm-bar setup printed no address within 10 s")
	}
	return ""
}

// noRedirects is a client that shows each response as it is, redirects
// included, and keeps no cookies.
func noRedirects() *http.Client {
	return &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// get sends a GET for url, with cookie if it's set, and gives the response
// with its body closed.
func get(t *testing.T, url string, cookie *http.Cookie) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	resp, err := noRedirects().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// TestSetupServesBehindToken is the setup page's tracer bullet (S2-2, phase
// 2's R12.1, R13.1): setup --no-open prints the page's address on
// 127.0.0.1 with a one-time token; the token, once, buys an HttpOnly,
// SameSite=Strict cookie and a redirect to /; and / is served only with
// that cookie. It serves the example app, whose profile is the temp HOME's.
func TestSetupServesBehindToken(t *testing.T) {
	line := startSetup(t, "-c", filepath.Join("..", "..", "apps", "travel-bar", "llm-bar.toml"), "--no-open")
	m := pageURL.FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("setup printed %q; want http://127.0.0.1:<port>/?t=<token>#k=<key>", line)
	}
	root := "http://127.0.0.1:" + m[1] + "/"

	resp := get(t, line, nil)
	if resp.StatusCode < 300 || resp.StatusCode > 399 || resp.Header.Get("Location") != "/" {
		t.Fatalf("GET with the token: %s, Location %q; want a redirect to /", resp.Status, resp.Header.Get("Location"))
	}
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Value != "" {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatalf("GET with the token set no cookie: %q", resp.Header.Values("Set-Cookie"))
	}
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Path != "/" {
		t.Errorf("the cookie is %q; want HttpOnly, SameSite=Strict and Path=/", resp.Header.Values("Set-Cookie"))
	}

	if resp := get(t, line, nil); resp.StatusCode != http.StatusForbidden || len(resp.Cookies()) != 0 {
		t.Errorf("the same token again: %s, cookies %q; want 403 and no cookie", resp.Status, resp.Header.Values("Set-Cookie"))
	}
	if resp := get(t, root, nil); resp.StatusCode != http.StatusForbidden {
		t.Errorf("/ without the cookie: %s; want 403", resp.Status)
	}
	forged := &http.Cookie{Name: cookie.Name, Value: "forged"}
	if resp := get(t, root, forged); resp.StatusCode != http.StatusForbidden {
		t.Errorf("/ with a forged cookie: %s; want 403", resp.Status)
	}
	if resp := get(t, root, cookie); resp.StatusCode != http.StatusOK {
		t.Errorf("/ with the cookie: %s; want 200", resp.Status)
	}
}

// A lockedBuffer is a process's output, written by exec's copier and read
// by the test as it comes.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// TestSetupKeyOnlyInTheAddress checks where the page's key goes (S2-2,
// through the CLI; phase 3's 1.3a, D53): only into the address setup
// prints, which is the one it opens too (openBrowser's check takes it,
// fragment and all). The key isn't the token or the cookie. Spending the
// token, then calling the page's files and its API with the cookie and the
// key, gives no response, header or event that holds it; and setup's own
// output, once it has stopped, holds it in that address alone: no log line
// does. The routes called are those that reach nothing beyond the Mac.
func TestSetupKeyOnlyInTheAddress(t *testing.T) {
	cmd := exec.Command(os.Args[0], "setup", "-c", exampleApp, "--profile", filepath.Join(t.TempDir(), "travel-bar.toml"), "--no-open")
	cmd.Env = append(os.Environ(), runMainEnv+"=1")
	var stdout, stderr lockedBuffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if stopped {
			return
		}
		stopped = true
		cmd.Process.Signal(os.Interrupt)
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			cmd.Process.Kill()
			t.Error("llm-bar setup didn't stop within 5 s of an interrupt")
		}
	}
	t.Cleanup(stop)
	var line string
	for deadline := time.Now().Add(10 * time.Second); line == "" && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if out, ok := strings.CutSuffix(stdout.String(), "\n"); ok {
			line, _, _ = strings.Cut(out, "\n")
		}
	}
	m := pageURL.FindStringSubmatch(line)
	if m == nil {
		t.Fatalf("setup printed %q; want http://127.0.0.1:<port>/?t=<token>#k=<key>", line)
	}
	root, token, key := "http://127.0.0.1:"+m[1]+"/", m[2], m[3]
	if !pageAddress.MatchString(line) {
		t.Errorf("openBrowser wouldn't open the address setup prints, %q: setup must open the address with its key", line)
	}
	resp := get(t, line, nil)
	var cookie *http.Cookie
	for _, c := range resp.Cookies() {
		if c.Value != "" {
			cookie = c
		}
	}
	if cookie == nil {
		t.Fatalf("spending the token: %s, no cookie", resp.Status)
	}
	if key == token || key == cookie.Value {
		t.Errorf("the key is the token or the cookie; want a secret of its own")
	}
	holds := func(what string, resp *http.Response, body string) {
		t.Helper()
		if strings.Contains(body, key) {
			t.Errorf("%s: the answer holds the key: %.200q", what, body)
		}
		for name, values := range resp.Header {
			for _, v := range values {
				if strings.Contains(v, key) {
					t.Errorf("%s: the header %s holds the key", what, name)
				}
			}
		}
	}
	type call struct{ method, path, body string }
	calls := []call{{http.MethodGet, "", ""}}
	for _, p := range []string{"app.js", "painter.js", "style.css", "dotfont.json", "firmware/manifest.json",
		"api/state", "api/setup", "api/doctor", "api/keys", "api/models", "api/ports", "api/devices", "api/firmware", "api/login"} {
		calls = append(calls, call{http.MethodGet, p, ""})
	}
	for _, p := range []string{"api/check", "api/save", "api/keys/set", "api/keys/remove", "api/wifi/check", "api/pair/cancel", "api/devices/revoke"} {
		calls = append(calls, call{http.MethodPost, p, `{}`})
	}
	for _, c := range calls {
		req, err := http.NewRequest(c.method, root+c.path, strings.NewReader(c.body))
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(cookie)
		req.Header.Set(setup.KeyHeader, key)
		if c.method == http.MethodPost {
			req.Header.Set("Origin", strings.TrimSuffix(root, "/"))
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := noRedirects().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		holds(c.method+" /"+c.path, resp, string(b))
	}
	// The event streams: what comes within a second.
	for _, p := range []string{"api/events", "api/streams"} {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, root+p, nil)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		req.AddCookie(cookie)
		req.Header.Set(setup.KeyHeader, key)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		cancel()
		holds("GET /"+p, resp, string(b))
	}
	stop()
	out, errOut := stdout.String(), stderr.String()
	if n := strings.Count(out, key); n != 1 || !strings.Contains(line, key) {
		t.Errorf("setup's output holds the key %d times; want once, in the address it printed:\n%s", n, out)
	}
	if strings.Contains(errOut, key) {
		t.Errorf("setup's log holds the key:\n%s", errOut)
	}
}
