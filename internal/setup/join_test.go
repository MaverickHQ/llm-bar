package setup_test

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// joinLog is one of the join watch's logs (internal/link/testdata/join/),
// a line each.
func joinLog(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "link", "testdata", "join", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// pairedBar pairs devsim through the page, BOOT held at once, and gives it:
// the join watch's start.
func pairedBar(t *testing.T, p *page) *devsim.USB {
	t.Helper()
	bar := openBar(t, devsim.USBOptions{AutoBoot: true})
	resp := p.send(http.MethodPost, "/api/pair", `{"port":"`+bar.Port+`","name":"bar-01"}`, &extras{within: 30 * time.Second})
	var answer setup.PairAnswer
	decode(t, resp, &answer)
	resp = p.send(http.MethodPost, "/api/pair/confirm", `{"fingerprint":"`+answer.BarFingerprint+`","wifi":[{"ssid":"HomeNet-2G","password":"wifi-PLANTED-8"}]}`, &extras{within: 30 * time.Second})
	var result setup.PairResult
	decode(t, resp, &result)
	if result.Result != "ok" {
		t.Fatalf("pairing: %s %s; want ok", resp.Status, text(resp))
	}
	return bar
}

// joinAnswer waits up to 10 s for the join watch's answer.
func joinAnswer(t *testing.T, done <-chan *http.Response) setup.JoinAnswer {
	t.Helper()
	select {
	case resp := <-done:
		var answer setup.JoinAnswer
		decode(t, resp, &answer)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /api/pair/join: %s %s; want 200", resp.Status, text(resp))
		}
		return answer
	case <-time.After(10 * time.Second):
		t.Fatal("the join watch didn't answer within 10 s of its log")
		return setup.JoinAnswer{}
	}
}

// TestJoinWatch (S3-3; R5.3): after pairing, POST /api/pair/join reads the
// bar's USB log while it restarts and joins, from the recorded logs
// (internal/link/testdata/join/, each line ending \r\n as the bar's do), and
// says how the join went:
//   - joined.log: joined;
//   - refused.log: "the password was refused", and only after the retries:
//     the kit's first refusal alone isn't an answer, and its retry a minute
//     later, refused again, is;
//   - not-seen.log: once its wait for the bar to try a network runs out
//     (the watch's clock, faked), one answer naming 5 GHz, range and the
//     name together.
//
// Each answer but joined offers Change the Wi-Fi networks.
func TestJoinWatch(t *testing.T) {
	never := make(chan time.Time)
	t.Run("joined", func(t *testing.T) {
		defer setup.SetJoinClock(func(time.Duration) <-chan time.Time { return never })()
		pairHome(t)
		p := openPage(t, setup.Config{})
		bar := pairedBar(t, p)
		done := make(chan *http.Response, 1)
		go func() { done <- p.send(http.MethodPost, "/api/pair/join", `{}`, &extras{within: 30 * time.Second}) }()
		bar.Play(joinLog(t, "joined.log")...)
		if a := joinAnswer(t, done); a.Result != "joined" || a.ChangeWifi {
			t.Errorf("joined.log: %+v; want joined, with no Change the Wi-Fi networks", a)
		}
	})

	t.Run("refused", func(t *testing.T) {
		defer setup.SetJoinClock(func(time.Duration) <-chan time.Time { return never })()
		pairHome(t)
		p := openPage(t, setup.Config{})
		bar := pairedBar(t, p)
		lines := joinLog(t, "refused.log")
		first := -1
		for i, l := range lines {
			if strings.Contains(l, "not connected (reason 1)") {
				first = i
				break
			}
		}
		if first < 0 {
			t.Fatal("refused.log has no refusal")
		}
		done := make(chan *http.Response, 1)
		go func() { done <- p.send(http.MethodPost, "/api/pair/join", `{}`, &extras{within: 30 * time.Second}) }()
		bar.Play(lines[:first+1]...)
		select {
		case resp := <-done:
			t.Fatalf("the watch answered at the first refusal, before the firmware's retry: %s %s", resp.Status, text(resp))
		case <-time.After(500 * time.Millisecond):
		}
		bar.Play(lines[first+1:]...)
		if a := joinAnswer(t, done); a.Result != "refused" || !strings.Contains(a.Detail, "the password was refused") || !a.ChangeWifi {
			t.Errorf("refused.log: %+v; want refused, saying the password was refused, offering Change the Wi-Fi networks", a)
		}
	})

	t.Run("not seen", func(t *testing.T) {
		seen := make(chan time.Time)
		defer setup.SetJoinClock(func(d time.Duration) <-chan time.Time {
			if d < time.Minute { // its wait for the bar to try a network
				return seen
			}
			return never
		})()
		pairHome(t)
		p := openPage(t, setup.Config{})
		bar := pairedBar(t, p)
		done := make(chan *http.Response, 1)
		go func() { done <- p.send(http.MethodPost, "/api/pair/join", `{}`, &extras{within: 30 * time.Second}) }()
		// A driver's line naming a network like the kit's line isn't the kit's (4.9's review).
		bar.Play(append(joinLog(t, "not-seen.log"), "I (2960) wifi:new network lcd349_wifi: connected, RSSI -40 dBm")...)
		select {
		case resp := <-done:
			t.Fatalf("the watch answered before its wait ran out: %s %s", resp.Status, text(resp))
		case <-time.After(500 * time.Millisecond):
		}
		select {
		case seen <- time.Now():
		case <-time.After(5 * time.Second):
			t.Fatal("the watch isn't waiting for the bar to try a network")
		}
		a := joinAnswer(t, done)
		if a.Result != "not_seen" || !a.ChangeWifi {
			t.Errorf("not-seen.log: %+v; want not_seen, offering Change the Wi-Fi networks", a)
		}
		for _, word := range []string{"5 GHz", "range", "name"} {
			if !strings.Contains(a.Detail, word) {
				t.Errorf("not-seen.log's answer %q doesn't name %s", a.Detail, word)
			}
		}
	})
}

// TestJoinWatchEnds (S3-3; R5.3, R5.5; the lane's review): the join watch's
// other ends.
//   - With no bar paired on this page, it's 409.
//   - The kit's "not connected (reason 2)", its network not found when it
//     tried it (lcd349-kit's wifi.c, LCD349_WIFI_REASON_NOT_FOUND), is
//     answered at once: not seen, naming 5 GHz, range and the name, and
//     offering Change the Wi-Fi networks.
//   - A bar that tried its network, then lost it (reason 3), and neither
//     joined nor was refused by the watch's end (its 3 min, faked) is
//     answered then, and not before: a failed join, offering Change the
//     Wi-Fi networks, that doesn't say the password was refused.
//   - A cancel ends a watch: it answers cancelled, the watch answers 409,
//     and the page is free to pair another bar.
func TestJoinWatchEnds(t *testing.T) {
	never := make(chan time.Time)
	// upToSettings is the bar's log from pairing's ok to its one saved
	// network: not-seen.log, which tries none.
	upToSettings := func(t *testing.T) []string { return joinLog(t, "not-seen.log") }
	join := func(p *page) <-chan *http.Response {
		done := make(chan *http.Response, 1)
		go func() { done <- p.send(http.MethodPost, "/api/pair/join", `{}`, &extras{within: 30 * time.Second}) }()
		return done
	}

	t.Run("nothing paired", func(t *testing.T) {
		pairHome(t)
		p := openPage(t, setup.Config{})
		if resp := p.send(http.MethodPost, "/api/pair/join", `{}`, nil); resp.StatusCode != http.StatusConflict {
			t.Errorf("POST /api/pair/join with no bar paired on this page: %s %s; want 409", resp.Status, text(resp))
		}
	})

	t.Run("not found", func(t *testing.T) {
		defer setup.SetJoinClock(func(time.Duration) <-chan time.Time { return never })()
		pairHome(t)
		p := openPage(t, setup.Config{})
		bar := pairedBar(t, p)
		done := join(p)
		bar.Play(append(upToSettings(t),
			"I (2950) lcd349_wifi: connecting to saved network 1",
			"W (6930) lcd349_wifi: not connected (reason 2)")...)
		a := joinAnswer(t, done)
		if a.Result != "not_seen" || !a.ChangeWifi {
			t.Errorf("reason 2: %+v; want not_seen, offering Change the Wi-Fi networks", a)
		}
		for _, word := range []string{"5 GHz", "range", "name"} {
			if !strings.Contains(a.Detail, word) {
				t.Errorf("reason 2's answer %q doesn't name %s", a.Detail, word)
			}
		}
	})

	t.Run("tried, then the watch's end", func(t *testing.T) {
		over := make(chan time.Time)
		defer setup.SetJoinClock(func(d time.Duration) <-chan time.Time {
			if d >= time.Minute { // the whole watch's wait
				return over
			}
			return never
		})()
		pairHome(t)
		p := openPage(t, setup.Config{})
		bar := pairedBar(t, p)
		done := join(p)
		bar.Play(append(upToSettings(t),
			"I (2950) lcd349_wifi: connecting to saved network 1",
			"W (22960) lcd349_wifi: not connected (reason 3)")...)
		select {
		case resp := <-done:
			t.Fatalf("the watch answered before its end, the bar having tried a network: %s %s", resp.Status, text(resp))
		case <-time.After(500 * time.Millisecond):
		}
		select {
		case over <- time.Now():
		case <-time.After(5 * time.Second):
			t.Fatal("the watch isn't waiting for its end")
		}
		a := joinAnswer(t, done)
		if a.Result == "joined" || a.Result == "refused" || !a.ChangeWifi || strings.Contains(a.Detail, "password was refused") {
			t.Errorf("a try that neither joined nor was refused: %+v; want a failed join, offering Change the Wi-Fi networks, not a refused password", a)
		}
		// The bar tried the network, so it saw it: not the not-seen answer, whose 5 GHz is wrong here.
		if strings.Contains(a.Detail, "5 GHz") {
			t.Errorf("a try that neither joined nor was refused: %q; want no 5 GHz: the bar saw its network", a.Detail)
		}
	})

	t.Run("cancel", func(t *testing.T) {
		defer setup.SetJoinClock(func(time.Duration) <-chan time.Time { return never })()
		pairHome(t)
		p := openPage(t, setup.Config{})
		pairedBar(t, p)
		reply := p.sendAsync(context.Background(), http.MethodPost, "/api/pair/join", `{}`)
		waitUntil(t, "the join watch to hold the page's pairing", func() bool { return setup.PairOpen(p.srv) })
		resp := p.send(http.MethodPost, "/api/pair/cancel", `{}`, nil)
		var result setup.PairResult
		decode(t, resp, &result)
		if resp.StatusCode != http.StatusOK || result.Result != "cancelled" {
			t.Errorf("cancel during the join watch: %s %s; want 200 and cancelled", resp.Status, text(resp))
		}
		select {
		case r := <-reply:
			if r.status != http.StatusConflict {
				t.Errorf("the cancelled join watch answered %d %s; want 409", r.status, r.body)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("cancel didn't end the join watch")
		}
		if setup.PairOpen(p.srv) {
			t.Error("the page holds a pairing after the join watch was cancelled")
		}
		pairWith(t, p, openBar(t, devsim.USBOptions{})) // another bar pairs
	})
}

// TestJoinWatchReopensThePort (S3-3; R5.3; lane pair's review, finding 1):
// the bar's USB port goes away while it restarts and comes back under the
// same name, as macOS shows a USB device that resets (herdr-pager's
// watchJoin). The watch opens it again, and answers from the log after the
// restart: joined. Here the port's name is a symlink to a pty, closed after
// the restart's line and pointed at a new pty that holds the rest of the log.
func TestJoinWatchReopensThePort(t *testing.T) {
	defer setup.SetJoinClock(func(time.Duration) <-chan time.Time { return make(chan time.Time) })()
	lines := joinLog(t, "joined.log")
	restart := -1
	for i, l := range lines {
		if strings.Contains(l, "exec: restarting") {
			restart = i
		}
	}
	if restart < 0 {
		t.Fatal("joined.log has no restart")
	}
	port := filepath.Join(t.TempDir(), "cu.usbmodem1101")
	plug := func() *os.File {
		t.Helper()
		peer, tty, err := pty.Open()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { tty.Close(); peer.Close() })
		os.Remove(port)
		if err := os.Symlink(tty.Name(), port); err != nil {
			t.Fatal(err)
		}
		return peer
	}
	before := plug()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	type answered struct {
		a   setup.JoinAnswer
		err error
	}
	done := make(chan answered, 1)
	go func() {
		a, err := setup.WatchJoin(ctx, port, func(string) {})
		done <- answered{a, err}
	}()
	for _, l := range lines[:restart+1] {
		before.WriteString(l + "\r\n")
	}
	time.Sleep(300 * time.Millisecond) // the watch reads up to the restart
	before.Close()                     // the port goes away
	after := plug()                    // and comes back
	for _, l := range lines[restart+1:] {
		after.WriteString(l + "\r\n")
	}
	select {
	case got := <-done:
		if got.err != nil || got.a.Result != "joined" {
			t.Errorf("the join watch across the restart: %+v, %v; want joined", got.a, got.err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the join watch didn't answer within 15 s of the log after the restart")
	}
}
