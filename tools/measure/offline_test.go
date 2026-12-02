package measure

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	offlineWithin = 120 * time.Second // task 16.5: serve stops, offline rows within 120 s
	fetchHeapMin  = 16 * 1024         // task 16.5: the lowest since reset after a TLS fetch, read as KiB
	// countdownURL is where the shipped app's offline spec points: TfL's real
	// Countdown feed, the one request in the checks that leaves the LAN, and
	// from the board, not the Mac (R13.1's exception for task 16.5).
	countdownURL = `url     = "https://countdown.api.tfl.gov.uk/interfaces/ura/instant_V1?`
)

var (
	offlineRows = regexp.MustCompile(`@L (\d+) screen board rows (\d+) offline ([1-9]\d*)$`)
	heapFields  = regexp.MustCompile(`heap (\d+) (\d+) (\d+) (\d+)$`)
)

// TestBoardOfflineFetchReal is R9.6 on the board (task 16.5): with the board
// paired and showing serve's cards, serve stops, and within 120 s the board
// shows offline rows from TfL's real Countdown feed, fetched by the board
// itself over HTTPS. Then the lowest free internal heap since reset, which
// takes in the TLS handshake, is at least 16 KB (ADR 0016). Since phase 2,
// serve's cards come with a session, `llm-bar on` (phase 2's R1.1, R1.3).
func TestBoardOfflineFetchReal(t *testing.T) {
	Require(t)
	s, r := PairAndServe(t, "offline_fetch_real", fixtureTime, nil)
	app, err := os.ReadFile(r.App)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(app), "[surface.offline]\n"+countdownURL) {
		t.Fatalf("the rig's app doesn't fetch TfL's real Countdown feed offline (%s)", r.App)
	}
	r.Session("on", "--for", "1h")
	s.Wait(boardRow, 60*time.Second)
	t.Logf("link up, before the fetch: %s", Heap(t, s))

	stopped := time.Now()
	r.StopServe()
	down := s.Wait(`@L \d+ link down$`, 30*time.Second)
	t.Logf("serve stopped; the link went down %.1f s later", down.At.Sub(stopped).Seconds())
	var fetches []string
	for {
		l, ok := s.WaitFor(`@L \d+ fetch (ok|failed) \d+$|`+offlineRows.String(), time.Until(stopped.Add(offlineWithin)))
		if !ok {
			t.Fatalf("no offline rows on the board within %v of serve stopping; fetches %q (the serial log is %s)", offlineWithin, fetches, s.LogPath())
		}
		if m := offlineRows.FindStringSubmatch(l.Text); m != nil {
			n, _ := strconv.Atoi(m[3])
			t.Logf("%.1f s after serve stopped: %q, %d offline rows; fetches %q", l.At.Sub(stopped).Seconds(), l.Text, n, fetches)
			break
		}
		fetches = append(fetches, l.Text[strings.Index(l.Text, "fetch "):])
	}

	h := Heap(t, s)
	m := heapFields.FindStringSubmatch(h)
	lowest, _ := strconv.Atoi(m[3])
	t.Logf("after the fetch: %s (the serial log is %s)", h, s.LogPath())
	if lowest < fetchHeapMin {
		t.Errorf("the lowest free internal heap since reset is %d bytes; want at least %d", lowest, fetchHeapMin)
	}
}
