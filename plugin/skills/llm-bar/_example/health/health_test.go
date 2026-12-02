package health_test

import (
	"context"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/health"
)

// at is the poll's time in every test: a fixed instant, never time.Now.
var at = time.Date(2026, 11, 1, 8, 0, 0, 0, time.UTC)

func registry() *kit.Registry {
	var r kit.Registry
	health.Register(&r)
	return &r
}

// fixtures starts fixturesrv answering /health with fixtures/health.json.
func fixtures(t *testing.T) *fixturesrv.Server {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	srv, err := fixturesrv.Start("fixtures")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	srv.Script("/health", fixturesrv.Reply{File: "health.json"})
	return srv
}

// newChecks makes the health.checks source of r, reading base.
func newChecks(t *testing.T, r *kit.Registry, base string) kit.Poll {
	t.Helper()
	def, ok := r.Source("health.checks")
	if !ok {
		t.Fatal("no source health.checks registered")
	}
	src, err := def.Poll(kit.Params{"base_url": base}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return src
}

// poll fetches the health.checks source once from fixturesrv, which answers
// /health with fixtures/health.json, and decodes it.
func poll(t *testing.T) []kit.Signal {
	t.Helper()
	src := newChecks(t, registry(), fixtures(t).URL)
	req, err := src.Request(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %s, %v", req.URL, resp.Status, err)
	}
	sigs, err := src.Decode(body, at)
	if err != nil {
		t.Fatal(err)
	}
	return sigs
}

// A source test (seam S1-2): the fixture's two checks become two signals.
// The expected keys, facts and text are written by hand from the fixture.
func TestChecksSourceEmitsSignals(t *testing.T) {
	sigs := poll(t)
	if len(sigs) != 2 {
		t.Fatalf("got %d signals, want 2: %+v", len(sigs), sigs)
	}
	q := sigs[1]
	if q.Key != "health:api:queue" || q.Facts["ok"] != false || q.Text != "connection refused" {
		t.Errorf("queue: key %q, ok %v, text %q; want health:api:queue, false, connection refused", q.Key, q.Facts["ok"], q.Text)
	}
}

// A processor and template test (seam S1-3): the queue shows only once it
// has failed two polls in a row, as "api queue down, 2 polls".
func TestDownAfterTwoPolls(t *testing.T) {
	r := registry()
	newDown, _ := r.Processor("health.down")
	p, err := newDown(kit.Params{"use": "health.down", "from": "checks"})
	if err != nil {
		t.Fatal(err)
	}
	queue := poll(t)[1]
	if _, cands, _ := p.Process(context.Background(), queue, nil); len(cands) != 0 {
		t.Fatalf("after one failing poll: %d candidates, want 0", len(cands))
	}
	_, cands, err := p.Process(context.Background(), queue, nil)
	if err != nil || len(cands) != 1 {
		t.Fatalf("after two failing polls: %d candidates (%v), want 1", len(cands), err)
	}
	tmpl, ok := r.Template(cands[0].Template)
	if !ok {
		t.Fatalf("template %q isn't registered", cands[0].Template)
	}
	lines, err := tmpl.Render(cands[0], nil)
	if err != nil || len(lines) != 1 || lines[0] != "api queue down, 2 polls" {
		t.Errorf("lines %q (%v), want [api queue down, 2 polls]", lines, err)
	}
}

// A processor test (seam S1-3): "in a row" means a passing poll starts the
// count again, so fail, pass, fail shows nothing, and one more fail shows
// "2 polls". The passing signal is the queue's, hand-built with ok true.
func TestDownCountsOnlyPollsInARow(t *testing.T) {
	r := registry()
	newDown, _ := r.Processor("health.down")
	p, err := newDown(kit.Params{"use": "health.down", "from": "checks"})
	if err != nil {
		t.Fatal(err)
	}
	failing := poll(t)[1]
	passing := failing
	passing.Facts = map[string]any{"service": "api", "name": "queue", "ok": true, "latency_ms": int64(9)}
	passing.Text = ""

	for i, s := range []kit.Signal{failing, passing, failing} {
		if _, cands, _ := p.Process(context.Background(), s, nil); len(cands) != 0 {
			t.Fatalf("signal %d of fail, pass, fail: %d candidates, want 0", i+1, len(cands))
		}
	}
	_, cands, err := p.Process(context.Background(), failing, nil)
	if err != nil || len(cands) != 1 {
		t.Fatalf("after the second fail in a row: %d candidates (%v), want 1", len(cands), err)
	}
	tmpl, _ := r.Template(cands[0].Template)
	if lines, err := tmpl.Render(cands[0], nil); err != nil || len(lines) != 1 || lines[0] != "api queue down, 2 polls" {
		t.Errorf("lines %q (%v), want [api queue down, 2 polls]", lines, err)
	}
}

// A tool test: ask's checks tool reads the service the app's source names,
// with GETs only, and gives the report as JSON. The expected JSON is the
// fixture's, written by hand, with the empty error the db check decodes to.
func TestChecksToolOnlyReads(t *testing.T) {
	r := registry()
	srv := fixtures(t)
	newChecks(t, r, srv.URL)
	tool, ok := r.Tool("health.checks")
	if !ok {
		t.Fatal("no tool health.checks registered")
	}
	out, err := tool.Call(context.Background(), []byte(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"service":"api","checks":[{"name":"db","ok":true,"latency_ms":12,"error":""},{"name":"queue","ok":false,"latency_ms":0,"error":"connection refused"}]}`
	if string(out) != want {
		t.Errorf("checks gave %s, want %s", out, want)
	}
	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Method != http.MethodGet || reqs[0].Path != "/health" {
		t.Errorf("requests %+v, want one GET /health", reqs)
	}
}
