package setup_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/secrets"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// The live output (S2-2; D49, R11): GET /api/streams, an event stream of
// lines on three channels, steps, serve and bar.

// hiddenLine is what a line holding a secret goes out as (D49).
const hiddenLine = "(a line held a secret and wasn't shown)"

// openStreams opens GET /api/streams as the page does, with the cookie and
// the page's key, and gives its lines as they come, until the test ends.
func openStreams(t *testing.T, p *page) <-chan setup.StreamLine {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.origin+"/api/streams", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(p.cookie)
	req.Header.Set(keyHeader, p.key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /api/streams: %v", err)
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		resp.Body.Close()
		t.Fatalf("GET /api/streams: %s, %q; want 200 and an event stream", resp.Status, resp.Header.Get("Content-Type"))
	}
	out := make(chan setup.StreamLine, 512)
	go func() {
		defer close(out)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			l, ok := strings.CutPrefix(sc.Text(), "data: ")
			if !ok {
				continue
			}
			var sl setup.StreamLine
			if json.Unmarshal([]byte(l), &sl) == nil {
				out <- sl
			}
		}
	}()
	return out
}

// A streamLog is every line a stream gave, as a test reads them.
type streamLog struct {
	t     *testing.T
	lines <-chan setup.StreamLine
	seen  []setup.StreamLine
}

// await waits up to 5 s for a line on channel ch for which match holds,
// and reports whether one came.
func (s *streamLog) await(ch string, match func(string) bool) bool {
	s.t.Helper()
	for _, l := range s.seen {
		if l.Channel == ch && match(l.Line) {
			return true
		}
	}
	end := time.After(5 * time.Second)
	for {
		select {
		case l, ok := <-s.lines:
			if !ok {
				return false
			}
			s.seen = append(s.seen, l)
			if l.Channel == ch && match(l.Line) {
				return true
			}
		case <-end:
			return false
		}
	}
}

// expect fails the test unless a line on ch holding want comes within 5 s.
func (s *streamLog) expect(ch, want string) {
	s.t.Helper()
	if !s.await(ch, func(l string) bool { return strings.Contains(l, want) }) {
		s.t.Errorf("the %s channel gave no line holding %q within 5 s; the stream gave %+v", ch, want, s.seen)
	}
}

// appendTo appends text to the file at path, as serve's log grows.
func appendTo(t *testing.T, path, text string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(text); err != nil {
		t.Fatal(err)
	}
}

// serveLog is serve's log in home, where the launchd agent writes it (D49).
func serveLog(home string) string {
	return filepath.Join(home, ".local", "state", "llm-bar", "log", "serve.log")
}

// TestStreams (S2-2; R11.1, D49): GET /api/streams carries, on its steps
// channel, the line for each step the page takes, here the TfL key saved and
// the pairing started and cancelled, never the key; on its serve channel,
// the lines appended to serve's log once the stream is open; and on its bar
// channel, devsim's USB log while a pairing holds its port.
func TestStreams(t *testing.T) {
	const planted = "tfl-PLANTED-75"
	cfg, home := newcomerConfig(t)
	macProbes(t, firewallOff, false)
	writeIn(t, serveLog(home), "serve: a line from before\n")
	p := openPage(t, cfg)
	s := &streamLog{t: t, lines: openStreams(t, p)}

	if resp := p.send(http.MethodPost, "/api/keys/set", `{"name":"tfl","value":"`+planted+`"}`, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/keys/set: %s %s", resp.Status, text(resp))
	}
	s.expect("steps", "The TfL key was saved")

	appendTo(t, serveLog(home), "serve: listening on 0.0.0.0:2278 for 1 paired bar\nlink: bar-01 connected\n")
	s.expect("serve", "serve: listening on 0.0.0.0:2278 for 1 paired bar")
	s.expect("serve", "link: bar-01 connected")

	bar := openBar(t, devsim.USBOptions{})
	pairWith(t, p, bar)
	s.expect("steps", "offer")
	if err := bar.Play("I (1203) ui: pair confirm shown; waiting for BOOT"); err != nil {
		t.Fatal(err)
	}
	s.expect("bar", "I (1203) ui: pair confirm shown; waiting for BOOT")
	if resp := p.send(http.MethodPost, "/api/pair/cancel", "{}", nil); resp.StatusCode != http.StatusOK {
		t.Errorf("POST /api/pair/cancel: %s %s", resp.Status, text(resp))
	}
	s.expect("steps", "cancelled")

	for _, l := range s.seen {
		if strings.Contains(l.Line, planted) {
			t.Errorf("the %s channel gave the TfL key: %q", l.Channel, l.Line)
		}
	}
}

// TestStreamsHideSecrets (S2-2; R11.3, D49's leak guard, N7): with a TfL
// key planted in the secrets file and a Wi-Fi password planted in a pairing
// the page confirmed, a line of serve's log holding either goes out as
// "(a line held a secret and wasn't shown)", and the line after it as it
// is. No line on any channel holds either.
//
// 11.1's review, finding 2: the password holds `<` and `"`, so the prov_set
// writes it as `wifi-PLANTED<\"76` (provision's encoder, which doesn't
// escape HTML), and a bar echoing that is hidden too; and a line over the
// tail's 4,096 bytes is guarded whole, before it's cut, so a key across the
// cut never goes out in part.
func TestStreamsHideSecrets(t *testing.T) {
	const key, pass, passJSON = "tfl-PLANTED-76", `wifi-PLANTED<"76`, `wifi-PLANTED<\"76`
	cfg, home := newcomerConfig(t)
	macProbes(t, firewallOff, false)
	if err := secrets.Set(cfg.Secrets, secrets.TfL, key); err != nil {
		t.Fatal(err)
	}
	writeIn(t, serveLog(home), "")
	bar := openBar(t, devsim.USBOptions{AutoBoot: true})
	p := openPage(t, cfg)
	s := &streamLog{t: t, lines: openStreams(t, p)}

	answer := pairWith(t, p, bar)
	resp := p.send(http.MethodPost, "/api/pair/confirm", confirmBody(answer, passJSON), &extras{within: 30 * time.Second})
	var result setup.PairResult
	decode(t, resp, &result)
	if result.Result != "ok" {
		t.Fatalf("the pairing: %s %s; want ok", resp.Status, text(resp))
	}

	appendTo(t, serveLog(home), "tfl: GET /Line/Mode/tube/Status?app_key="+key+"\nwifi: joining with "+pass+"\n"+
		`bar: @P {"t":"prov_set","wifi":[{"ssid":"HomeNet-2G","pass":"`+passJSON+`"}]}`+"\n"+
		strings.Repeat("x", 4088)+key+"\nserve: an ordinary line\n")
	hidden := 0
	if !s.await("serve", func(l string) bool {
		if l == hiddenLine {
			hidden++
		}
		return l == "serve: an ordinary line"
	}) {
		t.Errorf("serve's ordinary line never came; the stream gave %+v", s.seen)
	}
	if hidden != 4 {
		t.Errorf("serve's channel gave %d lines as %q; want 4: the key, the password, the prov_set's echo and the long line: %+v", hidden, hiddenLine, s.seen)
	}
	for _, l := range s.seen {
		if strings.Contains(l.Line, "PLAN") {
			t.Errorf("the %s channel gave a secret, or part of one: %q", l.Channel, l.Line)
		}
	}
}
