// Package setup is the setup page's server (phase 2's R12 and R13, design
// D31–D34): llm-bar setup's listener on 127.0.0.1, alive only while the page
// is open. It serves the embedded page and its API behind a one-time token,
// which the browser exchanges once for a cookie.
package setup

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// CookieName is the cookie the token buys.
const CookieName = "llmbar_setup"

// KeyHeader carries the page's second secret, the key in its address's
// fragment, on every /api/ request (phase 3's D53, ADR 0022). A browser
// sends the cookie to every port on 127.0.0.1, so another listener there
// could get it; it can't get the key, which the page keeps in
// sessionStorage, scoped to this origin and port.
const KeyHeader = "X-LLMBar-Key"

// shutdownTimeout bounds how long Serve waits for requests in flight once
// it's told to stop.
const shutdownTimeout = 5 * time.Second

//go:embed web
var webFS embed.FS

// headers go on every response (R13.2, design §The setup page's API): no
// inline script or style, nothing from another origin, and nothing kept.
var headers = map[string]string{
	"Content-Security-Policy": "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; " +
		"font-src 'self'; connect-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'",
	"X-Content-Type-Options": "nosniff",
	"Referrer-Policy":        "no-referrer",
	"Cache-Control":          "no-store",
}

// Config is what a Server works on.
type Config struct {
	// App is the app's TOML file, which the page's checks load the draft
	// with (D31).
	App string
	// Profile is the owner's profile, the only file the page writes (R13.5,
	// D31).
	Profile string
	// Secrets is the secrets file (D14). The page says which keys it holds,
	// and never what they are (R12.7, R13.3).
	Secrets string
	// Registry holds the packs the binary has.
	Registry *kit.Registry
	// Ctl is serve's control socket, which a save asks to reload (D32).
	Ctl string
	// Preview builds the preview's setup and cards (D33).
	Preview PreviewFunc
	// Firmware is the firmware the page serves ESP Web Tools (phase 3's
	// D45): a release folder with manifest.json, or an ESP-IDF build
	// directory; "" for none. setup's --firmware, or the share folder's
	// firmware/ (D47). Lane flash serves it.
	Firmware string
	// Clock times the stop after the last page closes (R12.1); nil is the
	// real clock. Tests fake it.
	Clock Clock
	// LocalHostName names the Mac in a pairing's offer: host_name, and host,
	// <name>.local, which the bar dials. nil is the Mac's own,
	// provision.LocalHostName. Tests give one, as a machine's own name may
	// make a host the bar refuses (GitHub's macOS runners: 13.3).
	LocalHostName func() (string, error)
}

// A Clock gives the stop timer.
type Clock interface {
	After(d time.Duration) <-chan time.Time
}

// A Server is the setup page's server: its listener, its one-time token and
// the cookie the token bought.
type Server struct {
	cfg Config
	l   net.Listener
	url string // the page's address with its token and key, as Listen made it
	mux *http.ServeMux
	// key is the page's second secret (D53), made with the token and fixed
	// for the server's life. It's only in url's fragment, never in an
	// answer, a header or a log line.
	key string

	searches window     // the stop searches that reached TfL
	saving   sync.Mutex // held by a save, from reading the base to writing

	// memos are what the page remembers of its keys, by name (keys.go), for
	// the server's life and no longer (phase 4's code review, C11).
	memoMu sync.Mutex
	memos  map[string]keyMemo

	// serving is done once Serve is told to stop, by its context or by stop;
	// every request's context is its child, so the event streams end too.
	serving context.Context
	stop    context.CancelFunc

	mu      sync.Mutex
	token   string // the one-time token; "" once it's spent
	cookie  string // the cookie's value; "" until the token is spent
	streams int    // the event streams open: the pages
	gen     uint64 // counts each stream's open and close, so a stop timer knows it's the latest
}

// Listen listens on 127.0.0.1, at a port the system picks (R12.1, R13.1),
// with a new one-time token and a new key (D53), to serve the page for cfg.
func Listen(cfg Config) (*Server, error) {
	token, err := secret()
	if err != nil {
		return nil, err
	}
	key, err := secret()
	if err != nil {
		return nil, err
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, fmt.Errorf("setup: %w", err)
	}
	s := &Server{
		cfg: cfg, l: l, url: "http://" + l.Addr().String() + "/?t=" + token + "#k=" + key,
		token: token, key: key, mux: http.NewServeMux(),
	}
	s.serving, s.stop = context.WithCancel(context.Background())
	web, err := fs.Sub(webFS, "web")
	if err != nil {
		l.Close()
		return nil, fmt.Errorf("setup: %w", err)
	}
	files := http.FileServerFS(web)
	for _, path := range pageFiles {
		s.mux.Handle("GET "+path, files)
	}
	s.mux.HandleFunc("GET /api/events", s.events)
	s.mux.HandleFunc("GET /api/lines", s.lines)
	s.mux.HandleFunc("GET /api/state", s.state)
	s.mux.HandleFunc("GET /api/stops", s.stops)
	s.mux.HandleFunc("POST /api/check", s.check)
	s.mux.HandleFunc("POST /api/save", s.save)
	s.mux.HandleFunc("POST /api/session", s.session)
	s.mux.HandleFunc("GET /api/preview", s.preview)
	// Phase 3's routes (design §The page's API, api.go's types), each in the
	// file of the lane that builds it (design §Lanes). The foundation's
	// stubs answer 501 until then.
	s.mux.HandleFunc("GET /api/setup", s.stations)               // steps.go: lane page
	s.mux.HandleFunc("GET /api/doctor", s.doctor)                // doctor.go: lane mac
	s.mux.HandleFunc("POST /api/doctor/live", s.doctorLive)      // doctor.go: lane mac
	s.mux.HandleFunc("GET /api/keys", s.keysList)                // keys.go: lane keys
	s.mux.HandleFunc("POST /api/keys/set", s.keySet)             // keys.go: lane keys
	s.mux.HandleFunc("POST /api/keys/test", s.keyTest)           // keys.go: lane keys
	s.mux.HandleFunc("POST /api/keys/remove", s.keyRemove)       // keys.go: lane keys
	s.mux.HandleFunc("GET /api/models", s.models)                // models.go: lane ai
	s.mux.HandleFunc("POST /api/models/test", s.modelTest)       // models.go: lane ai
	s.mux.HandleFunc("GET /api/ports", s.ports)                  // pair.go: lane pair
	s.mux.HandleFunc("POST /api/wifi/check", s.wifiCheck)        // wifi.go: lane pair
	s.mux.HandleFunc("POST /api/pair", s.pair)                   // pair.go: lane pair
	s.mux.HandleFunc("POST /api/pair/confirm", s.pairConfirm)    // pair.go: lane pair
	s.mux.HandleFunc("POST /api/pair/cancel", s.pairCancel)      // pair.go: lane pair
	s.mux.HandleFunc("POST /api/pair/join", s.pairJoin)          // join.go: lane pair
	s.mux.HandleFunc("GET /api/devices", s.devices)              // devices.go: lane pair
	s.mux.HandleFunc("POST /api/devices/revoke", s.deviceRevoke) // devices.go: lane pair
	s.mux.HandleFunc("GET /api/firmware", s.firmware)            // firmware.go: lane flash
	s.mux.HandleFunc("GET /firmware/{file...}", s.firmwareFile)  // firmware.go: lane flash
	s.mux.HandleFunc("GET /api/login", s.login)                  // login.go: lane mac
	s.mux.HandleFunc("POST /api/login", s.loginSet)              // login.go: lane mac
	s.mux.HandleFunc("POST /api/login/brew", s.loginBrew)        // login_brew.go: lane page (phase 6)
	s.mux.HandleFunc("GET /api/streams", s.liveOutput)           // streams.go: lane page
	giveTools(cfg)
	return s, nil
}

// URL is the page's address with its one-time token and its key, as setup
// prints and opens it: http://127.0.0.1:<port>/?t=<token>#k=<key>. It's the
// same once the token is spent. A browser sends the token, which buys the
// cookie, and never the fragment, which the page's script reads (D53).
func (s *Server) URL() string { return s.url }

// pageFiles are the page's files, from web/ (design §The setup page's API):
// the page, its script, the painter, the Setup line's logic (steps.mjs, S3-4),
// its styles and the dot fonts; and ESP Web Tools' scripts, its button and
// the chunks it imports beside it (D45). Nothing else there is served:
// parity.mjs is the parity test's, steps.test.mjs steps.mjs's, and ESP Web
// Tools' licence, manifests and SOURCE.md are the repository's. It's the one
// list of the page's served files (phase 3's 1.3).
var pageFiles = append([]string{"/{$}", "/app.js", "/painter.js", "/steps.mjs", "/style.css", "/dotfont.json"}, flasherFiles()...)

// flasherDir is ESP Web Tools' folder in web/ (D45).
const flasherDir = "web/esp-web-tools/10.4.0"

// flasherFiles are ESP Web Tools' scripts, by path: every .js in its folder.
func flasherFiles() []string {
	names, err := fs.Glob(webFS, flasherDir+"/*.js")
	if err != nil {
		panic(err) // the pattern is good
	}
	out := make([]string, len(names))
	for i, n := range names {
		out[i] = strings.TrimPrefix(n, "web")
	}
	return out
}

// Serve answers requests until ctx is done, or until 5 minutes after the
// last page closed (R12.1), then stops listening.
func (s *Server) Serve(ctx context.Context) error {
	stopOnCtx := context.AfterFunc(ctx, s.stop)
	defer stopOnCtx()
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return s.serving }}
	stop := context.AfterFunc(s.serving, func() {
		shut, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()
		srv.Shutdown(shut)
	})
	defer stop()
	if err := srv.Serve(s.l); !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("setup: %w", err)
	}
	return nil
}

// ServeHTTP answers one request: a token's exchange for the cookie, or,
// with the cookie, the page and its API. Anything else is 403 (R13.1).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The Host first, before the token or the cookie: a name rebound to
	// 127.0.0.1 gets nothing (design §Threat notes).
	for name, value := range headers {
		w.Header().Set(name, value)
	}
	host := s.l.Addr().String()
	if r.Host != host {
		http.Error(w, "forbidden: this page answers only to "+host, http.StatusForbidden)
		return
	}
	// A change only from the page itself: SameSite doesn't cover another
	// port on 127.0.0.1, which is the same site (design §Threat notes).
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Header.Get("Origin") != "http://"+host {
		http.Error(w, "forbidden: a change comes only from the page", http.StatusForbidden)
		return
	}
	if r.Method == http.MethodGet && r.URL.Path == "/" && r.URL.Query().Has("t") {
		s.exchange(w, r, r.URL.Query().Get("t"))
		return
	}
	if !s.hasCookie(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	// The API needs the page's key too (D53). The page's own files and the
	// firmware's hold no secret, and need the cookie alone. A tab without
	// the key gets the page, which says to run setup again.
	if api := path.Clean("/" + r.URL.Path); (api == "/api" || strings.HasPrefix(api, "/api/")) && !s.hasKey(r) {
		http.Error(w, "forbidden: this tab has no key for the page; run llm-bar setup again for a new address", http.StatusForbidden)
		return
	}
	// Every POST takes JSON only (design §The page's API; 11.1's review):
	// no form, and no body a route would read some other way.
	if r.Method == http.MethodPost {
		if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
			http.Error(w, "unsupported: a change's body is JSON, as application/json", http.StatusUnsupportedMediaType)
			return
		}
	}
	s.mux.ServeHTTP(w, r)
}

// hasKey reports whether r carries the page's key, compared in constant
// time.
func (s *Server) hasKey(r *http.Request) bool {
	return subtle.ConstantTimeCompare([]byte(r.Header.Get(KeyHeader)), []byte(s.key)) == 1
}

// exchange spends the one-time token for the cookie, and redirects to /, so
// the token leaves the address bar. A spent or wrong token is refused,
// unless the browser already holds the cookie, when it's only redirected.
func (s *Server) exchange(w http.ResponseWriter, r *http.Request, token string) {
	s.mu.Lock()
	ok := s.token != "" && subtle.ConstantTimeCompare([]byte(token), []byte(s.token)) == 1
	if ok {
		cookie, err := secret()
		if err != nil {
			s.mu.Unlock()
			http.Error(w, "no randomness for the cookie", http.StatusInternalServerError)
			return
		}
		s.token, s.cookie = "", cookie
		http.SetCookie(w, &http.Cookie{
			Name: CookieName, Value: cookie, Path: "/",
			HttpOnly: true, SameSite: http.SameSiteStrictMode,
		})
	}
	s.mu.Unlock()
	if !ok && !s.hasCookie(r) {
		http.Error(w, "this address's token has been used: run llm-bar setup again", http.StatusForbidden)
		return
	}
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// hasCookie reports whether r carries the cookie the token bought.
func (s *Server) hasCookie(r *http.Request) bool {
	c, err := r.Cookie(CookieName)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cookie != "" && subtle.ConstantTimeCompare([]byte(c.Value), []byte(s.cookie)) == 1
}

// secret is 32 random bytes, in base64url: a token or a cookie.
func secret() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("setup: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
