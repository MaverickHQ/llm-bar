package main

import (
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// TestServeNeverShowsTheKey (S1-1; R2.10, D14, the checkpoint's K11, task
// 18.1): serve sends a pack's key from the secrets file with each fetch, as
// the TfL pack sends its app_key, but the key is nowhere in serve's log, a
// recording or status --json, even when a fetch fails with an error that
// would quote its URL. TestCheckNeverPrintsTheKey does the same for check.
func TestServeNeverShowsTheKey(t *testing.T) {
	const key = "sekrit-77c2"
	home := shortHome(t)
	writeSecrets(t, home, "[demo]\napp_key = \""+key+"\"\n")
	srv, err := fixturesrv.Start("")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	// closed is an address nothing listens on, so its fetch fails to connect.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + l.Addr().String()
	l.Close()
	app := writeApp(t, serveApp+fmt.Sprintf(`
[sources.board]
pack     = "demo.feed"
base_url = %q
path     = "/tfl/arrivals_1.json"

[sources.refused]
pack     = "demo.feed"
base_url = %q
path     = "/x"
`, srv.URL, closed))
	rec := filepath.Join(t.TempDir(), "rec")
	s := startServe(t, "-c", app, "--record", rec)

	// Once the key has gone out and the refused source's failure is in
	// status, everything that could hold the key has had the chance.
	var status string
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		sent := false
		for _, r := range srv.Requests() {
			sent = sent || strings.Contains(r.Query, "app_key="+key)
		}
		out, _, code := llmBar(t, "status", "--json")
		if sent && code == 0 && strings.Contains(out, `"error"`) {
			status = out
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("10 s on, the key sent %v, and status --json (exit %d) is %s; want the key sent and the refused source's error in status", sent, code, out)
		}
	}
	s.stop(t)

	if strings.Contains(status, key) {
		t.Errorf("status --json holds the key:\n%s", status)
	}
	if strings.Contains(s.stderr.String(), key) {
		t.Errorf("serve's log holds the key:\n%s", s.stderr)
	}
	files := 0
	err = filepath.WalkDir(rec, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if strings.Contains(string(b), key) {
			t.Errorf("the recording's %s holds the key", d.Name())
		}
		return nil
	})
	if err != nil || files == 0 {
		t.Errorf("reading the recording: %d files, %v; want its files", files, err)
	}
}
