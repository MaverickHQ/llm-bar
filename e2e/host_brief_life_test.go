package e2e

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// The brief's life and a brief with no data (R6.1, R6.5, R6.6, ADR 0020's
// decisions 7 and 8, task 17.4h), at S1-13: serve as a process, its clock
// started at 07:31:00 on Monday 2 November (London is UTC then) and run 60
// times the real rate, so a minute passes in a second. The example's brief
// is at 07:35, so its first try is at 07:32 (3 minutes ahead, R6.1), then
// every 5 minutes, at 07:37, 07:42 and so on, until 08:05, 30 minutes after
// its time.

// briefClock starts serve's clock and is its rate (sim minutes a second).
const (
	briefClock = "2026-11-02T07:31:00Z"
	briefSpeed = "60"
)

// simAt is the sim time a real time since serve started stands for.
func simAt(since time.Duration) time.Time {
	start, _ := time.Parse(time.RFC3339, briefClock)
	return start.Add(since * 60)
}

// briefCard reads the pager's lines until a brief card comes, within d.
func briefCard(t *testing.T, d *devsim.Device, within time.Duration) protocol.Card {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		line, err := d.Recv(time.Until(deadline))
		if err != nil {
			break
		}
		if m, err := protocol.Decode([]byte(line)); err == nil {
			if c, ok := m.(protocol.CardMsg); ok && c.Card.Type == "brief" {
				return c.Card
			}
		}
	}
	t.Fatalf("no brief card within %v", within)
	return protocol.Card{}
}

// failSources has the brief's sources, the arrivals and the disruptions,
// answer 503 at every poll until scripted again.
func failSources(r *rig) {
	r.fx.Script(arrivalsURL, fixturesrv.Reply{Status: http.StatusServiceUnavailable})
	r.fx.Script(disruptionsURL, fixturesrv.Reply{Status: http.StatusServiceUnavailable})
}

const fakeBrief = `{"op":"brief","input_sha256":"*","output":{"lines":["Buses running, dry morning"]}}`

// TestBriefLastsUntilTheWindowEnds (R6.5): with until_window = "commute",
// the example's, the brief at 07:35 lasts until the end of the commute's
// span that holds it, 07:30 to 09:00: its card expires at 09:00. With a
// commute that ends at 07:50 it lasts at least 60 minutes after its time,
// so until 08:35. Both by hand.
func TestBriefLastsUntilTheWindowEnds(t *testing.T) {
	for _, c := range []struct {
		name, commute string
		want          time.Time
	}{
		{"the commute's end", "", time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)},
		{"at least 60 minutes", "07:30-07:50", time.Date(2026, 11, 2, 8, 35, 0, 0, time.UTC)},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newRig(t)
			if c.commute != "" {
				r.app = r.writeApp(t, func(app string) string {
					return replaceOnce(t, app, `"07:30-09:00"`, `"`+c.commute+`"`)
				})
			}
			mondayWeather(t, r)
			r.serve(t, "--clock", briefClock, "--speed", briefSpeed, "--llm-script", r.llmScript(t, fakeBrief))
			b := briefCard(t, r.pagerOn(t), 15*time.Second)
			if got := time.Unix(b.Expires, 0).UTC(); !got.Equal(c.want) {
				t.Errorf("brief %s expires at %s; want %s", b.ID, got.Format(time.TimeOnly), c.want.Format(time.TimeOnly))
			}
		})
	}
}

// TestBriefWaitsForData (R6.6): the brief's sources fail from the start,
// and the arrivals first answer at about 07:39:30 (8.5 s of real time). No
// brief card comes before then; the brief comes at the first try after the
// data, 07:42 (11 s), worded by the op.
func TestBriefWaitsForData(t *testing.T) {
	r := newRig(t)
	failSources(r)
	mondayWeather(t, r)
	start := time.Now()
	r.serve(t, "--clock", briefClock, "--speed", briefSpeed, "--llm-script", r.llmScript(t, fakeBrief))
	d := r.pagerOn(t)
	time.AfterFunc(8500*time.Millisecond, func() { r.fx.Script(arrivalsURL, fixturesrv.Reply{File: "tfl/arrivals_1.json"}) })

	b := briefCard(t, d, 20*time.Second)
	came := simAt(time.Since(start))
	if came.Before(time.Date(2026, 11, 2, 7, 40, 0, 0, time.UTC)) {
		t.Errorf("the brief came at about %s, before any data", came.Format(time.TimeOnly))
	}
	if b.Template || len(b.Lines) == 0 || b.Lines[0] != "Buses running, dry morning" {
		t.Errorf("brief %s is %q (template %v); want the op's, once the data came", b.ID, b.Lines, b.Template)
	}
}

// TestBriefGivesUpAfter30Minutes (R6.6): with no data at all, serve tries
// until 08:05, 30 minutes after the brief's time (34 s of real time), and
// then sends the template brief, marked, its first line "No live data".
func TestBriefGivesUpAfter30Minutes(t *testing.T) {
	r := newRig(t)
	failSources(r)
	mondayWeather(t, r)
	start := time.Now()
	r.serve(t, "--clock", briefClock, "--speed", briefSpeed, "--llm-script", r.llmScript(t, fakeBrief))
	d := r.pagerOn(t)

	b := briefCard(t, d, 50*time.Second)
	came := simAt(time.Since(start))
	if came.Before(time.Date(2026, 11, 2, 8, 4, 0, 0, time.UTC)) {
		t.Errorf("the brief came at about %s; want it at 08:05, after the last try", came.Format(time.TimeOnly))
	}
	if !b.Template || len(b.Lines) == 0 || b.Lines[0] != "No live data" {
		t.Errorf("brief %s is %q (template %v); want the template brief, first line \"No live data\"", b.ID, b.Lines, b.Template)
	}
}

// TestBriefRetriesANetworkFailure (R6.6): serve calls a Messages API on a
// port that's closed at the brief's first try, 07:32 (1 s of real time),
// and open from 07:35 (4 s); the brief at the next try, 07:37, is the op's.
// The API answers every call with the brief fixture
// (testdata/anthropic/brief.json), its text the line "Buses running, dry
// morning".
func TestBriefRetriesANetworkFailure(t *testing.T) {
	r := newRig(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close() // closed until the API starts
	r.app = r.writeApp(t, func(app string) string {
		return replaceOnce(t, app, "[llm.providers.claude]", "[llm.providers.claude]\nbase_url = \"http://"+addr+"\"")
	})
	data, err := os.ReadFile(filepath.Join("..", "testdata", "anthropic", "brief.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Body map[string]any `json:"body"`
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	fixture.Body["content"] = []any{map[string]any{"type": "text", "text": `{"lines":["Buses running, dry morning"]}`}}
	body, err := json.Marshal(fixture.Body)
	if err != nil {
		t.Fatal(err)
	}
	secrets := filepath.Join(r.home, ".config", "llm-bar", "secrets.toml")
	if err := os.MkdirAll(filepath.Dir(secrets), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secrets, []byte("[llm]\nanthropic_api_key = \"sk-ant-test-brief\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mondayWeather(t, r)
	start := time.Now()
	r.serve(t, "--clock", briefClock, "--speed", briefSpeed)
	d := r.pagerOn(t)
	time.AfterFunc(4*time.Second, func() {
		l2, err := net.Listen("tcp", addr)
		if err != nil {
			t.Errorf("the API's port: %v", err)
			return
		}
		srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Write(body)
		})}
		t.Cleanup(func() { srv.Close() })
		go srv.Serve(l2)
	})

	b := briefCard(t, d, 20*time.Second)
	came := simAt(time.Since(start))
	if came.Before(time.Date(2026, 11, 2, 7, 35, 0, 0, time.UTC)) {
		t.Errorf("the brief came at about %s, while the API's port was closed", came.Format(time.TimeOnly))
	}
	if b.Template || !slices.Contains(b.Lines, "Buses running, dry morning") {
		t.Errorf("brief %s is %q (template %v); want the op's, at the try after the port opened", b.ID, b.Lines, b.Template)
	}
	_ = strings.TrimSpace
}
