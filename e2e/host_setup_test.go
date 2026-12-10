package e2e

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// Lane setup's 7.9 (S1-13, phase 2's R12.9, R10.3): from the setup page to
// the bar, with serve, devsim and llm-bar setup each running as they do on
// the Mac. The test sends what the page's script sends.

// setupProfile is the owner's hand-written profile before the page saves
// it: the example's one place, home, with its routes. It has no lines, so
// lines is every place's routes (R10.4).
const setupProfile = `timezone    = "Europe/London"
quiet_hours = "22:30-06:45"

[places.home]
tfl_stop  = "490000173RC"
walk      = "4m"
direction = "towards Marylebone"
routes    = ["453", "88"]
`

// pageURL is the line setup prints: the page's address, its token, and its
// key in the fragment (phase 3's D53).
var pageURL = regexp.MustCompile(`^(http://127\.0\.0\.1:[0-9]+)/\?t=[A-Za-z0-9_-]+#k=([A-Za-z0-9_-]+)$`)

// A setupPage is llm-bar setup, running in the rig's HOME, with the cookie
// its token bought and the key its address holds.
type setupPage struct {
	origin string
	cookie *http.Cookie
	key    string
}

// startSetup runs llm-bar setup --no-open for the rig's app and the profile
// at profile, in the rig's HOME, so it reaches serve's control socket, and
// spends its token as the browser does. It's interrupted when the test ends.
func (r *rig) startSetup(t *testing.T, profile string) *setupPage {
	t.Helper()
	return r.startSetupWith(t, llmBar, profile)
}

// startSetupWith is startSetup with bin as the llm-bar that runs setup, and
// extra after its flags (phase 6's 1.6: a Homebrew-shaped install's).
func (r *rig) startSetupWith(t *testing.T, bin, profile string, extra ...string) *setupPage {
	t.Helper()
	cmd := exec.Command(bin, append([]string{"setup", "-c", r.app, "--profile", profile, "--no-open"}, extra...)...)
	cmd.Env = append(os.Environ(), "HOME="+r.home)
	cmd.Stderr = r.stderr
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cmd.Process.Signal(os.Interrupt)
		done := make(chan struct{})
		go func() { cmd.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(waitFor):
			cmd.Process.Kill()
		}
	})
	lines := make(chan string, 1)
	go func() {
		rd := bufio.NewReader(out)
		line, _ := rd.ReadString('\n')
		lines <- strings.TrimSpace(line)
		io.Copy(io.Discard, rd)
	}()
	var addr string
	select {
	case addr = <-lines:
	case <-time.After(waitFor):
		t.Fatal("llm-bar setup printed no address")
	}
	m := pageURL.FindStringSubmatch(addr)
	if m == nil {
		t.Fatalf("llm-bar setup printed %q; want its address", addr)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Get(addr)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Value != "" {
			return &setupPage{origin: m[1], cookie: c, key: m[2]}
		}
	}
	t.Fatalf("spending setup's token: %s, no cookie", resp.Status)
	return nil
}

// call sends one of the page's API calls, as its script does: from its own
// origin, with its cookie and its key, and JSON both ways.
func (p *setupPage) call(t *testing.T, method, path string, body, out any) int {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, p.origin+path, rd)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(p.cookie)
	req.Header.Set("X-LLMBar-Key", p.key)
	if method != http.MethodGet {
		req.Header.Set("Origin", p.origin)
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := (&http.Client{Timeout: waitFor}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			t.Fatalf("%s %s: %s %q: %v", method, path, resp.Status, b, err)
		}
	}
	return resp.StatusCode
}

// TestHostSetupChangesTheBar (S1-13, R12.9, R10.3): with serve, devsim and
// setup running, the page saves a draft with theme tracker and a second
// place, work at WORKSTOP (walk 2, route 30); within 2 s the pager gets a
// setup with display.theme tracker, and board rows from both stops.
//
// Worked by hand at 12:00:00 (noon), with margin 1: at home (walk 4) the 453
// at 12:15:30 leaves in ⌊15m30s − 5m⌋ = 10, due 15, and the 88 at 12:07:30
// in 2, due 7; at work (walk 2) the 30 at 12:07:30 in ⌊7m30s − 3m⌋ = 4,
// due 7. Before the save the board has home's two rows; after it, all
// three.
func TestHostSetupChangesTheBar(t *testing.T) {
	r := newRig(t)
	home := []prediction{{"V453", stop, "453", "Marylebone", "12:15:30"}, {"V88", stop, "88", "Camden Town", "12:07:30"}}
	r.fixture(t, "tfl/arrivals_home.json", arrivalsJSON(t, home...))
	r.fixture(t, "tfl/arrivals_work.json", arrivalsJSON(t, prediction{"V30", stopWork, "30", "Hackney Wick", "12:07:30"}))
	r.fx.Script(arrivalsURL, fixturesrv.Reply{File: "tfl/arrivals_home.json"})
	r.fx.Script(arrivalsOf(stopWork), fixturesrv.Reply{File: "tfl/arrivals_work.json"})
	r.fx.Script("/Line/453,88,30,victoria,central/Disruption", fixturesrv.Reply{File: "tfl/line_disruption.json"})
	profile := r.writeProfile(t, setupProfile)
	r.serve(t, "--profile", profile, "--clock", noon)
	d := r.pagerOn(t)

	before := []string{"453 Marylebone  leave in 10  due 15", "88 Camden Town  leave in 2  due 7"}
	b := &board{rows: map[string]protocol.Card{}}
	for deadline := time.Now().Add(waitFor); !slices.Equal(b.lines(), before) && time.Now().Before(deadline); {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		b.take(t, line)
	}
	if got := b.lines(); !slices.Equal(got, before) {
		t.Fatalf("before the save, the board reads\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(before, "\n  "))
	}

	// The page: its state, the owner's two changes, and the save.
	p := r.startSetup(t, profile)
	var state struct {
		Hash    string         `json:"hash"`
		Profile map[string]any `json:"profile"`
	}
	if code := p.call(t, http.MethodGet, "/api/state", nil, &state); code != http.StatusOK {
		t.Fatalf("GET /api/state: %d", code)
	}
	draft := state.Profile
	draft["display"].(map[string]any)["theme"] = "tracker"
	draft["places"] = append(draft["places"].([]any), map[string]any{
		"name": "work", "tfl_stop": stopWork, "walk": "2m", "direction": "towards Euston", "routes": []any{"30"},
	})
	var saved struct {
		Hash   string `json:"hash"`
		Reload struct {
			OK       bool     `json:"ok"`
			Error    string   `json:"error"`
			Problems []string `json:"problems"`
		} `json:"reload"`
		Problems []string `json:"problems"`
	}
	code := p.call(t, http.MethodPost, "/api/save", map[string]any{"draft": draft, "base": state.Hash}, &saved)
	savedAt := time.Now()
	if code != http.StatusOK || !saved.Reload.OK {
		t.Fatalf("POST /api/save: %d, %+v; want 200 and serve's reload ok", code, saved)
	}

	// Within 2 s, the pager has the new theme and both stops' rows.
	after := []string{"30 Hackney Wick  leave in 4  due 7", "453 Marylebone  leave in 10  due 15", "88 Camden Town  leave in 2  due 7"}
	theme := ""
	for deadline := savedAt.Add(2 * time.Second); (theme != "tracker" || !slices.Equal(b.lines(), after)) && time.Now().Before(deadline); {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		if m, err := protocol.Decode([]byte(line)); err == nil {
			if s, ok := m.(protocol.Setup); ok && s.Display != nil {
				theme = s.Display.Theme
			}
		}
		b.take(t, line)
	}
	if theme != "tracker" {
		t.Errorf("within 2 s of the save, the pager's latest setup has theme %q; want tracker", theme)
	}
	if got := b.lines(); !slices.Equal(got, after) {
		t.Errorf("within 2 s of the save, the board reads\n  %s\nwant\n  %s\nit got:\n%s",
			strings.Join(got, "\n  "), strings.Join(after, "\n  "), strings.Join(b.seen, "\n"))
	}
}
