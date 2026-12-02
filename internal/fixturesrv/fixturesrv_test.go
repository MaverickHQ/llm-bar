package fixturesrv_test

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// get fetches path from s, and gives the response and its body.
func get(t *testing.T, s *fixturesrv.Server, path string) (*http.Response, []byte) {
	t.Helper()
	resp, err := http.Get(s.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, body
}

func fixture(t *testing.T, file string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// TestFixtureServerServesAndFails checks the fake HTTP API (design D8,
// R13.1): it listens on 127.0.0.1 only; it serves testdata/ by path; a
// scripted path gives its replies in order, the last one repeating: a 500, a
// 429 with Retry-After, a file with a Cache-Control header, a file after a
// delay; nothing outside testdata/ is served; and it records each request.
func TestFixtureServerServesAndFails(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	s, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if u, err := url.Parse(s.URL); err != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" || u.Port() == "0" {
		t.Fatalf("the server is at %q; want http://127.0.0.1:<port>", s.URL)
	}

	resp, body := get(t, s, "/tfl/countdown.json")
	if resp.StatusCode != 200 || !bytes.Equal(body, fixture(t, "tfl/countdown.json")) {
		t.Errorf("/tfl/countdown.json: %d, %d bytes; want 200 and the fixture", resp.StatusCode, len(body))
	}

	const arrivals = "/StopPoint/490000173RC/Arrivals"
	s.Script(arrivals,
		fixturesrv.Reply{Status: 500},
		fixturesrv.Reply{Status: 429, RetryAfter: "120"},
		fixturesrv.Reply{File: "tfl/arrivals_1.json", Header: http.Header{"Cache-Control": {"max-age=60"}}},
		fixturesrv.Reply{File: "tfl/arrivals_2.json", Delay: 50 * time.Millisecond},
	)
	if resp, _ := get(t, s, arrivals); resp.StatusCode != 500 {
		t.Errorf("1st scripted reply: %d; want 500", resp.StatusCode)
	}
	if resp, _ := get(t, s, arrivals); resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "120" {
		t.Errorf("2nd: %d, Retry-After %q; want 429 and 120", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	resp, body = get(t, s, arrivals+"?app_key=k")
	if resp.StatusCode != 200 || !bytes.Equal(body, fixture(t, "tfl/arrivals_1.json")) ||
		resp.Header.Get("Cache-Control") != "max-age=60" || resp.Header.Get("Content-Type") != "application/json" {
		t.Errorf("3rd: %d, %d bytes, Cache-Control %q, Content-Type %q; want arrivals_1.json, max-age=60 and JSON",
			resp.StatusCode, len(body), resp.Header.Get("Cache-Control"), resp.Header.Get("Content-Type"))
	}
	for i := 4; i <= 5; i++ {
		start := time.Now()
		resp, body = get(t, s, arrivals)
		if took := time.Since(start); resp.StatusCode != 200 || !bytes.Equal(body, fixture(t, "tfl/arrivals_2.json")) || took < 50*time.Millisecond {
			t.Errorf("reply %d: %d, %d bytes after %v; want arrivals_2.json after at least 50ms", i, resp.StatusCode, len(body), took)
		}
	}

	for _, path := range []string{"/tfl/nothing.json", "/../go.mod", "/tfl"} {
		if resp, _ := get(t, s, path); resp.StatusCode != 404 {
			t.Errorf("%s: %d; want 404", path, resp.StatusCode)
		}
	}

	want := []string{"/tfl/countdown.json", arrivals, arrivals, arrivals, arrivals, arrivals, "/tfl/nothing.json", "/../go.mod", "/tfl"}
	reqs := s.Requests()
	if len(reqs) != len(want) {
		t.Fatalf("%d requests recorded; want %d: %+v", len(reqs), len(want), reqs)
	}
	for i, path := range want {
		if reqs[i].Method != "GET" || reqs[i].Path != path {
			t.Errorf("request %d: %s %s; want GET %s", i, reqs[i].Method, reqs[i].Path, path)
		}
	}
	if reqs[3].Query != "app_key=k" || reqs[3].Header.Get("User-Agent") == "" {
		t.Errorf("request 3's query %q and User-Agent %q; want app_key=k and Go's", reqs[3].Query, reqs[3].Header.Get("User-Agent"))
	}
}

// TestFixtureServerRefusesAsTfL (checkpoint 11.2's F7 and F9): the fake
// answers two requests as the live TfL did at the checkpoint, even where a
// test scripts the path, so no test can lean on what TfL refuses:
//   - /StopPoint/{a},{b}/Arrivals, a list of stops, is 404 (F9: each stop
//     alone 200, the two together 404, 2026-11-23);
//   - /StopPoint/{ids} with more than 20 ids is 400; 20 are served (F7:
//     20 ids 200, 21 ids 400).
func TestFixtureServerRefusesAsTfL(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	s, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)

	const one, two = "/StopPoint/490000173RC/Arrivals", "/StopPoint/490000173RC,STOP-WORK/Arrivals"
	s.Script(one, fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	s.Script(two, fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	if resp, _ := get(t, s, one); resp.StatusCode != 200 {
		t.Errorf("%s: %d; want 200, one stop's arrivals", one, resp.StatusCode)
	}
	if resp, _ := get(t, s, two); resp.StatusCode != 404 {
		t.Errorf("%s: %d; want 404, as TfL answers a list of stops", two, resp.StatusCode)
	}

	ids := func(n int) string {
		var b strings.Builder
		for i := range n {
			if i > 0 {
				b.WriteByte(',')
			}
			fmt.Fprintf(&b, "STOP-%02d", i)
		}
		return "/StopPoint/" + b.String()
	}
	twenty, twentyOne := ids(20), ids(21)
	s.Script(twenty, fixturesrv.Reply{File: "tfl/stop_details.json"})
	s.Script(twentyOne, fixturesrv.Reply{File: "tfl/stop_details.json"})
	if resp, _ := get(t, s, twenty); resp.StatusCode != 200 {
		t.Errorf("/StopPoint/{20 ids}: %d; want 200", resp.StatusCode)
	}
	if resp, _ := get(t, s, twentyOne); resp.StatusCode != 400 {
		t.Errorf("/StopPoint/{21 ids}: %d; want 400, as TfL refuses more than 20", resp.StatusCode)
	}
	if n := len(s.Requests()); n != 4 {
		t.Errorf("%d requests recorded; want 4, the refused ones too", n)
	}
}
