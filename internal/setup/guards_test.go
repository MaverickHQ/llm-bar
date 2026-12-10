package setup_test

import (
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// TestSetupListensOnLoopbackOnly checks that the page's server is on
// 127.0.0.1 and nowhere else (S2-2, phase 2's R13.1): not on IPv6's
// loopback, and not on any of this Mac's other addresses.
func TestSetupListensOnLoopbackOnly(t *testing.T) {
	p := openPage(t, setup.Config{})
	u, err := url.Parse(p.srv.URL())
	if err != nil {
		t.Fatal(err)
	}
	if u.Hostname() != "127.0.0.1" {
		t.Fatalf("the page's address is %s; want one on 127.0.0.1", p.srv.URL())
	}
	others := []string{"::1"}
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range addrs {
			n, ok := a.(*net.IPNet)
			if !ok || n.IP.Equal(net.IPv4(127, 0, 0, 1)) || n.IP.Equal(net.IPv6loopback) {
				continue
			}
			host := n.IP.String()
			if n.IP.To4() == nil && n.IP.IsLinkLocalUnicast() {
				host += "%" + iface.Name
			}
			others = append(others, host)
		}
	}
	var wg sync.WaitGroup
	for _, host := range others {
		wg.Go(func() {
			conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, u.Port()), time.Second)
			if err == nil {
				conn.Close()
				t.Errorf("the page's port %s answers on %s; want 127.0.0.1 only", u.Port(), host)
			}
		})
	}
	wg.Wait()
	t.Logf("tried %d other addresses: %v", len(others), others)
}

// TestSetupRefusesWrongHost checks that a request whose Host isn't
// 127.0.0.1:<port> is refused, the cookie or the token notwithstanding
// (S2-2, phase 2's R13.1): a page on another site that rebinds its name to
// 127.0.0.1 can't read or change the setup (design §Threat notes).
func TestSetupRefusesWrongHost(t *testing.T) {
	p := servePage(t, setup.Config{})
	_, port, err := net.SplitHostPort(p.host)
	if err != nil {
		t.Fatal(err)
	}
	wrong := []string{
		"localhost:" + port,
		"rebind.example",
		"rebind.example:" + port,
		"127.0.0.1",
		"127.0.0.1:1" + port,
		"[::1]:" + port,
	}
	// The token isn't spent by a request with the wrong Host.
	for _, host := range wrong {
		resp := p.send(http.MethodGet, p.srv.URL(), "", &extras{host: host})
		if resp.StatusCode != http.StatusForbidden || len(resp.Cookies()) != 0 {
			t.Errorf("the token with Host %s: %s, cookies %q; want 403 and no cookie", host, resp.Status, resp.Header.Values("Set-Cookie"))
		}
	}
	resp := p.send(http.MethodGet, p.srv.URL(), "", nil)
	for _, c := range resp.Cookies() {
		if c.Name == setup.CookieName {
			p.cookie = c
		}
	}
	if resp.StatusCode != http.StatusSeeOther || p.cookie == nil {
		t.Fatalf("the token with Host %s, after the wrong ones: %s; want 303 and the cookie", p.host, resp.Status)
	}
	// Nor is anything served with the cookie.
	for _, host := range wrong {
		for _, path := range []string{"/", "/api/state"} {
			if resp := p.send(http.MethodGet, path, "", &extras{host: host}); resp.StatusCode != http.StatusForbidden {
				t.Errorf("GET %s with the cookie and Host %s: %s; want 403", path, host, resp.Status)
			}
		}
	}
	if resp := p.send(http.MethodGet, "/", "", nil); resp.StatusCode != http.StatusOK {
		t.Errorf("GET / with the cookie and Host %s: %s; want 200", p.host, resp.Status)
	}
}

// TestSetupRefusesCrossOrigin checks that a change, any request but a GET
// or a HEAD, whose Origin isn't the page's own is refused, with the cookie
// and the right Host, and that the profile is unchanged (S2-2, phase 2's
// R13.1). The cookie's SameSite doesn't cover another port on 127.0.0.1,
// which is the same site. The save sent is one the page's own origin then
// writes, so it's the Origin alone that keeps the file as it was.
func TestSetupRefusesCrossOrigin(t *testing.T) {
	serve := startFakeServe(t)
	profile := writeProfile(t, handWritten)
	before := stat(t, profile)
	cfg := exampleConfig(t, startFixtures(t), profile, "")
	cfg.Ctl = serve.path
	p := openPage(t, cfg)
	save := saveBody(t, goodDraft(t), stateHash(t, p))
	_, port, err := net.SplitHostPort(p.host)
	if err != nil {
		t.Fatal(err)
	}
	foreign := []string{
		"-", // none at all
		"null",
		"http://rebind.example",
		"http://localhost:" + port,
		"http://127.0.0.1:1" + port,
		"https://127.0.0.1:" + port,
	}
	changes := []struct{ method, path, body string }{
		{http.MethodPost, "/api/save", save},
		{http.MethodPost, "/api/check", save},
		{http.MethodPost, "/api/session", `{"on":60}`},
		{http.MethodPut, "/api/save", save},
		{http.MethodPatch, "/api/save", save},
		{http.MethodDelete, "/api/save", ""},
	}
	for _, c := range changes {
		for _, origin := range foreign {
			if resp := p.send(c.method, c.path, c.body, &extras{origin: origin}); resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s %s with Origin %q: %s; want 403", c.method, c.path, origin, resp.Status)
			}
		}
	}
	if after := stat(t, profile); after != before {
		t.Errorf("the profile changed: %+v, then %+v", before, after)
	}
	if got := serve.got(); len(got) != 0 {
		t.Errorf("serve was asked for %+v; want nothing", got)
	}
	// From the page's own origin, the same calls aren't refused, and the
	// save is written.
	for _, c := range changes[:3] {
		if resp := p.send(c.method, c.path, c.body, nil); resp.StatusCode == http.StatusForbidden {
			t.Errorf("%s %s from the page's origin: %s %q; want it not refused", c.method, c.path, resp.Status, text(resp))
		}
	}
	if after := stat(t, profile); after.content == before.content {
		t.Errorf("the page's own save left the profile as it was")
	}
}

// TestSetupNeedsTheKeyHeader checks the page's second secret (S2-2; phase
// 3's 1.3a, D53, R12.1, R12.4). The page's address carries a key in its
// fragment, #k=<32 random bytes in base64url>, which a browser never sends.
// Every /api/ route, with the cookie and from the page's Origin but with no
// X-LLMBar-Key, or a wrong one, is 403, and changes nothing: a save that the
// page's own origin then writes leaves the profile as it was, and serve is
// asked nothing. With the key, the same calls aren't refused, and the save
// is written. The page's own files, and the firmware's for ESP Web Tools,
// need the cookie alone. So another listener on 127.0.0.1, which gets the
// cookie as every port does, can't call the API.
func TestSetupNeedsTheKeyHeader(t *testing.T) {
	serve := startFakeServe(t)
	profile := writeProfile(t, handWritten)
	before := stat(t, profile)
	cfg := exampleConfig(t, startFixtures(t), profile, "")
	cfg.Ctl = serve.path
	p := openPage(t, cfg)
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(p.key) {
		t.Fatalf("the page's address %q has no key in its fragment; want #k=<32 random bytes in base64url>", p.srv.URL())
	}
	last := "A"
	if strings.HasSuffix(p.key, "A") {
		last = "B"
	}
	wrong := []extras{
		{noKey: true},
		{key: "wrong"},
		{key: p.key[:42] + last}, // one character off
		{key: p.key + "A"},
		{key: p.cookie.Value}, // the cookie's value isn't the key
	}
	save := saveBody(t, goodDraft(t), stateHash(t, p))
	calls := append([]route{
		{http.MethodPost, "/api/save", save},
		{http.MethodPost, "/api/session", `{"on":60}`},
	}, apiRoutes...)
	for _, r := range calls {
		if !strings.HasPrefix(r.path, "/api/") {
			continue
		}
		for _, x := range wrong {
			x.headersOnly = true
			if resp := p.send(r.method, r.path, r.body, &x); resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s %s with the cookie and key %q (none: %v): %s; want 403", r.method, r.path, x.key, x.noKey, resp.Status)
			}
		}
	}
	if after := stat(t, profile); after != before {
		t.Errorf("the profile changed: %+v, then %+v", before, after)
	}
	if got := serve.got(); len(got) != 0 {
		t.Errorf("serve was asked for %+v; want nothing", got)
	}
	// The page's own files, and the firmware's, with the cookie alone.
	for _, path := range []string{"/", "/app.js", "/painter.js", "/style.css", "/dotfont.json", "/firmware/manifest.json"} {
		if resp := p.send(http.MethodGet, path, "", &extras{noKey: true, headersOnly: true}); resp.StatusCode == http.StatusForbidden {
			t.Errorf("GET %s with the cookie and no key: %s; want it not refused: it holds no secret", path, resp.Status)
		}
	}
	// With the key, as before.
	for _, r := range calls {
		if !strings.HasPrefix(r.path, "/api/") {
			continue
		}
		if resp := p.send(r.method, r.path, r.body, &extras{headersOnly: true}); resp.StatusCode == http.StatusForbidden {
			t.Errorf("%s %s with the cookie and the key: %s; want it not refused", r.method, r.path, resp.Status)
		}
	}
	if after := stat(t, profile); after.content == before.content {
		t.Errorf("the save with the key left the profile as it was")
	}
}

// pageHeaders are the headers every response carries, as design §The setup
// page's API gives them.
var pageHeaders = map[string]string{
	"Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
		"font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
	"X-Content-Type-Options": "nosniff",
	"Referrer-Policy":        "no-referrer",
	"Cache-Control":          "no-store",
}

// A route is one of the page's routes, as the page calls it.
type route struct{ method, path, body string }

// apiRoutes are every route in phase 2's design §The setup page's API, but
// the token's, and phase 3's (phase3Routes), each as the page calls it.
var apiRoutes = append([]route{
	{http.MethodGet, "/", ""},
	{http.MethodGet, "/app.js", ""},
	{http.MethodGet, "/painter.js", ""},
	{http.MethodGet, "/style.css", ""},
	{http.MethodGet, "/dotfont.json", ""},
	{http.MethodGet, "/fonts/big.txt", ""},
	{http.MethodGet, "/api/state", ""},
	{http.MethodGet, "/api/stops?q=baker", ""},
	{http.MethodGet, "/api/lines", ""},
	{http.MethodPost, "/api/check", `{}`},
	{http.MethodPost, "/api/save", `{}`},
	{http.MethodPost, "/api/session", `{}`},
	{http.MethodGet, "/api/preview?screen=board", ""},
	{http.MethodGet, "/api/events", ""},
}, phase3Routes...)

// phase3Routes are the routes phase 3's design §The page's API adds to phase
// 2's, each as the page (or, for /firmware/, ESP Web Tools) calls it. A POST's
// body is {}: these tests are about the guards, not what a route does.
var phase3Routes = []route{
	{http.MethodGet, "/api/setup", ""},
	{http.MethodGet, "/api/doctor", ""},
	{http.MethodPost, "/api/doctor/live", `{}`},
	{http.MethodGet, "/api/keys", ""},
	{http.MethodPost, "/api/keys/set", `{}`},
	{http.MethodPost, "/api/keys/test", `{}`},
	{http.MethodPost, "/api/keys/remove", `{}`},
	{http.MethodGet, "/api/models", ""},
	{http.MethodPost, "/api/models/test", `{}`},
	{http.MethodGet, "/api/ports", ""},
	{http.MethodPost, "/api/wifi/check", `{}`},
	{http.MethodPost, "/api/pair", `{}`},
	{http.MethodPost, "/api/pair/confirm", `{}`},
	{http.MethodPost, "/api/pair/cancel", `{}`},
	{http.MethodPost, "/api/pair/join", `{}`},
	{http.MethodGet, "/api/devices", ""},
	{http.MethodPost, "/api/devices/revoke", `{}`},
	{http.MethodGet, "/api/firmware", ""},
	{http.MethodGet, "/firmware/manifest.json", ""},
	{http.MethodGet, "/firmware/llm-bar.bin", ""},
	{http.MethodGet, "/api/login", ""},
	{http.MethodPost, "/api/login", `{}`},
	{http.MethodGet, "/api/streams", ""},
	{http.MethodPost, "/api/login/brew", `{}`}, // phase 6's D78
}

// TestSetupRoutesAreGuarded checks phase 3's routes (S2-2; phase 3's 1.3,
// R12.1, R12.4): each route in design §The page's API is one the server
// has, every route refuses a request without the cookie, and every POST
// refuses another Origin, with the cookie.
func TestSetupRoutesAreGuarded(t *testing.T) {
	p := openPage(t, setup.Config{Profile: writeProfile(t, "timezone = \"Europe/London\"\n")})
	for _, r := range phase3Routes {
		if pattern := p.srv.RouteOf(r.method, r.path); pattern == "" {
			t.Errorf("%s %s: no route has it; want one (design §The page's API)", r.method, r.path)
		}
	}
	_, port, err := net.SplitHostPort(p.host)
	if err != nil {
		t.Fatal(err)
	}
	foreign := []string{"-", "null", "http://rebind.example", "http://localhost:" + port, "http://127.0.0.1:1" + port}
	for _, r := range apiRoutes {
		if resp := p.send(r.method, r.path, r.body, &extras{noAuth: true, headersOnly: true}); resp.StatusCode != http.StatusForbidden {
			t.Errorf("%s %s without the cookie: %s; want 403", r.method, r.path, resp.Status)
		}
		// The API needs the page's key too (1.3a, D53).
		if strings.HasPrefix(r.path, "/api/") {
			if resp := p.send(r.method, r.path, r.body, &extras{noKey: true, headersOnly: true}); resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s %s with the cookie and without the key: %s; want 403", r.method, r.path, resp.Status)
			}
		}
		if r.method != http.MethodPost {
			continue
		}
		for _, origin := range foreign {
			if resp := p.send(r.method, r.path, r.body, &extras{origin: origin, headersOnly: true}); resp.StatusCode != http.StatusForbidden {
				t.Errorf("%s %s with the cookie and Origin %q: %s; want 403", r.method, r.path, origin, resp.Status)
			}
		}
	}
}

// TestSetupPostsTakeJSONOnly (S2-2; design §The page's API, "every POST
// takes JSON only"; 11.1's review, finding 3): every POST, with the cookie,
// the key and the page's Origin, is refused as 415 when its body isn't
// application/json: a form's text/plain, a form's urlencoded, or none
// named. /api/models/test, /api/doctor/live, /api/pair/cancel and
// /api/pair/join took any.
func TestSetupPostsTakeJSONOnly(t *testing.T) {
	p := openPage(t, setup.Config{Profile: writeProfile(t, "timezone = \"Europe/London\"\n")})
	for _, r := range apiRoutes {
		if r.method != http.MethodPost {
			continue
		}
		for _, ct := range []string{"text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x", "-"} {
			x := &extras{contentType: ct}
			if ct == "-" {
				x.contentType = "" // and no body: no Content-Type at all
			}
			body := r.body
			if ct == "-" {
				body = ""
			}
			if resp := p.send(r.method, r.path, body, x); resp.StatusCode != http.StatusUnsupportedMediaType {
				t.Errorf("%s %s as %q: %s %s; want 415", r.method, r.path, ct, resp.Status, text(resp))
			}
		}
	}
}

// TestSetupHeaders checks that every response carries the page's headers
// (S2-2, phase 2's R13.2): the API's routes, the token's exchange, a path
// that isn't one, and each refusal. The policy allows no inline script or
// style, and no origin but the page's own.
func TestSetupHeaders(t *testing.T) {
	cfg := setup.Config{Profile: writeProfile(t, "timezone = \"Europe/London\"\n")}
	fresh := servePage(t, cfg) // its token unspent
	p := openPage(t, cfg)
	type call struct {
		name               string
		on                 *page // p if nil
		method, path, body string
		x                  extras
	}
	calls := []call{
		{name: "the token", on: fresh, method: http.MethodGet, path: fresh.srv.URL()},
		{name: "a spent token", method: http.MethodGet, path: p.srv.URL(), x: extras{noAuth: true}},
		{name: "no cookie", method: http.MethodGet, path: "/", x: extras{noAuth: true}},
		{name: "the wrong Host", method: http.MethodGet, path: "/", x: extras{host: "rebind.example"}},
		{name: "another origin", method: http.MethodPost, path: "/api/save", body: `{}`, x: extras{origin: "http://rebind.example"}},
		{name: "no such path", method: http.MethodGet, path: "/nothing-here"},
	}
	for _, r := range apiRoutes {
		calls = append(calls, call{name: "the API", method: r.method, path: r.path, body: r.body})
	}
	for _, c := range calls {
		on := c.on
		if on == nil {
			on = p
		}
		c.x.headersOnly = true
		resp := on.send(c.method, c.path, c.body, &c.x)
		for name, want := range pageHeaders {
			if got := resp.Header.Values(name); len(got) != 1 || got[0] != want {
				t.Errorf("%s, %s %s (%s): %s is %q; want %q", c.name, c.method, c.path, resp.Status, name, got, want)
			}
		}
		for _, d := range strings.Split(resp.Header.Get("Content-Security-Policy"), ";") {
			fields := strings.Fields(d)
			if len(fields) == 0 {
				continue
			}
			for _, src := range fields[1:] {
				if src != "'self'" && src != "'none'" && src != "data:" {
					t.Errorf("%s, %s %s: the policy's %q allows %s; want only 'self', 'none' and data:", c.name, c.method, c.path, strings.TrimSpace(d), src)
				}
			}
		}
	}
}
