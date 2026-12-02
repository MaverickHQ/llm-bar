package setup_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// The keys TestSetupNeverServesASecret plants: TfL's and an LLM's in the
// secrets file, and Claude's in the environment. Each is spelt in short
// parts, so that no secret scanner reads one as a key (phase 4's D72).
const (
	tflKey     = "tfl-" + "6f1c0b7e" + "9a2d4c58" + "b3e1"
	minimaxKey = "mm-" + "3d9a71c2" + "e8f04b6a" + "95d7"
	claudeKey  = "sk-" + "ant-" + "api03-" + "7c2e5a9d" + "1b8f4e60"
)

// TestSetupNeverServesASecret checks that no response, from any route in
// the API table, holds a key or the secrets file's text (S2-2, phase 2's
// R13.3), with a secrets file holding TfL's key and an LLM's, and Claude's
// key in the environment. The state says each key is set, so the page was
// given them; it never says what they are.
func TestSetupNeverServesASecret(t *testing.T) {
	secretsText := "[tfl]\napp_key = \"" + tflKey + "\"\n\n[minimax]\napi_key = \"" + minimaxKey + "\"\n"
	t.Setenv("ANTHROPIC_API_KEY", claudeKey)
	fx := startFixtures(t)
	// A search TfL fails, so its error is answered too.
	fx.Script("/StopPoint/Search/fails", fixturesrv.Reply{Status: http.StatusInternalServerError})
	cfg := exampleConfig(t, fx, writeProfile(t, "timezone = \"Europe/London\"\n"), writeSecrets(t, secretsText))
	// The success paths too (the pre-board review's W4): a serve to reload and
	// to start a session, and a preview. The real preview is the CLI's, scanned
	// in cmd/llm-bar's TestPreviewHoldsNoSecret; this one is the page's own
	// handler over a recorded board.
	cfg.Ctl = startFakeServe(t).path
	cfg.Preview = boardPreview(t)
	p := openPage(t, cfg)
	good := saveBody(t, goodDraft(t), stateHash(t, p))

	type call struct{ method, path, body string }
	calls := []call{
		{http.MethodGet, "/nothing-here", ""},
		{http.MethodGet, "/api/stops?q=fails", ""},
		{http.MethodGet, "/api/stops?q=71995", ""},
		{http.MethodPost, "/api/check", `{"draft":{"timezone":"Europe/London"}}`},
		{http.MethodPost, "/api/check", good},
		{http.MethodGet, "/api/preview?screen=board", ""},
		{http.MethodPost, "/api/session", `{"on":60}`},
		{http.MethodPost, "/api/session", `{"off":true}`},
	}
	for _, r := range apiRoutes {
		calls = append(calls, call(r))
	}
	calls = append(calls, call{http.MethodPost, "/api/save", good})
	for _, c := range calls {
		resp := p.send(c.method, c.path, c.body, &extras{within: 2500 * time.Millisecond})
		seen := text(resp)
		// The success paths must be reached, or the scan below proves nothing.
		if succeeds := c.body == good || strings.HasPrefix(c.path, "/api/preview?") || c.path == "/api/session" && c.body != `{}`; succeeds && resp.StatusCode != http.StatusOK {
			t.Errorf("%s %s: %s %.200q; want 200, a success path to scan", c.method, c.path, resp.Status, seen)
		}
		for name, values := range resp.Header {
			seen += "\n" + name + ": " + strings.Join(values, ", ")
		}
		for _, secret := range []string{tflKey, minimaxKey, claudeKey, secretsText} {
			if strings.Contains(seen, secret) {
				t.Errorf("%s %s (%s) holds a secret, %q:\n%s", c.method, c.path, resp.Status, secret, seen)
			}
		}
	}

	resp := p.send(http.MethodGet, "/api/state", "", nil)
	var state struct {
		Keys []struct {
			Pack, Key, Where string
			Set              bool
		} `json:"keys"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &state); err != nil {
		t.Fatalf("GET /api/state: %s %q: %v", resp.Status, text(resp), err)
	}
	for _, want := range []struct{ pack, key string }{{"tfl", "app_key"}, {"minimax", "api_key"}} {
		found := false
		for _, k := range state.Keys {
			if k.Pack == want.pack && k.Key == want.key {
				found = true
				if !k.Set || !strings.Contains(k.Where, "["+want.pack+"] "+want.key) {
					t.Errorf("the state's %s %s: set %v, where %q; want set, and where it belongs", want.pack, want.key, k.Set, k.Where)
				}
			}
		}
		if !found {
			t.Errorf("the state's keys are %+v; want %s's %s among them", state.Keys, want.pack, want.key)
		}
	}
}
