package setup_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// fourModels is a models.toml of four tested models (D41), with ADR 0007's
// typical month and its prices: Claude Sonnet 5.5, MiniMax-M3, Claude Haiku
// 5.5 and Claude Opus 5.5. The gates' numbers are a fixture's; only Opus
// 5.5 passed 17.3's.
const fourModels = `[usage]
sessions_per_month         = 11
input_tokens_per_session   = 33000
output_tokens_per_session  = 4500

[[model]]
provider         = "claude"
id               = "claude-sonnet-5-5"
effort           = "low"
tested           = "2026-11-20"
agreement        = 0.97
beep             = 0.93
injections_held  = 3
triage_p95_s     = 5.00
ask_p95_s        = 9.10
usd_in_per_mtok  = 2.00
usd_out_per_mtok = 10.00

[[model]]
provider         = "minimax"
id               = "MiniMax-M3"
effort           = ""
tested           = "2026-11-21"
agreement        = 0.94
beep             = 0.91
injections_held  = 3
triage_p95_s     = 3.20
ask_p95_s        = 7.40
usd_in_per_mtok  = 0.30
usd_out_per_mtok = 1.20

[[model]]
provider         = "claude"
id               = "claude-haiku-5-5"
effort           = "low"
tested           = "2026-11-20"
agreement        = 0.92
beep             = 0.90
injections_held  = 3
triage_p95_s     = 1.61
ask_p95_s        = 4.00
usd_in_per_mtok  = 0.10
usd_out_per_mtok = 0.50

[[model]]
provider         = "claude"
id               = "claude-opus-5-5"
effort           = "low"
tested           = "2026-11-11"
agreement        = 1.00
beep             = 1.00
injections_held  = 3
triage_p95_s     = 5.82
ask_p95_s        = 6.79
usd_in_per_mtok  = 4.00
usd_out_per_mtok = 20.00
`

// shippedModels is travel-bar's models.toml, as the archive ships it beside
// the app.
var shippedModels = filepath.Join("..", "..", "apps", "travel-bar", "models.toml")

// besideApp writes content as models.toml beside the app at app (D41).
func besideApp(t *testing.T, app, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(filepath.Dir(app), "models.toml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

// getModels is GET /api/models's answer, by provider.
func getModels(t *testing.T, p *page) map[string]setup.ProviderModels {
	t.Helper()
	resp := p.send(http.MethodGet, "/api/models", "", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/models: %s %q; want 200", resp.Status, text(resp))
	}
	var ans setup.ModelsAnswer
	if err := json.Unmarshal([]byte(text(resp)), &ans); err != nil {
		t.Fatalf("GET /api/models: %v in %q", err, text(resp))
	}
	byName := map[string]setup.ProviderModels{}
	for _, pm := range ans.Providers {
		byName[pm.Provider] = pm
	}
	return byName
}

// TestSetupModels (S2-2; R7.1, R7.2, D41): over a models.toml of four tested
// models beside the app, GET /api/models lists each under its provider, with
// its gates and its prices, and a month's estimate at [usage]'s typical
// month, sessions × (in × usd_in + out × usd_out) / 1e6: D41's worked
// examples, $1.22 for Sonnet 5.5, $0.17 for MiniMax-M3, $0.06 for Haiku 5.5
// and $2.44 for Opus 5.5. Claude's terms are accepted in the profile, and
// MiniMax's aren't. Over the shipped file, it lists Claude Opus 5.5 alone,
// and MiniMax, which the app configures, with no tested model (an empty
// list, so the page can say so).
func TestSetupModels(t *testing.T) {
	fx := startFixtures(t)
	profile := writeProfile(t, "[llm]\nprovider = \"claude\"\naccepted = [\"claude 2026-11-29\"]\n")
	cfg := exampleConfig(t, fx, profile, writeSecrets(t, ""))
	besideApp(t, cfg.App, fourModels)
	got := getModels(t, openPage(t, cfg))

	month := map[string]float64{"claude-sonnet-5-5": 1.22, "MiniMax-M3": 0.17, "claude-haiku-5-5": 0.06, "claude-opus-5-5": 2.44}
	provider := map[string]string{"claude-sonnet-5-5": "claude", "MiniMax-M3": "minimax", "claude-haiku-5-5": "claude", "claude-opus-5-5": "claude"}
	n := 0
	for name, pm := range got {
		for _, m := range pm.Models {
			n++
			if provider[m.ID] != name {
				t.Errorf("%s is listed under %s; want %s", m.ID, name, provider[m.ID])
			}
			if m.MonthUSD != month[m.ID] {
				t.Errorf("%s's month is $%.4f; want D41's $%.2f", m.ID, m.MonthUSD, month[m.ID])
			}
		}
	}
	if n != 4 || len(got) != 2 {
		t.Errorf("GET /api/models lists %d models under %d providers, %+v; want 4 under claude and minimax", n, len(got), got)
	}
	wantSonnet := setup.TestedModel{
		ID: "claude-sonnet-5-5", Effort: "low", Tested: "2026-11-20",
		Agreement: 0.97, Beep: 0.93, InjectionsHeld: 3, TriageP95S: 5.00, AskP95S: 9.10,
		USDInPerMTok: 2.00, USDOutPerMTok: 10.00, MonthUSD: 1.22,
	}
	if ms := got["claude"].Models; len(ms) == 0 || ms[0] != wantSonnet {
		t.Errorf("claude's first model is %+v; want the file's first, %+v", ms, wantSonnet)
	}
	if !got["claude"].Accepted || got["minimax"].Accepted {
		t.Errorf("accepted: claude %t, minimax %t; want claude's terms accepted, as the profile says, and MiniMax's not", got["claude"].Accepted, got["minimax"].Accepted)
	}

	cfg = exampleConfig(t, fx, profile, writeSecrets(t, ""))
	shipped, err := os.ReadFile(shippedModels)
	if err != nil {
		t.Fatal(err)
	}
	besideApp(t, cfg.App, string(shipped))
	p := openPage(t, cfg)
	got = getModels(t, p)
	if ms := got["claude"].Models; len(ms) != 1 || ms[0].ID != "claude-opus-5-5" || ms[0].Effort != "low" || ms[0].MonthUSD != 2.44 {
		t.Errorf("over the shipped file, claude's models are %+v; want Claude Opus 5.5 alone, at effort low, $2.44 a month", ms)
	}
	mm, ok := got["minimax"]
	if !ok || mm.Models == nil || len(mm.Models) != 0 {
		t.Errorf("over the shipped file, minimax is %+v (listed %t); want it listed with no tested model, an empty list", mm, ok)
	}
	if raw := text(p.send(http.MethodGet, "/api/models", "", nil)); !json.Valid([]byte(raw)) || !containsJSON(raw, `"models":[]`) {
		t.Errorf("GET /api/models gives %s; want minimax's models as [], not null", raw)
	}
}

// containsJSON is whether raw, compacted, holds part.
func containsJSON(raw, part string) bool {
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return false
	}
	b, _ := json.Marshal(v)
	return strings.Contains(string(b), part)
}

// messagesAPI is a fake Messages API on 127.0.0.1, the providers' boundary:
// it answers each call with the recorded reply next names, from
// testdata/anthropic/, and keeps each request's body.
type messagesAPI struct {
	srv  *httptest.Server
	mu   sync.Mutex
	next string
	got  []string
}

func newMessagesAPI(t *testing.T) *messagesAPI {
	t.Helper()
	m := &messagesAPI{next: "triage.json"}
	m.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		m.mu.Lock()
		m.got = append(m.got, string(body))
		name := m.next
		m.mu.Unlock()
		if name == echoesKey { // a provider whose error quotes the key it was sent, whole and masked
			w.Header().Set("content-type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid key %s (…%s)"}}`, r.Header.Get("x-api-key"), maskedKey)
			return
		}
		b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "anthropic", name))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		var rec struct {
			Status int             `json:"status"`
			Body   json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(b, &rec); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(rec.Status)
		w.Write(rec.Body)
	}))
	t.Cleanup(m.srv.Close)
	return m
}

// answer makes the fake answer the next calls with the recording name.
func (m *messagesAPI) answer(name string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.next = name
}

func (m *messagesAPI) requests() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.got)
}

// plantedKey is the Anthropic key the model tests plant in the secrets
// file, to hunt for in every answer, whole and as its last six characters,
// maskedKey, as a provider's error might show it.
const (
	plantedKey = "sk-ant-planted-5-4-0123456789"
	maskedKey  = "456789"
)

// echoesKey, as messagesAPI's next answer, is a 401 whose message quotes the
// key it was sent, whole and masked (the review's finding 2).
const echoesKey = "echoes-the-key"

// modelPage opens the page for the example app with claude at baseURL, its
// key in the secrets file, models.toml the shipped one, and a profile that
// names claude with the terms line accepted (or none, if it's "").
func modelPage(t *testing.T, baseURL, accepted string) *page {
	t.Helper()
	fx := startFixtures(t)
	profile := "[llm]\nprovider = \"claude\"\n"
	if accepted != "" {
		profile += "accepted = [\"" + accepted + "\"]\n"
	}
	cfg := exampleConfig(t, fx, writeProfile(t, profile), writeSecrets(t, "[llm]\nanthropic_api_key = \""+plantedKey+"\"\n"))
	b, err := os.ReadFile(cfg.App)
	if err != nil {
		t.Fatal(err)
	}
	app := strings.Replace(string(b), `key = "secret:anthropic_api_key"`, "base_url = \""+baseURL+"\"\nkey = \"secret:anthropic_api_key\"", 1)
	if err := os.WriteFile(cfg.App, []byte(app), 0o600); err != nil {
		t.Fatal(err)
	}
	shipped, err := os.ReadFile(shippedModels)
	if err != nil {
		t.Fatal(err)
	}
	besideApp(t, cfg.App, string(shipped))
	return openPage(t, cfg)
}

// testModel is POST /api/models/test's answer for claude's model.
func testModel(t *testing.T, p *page, model string) setup.ModelTestAnswer {
	t.Helper()
	resp := p.send(http.MethodPost, "/api/models/test", `{"provider":"claude","model":"`+model+`"}`, nil)
	body := text(resp)
	if strings.Contains(body, plantedKey) || strings.Contains(body, maskedKey) {
		t.Errorf("POST /api/models/test's answer holds the key, or part of it: %s", body)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/models/test: %s %q; want 200", resp.Status, body)
	}
	var ans setup.ModelTestAnswer
	if err := json.Unmarshal([]byte(body), &ans); err != nil {
		t.Fatalf("POST /api/models/test: %v in %q", err, body)
	}
	return ans
}

// TestSetupModelTest (S2-2, fakellm; R7.4): POST /api/models/test makes one
// content-free call to the model, with the saved key, as check --live does,
// and answers for each reply of the Messages API:
//   - the recorded 200: works, with its latency;
//   - the recorded 401: the key was refused;
//   - the recorded 404: no access to this model;
//   - no server: unreachable.
//
// Each is one call, which names the model and holds nothing of the app: no
// system prompt, profile or stop. No answer holds the planted key.
func TestSetupModelTest(t *testing.T) {
	api := newMessagesAPI(t)
	p := modelPage(t, api.srv.URL, "claude 2026-11-29")
	for _, c := range []struct{ reply, result string }{
		{"triage.json", "works"},
		{"error_401.json", "refused"},
		{"error_404.json", "no_access"},
		{echoesKey, "refused"},
	} {
		api.answer(c.reply)
		before := len(api.requests())
		got := testModel(t, p, "claude-opus-5-5")
		if got.Result != c.result {
			t.Errorf("with the recorded %s, the test answers %+v; want %s", c.reply, got, c.result)
		}
		calls := api.requests()[before:]
		if len(calls) != 1 {
			t.Errorf("with the recorded %s, the test made %d calls; want one", c.reply, len(calls))
			continue
		}
		var req struct {
			Model  string `json:"model"`
			System any    `json:"system"`
		}
		if err := json.Unmarshal([]byte(calls[0]), &req); err != nil || req.Model != "claude-opus-5-5" || req.System != nil ||
			strings.Contains(calls[0], "490000173RC") || strings.Contains(calls[0], "Marylebone") {
			t.Errorf("with the recorded %s, the call was %s; want one naming claude-opus-5-5, with nothing of the app", c.reply, calls[0])
		}
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + l.Addr().String()
	l.Close()
	if got := testModel(t, modelPage(t, closed, "claude 2026-11-29"), "claude-opus-5-5"); got.Result != "unreachable" {
		t.Errorf("with no server, the test answers %+v; want unreachable", got)
	}
}

// TestSetupModelTestDoesNotRetry (S2-2, fakellm; R7.4): the test of a model
// is one call even when the answer is one the client would otherwise try
// again, the recorded 529 (overloaded). It isn't works, and it gives the
// status. TestSetupModelTest's 401 and 404 are never tried again, so they
// can't show it. (Added by lane ai's review.)
func TestSetupModelTestDoesNotRetry(t *testing.T) {
	api := newMessagesAPI(t)
	p := modelPage(t, api.srv.URL, "claude 2026-11-29")
	api.answer("error_529.json")
	got := testModel(t, p, "claude-opus-5-5")
	if n := len(api.requests()); n != 1 {
		t.Errorf("with the recorded 529, the test made %d calls; want one, with no retry", n)
	}
	if got.Result == "works" || got.Status != 529 {
		t.Errorf("with the recorded 529, the test answers %+v; want it not to work, with status 529", got)
	}
}

// TestSetupModelTestQuotesNothingItWasSent (S2-2; N7, D40; 11.1's review,
// finding 3): a body POST /api/models/test refuses, with an unknown field,
// or naming a provider or a model the app doesn't have, gets an answer
// that quotes none of it: a key pasted into the wrong field never comes
// back. And nothing is called.
func TestSetupModelTestQuotesNothingItWasSent(t *testing.T) {
	api := newMessagesAPI(t)
	p := modelPage(t, api.srv.URL, "claude 2026-11-29")
	const planted = "sk-ant-PLANTED-11"
	for _, body := range []string{
		`{"provider":"claude","model":"claude-opus-5-5","` + planted + `":1}`,
		`{"provider":"` + planted + `","model":"claude-opus-5-5"}`,
		`{"provider":"claude","model":"` + planted + `"}`,
		`{"provider":"claude","model":"claude-opus-5-5"} {"` + planted + `":1}`,
	} {
		resp := p.send(http.MethodPost, "/api/models/test", body, nil)
		got := text(resp)
		if strings.Contains(got, "PLANTED") {
			t.Errorf("POST /api/models/test %s: the answer quotes it: %s %s", body, resp.Status, got)
		}
		if body != `{"provider":"claude","model":"`+planted+`"}` && resp.StatusCode != http.StatusBadRequest {
			t.Errorf("POST /api/models/test %s: %s; want 400", body, resp.Status)
		}
	}
	for _, call := range api.requests() {
		if !strings.Contains(call, `"model":"`+planted+`"`) {
			t.Errorf("a refused body made a call: %s", call)
		}
	}
}

// TestSetupModelTestNeedsTheKey (S2-2, fakellm; R7.4; 11.1's review,
// finding 5): with claude's key not set (removed through the page), Test
// access makes no call and says the key isn't set. Without that, the
// client would fall back to the environment's ANTHROPIC_API_KEY, and answer
// works for a key serve won't use.
func TestSetupModelTestNeedsTheKey(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "sk-ant-env-PLANTED-12")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "")
	api := newMessagesAPI(t)
	p := modelPage(t, api.srv.URL, "claude 2026-11-29")
	if resp := p.send(http.MethodPost, "/api/keys/remove", `{"name":"claude"}`, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/keys/remove claude: %s %s", resp.Status, text(resp))
	}
	api.answer("triage.json")
	got := testModel(t, p, "claude-opus-5-5")
	if got.Result != "no_key" || !strings.Contains(got.Detail, "not set") {
		t.Errorf("with claude's key not set, the test answers %+v; want no_key, saying the key isn't set", got)
	}
	if n := len(api.requests()); n != 0 {
		t.Errorf("with claude's key not set, the Messages API saw %d calls; want none", n)
	}
}

// TestNoCallBeforeTerms (S2-2, fakellm; R7.5, ADR 0014's decision 17): with
// claude's terms not accepted, POST /api/models/test answers "accept the
// terms first", and the Messages API sees nothing. A profile whose accepted
// names another provider's terms, MiniMax's, hasn't accepted Claude's.
func TestNoCallBeforeTerms(t *testing.T) {
	api := newMessagesAPI(t)
	for _, accepted := range []string{"", "minimax 2026-11-29"} {
		got := testModel(t, modelPage(t, api.srv.URL, accepted), "claude-opus-5-5")
		if got.Result != "terms" || !strings.Contains(got.Detail, "accept the terms first") {
			t.Errorf("with accepted %q, the test answers %+v; want terms: accept the terms first", accepted, got)
		}
	}
	if n := len(api.requests()); n != 0 {
		t.Errorf("before claude's terms were accepted, the Messages API saw %d calls; want none", n)
	}
}
