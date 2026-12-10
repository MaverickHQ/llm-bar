package setup_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// The Mac's name, checked before pairing (S6-4; phase 6's R4.1 to R4.3,
// D81): the bar takes a host of at most 64 bytes, so <LocalHostName>.local
// needs a name of at most 58, in letters, digits and hyphens. GET
// /api/setup's pair facts say when the name is refused, and POST /api/pair
// says why, in the page's words, before anything reaches the bar.

// The spec's names: 59 bytes is one over the limit, 58 is at it.
var (
	name59 = "studio-mac-" + strings.Repeat("x", 48)
	name58 = "studio-mac-" + strings.Repeat("x", 47)
)

// A macName is the Mac's name as Config.LocalHostName gives it, which a test
// changes as it goes, as the owner renames the Mac in System Settings.
type macName struct {
	mu   sync.Mutex
	name string
	err  error
}

// set makes the Mac's name name, or err.
func (m *macName) set(name string, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.name, m.err = name, err
}

// get is Config.LocalHostName.
func (m *macName) get() (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.name, m.err
}

// namedPage opens the setup page for a newcomer whose Mac is named by m.
func namedPage(t *testing.T, m *macName) *page {
	t.Helper()
	cfg, _ := newcomerConfig(t)
	cfg.LocalHostName = m.get
	return openPage(t, cfg)
}

// pairFactNow is GET /api/setup's Pair station's fact named fact, such as
// host_refused (R4.1) or bars (R5.1), as JSON, "" for none.
func pairFactNow(t *testing.T, p *page, fact string) string {
	t.Helper()
	got, _ := getSetup(t, p)
	for _, st := range got.Stations {
		if st.ID != "pair" {
			continue
		}
		v, ok := st.Facts[fact]
		if !ok {
			return ""
		}
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	t.Fatalf("GET /api/setup has no Pair station: %+v", got.Stations)
	return ""
}

// TestPairFactsHostRefused (S6-4; R4.1): a name of 59 bytes gives the length
// case, with its bytes; one of 58 gives none. A character outside letters,
// digits and hyphens, and no local hostname at all, give the form case.
func TestPairFactsHostRefused(t *testing.T) {
	if len(name59) != 59 || len(name58) != 58 {
		t.Fatalf("the test's names are %d and %d bytes; want 59 and 58", len(name59), len(name58))
	}
	m := &macName{}
	p := namedPage(t, m)
	cases := []struct {
		what string
		name string
		err  error
		want string
	}{
		{"59 bytes", name59, nil, `{"bytes":59,"case":"length"}`},
		{"58 bytes", name58, nil, ""},
		{"an underscore", "studio_mac", nil, `{"case":"form"}`},
		{"a space", "Studio Mac", nil, `{"case":"form"}`},
		{"no local hostname", "", errors.New("can't find the Mac's name (scutil and the host name both failed): give --host"), `{"case":"form"}`},
	}
	for _, c := range cases {
		m.set(c.name, c.err)
		if got := pairFactNow(t, p, "host_refused"); got != c.want {
			t.Errorf("a Mac's name with %s: the pair facts' host_refused is %q; want %q", c.what, got, c.want)
		}
	}
}

// TestPairStartRefusesHost (S6-4; R4.1, R4.2): with a name the bar refuses,
// POST /api/pair answers 409 in the page's words, naming the limit and where
// to change the name, not provision's own error, and nothing reaches the
// bar.
func TestPairStartRefusesHost(t *testing.T) {
	const where = "System Settings › General › Sharing › Local hostname"
	bar := openBar(t, devsim.USBOptions{})
	m := &macName{}
	p := namedPage(t, m)
	cases := []struct {
		what string
		name string
		err  error
		say  string // what the words hold besides where
	}{
		{"59 bytes", name59, nil, "58"},
		{"an underscore", "studio_mac", nil, "letters, digits and hyphens"},
		{"no local hostname", "", errors.New("can't find the Mac's name (scutil and the host name both failed): give --host"), "letters, digits and hyphens"},
	}
	for _, c := range cases {
		m.set(c.name, c.err)
		resp := p.send(http.MethodPost, "/api/pair", `{"port":"`+bar.Port+`","name":"bar-01"}`, &extras{within: 30 * time.Second})
		body := text(resp)
		if resp.StatusCode != http.StatusConflict {
			t.Errorf("POST /api/pair with a Mac's name of %s: %s %s; want 409", c.what, resp.Status, body)
			continue
		}
		var answer struct{ Error string }
		decode(t, resp, &answer)
		if !strings.Contains(answer.Error, c.say) || !strings.Contains(answer.Error, where) {
			t.Errorf("POST /api/pair with a Mac's name of %s says %q; want words holding %q and %q", c.what, answer.Error, c.say, where)
		}
		for _, raw := range []string{"provision:", "not in its allowed form", "give --host"} {
			if strings.Contains(body, raw) {
				t.Errorf("POST /api/pair with a Mac's name of %s answers %s; want the page's words, not %q", c.what, body, raw)
			}
		}
	}
	if lines := bar.Lines(); len(lines) != 0 {
		t.Errorf("the bar got %d lines, the first %q; want none", len(lines), lines[0])
	}
	if setup.PairOpen(p.srv) {
		t.Error("a pairing is open after the refusals; want none")
	}
}

// TestPairUsesRenamedMac (S6-4; R4.3): the name is read at each answer, so
// once the owner renames the Mac to one the bar takes, while the page runs,
// the next answer has no host_refused, and the pairing goes ahead with the
// new name.
func TestPairUsesRenamedMac(t *testing.T) {
	bar := openBar(t, devsim.USBOptions{})
	m := &macName{}
	m.set(name59, nil)
	p := namedPage(t, m)
	if got := pairFactNow(t, p, "host_refused"); got != `{"bytes":59,"case":"length"}` {
		t.Fatalf("a Mac's name of 59 bytes: host_refused is %q; want the length case", got)
	}

	m.set("studio-mac-2", nil) // 12 bytes
	if got := pairFactNow(t, p, "host_refused"); got != "" {
		t.Errorf("renamed to studio-mac-2: host_refused is %s; want none", got)
	}
	resp := p.send(http.MethodPost, "/api/pair", `{"port":"`+bar.Port+`","name":"bar-01"}`, &extras{within: 30 * time.Second})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/pair once renamed: %s %s; want 200", resp.Status, text(resp))
	}
	offer, err := bar.Offer(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if offer.HostName != "studio-mac-2" || offer.Host != "studio-mac-2.local" {
		t.Errorf("the offer names the Mac %q at %q; want studio-mac-2 at studio-mac-2.local", offer.HostName, offer.Host)
	}
	p.send(http.MethodPost, "/api/pair/cancel", `{}`, nil)
}

// A host for the bar, when the Mac's name is refused (S6-4; phase 6's R4.4
// to R4.6, D81): POST /api/pair takes an optional host, checked as the bar
// reads one (provision.HostAllowed) and never this Mac's loopback, and the
// offer gives the bar that host, for that pairing only.

// pairAt sends POST /api/pair for bar as name, with host, and gives the
// response.
func pairAt(t *testing.T, p *page, bar *devsim.USB, name, host string) *http.Response {
	t.Helper()
	body, err := json.Marshal(map[string]string{"port": bar.Port, "name": name, "host": host})
	if err != nil {
		t.Fatal(err)
	}
	return p.send(http.MethodPost, "/api/pair", string(body), &extras{within: 30 * time.Second})
}

// offeredHost checks that POST /api/pair answered 200, and that the bar's
// offer gives it host to call, then cancels the pairing.
func offeredHost(t *testing.T, p *page, bar *devsim.USB, resp *http.Response, host string) {
	t.Helper()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/pair with host %s: %s %s; want 200", host, resp.Status, text(resp))
	}
	offer, err := bar.Offer(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if offer.Host != host {
		t.Errorf("the offer gives the bar the host %q; want %q", offer.Host, host)
	}
	if c := p.send(http.MethodPost, "/api/pair/cancel", `{}`, nil); c.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/pair/cancel: %s %s", c.Status, text(c))
	}
}

// TestPairStartTakesAHost (S6-4; R4.4, R4.6): with a name the bar refuses, a
// .local name and an IP address each start the pairing, and the offer gives
// the bar that host.
func TestPairStartTakesAHost(t *testing.T) {
	m := &macName{}
	m.set(name59, nil)
	p := namedPage(t, m)
	for _, host := range []string{"mac-mini.local", "192.168.1.20"} {
		bar := openBar(t, devsim.USBOptions{}) // a bar of its own: one the page cancelled on still shows its offer
		offeredHost(t, p, bar, pairAt(t, p, bar, "bar-01", host), host)
	}
}

// TestPairStartRefusesBadHost (S6-4; R4.5): a host not in the bar's form, or
// one naming this Mac's loopback, answers 400 with why, and nothing reaches
// the bar.
func TestPairStartRefusesBadHost(t *testing.T) {
	bar := openBar(t, devsim.USBOptions{})
	m := &macName{}
	m.set(name59, nil)
	p := namedPage(t, m)
	cases := []struct{ host, why string }{
		{"bad host!", "letters, digits"},
		{strings.Repeat("a", 65), "64"},
		{"localhost", "loopback"},
		{"bar.localhost", "loopback"},
		{"127.0.0.1", "loopback"},
		{"127.8.8.8", "loopback"},
		{"::1", "loopback"},
	}
	for _, c := range cases {
		resp := pairAt(t, p, bar, "bar-01", c.host)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("POST /api/pair with host %q: %s %s; want 400", c.host, resp.Status, text(resp))
			continue
		}
		var answer struct{ Error string }
		decode(t, resp, &answer)
		if !strings.Contains(answer.Error, "host") || !strings.Contains(answer.Error, c.why) {
			t.Errorf("POST /api/pair with host %q says %q; want why, holding %q", c.host, answer.Error, c.why)
		}
	}
	if lines := bar.Lines(); len(lines) != 0 {
		t.Errorf("the bar got %d lines, the first %q; want none", len(lines), lines[0])
	}
	if setup.PairOpen(p.srv) {
		t.Error("a pairing is open after the refusals; want none")
	}
}

// TestPairRefusesShortLoopback (S6-4; R4.5, phase 6's D89, lane page's
// review finding 3): the bar reads a host in one of inet_aton's numeric
// forms as an address, as lwIP's ipaddr_aton does before any DNS, so 127.1,
// 127.0.1, 0x7f.1, 0177.0.0.1 and 2130706433 are each 127.0.0.1, the bar
// itself. POST /api/pair with each answers 400 naming the loopback, and
// nothing reaches the bar. 10.1.2.3 and 192.168.1.20 still start the
// pairing.
func TestPairRefusesShortLoopback(t *testing.T) {
	m := &macName{}
	m.set(name59, nil)
	p := namedPage(t, m)
	bar := openBar(t, devsim.USBOptions{})
	for _, host := range []string{"127.1", "127.0.1", "0x7f.1", "0177.0.0.1", "2130706433"} {
		resp := pairAt(t, p, bar, "bar-01", host)
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("POST /api/pair with host %q: %s %s; want 400", host, resp.Status, text(resp))
			continue
		}
		var answer struct{ Error string }
		decode(t, resp, &answer)
		if !strings.Contains(answer.Error, "loopback") {
			t.Errorf("POST /api/pair with host %q says %q; want it to name the loopback", host, answer.Error)
		}
	}
	if lines := bar.Lines(); len(lines) != 0 {
		t.Errorf("the bar got %d lines, the first %q; want none", len(lines), lines[0])
	}
	for _, host := range []string{"10.1.2.3", "192.168.1.20"} {
		bar := openBar(t, devsim.USBOptions{}) // a bar of its own: one the page cancelled on still shows its offer
		offeredHost(t, p, bar, pairAt(t, p, bar, "bar-01", host), host)
	}
}

// TestPairHostWhenNoLocalName (S6-4; R4.4, R4.6): with no local hostname at
// all, a given host still starts the pairing, with that host in the offer.
func TestPairHostWhenNoLocalName(t *testing.T) {
	bar := openBar(t, devsim.USBOptions{})
	m := &macName{}
	m.set("", errors.New("can't find the Mac's name (scutil and the host name both failed): give --host"))
	p := namedPage(t, m)
	offeredHost(t, p, bar, pairAt(t, p, bar, "bar-01", "192.168.1.20"), "192.168.1.20")
}

// TestPairHostIsForThatPairingOnly (S6-4; R4.6): the host is for its pairing
// alone. Once a pairing with a given host has paired the bar, the line still
// names the refused name, no file in llm-bar's folder holds the host, and a
// pairing without one is refused again.
func TestPairHostIsForThatPairingOnly(t *testing.T) {
	const host = "mac-mini.local"
	bar := openBar(t, devsim.USBOptions{})
	m := &macName{}
	m.set(name59, nil)
	cfg, home := newcomerConfig(t)
	cfg.LocalHostName = m.get
	p := openPage(t, cfg)

	resp := pairAt(t, p, bar, "bar-01", host)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/pair with host %s: %s %s; want 200", host, resp.Status, text(resp))
	}
	var answer setup.PairAnswer
	decode(t, resp, &answer)
	shown(t, bar)
	bar.Boot()
	resp = p.send(http.MethodPost, "/api/pair/confirm", confirmBody(answer, "correct-horse-battery"), &extras{within: 30 * time.Second})
	var result setup.PairResult
	decode(t, resp, &result)
	if resp.StatusCode != http.StatusOK || result.Result != "ok" {
		t.Fatalf("POST /api/pair/confirm: %s %+v; want ok", resp.Status, result)
	}

	if got := pairFactNow(t, p, "host_refused"); got != `{"bytes":59,"case":"length"}` {
		t.Errorf("after a pairing with a given host, host_refused is %q; want the length case still", got)
	}
	dir := filepath.Join(home, ".config", "llm-bar")
	for _, f := range filesUnder(t, dir) {
		if b, err := os.ReadFile(filepath.Join(dir, f)); err == nil && strings.Contains(string(b), host) {
			t.Errorf("%s holds the given host, %s; want it kept nowhere on the Mac", f, host)
		}
	}
	resp = pairAt(t, p, bar, "bar-02", "")
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("POST /api/pair without a host after one with: %s %s; want 409, the name refused again", resp.Status, text(resp))
	}
}
