package gate_test

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fakellm"
)

// fakeAPI is a fake Messages API on 127.0.0.1. It answers a call that
// offers tools (ask's) with testdata/anthropic/ask_answer.json, and any
// other (triage's) with triage.json, and keeps each call's credentials. As
// the real API does, it answers 400 to a schema the API doesn't take
// (fakellm.RefuseSchema, task 17.2b), and it fails a call its answer would
// break the schema's pattern for (fakellm.RefusePattern, task 17.2e).
type fakeAPI struct {
	srv   *httptest.Server
	mu    sync.Mutex
	calls []apiCall
}

type apiCall struct {
	key, auth string
	tools     bool
	system    string // the request's system prompt, as its JSON
}

// newFakeAPI is the fake Messages API. With askText "", ask's answer is
// ask_answer.json's; otherwise it's that message with askText as its one
// text block, the op's JSON output.
func newFakeAPI(t *testing.T, askText string) *fakeAPI {
	t.Helper()
	answers := map[bool][]byte{}
	for tools, name := range map[bool]string{false: "triage.json", true: "ask_answer.json"} {
		data, err := os.ReadFile(filepath.Join("..", "..", "testdata", "anthropic", name))
		if err != nil {
			t.Fatal(err)
		}
		var fixture struct { // testdata/anthropic/README.md: status, headers and body
			Body json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(data, &fixture); err != nil || len(fixture.Body) == 0 {
			t.Fatalf("%s: no body (%v)", name, err)
		}
		answers[tools] = fixture.Body
	}
	if askText != "" {
		var msg map[string]any
		if err := json.Unmarshal(answers[true], &msg); err != nil {
			t.Fatal(err)
		}
		msg["content"] = []any{map[string]any{"type": "text", "text": askText}}
		body, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		answers[true] = body
	}
	f := &fakeAPI{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		tools := strings.Contains(string(body), `"tools"`)
		var req struct {
			System json.RawMessage `json:"system"`
		}
		_ = json.Unmarshal(body, &req)
		f.mu.Lock()
		f.calls = append(f.calls, apiCall{key: r.Header.Get("X-Api-Key"), auth: r.Header.Get("Authorization"), tools: tools, system: string(req.System)})
		f.mu.Unlock()
		if fakellm.RefuseSchema(w, body) || fakellm.RefusePattern(w, body, answers[tools]) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(answers[tools])
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) seen() []apiCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]apiCall(nil), f.calls...)
}

// runGates runs the gates that match run (a -test.run pattern) as a process,
// this test binary with LLMBAR_LIVE=1, against api through the SDK's
// ANTHROPIC_BASE_URL, with extra in its environment. A dead proxy stands in
// front of every other host, so nothing can reach a real API (R13.1). It
// gives their output, and the error of a gate that failed.
func runGates(t *testing.T, api *fakeAPI, run string, extra ...string) ([]byte, error) {
	t.Helper()
	env := []string{
		"LLMBAR_LIVE=1",
		"ANTHROPIC_BASE_URL=" + api.srv.URL,
		"HTTPS_PROXY=http://127.0.0.1:1", "HTTP_PROXY=http://127.0.0.1:1", "NO_PROXY=",
	}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case strings.HasPrefix(name, "ANTHROPIC_"), strings.HasPrefix(name, "LLMBAR_"),
			name == "HOME", strings.HasSuffix(strings.ToUpper(name), "_PROXY"):
			continue
		}
		env = append(env, kv)
	}
	env = append(env, extra...)
	cmd := exec.CommandContext(t.Context(), os.Args[0],
		"-test.run="+run, "-test.v", "-test.count=1", "-test.timeout=5m")
	cmd.Env = env
	return cmd.CombinedOutput()
}

// TestGateKeyFromSecrets (S1-7, offline; task 17.3, 17.2's choice): with
// ANTHROPIC_API_KEY and ANTHROPIC_AUTH_TOKEN unset, both gates take the key
// from the [llm] table's anthropic_api_key of the owner's secrets file. They
// find the file under the real home, before they set their temp HOME
// (R13.2), or at LLMBAR_SECRETS if it's set. The key goes only to the
// client: every call carries it, and the gates' output never holds it.
//
// The gates run as a process, this test binary with LLMBAR_LIVE=1, against
// a fake Messages API on 127.0.0.1 through the SDK's ANTHROPIC_BASE_URL. A
// dead proxy stands in front of every other host, so nothing here can reach
// a real API (R13.1).
func TestGateKeyFromSecrets(t *testing.T) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		t.Fatal(err)
	}
	key := "sk-ant-test-" + hex.EncodeToString(b[:])
	secrets := "[llm]\nanthropic_api_key = \"" + key + "\"\n"

	for _, tc := range []struct {
		name string
		// place writes the secrets file and gives the gates' environment.
		place func(t *testing.T) []string
	}{
		{"under the real home", func(t *testing.T) []string {
			home := t.TempDir()
			dir := filepath.Join(home, ".config", "llm-bar")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "secrets.toml"), []byte(secrets), 0o600); err != nil {
				t.Fatal(err)
			}
			return []string{"HOME=" + home}
		}},
		{"at LLMBAR_SECRETS", func(t *testing.T) []string {
			path := filepath.Join(t.TempDir(), "elsewhere.toml")
			if err := os.WriteFile(path, []byte(secrets), 0o600); err != nil {
				t.Fatal(err)
			}
			return []string{"HOME=" + t.TempDir(), "LLMBAR_SECRETS=" + path}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := newFakeAPI(t, "")
			out, err := runGates(t, api, "^(TestTriageGate|TestAskLatency)$", tc.place(t)...)
			shown := strings.ReplaceAll(string(out), key, "[the key]")
			t.Logf("the gates against the fake API (%v); the end of their output, with the key masked:\n%s", err, shown[max(0, len(shown)-1500):])

			if strings.Contains(string(out), key) {
				t.Errorf("the gates' output holds the key")
			}
			for _, gate := range []string{"TestTriageGate", "TestAskLatency"} {
				if !strings.Contains(string(out), "=== RUN   "+gate) {
					t.Errorf("%s didn't run", gate)
				}
			}
			calls := api.seen()
			var triage, ask int
			for i, c := range calls {
				if c.key != key || c.auth != "" {
					t.Errorf("call %d carried x-api-key %t and an Authorization header %t; want the secret's key, and no Authorization", i, c.key == key, c.auth != "")
					break
				}
				if c.tools {
					ask++
				} else {
					triage++
				}
			}
			if triage == 0 || ask == 0 {
				t.Errorf("the fake API got %d triage calls and %d ask calls; want both gates to call it with the secret's key", triage, ask)
			}
		})
	}
}
