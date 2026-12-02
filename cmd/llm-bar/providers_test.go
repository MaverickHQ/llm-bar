package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fakellm"
)

// mmKey is a stand-in MiniMax key, for the secrets file only.
const mmKey = "mm-test-key-not-real-0123456789"

// providerApp is serveApp with ask on a MiniMax-like provider whose key is
// in secrets.toml (R8.8, ADR 0007).
const providerApp = serveApp + `
[llm.providers.minimax]
base_url   = "http://127.0.0.1:9/anthropic"
key        = "secret:minimax_api_key"
structured = "tool"
effort     = false

[ops.ask]
provider = "minimax"
model    = "MiniMax-M3"

[prices]
"MiniMax-M3" = { input = 0.30, output = 1.20 }
`

// writeSecrets writes home's secrets.toml, mode 0600.
func writeSecrets(t *testing.T, home, data string) {
	t.Helper()
	dir := filepath.Join(home, ".config", "llm-bar")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "secrets.toml"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
}

// fakeMessages is a fake Messages API on 127.0.0.1 that answers every call
// with testdata/anthropic/triage.json's body and keeps each request's body.
// As the real API does, it answers 400 to a schema the API doesn't take
// (fakellm.RefuseSchema, task 17.2b), and it fails a call its answer would
// break the schema's pattern for (fakellm.RefusePattern, task 17.2e).
type fakeMessages struct {
	srv *httptest.Server
	mu  sync.Mutex
	got []string
}

func newFakeMessages(t *testing.T) *fakeMessages {
	t.Helper()
	data, err := os.ReadFile("../../testdata/anthropic/triage.json")
	if err != nil {
		t.Fatal(err)
	}
	var fx struct {
		Body json.RawMessage `json:"body"`
	}
	if err := json.Unmarshal(data, &fx); err != nil {
		t.Fatal(err)
	}
	f := &fakeMessages{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.got = append(f.got, string(b))
		f.mu.Unlock()
		if fakellm.RefuseSchema(w, b) || fakellm.RefusePattern(w, b, fx.Body) {
			return
		}
		w.Header().Set("content-type", "application/json")
		w.Write(fx.Body)
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeMessages) requests() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.got...)
}

// TestCheckLiveProbesProviders (S1-1, R8.8, ADR 0007): check --live makes
// one content-free call to each provider the app's ops use, and says how
// each went: two ops on one provider are one call, and a provider no op
// uses gets none. The call holds nothing of the app: no profile, no
// sources' text, no op's prompt.
func TestCheckLiveProbesProviders(t *testing.T) {
	shortHome(t)
	claude, minimax, unused := newFakeMessages(t), newFakeMessages(t), newFakeMessages(t)
	t.Setenv("LLMBAR_TEST_CLAUDE_KEY", "claude-test-key-not-real")
	app := writeApp(t, serveApp+`
[llm.providers.claude]
base_url = "`+claude.srv.URL+`"
key      = "env:LLMBAR_TEST_CLAUDE_KEY"

[llm.providers.minimax]
base_url   = "`+minimax.srv.URL+`"
key        = "env:LLMBAR_TEST_CLAUDE_KEY"
structured = "tool"
effort     = false

[llm.providers.spare]
base_url = "`+unused.srv.URL+`"

[ops.triage]
provider = "minimax"
model    = "MiniMax-M3"

[ops.ask]
provider = "minimax"
model    = "MiniMax-M3"

[ops.brief]
model = "claude-sonnet-5-5"
at    = "07:35"

[prices]
"MiniMax-M3"        = { input = 0.30, output = 1.20 }
"claude-sonnet-5-5" = { input = 2.00, output = 10.00 }
`)
	out, errOut, code := llmBar(t, "check", "-c", app, "--live")
	if code != 0 {
		t.Fatalf("check --live: exit %d, stdout %q, stderr %q; want 0", code, out, errOut)
	}
	for name, f := range map[string]*fakeMessages{"claude": claude, "minimax": minimax} {
		reqs := f.requests()
		if len(reqs) != 1 {
			t.Errorf("%s got %d calls; want 1", name, len(reqs))
			continue
		}
		if strings.Contains(reqs[0], "Europe/London") || strings.Contains(reqs[0], "triage") || strings.Contains(reqs[0], "system") {
			t.Errorf("%s's call holds something of the app: %s", name, reqs[0])
		}
		if !strings.Contains(out, name) {
			t.Errorf("check --live doesn't report %s:\n%s", name, out)
		}
	}
	if n := len(unused.requests()); n != 0 {
		t.Errorf("a provider no op uses got %d calls; want none", n)
	}
}

// TestProviderKeyNeverShown (S1-1, R8.8, R2.10): with the provider's key in
// secrets.toml, check, serve's log and status --json never show it. Without
// it, check exits 1 naming the provider and where its key was expected.
func TestProviderKeyNeverShown(t *testing.T) {
	home := shortHome(t)
	app := writeApp(t, providerApp)
	writeSecrets(t, home, "[llm]\nminimax_api_key = \""+mmKey+"\"\n")

	out, errOut, code := llmBar(t, "check", "-c", app)
	if code != 0 || strings.Contains(out+errOut, mmKey) {
		t.Errorf("check: exit %d, output %q; want 0, and never the key", code, out+errOut)
	}
	s := startServe(t, "-c", app)
	status, _, code := llmBar(t, "status", "--json")
	s.stop(t)
	if code != 0 || strings.Contains(status, mmKey) || strings.Contains(s.stderr.String(), mmKey) {
		t.Errorf("status --json (exit %d) or serve's log holds the key:\n%s\n%s", code, status, s.stderr)
	}

	writeSecrets(t, home, "[tfl]\napp_key = \"tfl-test-key-not-real\"\n")
	out, errOut, code = llmBar(t, "check", "-c", app)
	if code != 1 || !strings.Contains(out, "llm.providers.minimax.key") || !strings.Contains(out, "minimax_api_key") || !strings.Contains(out, "[llm]") {
		t.Errorf("check with no key: exit %d, stdout %q, stderr %q; want exit 1 naming llm.providers.minimax.key and where: minimax_api_key in [llm]", code, out, errOut)
	}
}
