package setup_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// First board (S2-2; R9, D39): GET /api/setup's First board station, as
// serve's status, from a fake control socket, changes.

// A liveServe is serve's side of the control socket, answering status with
// devices a test changes as it goes.
type liveServe struct {
	path string
	mu   sync.Mutex
	devs []ctl.DeviceStatus
}

// startLiveServe listens on a control socket in a new short directory
// (macOS's socket paths are at most 104 bytes) until the test ends.
func startLiveServe(t *testing.T) *liveServe {
	t.Helper()
	dir, err := os.MkdirTemp("", "lbctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &liveServe{path: filepath.Join(dir, "ctl.sock")}
	status := func(context.Context, ctl.Request) ctl.Reply {
		f.mu.Lock()
		defer f.mu.Unlock()
		return ctl.Reply{OK: true, Status: &ctl.Status{Devices: append([]ctl.DeviceStatus(nil), f.devs...), NeedsOwner: []string{}}}
	}
	srv, err := ctl.Listen(f.path, map[string]ctl.Handler{ctl.TypeStatus: status})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return f
}

// set makes serve's status say devs.
func (f *liveServe) set(devs ...ctl.DeviceStatus) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.devs = devs
}

// board is GET /api/setup's First board station.
func board(t *testing.T, p *page) setup.Station {
	t.Helper()
	got, _ := getSetup(t, p)
	for _, st := range got.Stations {
		if st.ID == "board" {
			return st
		}
	}
	t.Fatalf("GET /api/setup has no First board: %+v", got.Stations)
	return setup.Station{}
}

// TestFirstBoard (S2-2, a fake control socket; R9.1): with bar-01 paired,
// First board answers waiting while nothing is linked, then linked once
// serve's status says bar-01 is, then board sent, done, once serve has sent
// it a board card.
func TestFirstBoard(t *testing.T) {
	cfg, home := newcomerConfig(t)
	h := &stationHome{cfg: cfg, home: home, dir: filepath.Join(home, ".config", "llm-bar")}
	h.pairedBars(t, "bar-01")
	serve := startLiveServe(t)
	h.cfg.Ctl = serve.path
	macProbes(t, firewallOff, false)
	p := openPage(t, h.cfg)

	sent := time.Date(2026, 11, 25, 7, 40, 0, 0, time.UTC)
	for _, step := range []struct {
		devs     []ctl.DeviceStatus
		progress string
		state    string
	}{
		{nil, "waiting", setup.StationToDo},
		{[]ctl.DeviceStatus{{Name: "bar-01", Connected: true, FW: "0.3.0"}}, "linked", setup.StationToDo},
		{[]ctl.DeviceStatus{{Name: "bar-01", Connected: true, FW: "0.3.0", BoardSent: &sent}}, "board_sent", setup.StationDone},
	} {
		serve.set(step.devs...)
		st := board(t, p)
		if st.Facts["progress"] != step.progress || st.State != step.state {
			t.Errorf("with serve's devices %+v, First board: %+v; want progress %q, %s", step.devs, st, step.progress, step.state)
		}
	}
}

// TestBoardDoneWhenSent (S6-4; phase 6's R3.2, a guard: it holds already):
// with bar-01 linked and no board sent, First board isn't done; on the
// answer after serve's status reports the first board sent, it's done, with
// no wait of its own, so the page's re-read (at most LINE_REREAD_MS, 4 s)
// shows it within 5 s.
func TestBoardDoneWhenSent(t *testing.T) {
	cfg, home := newcomerConfig(t)
	h := &stationHome{cfg: cfg, home: home, dir: filepath.Join(home, ".config", "llm-bar")}
	h.pairedBars(t, "bar-01")
	serve := startLiveServe(t)
	h.cfg.Ctl = serve.path
	macProbes(t, firewallOff, false)
	p := openPage(t, h.cfg)

	serve.set(ctl.DeviceStatus{Name: "bar-01", Connected: true, FW: "1.0.1"})
	if st := board(t, p); st.State == setup.StationDone || st.Facts["progress"] != "linked" {
		t.Fatalf("First board with bar-01 linked and no board sent: %+v; want linked, not done", st)
	}
	sent := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	serve.set(ctl.DeviceStatus{Name: "bar-01", Connected: true, FW: "1.0.1", BoardSent: &sent})
	if st := board(t, p); st.State != setup.StationDone {
		t.Errorf("First board on the answer after serve sent bar-01 its first board: %+v; want done", st)
	}
}

// TestWifiAfterPairing (S2-2; D39, 7.8's review): once a pairing on the page
// has sent the bar its networks, the page holds them no longer, yet Wi-Fi
// stays done until the bar links, as the mockup has it; and once the join
// watch hears the password refused, Wi-Fi needs you, as the networks are
// what to fix.
func TestWifiAfterPairing(t *testing.T) {
	cfg, _ := newcomerConfig(t)
	macProbes(t, firewallOff, false)
	p := openPage(t, cfg)
	wifi := func() string {
		got, _ := getSetup(t, p)
		for _, st := range got.Stations {
			if st.ID == "wifi" {
				return st.State
			}
		}
		return ""
	}
	never := make(chan time.Time)
	defer setup.SetJoinClock(func(time.Duration) <-chan time.Time { return never })()
	bar := pairedBar(t, p)
	if got := wifi(); got != setup.StationDone {
		t.Errorf("Wi-Fi once the bar took its networks: %q; want done", got)
	}
	done := make(chan *http.Response, 1)
	go func() { done <- p.send(http.MethodPost, "/api/pair/join", `{}`, &extras{within: 30 * time.Second}) }()
	bar.Play(joinLog(t, "refused.log")...)
	if a := joinAnswer(t, done); a.Result != "refused" {
		t.Fatalf("the join watch: %+v; want refused", a)
	}
	if got := wifi(); got != setup.StationNeedsYou {
		t.Errorf("Wi-Fi once its password was refused: %q; want needs you", got)
	}
}

// TestFirstBoardSaysWhy (S2-2; R9.2): with a bar paired and nothing linked,
// First board waits without a cause for 60 s, on the page's clock (faked),
// and then names the likeliest one: the join watch's refused password; the
// firewall's failing check; or serve not running.
func TestFirstBoardSaysWhy(t *testing.T) {
	never := make(chan time.Time)
	for _, tc := range []struct {
		name, cause string
		prepare     func(t *testing.T, h *stationHome) // before the page opens
		then        func(t *testing.T, p *page)        // once it's open
		firewall    map[string]string
	}{
		{name: "the join watch heard the password refused", cause: "join_refused",
			prepare: func(t *testing.T, h *stationHome) { h.cfg.Ctl = startLiveServe(t).path },
			then: func(t *testing.T, p *page) {
				defer setup.SetJoinClock(func(time.Duration) <-chan time.Time { return never })()
				bar := pairedBar(t, p)
				done := make(chan *http.Response, 1)
				go func() { done <- p.send(http.MethodPost, "/api/pair/join", `{}`, &extras{within: 30 * time.Second}) }()
				bar.Play(joinLog(t, "refused.log")...)
				if a := joinAnswer(t, done); a.Result != "refused" {
					t.Fatalf("the join watch: %+v; want refused", a)
				}
			}},
		{name: "the firewall blocks", cause: "firewall", firewall: firewallBlocking,
			prepare: func(t *testing.T, h *stationHome) {
				h.doctorRan(t, firewallBlocking)
				h.pairedBars(t, "bar-01")
				h.cfg.Ctl = startLiveServe(t).path
			}},
		{name: "serve isn't running", cause: "no_serve",
			prepare: func(t *testing.T, h *stationHome) { h.pairedBars(t, "bar-01") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, home := newcomerConfig(t)
			h := &stationHome{cfg: cfg, home: home, dir: filepath.Join(home, ".config", "llm-bar")}
			tc.prepare(t, h)
			fw := tc.firewall
			if fw == nil {
				fw = firewallOff
			}
			macProbes(t, fw, false)
			now := time.Date(2026, 11, 25, 8, 0, 0, 0, time.UTC)
			defer setup.SetFirstBoardClock(func() time.Time { return now })()
			p := openPage(t, h.cfg)
			if tc.then != nil {
				tc.then(t, p)
			}
			if st := board(t, p); st.Facts["progress"] != "waiting" || st.Facts["why"] != nil {
				t.Errorf("First board at once: %+v; want waiting, with no cause yet", st)
			}
			now = now.Add(59 * time.Second)
			if st := board(t, p); st.Facts["why"] != nil {
				t.Errorf("First board after 59 s: %+v; want no cause yet", st)
			}
			now = now.Add(2 * time.Second)
			st := board(t, p)
			why, _ := st.Facts["why"].(map[string]any)
			if why["cause"] != tc.cause || why["detail"] == "" || why["detail"] == nil {
				t.Errorf("First board after 61 s with nothing linked: %+v; want the cause %q, in words", st, tc.cause)
			}
		})
	}
}

// TestNoServeCauseNamesBrewServices (S6-4; phase 6's R2.4, D78): on a
// Homebrew install, with bar-01 paired, serve not answering and nothing
// linked for a minute, First board's cause is no_serve, and its words name
// Run at login's command there, brew services start llm-bar.
func TestNoServeCauseNamesBrewServices(t *testing.T) {
	cfg, home := newcomerConfig(t)
	h := &stationHome{cfg: cfg, home: home, dir: filepath.Join(home, ".config", "llm-bar")}
	h.pairedBars(t, "bar-01")
	brewPrefix(t)
	macProbes(t, firewallOff, false)
	now := time.Date(2026, 12, 8, 8, 0, 0, 0, time.UTC)
	defer setup.SetFirstBoardClock(func() time.Time { return now })()
	p := openPage(t, h.cfg)

	board(t, p) // the wait starts
	now = now.Add(61 * time.Second)
	st := board(t, p)
	why, _ := st.Facts["why"].(map[string]any)
	detail, _ := why["detail"].(string)
	if why["cause"] != "no_serve" || !strings.Contains(detail, "brew services start llm-bar") {
		t.Errorf("First board on a Homebrew install, serve not answering, after 61 s: %+v; want the cause no_serve, its words naming brew services start llm-bar", st)
	}
}
