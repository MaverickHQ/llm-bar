package setup_test

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// The setup page's tests (seam S2-2): internal/setup's server on loopback,
// with a temp HOME, driven over HTTP as the page's script would drive it.

// TestMain gives every test a temporary HOME (phase 1's R13.2), so nothing
// can reach the owner's config or state.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "lb")
	if err != nil {
		panic(err)
	}
	os.Setenv("HOME", home)
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// A page is one setup server under test, serving until the test ends.
type page struct {
	t   *testing.T
	srv *setup.Server
	// origin is the page's own, http://127.0.0.1:<port>, and host its
	// Host, 127.0.0.1:<port>.
	origin, host string
	// key is the page's second secret, from its address's fragment, #k=…
	// (D53), which send sends as X-LLMBar-Key on every /api/ request, as
	// app.js does.
	key string
	// cookie is the one the token bought, once open has spent it.
	cookie *http.Cookie
	// stopped is closed once Serve has returned, and served is what it
	// returned.
	stopped chan struct{}
	served  error
}

// servePage starts a setup server with cfg, and stops it when the test ends.
// Its token isn't spent.
func servePage(t *testing.T, cfg setup.Config) *page {
	t.Helper()
	srv, err := setup.Listen(withMacName(cfg))
	if err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(srv.URL())
	if err != nil {
		t.Fatal(err)
	}
	frag, _ := url.ParseQuery(u.Fragment)
	p := &page{t: t, srv: srv, origin: "http://" + u.Host, host: u.Host, key: frag.Get("k"), stopped: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		p.served = srv.Serve(ctx)
		close(p.stopped)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-p.stopped:
			if p.served != nil {
				t.Errorf("Serve: %v", p.served)
			}
		case <-time.After(5 * time.Second):
			t.Error("Serve didn't return within 5 s of its context's end")
		}
	})
	return p
}

// openPage starts a setup server with cfg, as servePage does, and spends
// its token for the cookie, as the browser does when the owner opens the
// printed address.
func openPage(t *testing.T, cfg setup.Config) *page {
	t.Helper()
	p := servePage(t, cfg)
	resp := p.send(http.MethodGet, p.srv.URL(), "", nil)
	for _, c := range resp.Cookies() {
		if c.Name == setup.CookieName {
			p.cookie = c
		}
	}
	if resp.StatusCode != http.StatusSeeOther || p.cookie == nil {
		t.Fatalf("spending the token: %s, cookies %q; want 303 and the cookie", resp.Status, resp.Header.Values("Set-Cookie"))
	}
	return p
}

// keyHeader carries the page's second secret on every /api/ request (D53).
const keyHeader = "X-LLMBar-Key"

// A request's extras: its body is the call's, and these change the rest.
type extras struct {
	host   string // the Host header, if not the page's
	origin string // the Origin header, if set; "-" sends none
	noAuth bool   // send no cookie
	// noKey sends no X-LLMBar-Key, and key, if set, sends it in place of
	// the page's (D53). Without either, an /api/ request carries the
	// page's key, and any other none.
	noKey bool
	key   string
	// headersOnly reads no body, for a stream that doesn't end.
	headersOnly bool
	// contentType is the Content-Type, if not application/json (sent with
	// any body).
	contentType string
	// within bounds the whole call, 5 s if zero. A body still coming then,
	// such as a stream's, is cut there.
	within time.Duration
}

// send sends a request to target (a path, or a whole URL) with body, from
// the page's own origin with its cookie unless x says otherwise, and gives
// the response, its body read into the response's Body again.
func (p *page) send(method, target, body string, x *extras) *http.Response {
	p.t.Helper()
	if x == nil {
		x = &extras{}
	}
	if strings.HasPrefix(target, "/") {
		target = p.origin + target
	}
	within := x.within
	if within == 0 {
		within = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, target, strings.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	if x.host != "" {
		req.Host = x.host
	}
	switch {
	case x.origin == "-":
	case x.origin != "":
		req.Header.Set("Origin", x.origin)
	case method != http.MethodGet:
		req.Header.Set("Origin", p.origin)
	}
	switch {
	case x.contentType != "":
		req.Header.Set("Content-Type", x.contentType)
	case body != "":
		req.Header.Set("Content-Type", "application/json")
	}
	if p.cookie != nil && !x.noAuth {
		req.AddCookie(p.cookie)
	}
	switch {
	case x.noKey:
	case x.key != "":
		req.Header.Set(keyHeader, x.key)
	case strings.HasPrefix(req.URL.Path, "/api/"):
		req.Header.Set(keyHeader, p.key)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		p.t.Fatalf("%s %s: %v", method, target, err)
	}
	if x.headersOnly {
		resp.Body.Close()
		resp.Body = io.NopCloser(strings.NewReader(""))
		return resp
	}
	b, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil && ctx.Err() == nil {
		p.t.Fatalf("%s %s: reading the body: %v", method, target, err)
	}
	resp.Body = io.NopCloser(strings.NewReader(string(b)))
	return resp
}

// writeProfile writes a profile holding content in a new temp directory, as
// the owner's hand-written one, with mode 0600, and gives its path.
func writeProfile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "travel-bar.toml")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// A fileState is what a test sees of a file: its bytes, mode and time.
type fileState struct {
	content string
	mode    os.FileMode
	mtime   time.Time
}

// stat is path's state now.
func stat(t *testing.T, path string) fileState {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return fileState{string(b), info.Mode(), info.ModTime()}
}

// text is resp's body.
func text(resp *http.Response) string {
	b, _ := io.ReadAll(resp.Body)
	resp.Body = io.NopCloser(strings.NewReader(string(b)))
	return string(b)
}
