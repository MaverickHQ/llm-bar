package measure

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// Phase 3's task 9.2 (R5.1–R5.3, N4): two-step pairing on the board, by
// llm-bar provision and by the setup page, and the page's join watch reading
// the bar's real USB log.

// wrongPass is the planted wrong password for the refused leg: recognisable,
// so the check can hunt for it in everything the page said (phase 3's rule:
// secrets are planted, then hunted). It's 8 bytes or more, as WPA2 wants.
const wrongPass = "llmbar-9.2-wrong-password"

// TestBoardProvisionTwoSteps is 9.2's first part: with the test hooks' BOOT,
// `llm-bar provision --yes` pairs in two steps, and the bar's USB log shows
// the order. The offer went, with nothing secret; the bar showed its confirm
// screen; BOOT was held; the bar said its confirmed hello; and only then did
// the prov_set, which holds the passwords, go. Then the bar restarted paired
// and joined its Wi-Fi.
func TestBoardProvisionTwoSteps(t *testing.T) {
	Require(t)
	port := Port(t)
	FlashTest(t, port)
	nets := Wifi(t)
	r := NewRig(t, nets)
	s := Open(t, port, "provision_two_steps")
	BootUnpaired(t, s)
	pty := s.Proxy()
	var confirm Line
	var boot time.Time
	err := r.Provision(pty, "pager-01", 3*time.Minute, func() {
		confirm = s.Wait(`@L \d+ screen pair_confirm `, 2*time.Minute)
		boot = s.Send("@T press BOOT 1500")
	})
	if err != nil {
		t.Fatalf("provision: %v:\n%s", err, mask(r.Log.String(), secrets(nets)))
	}
	s.EndProxy()
	hello := s.Wait(`@P \{"t":"prov_hello",.*"state":"confirmed"`, 10*time.Second)
	result := s.Wait(`@P \{"t":"prov_result","ok":true\}`, 10*time.Second)
	s.Wait(booted("paired"), 60*time.Second)
	// The kit's first try may end with the network dropping the bar, as the
	// board's mesh did twice in phase 4's 8.1 (2026-12-01): right after the
	// canvas check, the bar was reset without leaving its access point, then
	// joined another and was deauthenticated 2 s on, "not connected (reason
	// 3)". The kit tries again at its next scan, a minute later, so the check
	// waits for that one try more, and logs the first's end. This wait isn't
	// N4's: N4's 60 s is the join watch's (TestBoardJoinWatch).
	joined := s.Wait(joinTry, 60*time.Second)
	var first Line
	if !strings.Contains(joined.Text, joinedText) {
		first = joined
		joined = s.Wait(regexp.QuoteMeta(joinedText), 90*time.Second)
	}

	sent := s.Sent()
	var offers, sets []time.Time
	for _, m := range sent {
		switch m.Type {
		case "prov_offer":
			offers = append(offers, m.At)
		case "prov_set":
			sets = append(sets, m.At)
		}
	}
	t.Logf("provision's lines to the bar: %v", sent)
	if len(offers) != 1 || len(sets) != 1 {
		t.Fatalf("provision sent %d prov_offer and %d prov_set; want one of each", len(offers), len(sets))
	}
	for _, step := range []struct {
		what        string
		before, now time.Time
	}{
		{"the confirm screen after the offer", offers[0], confirm.At},
		{"BOOT after the confirm screen", confirm.At, boot},
		{"the confirmed hello after BOOT", boot, hello.At},
		{"the prov_set after the confirmed hello", hello.At, sets[0]},
		{"the bar's ok after the prov_set", sets[0], result.At},
	} {
		if !step.now.After(step.before) {
			t.Errorf("%s: it came at %s, not after %s", step.what, step.now.Format("15:04:05.000"), step.before.Format("15:04:05.000"))
		}
	}
	if !strings.Contains(r.Log.String(), "Paired pager-01.") {
		t.Errorf("provision didn't say it paired pager-01:\n%s", mask(r.Log.String(), secrets(nets)))
	}
	if first.Text != "" {
		t.Logf("the kit's first try ended %.1f s after BOOT: %q; the bar joined at its next", first.At.Sub(boot).Seconds(), first.Text)
	}
	t.Logf("offer %s; confirm screen %s; BOOT %s; confirmed hello %s; prov_set %s; ok %s; joined %s, %.1f s after BOOT (the serial log is %s)",
		offers[0].Format("15:04:05.000"), confirm.At.Format("15:04:05.000"), boot.Format("15:04:05.000"),
		hello.At.Format("15:04:05.000"), sets[0].Format("15:04:05.000"), result.At.Format("15:04:05.000"),
		joined.At.Format("15:04:05.000"), joined.At.Sub(boot).Seconds(), s.LogPath())
}

// joinedText is the kit's line when the bar has joined its Wi-Fi, and joinTry
// matches the end of any one try: that, or "not connected" with its reason.
const (
	joinedText = "lcd349_wifi: connected, "
	joinTry    = `lcd349_wifi: (connected, |not connected \(reason \d+\))`
)

// TestJoinTryTakesEitherEnd needs no board: the kit's lines from 8.1's
// serial logs (2026-12-01) end a try, and only the first is a join.
func TestJoinTryTakesEitherEnd(t *testing.T) {
	try := regexp.MustCompile(joinTry)
	for _, c := range []struct {
		line   string
		joined bool
	}{
		{"I (6284) lcd349_wifi: connected, RSSI -54 dBm", true},
		{"W (6910) lcd349_wifi: not connected (reason 3)", false},
		{"W (4866) lcd349_wifi: not connected (reason 1)", false},
	} {
		if !try.MatchString(c.line) {
			t.Errorf("%q doesn't end a try", c.line)
		}
		if got := strings.Contains(c.line, joinedText); got != c.joined {
			t.Errorf("%q: joined %v; want %v", c.line, got, c.joined)
		}
	}
	for _, line := range []string{"I (3835) lcd349_wifi: connecting to saved network 1", "I (6288) ssh_link: dialling the bridge"} {
		if try.MatchString(line) {
			t.Errorf("%q ends a try; it doesn't", line)
		}
	}
}

// TestBoardJoinWatch is 9.2's second part: the setup page pairs the bar on
// its real port, as a newcomer's page does, and its join watch (POST
// /api/pair/join) reads the bar's real USB log. Three pairings, each after
// the test hooks' "@T unpair":
//   - the networks, right: joined, under 60 s from BOOT (N4);
//   - the first network only, with a wrong password: "the password was
//     refused", at the second refusal, under 90 s from BOOT (N4, open
//     decision 25);
//   - the networks, right again: joined, with the bar restarted once more
//     by an RTS reset while the watch reads (pair's review, finding 1, said
//     its port may go away while it restarts). Each leg logs every time the
//     port's path went: on this board, it never did.
//
// The planted wrong password, and the real ones, must be in nothing the page
// said.
func TestBoardJoinWatch(t *testing.T) {
	Require(t)
	port := Port(t)
	FlashTest(t, port)
	nets := Wifi(t)
	r := NewRig(t, nets)
	hidden := append(secrets(nets), wrongPass)
	page := StartPage(t, r, hidden)

	unpairBar(t, port, "join_unpair_1")
	right := page.Leg(port, "pager-01", nets, nil)
	t.Logf("right: %s", right)
	if right.Answer.Result != "joined" {
		t.Errorf("the join watch, the networks right: %+v; want joined", right.Answer)
	} else if right.Joined.IsZero() {
		t.Errorf("the join watch answered joined, but its bar channel carried no kit's \"connected\"")
	} else if d := right.Answered.Sub(right.Boot); d >= 60*time.Second {
		t.Errorf("joined %.1f s after BOOT; N4 wants under 60 s", d.Seconds())
	}

	unpairBar(t, port, "join_unpair_2")
	wrong := page.Leg(port, "pager-01", []Network{{SSID: nets[0].SSID, Pass: wrongPass}}, nil)
	t.Logf("wrong: %s", wrong)
	if wrong.Answer.Result != "refused" || !strings.Contains(wrong.Answer.Detail, "the password was refused") || !wrong.Answer.ChangeWifi {
		t.Errorf("the join watch, a wrong password: %+v; want refused, saying the password was refused, offering to change the networks", wrong.Answer)
	} else if d := wrong.Answered.Sub(wrong.Boot); d >= 90*time.Second {
		t.Errorf("refused %.1f s after BOOT; N4 wants under 90 s", d.Seconds())
	} else if d < 60*time.Second {
		// Open decision 25: the second refusal, at the kit's next scan a minute on.
		t.Errorf("refused %.1f s after BOOT: before the kit's second try, a minute after its first", d.Seconds())
	}

	// The third: one more restart while the watch reads, after pairing's own:
	// an RTS chip reset, once the watch has read the first boot. The watch
	// must read across it, and answer from the second boot's lines.
	unpairBar(t, port, "join_unpair_3")
	var last pageLine
	again := page.Leg(port, "pager-01", nets, func(since int) {
		page.WaitBar(t, `pump: boot: paired$`, since, 30*time.Second)
		n := len(page.Lines())
		resetBar(t, port)
		page.WaitBar(t, `rst:0x15 \(USB_UART_CHIP_RESET\)`, n, 10*time.Second)
		last = page.WaitBar(t, `pump: boot: paired$`, n, 30*time.Second)
	})
	t.Logf("right again, reset by RTS while the watch read: %s", again)
	if again.Answer.Result != "joined" {
		t.Errorf("the join watch, right again, across an RTS reset: %+v; want joined", again.Answer)
	} else if again.Joined.IsZero() || !again.Joined.After(last.At) {
		t.Errorf("the kit's \"connected\" (%s) didn't come after the second boot (%s): the watch answered from before it",
			again.Joined.Format("15:04:05.000"), last.At.Format("15:04:05.000"))
	}
	if len(right.Gaps)+len(wrong.Gaps)+len(again.Gaps) == 0 {
		t.Logf("the bar's port, %s, never went: not at pairing's restart (a CPU reset), nor at an RTS reset. The watch read on, on one descriptor", port)
	}

	// Hunt the passwords in everything the page said, and in setup's own output.
	said := page.Said() + r.Log.String()
	for _, l := range []legResult{right, wrong, again} {
		said += l.Answer.Detail
	}
	for _, p := range append([]string{wrongPass}, passwords(nets)...) {
		if len(p) >= 3 && strings.Contains(said, p) {
			t.Errorf("a password went to the page's output or answers (the page's log is %s, masked)", page.LogPath())
		}
	}
	t.Logf("the page's live output is %s", page.LogPath())
}

// passwords is the networks' passwords.
func passwords(nets []Network) []string {
	var p []string
	for _, n := range nets {
		p = append(p, n.Pass)
	}
	return p
}

// unpairBar has the test build on the bar forget its host, "@T unpair", and
// waits until it has booted unpaired and said its waiting hello on USB. Its
// serial log is OutDir/<name>.serial.log. The port is closed again after.
func unpairBar(t testing.TB, port, name string) {
	t.Helper()
	s := Open(t, port, name)
	defer s.Close()
	s.Send("@T unpair")
	if _, ok := s.WaitFor(`@L \d+ unpair `, 5*time.Second); !ok {
		Boot(t, s) // still starting after a flash, or the line was lost: boot it, then ask again
		s.Send("@T unpair")
		s.Wait(`@L \d+ unpair `, 10*time.Second)
	}
	s.Wait(bootLine(t), 60*time.Second)
	s.Wait(booted("unpaired"), 30*time.Second)
	s.Wait(`@P \{"t":"prov_hello",.*"state":"waiting"`, 10*time.Second)
}

// sendHook writes a test hook's line to the test build on port through a
// second, write-only descriptor, while the page holds the port. It reads
// nothing, so every byte the bar sends still goes to the page, and it leaves
// the port's modem lines and settings as the page set them. It returns when
// the line went.
func sendHook(t testing.TB, port, line string) time.Time {
	t.Helper()
	f, err := os.OpenFile(port, os.O_WRONLY|syscall.O_NOCTTY|syscall.O_NONBLOCK, 0)
	if err != nil {
		t.Fatalf("opening %s for %q: %v", port, line, err)
	}
	defer f.Close()
	if _, err := f.Write([]byte(line + "\n")); err != nil {
		t.Fatalf("%q on %s: %v", line, port, err)
	}
	return time.Now()
}

// pressBoot holds BOOT for 1.5 s with the test hooks, "@T press BOOT 1500":
// a person's 1 s hold, given by the test build while the page holds the port.
func pressBoot(t testing.TB, port string) time.Time {
	t.Helper()
	return sendHook(t, port, "@T press BOOT 1500")
}

// resetBar resets the bar as esptool's hard reset does, through a second
// descriptor on port while the page's join watch holds it: DTR low, RTS high
// (EN low) for 200 ms, then RTS low. That's a chip reset
// (USB_UART_CHIP_RESET), where pairing's restart is a CPU reset
// (RTC_SW_CPU_RST). Should the port go once EN is low, errors after the
// first are let pass.
func resetBar(t testing.TB, port string) {
	t.Helper()
	fd, err := syscall.Open(port, syscall.O_WRONLY|syscall.O_NOCTTY|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Fatalf("opening %s to reset the bar: %v", port, err)
	}
	defer syscall.Close(fd)
	dtr, rts := int32(syscall.TIOCM_DTR), int32(syscall.TIOCM_RTS)
	if err := ioctl(fd, syscall.TIOCMBIC, unsafe.Pointer(&dtr)); err != nil {
		t.Fatalf("lowering DTR on %s: %v", port, err)
	}
	ioctl(fd, syscall.TIOCMBIS, unsafe.Pointer(&rts))
	time.Sleep(200 * time.Millisecond)
	ioctl(fd, syscall.TIOCMBIC, unsafe.Pointer(&rts))
}

// A portGap is a time port's path was gone, and when it came back (zero if
// it hadn't by the watch's end).
type portGap struct{ Gone, Back time.Time }

// watchPort polls port's path every 10 ms until stop closes, then gives
// every gap it saw.
func watchPort(port string, stop <-chan struct{}) <-chan []portGap {
	out := make(chan []portGap, 1)
	go func() {
		var gaps []portGap
		gone := false
		for {
			select {
			case <-stop:
				out <- gaps
				return
			case <-time.After(10 * time.Millisecond):
			}
			_, err := os.Stat(port)
			switch {
			case err != nil && !gone:
				gone = true
				gaps = append(gaps, portGap{Gone: time.Now()})
			case err == nil && gone:
				gone = false
				gaps[len(gaps)-1].Back = time.Now()
			}
		}
	}()
	return out
}

// A legResult is one pairing through the page and its join watch, timed on
// the Mac.
type legResult struct {
	Answer    setup.JoinAnswer
	Offered   time.Time // POST /api/pair answered: the bar had the offer
	Boot      time.Time // BOOT was held
	Confirmed time.Time // POST /api/pair/confirm answered ok
	During    time.Time // during ended, after the restarts it made while the watch read; zero for none
	Answered  time.Time // POST /api/pair/join answered
	Joined    time.Time // the page's bar channel carried the kit's "connected"; zero if it didn't
	Gaps      []portGap // the port's path gone, from the offer to the answer
}

func (l legResult) String() string {
	at := func(t time.Time) string {
		if t.IsZero() {
			return "-"
		}
		return fmt.Sprintf("%+.1f s", t.Sub(l.Boot).Seconds())
	}
	var gaps []string
	for _, g := range l.Gaps {
		gaps = append(gaps, fmt.Sprintf("gone %s, back %s", at(g.Gone), at(g.Back)))
	}
	if gaps == nil {
		gaps = []string{"none"}
	}
	return fmt.Sprintf("%s (%q); from BOOT at %s: offered %s, confirmed %s, the restarts while it read done %s, the kit's connected %s, answered %s; the port's gaps: %s",
		l.Answer.Result, l.Answer.Detail, l.Boot.Format("15:04:05.000"), at(l.Offered), at(l.Confirmed), at(l.During), at(l.Joined), at(l.Answered), strings.Join(gaps, "; "))
}

// Leg pairs the bar on port through the page, as name, with nets: POST
// /api/pair, then POST /api/pair/confirm with the bar's fingerprint, and BOOT
// held a second later, as a person matching the fingerprints would. Once the
// bar's ok came, it asks POST /api/pair/join. during, if set, runs while the
// watch reads, given the index of the page's first line since the join was
// asked.
func (p *Page) Leg(port, name string, nets []Network, during func(since int)) (res legResult) {
	p.t.Helper()
	stop := make(chan struct{}) // the deferred read below sets the named result's Gaps
	gaps := watchPort(port, stop)
	defer func() {
		close(stop)
		res.Gaps = <-gaps
	}()
	var offer setup.PairAnswer
	if err := p.Call("POST", "/api/pair", setup.PairRequest{Port: port, Name: name}, &offer); err != nil {
		p.t.Fatalf("POST /api/pair: %v", err)
	}
	res.Offered = time.Now()
	wifi := make([]setup.WifiNetwork, len(nets))
	for i, n := range nets {
		wifi[i] = setup.WifiNetwork{SSID: n.SSID, Password: n.Pass}
	}
	type confirmed struct {
		res setup.PairResult
		err error
	}
	done := make(chan confirmed, 1)
	go func() {
		var c confirmed
		c.err = p.Call("POST", "/api/pair/confirm", setup.PairConfirmRequest{Fingerprint: offer.BarFingerprint, Wifi: wifi}, &c.res)
		done <- c
	}()
	time.Sleep(time.Second)
	res.Boot = pressBoot(p.t, port)
	c := <-done
	if c.err != nil {
		p.t.Fatalf("POST /api/pair/confirm: %v", c.err)
	}
	if c.res.Result != "ok" {
		p.t.Fatalf("POST /api/pair/confirm: %+v; want ok", c.res)
	}
	res.Confirmed = time.Now()
	asked := len(p.Lines())
	answered := make(chan error, 1)
	// An empty JSON object, as the page's own script sends (app.js): every
	// POST takes JSON only (phase 3's 11.1), so one with no body is refused.
	go func() { answered <- p.Call("POST", "/api/pair/join", struct{}{}, &res.Answer) }()
	if during != nil {
		during(asked)
		res.During = time.Now()
	}
	if err := <-answered; err != nil {
		p.t.Fatalf("POST /api/pair/join: %v", err)
	}
	res.Answered = time.Now()
	time.Sleep(500 * time.Millisecond) // the live output's lines may trail the answer a little
	for _, l := range p.Lines()[asked:] {
		if l.Channel == "bar" && strings.Contains(l.Line, "lcd349_wifi: connected, ") {
			res.Joined = l.At
			break
		}
	}
	return res
}

// A Page is the fixed llm-bar's setup page, run with the rig's HOME, so
// what it pairs goes to the rig's devices.toml: `llm-bar setup -c <app>
// --profile <profile> --no-open`. Its token is spent for the cookie, its key
// is its address's fragment, and its live output (GET /api/streams) is read
// from the start, every line kept, and written masked to
// OutDir/<test>.page.log when the test ends.
type Page struct {
	t      testing.TB
	base   string // http://127.0.0.1:<port>
	key    string
	client *http.Client
	log    string
	hidden []string

	mu    sync.Mutex
	lines []pageLine
}

// A pageLine is one line of the page's live output, stamped as it came.
type pageLine struct {
	At time.Time
	setup.StreamLine
}

// StartPage starts the page on r and reads its live output. hidden is
// masked in its log.
func StartPage(t testing.TB, r *Rig, hidden []string) *Page {
	t.Helper()
	cmd := r.Command("setup", "-c", r.App, "--profile", r.Profile, "--no-open")
	cmd.Stderr = r.Log
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &Page{t: t, hidden: hidden, log: filepath.Join(OutDir(t), strings.ReplaceAll(t.Name(), "/", "_")+".page.log")}
	t.Cleanup(func() {
		cancel()
		stopCmd(cmd)
		var b strings.Builder
		for _, l := range p.Lines() {
			fmt.Fprintf(&b, "%s %s: %s\n", l.At.Format("15:04:05.000"), l.Channel, l.Line)
		}
		os.WriteFile(p.log, []byte(mask(b.String(), hidden)), 0o644)
	})
	first := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(stdout).ReadString('\n')
		first <- strings.TrimSpace(line)
		io.Copy(io.Discard, stdout)
	}()
	var addr string
	select {
	case addr = <-first:
	case <-time.After(15 * time.Second):
		t.Fatalf("llm-bar setup printed no address within 15 s:\n%s", mask(r.Log.String(), hidden))
	}
	u, err := url.Parse(addr)
	if err != nil || u.Query().Get("t") == "" || !strings.HasPrefix(u.Fragment, "k=") {
		t.Fatalf("llm-bar setup's address %q isn't http://127.0.0.1:<port>/?t=<token>#k=<key>", addr)
	}
	p.base, p.key = u.Scheme+"://"+u.Host, strings.TrimPrefix(u.Fragment, "k=")
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	p.client = &http.Client{Jar: jar}
	resp, err := p.client.Get(p.base + "/?t=" + url.QueryEscape(u.Query().Get("t")))
	if err != nil {
		t.Fatalf("spending the page's token: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("spending the page's token: %s", resp.Status)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", p.base+"/api/streams", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(setup.KeyHeader, p.key)
	stream, err := p.client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/streams: %v", err)
	}
	if stream.StatusCode != http.StatusOK {
		stream.Body.Close()
		t.Fatalf("GET /api/streams: %s", stream.Status)
	}
	go func() {
		defer stream.Body.Close()
		sc := bufio.NewScanner(stream.Body)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		for sc.Scan() {
			data, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var l setup.StreamLine
			if json.Unmarshal([]byte(data), &l) != nil {
				l = setup.StreamLine{Channel: "(not a line)", Line: data}
			}
			p.mu.Lock()
			p.lines = append(p.lines, pageLine{At: time.Now(), StreamLine: l})
			p.mu.Unlock()
		}
	}()
	return p
}

// stopCmd interrupts cmd and waits up to 10 s for it to exit.
func stopCmd(cmd *exec.Cmd) {
	if cmd.Process == nil {
		return
	}
	cmd.Process.Signal(os.Interrupt)
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		<-done
	}
}

// Lines is the page's live output so far.
func (p *Page) Lines() []pageLine {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]pageLine(nil), p.lines...)
}

// WaitBar waits up to timeout for a line on the page's bar channel matching
// re, from the page's line since on, failing t if none came.
func (p *Page) WaitBar(t testing.TB, re string, since int, timeout time.Duration) pageLine {
	t.Helper()
	rx := regexp.MustCompile(re)
	for deadline := time.Now().Add(timeout); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		lines := p.Lines()
		for _, l := range lines[min(since, len(lines)):] {
			if l.Channel == "bar" && rx.MatchString(l.Line) {
				return l
			}
		}
	}
	t.Fatalf("no line matching /%s/ on the page's bar channel within %v", re, timeout)
	return pageLine{}
}

// Said is every line of the page's live output so far, unmasked, for a hunt.
func (p *Page) Said() string {
	var b strings.Builder
	for _, l := range p.Lines() {
		b.WriteString(l.Line + "\n")
	}
	return b.String()
}

// LogPath is where the page's live output goes, masked, when the test ends.
func (p *Page) LogPath() string { return p.log }

// Call sends method path to the page with body as JSON (none if nil), with
// the cookie, the key and the page's own Origin, and decodes a 200's answer
// into out. Any other status is an error with the page's words. It waits up
// to 4 minutes: the join watch's own limit is 3.
func (p *Page) Call(method, path string, body, out any) error {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		rd = bytes.NewReader(b)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, p.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set(setup.KeyHeader, p.key)
	if method != "GET" {
		req.Header.Set("Origin", p.base)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := p.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", resp.Status, mask(strings.TrimSpace(string(b)), p.hidden))
	}
	return json.Unmarshal(b, out)
}
