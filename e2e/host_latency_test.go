package e2e

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// A gate stands in front of fixturesrv: it holds each arrivals request until
// the test opens it once, then answers with fixturesrv's reply and notes
// when it did.
type gate struct {
	open chan struct{}
	mu   sync.Mutex
	sent time.Time // when the last arrivals reply was written
}

func newGate(t *testing.T, r *rig) *httptest.Server {
	g := &gate{open: make(chan struct{})}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		arrivals := req.URL.Path == arrivalsURL
		if arrivals {
			select {
			case <-g.open:
			case <-req.Context().Done():
				return
			}
		}
		resp, err := http.Get(r.fx.URL + req.URL.RequestURI())
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		w.WriteHeader(resp.StatusCode)
		if arrivals {
			g.mu.Lock()
			g.sent = time.Now()
			g.mu.Unlock()
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	r.gate = g
	return srv
}

// TestInterruptLatencyHost (S1-13, N1's host leg): over 50 polls, the time
// from fixturesrv's arrivals reaching serve to LTZ1294's interrupt on the
// pager (leave now, in the commute window, with no op in the path) is at
// most 2 s at p95.
func TestInterruptLatencyHost(t *testing.T) {
	r := newRigShifted(t, toMonday)
	proxy := newGate(t, r)
	r.app = r.writeApp(t, func(app string) string {
		app = strings.ReplaceAll(app, r.fx.URL, proxy.URL)
		return replaceOnce(t, app, `every  = "30s"`, `every  = "100ms"`)
	})
	r.serve(t, "--clock", inCommute)
	d := r.pagerOn(t)

	const n = 50
	var lat []time.Duration
	for range n {
		r.gate.open <- struct{}{}
		cardWhere(t, d, ltz1294, func(c protocol.Card) bool { return c.Class == "interrupt" })
		got := time.Now()
		r.gate.mu.Lock()
		lat = append(lat, got.Sub(r.gate.sent))
		r.gate.mu.Unlock()
	}
	slices.Sort(lat)
	p95 := lat[(n*95+99)/100-1]
	t.Logf("interrupt latency over %d: p50 %v, p95 %v, max %v", n, lat[n/2-1], p95, lat[n-1])
	if p95 > 2*time.Second {
		t.Errorf("interrupt latency at p95 is %v; want at most 2 s (N1)", p95)
	}
}

// TestHostMemory (S1-13, N4): after an hour of the example's traffic,
// played at 60× speed on serve's clock (a minute of real time) with the
// pager connected, serve's resident memory is at most 150 MB.
//
// The hour is checked by the polls: arrivals every 30 s is about 120 fetches
// in an hour.
func TestHostMemory(t *testing.T) {
	if testing.Short() {
		t.Skip("plays an hour of traffic in a minute")
	}
	r := newRig(t)
	oneDisruption(t, r)
	script := r.llmScript(t, `{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"minor","line":"Diverted away from your stop"}}`)
	r.serve(t, "--clock", fixtureTime, "--speed", "60", "--llm-script", script)
	d := r.pagerOn(t)
	for end := time.Now().Add(61 * time.Second); time.Now().Before(end); {
		d.Recv(time.Second)
	}
	if n := r.arrivalsGETs(); n < 100 {
		t.Errorf("serve fetched arrivals %d times; an hour at one each 30 s is about 120", n)
	}
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(r.pid)).Output()
	if err != nil {
		t.Fatalf("ps: %v", err)
	}
	kb, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("ps printed %q: %v", out, err)
	}
	t.Logf("serve's RSS after an hour: %d KB", kb)
	if kb > 150*1024 {
		t.Errorf("serve's RSS is %d KB; want at most 150 MB (N4)", kb)
	}
}
