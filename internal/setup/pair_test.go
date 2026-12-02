package setup_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/MaverickHQ/llm-bar/internal/link/devices"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/link/provision"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// Pairing through the page (seam S3-3, design D46): the page's pair
// endpoints against devsim's USB side, on a pty, as the bar's serial port.

// The fixture bar's key and its full fingerprint, from the provisioning
// fixtures' README (internal/link/testdata/provisioning/README.md).
const (
	fixtureBarKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAnULfN18UYEHFPLj/PhfEMf7NvNdFoELzBJBtMsCVgj"
	fixtureBarFP  = "SHA256://a7FlX9Y4t0WSS+W8ANyY4w+5+axSEVbGzNXp6txjY"
)

// openBar starts devsim's USB side, stopped when the test ends.
func openBar(t *testing.T, o devsim.USBOptions) *devsim.USB {
	t.Helper()
	bar, err := devsim.OpenUSB(o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bar.Close() })
	return bar
}

// pairHome gives the test a HOME of its own, so its host key and
// devices.toml are its own, and gives llm-bar's config folder there.
func pairHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	return filepath.Join(home, ".config", "llm-bar")
}

// sentPasswords counts the lines the bar got that are prov_sets, and those
// that hold pass.
func sentPasswords(bar *devsim.USB, pass string) (sets, withPass int) {
	for _, l := range bar.Lines() {
		if bytes.Contains(l, []byte(`"t":"prov_set"`)) {
			sets++
		}
		if bytes.Contains(l, []byte(pass)) {
			withPass++
		}
	}
	return sets, withPass
}

// decode reads resp's JSON body into v.
func decode(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text(resp)), v); err != nil {
		t.Fatalf("the answer %q isn't JSON: %v", text(resp), err)
	}
}

// TestSetupPairsInTwoSteps (S3-3; R5.1, R10.2): the page pairs devsim in two
// steps. POST /api/pair sends the offer, nothing secret, and answers both
// full fingerprints. Once the bar reports its BOOT hold, POST
// /api/pair/confirm with the bar's fingerprint and the networks sends the
// prov_set, the bar answers ok, and devices.toml holds bar-01's full key.
func TestSetupPairsInTwoSteps(t *testing.T) {
	const pass = "correct-horse-battery" // prov_set.txt's
	dir := pairHome(t)
	bar := openBar(t, devsim.USBOptions{})
	p := openPage(t, setup.Config{})

	// 1. The offer, and both full fingerprints.
	resp := p.send(http.MethodPost, "/api/pair", `{"port":"`+bar.Port+`","name":"bar-01"}`, &extras{within: 30 * time.Second})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/pair: %s %s; want 200", resp.Status, text(resp))
	}
	var answer setup.PairAnswer
	decode(t, resp, &answer)
	offer, err := bar.Offer(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if offer.Name != "bar-01" || offer.Port != 2278 || offer.HostName == "" {
		t.Errorf("the offer is for %s on :%d from %q; want bar-01 on :2278, from the Mac's name", offer.Name, offer.Port, offer.HostName)
	}
	pub, err := os.ReadFile(filepath.Join(dir, "host_ed25519.pub"))
	if err != nil {
		t.Fatalf("the Mac's host key: %v", err)
	}
	hostKey, _, _, _, err := ssh.ParseAuthorizedKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	if offer.HostKey+"\n" != string(pub) {
		t.Errorf("the offer's host key is %s; want the Mac's, %s", offer.HostKey, pub)
	}
	want := setup.PairAnswer{Name: "bar-01", HostName: offer.HostName, HostFingerprint: ssh.FingerprintSHA256(hostKey), BarFingerprint: fixtureBarFP}
	if answer != want {
		t.Errorf("POST /api/pair answers %+v; want %+v", answer, want)
	}
	if sets, withPass := sentPasswords(bar, pass); sets != 0 || withPass != 0 {
		t.Fatalf("before BOOT and the confirm, the bar got %d prov_set and %d lines with the password; want none", sets, withPass)
	}

	// 2. The owner holds BOOT on the bar.
	bar.Boot()

	// 3. The confirm sends the prov_set, and the bar answers ok.
	body := `{"fingerprint":"` + answer.BarFingerprint + `","wifi":[{"ssid":"HomeNet-2G","password":"` + pass + `"}]}`
	resp = p.send(http.MethodPost, "/api/pair/confirm", body, &extras{within: 30 * time.Second})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/pair/confirm: %s %s; want 200", resp.Status, text(resp))
	}
	var result setup.PairResult
	decode(t, resp, &result)
	if result.Result != "ok" {
		t.Errorf("POST /api/pair/confirm answers %+v; want ok", result)
	}
	set, err := bar.Set(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.WiFi) != 1 || set.WiFi[0] != (provision.Network{SSID: "HomeNet-2G", Pass: pass}) || set.HostKey != offer.HostKey {
		t.Errorf("the prov_set holds %+v under %s; want HomeNet-2G and its password, under the offer's host key", set.WiFi, set.HostKey)
	}
	if strings.Contains(text(resp), pass) {
		t.Errorf("the confirm's answer holds the password")
	}

	// 4. devices.toml holds bar-01's full key.
	devs, err := devices.Load(filepath.Join(dir, devices.File))
	if err != nil {
		t.Fatal(err)
	}
	if len(devs) != 1 || devs[0].Name != "bar-01" || !strings.HasPrefix(devs[0].Key, fixtureBarKey) || devs[0].Fingerprint() != fixtureBarFP {
		t.Errorf("devices.toml holds %+v; want bar-01 with the fixture bar's full key", devs)
	}
}

// TestPairConfirmWaitsForBoot (S3-3; R5.1): a confirm sent before the bar's
// BOOT hold waits for it, and sends nothing meanwhile. Without BOOT within
// the bar's 30 s (devsim's clock, faked), the bar ends the offer, and the
// confirm ends with no_boot, saying BOOT wasn't held; the bar has had no
// prov_set and no password, and devices.toml no bar.
func TestPairConfirmWaitsForBoot(t *testing.T) {
	const pass = "wifi-PLANTED-6"
	dir := pairHome(t)
	thirty := make(chan time.Time)
	bar := openBar(t, devsim.USBOptions{After: func(d time.Duration) <-chan time.Time {
		if d == 30*time.Second {
			return thirty
		}
		return time.After(d)
	}})
	p := openPage(t, setup.Config{})
	resp := p.send(http.MethodPost, "/api/pair", `{"port":"`+bar.Port+`","name":"bar-01"}`, &extras{within: 30 * time.Second})
	var answer setup.PairAnswer
	decode(t, resp, &answer)

	done := make(chan *http.Response, 1)
	go func() {
		done <- p.send(http.MethodPost, "/api/pair/confirm",
			`{"fingerprint":"`+answer.BarFingerprint+`","wifi":[{"ssid":"HomeNet-2G","password":"`+pass+`"}]}`, &extras{within: 30 * time.Second})
	}()
	select {
	case resp := <-done:
		t.Fatalf("the confirm answered before BOOT: %s %s; want it to wait", resp.Status, text(resp))
	case <-time.After(500 * time.Millisecond):
	}
	if sets, withPass := sentPasswords(bar, pass); sets != 0 || withPass != 0 {
		t.Fatalf("waiting for BOOT, the bar got %d prov_set and %d lines with the password; want none", sets, withPass)
	}
	select {
	case thirty <- time.Now(): // the bar's 30 s run out, with no BOOT
	case <-time.After(5 * time.Second):
		t.Fatal("the bar isn't waiting 30 s for BOOT")
	}
	select {
	case resp = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the confirm didn't end when the bar's 30 s ran out")
	}
	var result setup.PairResult
	decode(t, resp, &result)
	if resp.StatusCode != http.StatusOK || result.Result != "no_boot" || !strings.Contains(result.Detail, "BOOT wasn't held") {
		t.Errorf("the confirm ended %s %s; want 200, no_boot, saying BOOT wasn't held", resp.Status, text(resp))
	}
	if sets, withPass := sentPasswords(bar, pass); sets != 0 || withPass != 0 {
		t.Errorf("the bar got %d prov_set and %d lines with the password; want none", sets, withPass)
	}
	if devs, err := devices.Load(filepath.Join(dir, devices.File)); err != nil || len(devs) != 0 {
		t.Errorf("devices.toml holds %+v (%v); want no bar", devs, err)
	}
}

// openStoppablePage is openPage with a stop of its own, as the page's
// server stops when setup's last page has gone (R12.1): stop cancels Serve's
// context and waits for it to return. It's also called when the test ends.
func openStoppablePage(t *testing.T, cfg setup.Config) (p *page, stop func()) {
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
	p = &page{t: t, srv: srv, origin: "http://" + u.Host, host: u.Host, key: frag.Get("k"), stopped: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		p.served = srv.Serve(ctx)
		close(p.stopped)
	}()
	stop = func() {
		cancel()
		select {
		case <-p.stopped:
		case <-time.After(10 * time.Second):
			t.Error("Serve didn't return within 10 s of its stop")
		}
	}
	t.Cleanup(stop)
	resp := p.send(http.MethodGet, srv.URL(), "", nil)
	for _, c := range resp.Cookies() {
		if c.Name == setup.CookieName {
			p.cookie = c
		}
	}
	if p.cookie == nil {
		t.Fatalf("spending the token: %s; want the cookie", resp.Status)
	}
	return p, stop
}

// An asyncReply is a sendAsync's answer: its status and body, or status -1
// if the request failed (the page stopped mid-answer, or ctx ended).
type asyncReply struct {
	status int
	body   string
}

// sendAsync sends what p.send does, under ctx, from another goroutine, and
// gives its answer: it never ends the test itself.
func (p *page) sendAsync(ctx context.Context, method, path, body string) <-chan asyncReply {
	done := make(chan asyncReply, 1)
	req, err := http.NewRequestWithContext(ctx, method, p.origin+path, strings.NewReader(body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Origin", p.origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(keyHeader, p.key)
	req.AddCookie(p.cookie)
	go func() {
		resp, err := (&http.Client{Timeout: 60 * time.Second}).Do(req)
		if err != nil {
			done <- asyncReply{status: -1}
			return
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		done <- asyncReply{resp.StatusCode, string(b)}
	}()
	return done
}

// waitUntil polls cond every 20 ms for up to 5 s, and fails the test if it
// never holds.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if cond() {
			return
		}
	}
	t.Fatalf("waited 5 s for %s", what)
}

// TestPairOneAtATime (S3-3; R5.5): the page pairs one bar at a time. While
// a pairing waits for its bar's hello, or once its offer is sent, a second
// POST /api/pair is 409, and the second bar gets nothing. Cancel ends a
// pairing (and its wait), so the next can start. The page's stop ends one
// too: a confirm waiting for BOOT ends, nothing is sent, and none is open.
func TestPairOneAtATime(t *testing.T) {
	const pass = "wifi-PLANTED-7"
	pairHome(t)
	p, stop := openStoppablePage(t, setup.Config{})
	pairBody := func(bar *devsim.USB) string { return `{"port":"` + bar.Port + `","name":"bar-01"}` }
	cancel := func(when string) {
		t.Helper()
		resp := p.send(http.MethodPost, "/api/pair/cancel", `{}`, nil)
		var result setup.PairResult
		decode(t, resp, &result)
		if resp.StatusCode != http.StatusOK || result.Result != "cancelled" {
			t.Fatalf("cancel %s: %s %s; want 200 and cancelled", when, resp.Status, text(resp))
		}
	}
	other := openBar(t, devsim.USBOptions{})

	// Waiting for the hello of a bar that says none (a paired one).
	quiet := openBar(t, devsim.USBOptions{Paired: true})
	first := p.sendAsync(context.Background(), http.MethodPost, "/api/pair", pairBody(quiet))
	waitUntil(t, "the first pairing to open", func() bool { return setup.PairOpen(p.srv) })
	if resp := p.send(http.MethodPost, "/api/pair", pairBody(other), nil); resp.StatusCode != http.StatusConflict {
		t.Errorf("a second pairing while the first waits for its hello: %s %s; want 409", resp.Status, text(resp))
	}
	cancel("while it waits for the hello")
	select {
	case reply := <-first:
		if reply.status == http.StatusOK {
			t.Errorf("the cancelled pairing answered 200")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancel didn't end the first pairing's wait for its hello")
	}

	// Offered.
	bar := openBar(t, devsim.USBOptions{})
	if resp := p.send(http.MethodPost, "/api/pair", pairBody(bar), &extras{within: 30 * time.Second}); resp.StatusCode != http.StatusOK {
		t.Fatalf("a pairing once the first was cancelled: %s %s; want 200", resp.Status, text(resp))
	}
	if resp := p.send(http.MethodPost, "/api/pair", pairBody(other), nil); resp.StatusCode != http.StatusConflict {
		t.Errorf("a second pairing while one is offered: %s %s; want 409", resp.Status, text(resp))
	}
	if _, err := other.Offer(300 * time.Millisecond); err == nil {
		t.Error("the second bar got an offer")
	}
	cancel("once offered")
	if setup.PairOpen(p.srv) {
		t.Error("a pairing is still open after cancel")
	}

	// The next pairs; the page's stop ends it.
	resp := p.send(http.MethodPost, "/api/pair", pairBody(other), &extras{within: 30 * time.Second})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a pairing after cancel: %s %s; want 200", resp.Status, text(resp))
	}
	var answer setup.PairAnswer
	decode(t, resp, &answer)
	confirm := p.sendAsync(context.Background(), http.MethodPost, "/api/pair/confirm",
		`{"fingerprint":"`+answer.BarFingerprint+`","wifi":[{"ssid":"HomeNet-2G","password":"`+pass+`"}]}`)
	time.Sleep(300 * time.Millisecond) // it waits for BOOT
	stop()
	select {
	case <-confirm:
	case <-time.After(10 * time.Second):
		t.Fatal("the confirm waiting for BOOT didn't end when the page stopped")
	}
	if setup.PairOpen(p.srv) {
		t.Error("a pairing is still open after the page stopped")
	}
	other.Boot() // too late: the page has gone
	time.Sleep(200 * time.Millisecond)
	if sets, withPass := sentPasswords(other, pass); sets != 0 || withPass != 0 {
		t.Errorf("the bar got %d prov_set and %d lines with the password; want none", sets, withPass)
	}
}

// TestSetupPorts (S2-2; 4.9's review): GET /api/ports lists the Mac's USB
// serial ports a bar can be on, cu.usbmodem<n>, in order, and nothing else
// (a fake /dev); with none, an empty list.
func TestSetupPorts(t *testing.T) {
	dev := t.TempDir()
	for _, name := range []string{"cu.usbmodem2201", "cu.usbmodem1101", "cu.Bluetooth-Incoming-Port", "tty.usbmodem1101"} {
		if err := os.WriteFile(filepath.Join(dev, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	restore := setup.SetBarPorts(filepath.Join(dev, "cu.usbmodem*"))
	defer restore()
	p := openPage(t, setup.Config{})
	resp := p.send(http.MethodGet, "/api/ports", "", nil)
	var answer setup.PortsAnswer
	decode(t, resp, &answer)
	want := []setup.Port{{Path: filepath.Join(dev, "cu.usbmodem1101")}, {Path: filepath.Join(dev, "cu.usbmodem2201")}}
	if resp.StatusCode != http.StatusOK || len(answer.Ports) != 2 || answer.Ports[0] != want[0] || answer.Ports[1] != want[1] {
		t.Errorf("GET /api/ports: %s %s; want 200 and %+v", resp.Status, text(resp), want)
	}
	setup.SetBarPorts(filepath.Join(dev, "none*"))
	resp = p.send(http.MethodGet, "/api/ports", "", nil)
	decode(t, resp, &answer)
	if resp.StatusCode != http.StatusOK || answer.Ports == nil || len(answer.Ports) != 0 {
		t.Errorf("GET /api/ports with no bar: %s %s; want 200 and an empty list", resp.Status, text(resp))
	}
}

// pairWith sends POST /api/pair for bar as bar-01, and gives its answer,
// failing the test unless it's 200. A bar that takes offers has its offer
// shown when it returns, so a BOOT or a PWR after it is on the offer.
func pairWith(t *testing.T, p *page, bar *devsim.USB) setup.PairAnswer {
	t.Helper()
	resp := p.send(http.MethodPost, "/api/pair", `{"port":"`+bar.Port+`","name":"bar-01"}`, &extras{within: 30 * time.Second})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/pair: %s %s; want 200", resp.Status, text(resp))
	}
	var answer setup.PairAnswer
	decode(t, resp, &answer)
	return answer
}

// shown waits until bar shows the offer it was sent.
func shown(t *testing.T, bar *devsim.USB) {
	t.Helper()
	if _, err := bar.Offer(5 * time.Second); err != nil {
		t.Fatal(err)
	}
}

// confirmBody is POST /api/pair/confirm's body for answer's bar, with one
// network and pass.
func confirmBody(answer setup.PairAnswer, pass string) string {
	return `{"fingerprint":"` + answer.BarFingerprint + `","wifi":[{"ssid":"HomeNet-2G","password":"` + pass + `"}]}`
}

// TestPairEndsOnTheBar (S3-3; R5.5, 4.9's review): a pairing the bar ends by
// itself frees the page. PWR on the bar with no confirm waiting: the page
// closes the port and frees its pairing within seconds; a confirm then is
// 409, saying it was cancelled on the bar; and a new pairing starts. PWR
// while a confirm waits for BOOT: the confirm answers cancelled. Nothing is
// sent either time.
func TestPairEndsOnTheBar(t *testing.T) {
	const pass = "wifi-PLANTED-10"
	pairHome(t)
	p := openPage(t, setup.Config{})
	bar := openBar(t, devsim.USBOptions{})

	answer := pairWith(t, p, bar)
	shown(t, bar)
	bar.Pwr()
	waitUntil(t, "the page to free the pairing the bar cancelled", func() bool { return !setup.PairOpen(p.srv) })
	resp := p.send(http.MethodPost, "/api/pair/confirm", confirmBody(answer, pass), nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(text(resp), "cancelled on the bar") {
		t.Errorf("a confirm after PWR: %s %s; want 409, saying it was cancelled on the bar", resp.Status, text(resp))
	}

	answer = pairWith(t, p, bar) // the bar waits for an offer again
	shown(t, bar)
	done := p.sendAsync(context.Background(), http.MethodPost, "/api/pair/confirm", confirmBody(answer, pass))
	time.Sleep(300 * time.Millisecond) // it waits for BOOT
	bar.Pwr()
	select {
	case reply := <-done:
		if reply.status != http.StatusOK || !strings.Contains(reply.body, `"result":"cancelled"`) {
			t.Errorf("a confirm waiting when PWR was pressed: %d %s; want 200 and cancelled", reply.status, reply.body)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the confirm didn't end when PWR was pressed")
	}
	if sets, withPass := sentPasswords(bar, pass); sets != 0 || withPass != 0 {
		t.Errorf("the bar got %d prov_set and %d lines with the password; want none", sets, withPass)
	}

	// A bar on older firmware, which pairs in one step, refuses the offer as invalid: flash it first.
	old := openBar(t, devsim.USBOptions{OneStep: true})
	answer = pairWith(t, p, old)
	waitUntil(t, "the page to free the pairing the old bar refused", func() bool { return !setup.PairOpen(p.srv) })
	resp = p.send(http.MethodPost, "/api/pair/confirm", confirmBody(answer, pass), nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(text(resp), "Flash it first") || strings.Contains(text(resp), "BOOT wasn't held") {
		t.Errorf("a confirm after an old bar refused the offer: %s %s; want 409, saying to flash it first", resp.Status, text(resp))
	}
}

// TestPairSentRunsToTheAnswer (S3-3; 4.9's review): once the networks have
// gone to the bar, the pairing runs to the bar's answer. A cancel then is
// 409, and changes nothing; and a confirm whose page went away after the
// networks went (its request dropped) still adds the bar to devices.toml on
// the bar's ok, so the bar and devices.toml agree.
func TestPairSentRunsToTheAnswer(t *testing.T) {
	dir := pairHome(t)
	hold := make(chan struct{})
	bar := openBar(t, devsim.USBOptions{AutoBoot: true, HoldOK: hold})
	p := openPage(t, setup.Config{})
	answer := pairWith(t, p, bar)

	ctx, drop := context.WithCancel(context.Background())
	defer drop()
	p.sendAsync(ctx, http.MethodPost, "/api/pair/confirm", confirmBody(answer, "wifi-PLANTED-11"))
	if _, err := bar.Set(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	resp := p.send(http.MethodPost, "/api/pair/cancel", `{}`, nil)
	if resp.StatusCode != http.StatusConflict || !strings.Contains(text(resp), "have gone to the bar") {
		t.Errorf("a cancel after the networks went: %s %s; want 409, saying they have gone to the bar", resp.Status, text(resp))
	}
	drop() // the page goes away
	time.Sleep(200 * time.Millisecond)
	close(hold) // the bar saves its settings, and answers ok
	waitUntil(t, "devices.toml to hold the bar", func() bool {
		devs, err := devices.Load(filepath.Join(dir, devices.File))
		return err == nil && len(devs) == 1 && devs[0].Fingerprint() == fixtureBarFP
	})
	waitUntil(t, "the page to free the pairing", func() bool { return !setup.PairOpen(p.srv) })
}

// TestPasswordOnlyReachesTheBar (S3-3; R4.4, R5.1, N7): a Wi-Fi password,
// planted as wifi-PLANTED-3, goes to the bar and nowhere else. The page pairs
// devsim with it; then every route in the API table is called, the event
// stream and the step channel (/api/streams) among them, and the scan
// covers every response's headers and body, every file under HOME and the
// process's log. The password is found only in the bar's one prov_set.
func TestPasswordOnlyReachesTheBar(t *testing.T) {
	const pass = "wifi-PLANTED-3"
	var logged bytes.Buffer
	log.SetOutput(&logged)
	defer log.SetOutput(os.Stderr)
	home := filepath.Dir(filepath.Dir(pairHome(t)))
	bar := openBar(t, devsim.USBOptions{AutoBoot: true})
	p := openPage(t, setup.Config{Profile: writeProfile(t, "timezone = \"Europe/London\"\n")})

	var seen []string // every response, its headers and body
	call := func(method, path, body string, within time.Duration) *http.Response {
		resp := p.send(method, path, body, &extras{within: within})
		var h strings.Builder
		resp.Header.Write(&h)
		seen = append(seen, method+" "+path+"\n"+h.String()+"\n"+text(resp))
		return resp
	}
	resp := call(http.MethodPost, "/api/pair", `{"port":"`+bar.Port+`","name":"bar-01"}`, 30*time.Second)
	var answer setup.PairAnswer
	decode(t, resp, &answer)
	// A password in the address is refused, and nothing is sent (R12.4; 4.9's review).
	if resp := call(http.MethodPost, "/api/pair/confirm?password="+pass, confirmBody(answer, "wifi-PLANTED-3b"), 5*time.Second); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a confirm with a password in its address: %s %s; want 400", resp.Status, text(resp))
	}
	seen = seen[:len(seen)-1] // its request's own address holds the password, which the scan isn't about
	resp = call(http.MethodPost, "/api/pair/confirm", `{"fingerprint":"`+answer.BarFingerprint+`","wifi":[{"ssid":"HomeNet-2G","password":"`+pass+`"}]}`, 30*time.Second)
	var result setup.PairResult
	decode(t, resp, &result)
	if result.Result != "ok" {
		t.Fatalf("the pairing: %s %s; want ok", resp.Status, text(resp))
	}
	joined := joinLog(t, "joined.log")
	go bar.Play(joined...) // the bar restarts and joins: the join watch, among the routes, reads it
	for _, r := range apiRoutes {
		call(r.method, r.path, r.body, 2500*time.Millisecond) // a stream is read for 2.5 s: its first events
	}

	for _, s := range seen {
		if strings.Contains(s, pass) {
			t.Errorf("a response holds the password:\n%s", s)
		}
	}
	err := filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if b, err := os.ReadFile(path); err != nil || bytes.Contains(b, []byte(pass)) {
			t.Errorf("%s holds the password (%v)", path, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logged.String(), pass) {
		t.Errorf("the log holds the password:\n%s", logged.String())
	}
	var holding []string
	for _, l := range bar.Lines() {
		if bytes.Contains(l, []byte(pass)) {
			holding = append(holding, string(l))
		}
	}
	if len(holding) != 1 || !strings.HasPrefix(holding[0], `@P {"t":"prov_set"`) {
		t.Errorf("the bar got the password in %q; want it in its one prov_set alone", holding)
	}
}

// TestPairConfirmNeedsTheBarsFingerprint (S3-3; R5.1, herdr-pager's ADR
// 0011; the lane's review): the confirm is the person's word that the bar's
// fingerprint matches its screen, so only the bar's own full fingerprint
// sends anything. A confirm with the Mac's fingerprint, with the bar's but
// one character changed, or with none, is 409 at once, holds no password,
// and sends nothing. So is the second of two confirms while the first waits
// for BOOT. The pairing waits all the while: the waiting confirm sends its
// networks once BOOT is held, and no other password ever reaches the bar.
func TestPairConfirmNeedsTheBarsFingerprint(t *testing.T) {
	const pass, other, wrongPass = "wifi-PLANTED-12", "wifi-PLANTED-13", "wifi-PLANTED-16"
	dir := pairHome(t)
	bar := openBar(t, devsim.USBOptions{})
	p := openPage(t, setup.Config{})
	answer := pairWith(t, p, bar)
	shown(t, bar)

	nearly := fixtureBarFP[:len(fixtureBarFP)-1] + "Z" // the fixture's ends in Y
	for _, fp := range []string{answer.HostFingerprint, nearly, ""} {
		wrong := answer
		wrong.BarFingerprint = fp
		resp := p.send(http.MethodPost, "/api/pair/confirm", confirmBody(wrong, wrongPass), nil)
		if resp.StatusCode != http.StatusConflict {
			t.Errorf("a confirm with the fingerprint %q: %s %s; want 409", fp, resp.Status, text(resp))
		}
		if strings.Contains(text(resp), wrongPass) {
			t.Errorf("the refusal of the fingerprint %q holds the password: %s", fp, text(resp))
		}
	}
	if sets, withPass := sentPasswords(bar, wrongPass); sets != 0 || withPass != 0 {
		t.Fatalf("after confirms with other fingerprints, the bar got %d prov_set and %d lines with the password; want none", sets, withPass)
	}

	// Two good confirms at once, each with its own password: whichever comes
	// second is refused at once, while the first waits for BOOT.
	a := p.sendAsync(context.Background(), http.MethodPost, "/api/pair/confirm", confirmBody(answer, pass))
	b := p.sendAsync(context.Background(), http.MethodPost, "/api/pair/confirm", confirmBody(answer, other))
	var refused asyncReply
	var waiting <-chan asyncReply
	var sent, kept string // the waiting confirm's password, and the refused one's
	select {
	case refused = <-a:
		waiting, sent, kept = b, other, pass
	case refused = <-b:
		waiting, sent, kept = a, pass, other
	case <-time.After(5 * time.Second):
		t.Fatal("neither of two confirms was refused while the other waits for BOOT")
	}
	if refused.status != http.StatusConflict || strings.Contains(refused.body, kept) {
		t.Errorf("a second confirm while one waits for BOOT: %d %s; want 409, without its password", refused.status, refused.body)
	}
	bar.Boot()
	select {
	case reply := <-waiting:
		if reply.status != http.StatusOK || !strings.Contains(reply.body, `"result":"ok"`) {
			t.Fatalf("the confirm waiting for BOOT: %d %s; want 200 and ok", reply.status, reply.body)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the confirm waiting for BOOT didn't end once BOOT was held")
	}
	if set, err := bar.Set(0); err != nil || len(set.WiFi) != 1 || set.WiFi[0].Pass != sent {
		t.Errorf("the bar took %+v (%v); want the waiting confirm's network", set, err)
	}
	for _, never := range []string{kept, wrongPass} {
		if sets, withPass := sentPasswords(bar, never); sets != 1 || withPass != 0 {
			t.Errorf("the bar got %d prov_set and %d lines with a refused confirm's password, %s; want one prov_set, and none", sets, withPass, never)
		}
	}
	if devs, err := devices.Load(filepath.Join(dir, devices.File)); err != nil || len(devs) != 1 || devs[0].Fingerprint() != fixtureBarFP {
		t.Errorf("devices.toml holds %+v (%v); want bar-01, the fixture bar", devs, err)
	}
}

// TestPairConfirmRefusesNetworksTheBarWouldnt (S3-3; R4.4, N7; the lane's
// review): a confirm with a password the bar wouldn't take, 64 characters
// that aren't all hex digits (the provisioning README's pass rule), is 400
// at once, with BOOT held: nothing is sent, and the refusal doesn't hold the
// password. The pairing waits for networks the bar will take: the same
// confirm with a good password then pairs.
func TestPairConfirmRefusesNetworksTheBarWouldnt(t *testing.T) {
	const good, planted = "wifi-PLANTED-14", "wifi-PLANTED-15"
	bad := planted + "-" + strings.Repeat("x", 64-len(planted)-1)
	dir := pairHome(t)
	bar := openBar(t, devsim.USBOptions{AutoBoot: true})
	p := openPage(t, setup.Config{})
	answer := pairWith(t, p, bar)
	shown(t, bar)

	resp := p.send(http.MethodPost, "/api/pair/confirm", confirmBody(answer, bad), nil)
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("a confirm with a 64-character password that isn't hex: %s %s; want 400", resp.Status, text(resp))
	}
	if strings.Contains(text(resp), planted) {
		t.Errorf("the refusal holds the password: %s", text(resp))
	}
	if sets, withPass := sentPasswords(bar, planted); sets != 0 || withPass != 0 {
		t.Fatalf("after the refusal the bar got %d prov_set and %d lines with the password; want none", sets, withPass)
	}

	resp = p.send(http.MethodPost, "/api/pair/confirm", confirmBody(answer, good), &extras{within: 30 * time.Second})
	var result setup.PairResult
	decode(t, resp, &result)
	if resp.StatusCode != http.StatusOK || result.Result != "ok" {
		t.Fatalf("then the confirm with a good password: %s %s; want 200 and ok", resp.Status, text(resp))
	}
	if set, err := bar.Set(0); err != nil || len(set.WiFi) != 1 || set.WiFi[0].Pass != good {
		t.Errorf("the bar took %+v (%v); want the good password's network", set, err)
	}
	if devs, err := devices.Load(filepath.Join(dir, devices.File)); err != nil || len(devs) != 1 || devs[0].Fingerprint() != fixtureBarFP {
		t.Errorf("devices.toml holds %+v (%v); want bar-01, the fixture bar", devs, err)
	}
}

// TestPairOpensOnlyADevice (S2-2; the lane's review): POST /api/pair opens
// only a serial port, a path under /dev/. A file's path, a relative path, a
// path that leaves /dev by "..", or none, is 400 before anything is opened:
// no pairing opens, and the file is as it was.
func TestPairOpensOnlyADevice(t *testing.T) {
	pairHome(t)
	file := filepath.Join(t.TempDir(), "not-a-port")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	p := openPage(t, setup.Config{})
	for _, port := range []string{file, "cu.usbmodem1101", "/dev/.." + file, ""} {
		for _, again := range []string{"false", "true"} { // again writes pair_again as soon as the port opens
			resp := p.send(http.MethodPost, "/api/pair", `{"port":"`+port+`","name":"bar-01","again":`+again+`}`, nil)
			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("POST /api/pair on %q, again %s: %s %s; want 400", port, again, resp.Status, text(resp))
			}
			if setup.PairOpen(p.srv) {
				t.Fatalf("a pairing is open after the port %q was refused", port)
			}
		}
	}
	if b, err := os.ReadFile(file); err != nil || len(b) != 0 {
		t.Errorf("the file holds %q (%v); want it empty, as it was", b, err)
	}
}
