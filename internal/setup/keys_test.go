package setup_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/internal/secrets"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// The page's keys (D40; phase 3's 3.3): written through internal/secrets,
// never read back.

// A keyStatus is one key's state as the page has it: never its value.
type keyStatus struct {
	Name     string     `json:"name"`
	For      string     `json:"for"`
	State    string     `json:"state"`
	Where    string     `json:"where"`
	SetAt    *time.Time `json:"set_at"`
	TestedAt *time.Time `json:"tested_at"`
	Result   string     `json:"result"`
	FromEnv  bool       `json:"from_env"`
}

// keyPage opens the page for the example app fetching from fx, a profile
// not written yet, as a newcomer's, and a secrets file not there yet, in a
// folder of its own; and gives the page and the secrets file's path.
func keyPage(t *testing.T, fx *fixturesrv.Server) (*page, string) {
	t.Helper()
	secrets := filepath.Join(t.TempDir(), "llm-bar", "secrets.toml")
	cfg := exampleConfig(t, fx, filepath.Join(t.TempDir(), "travel-bar.toml"), secrets)
	return openPage(t, cfg), secrets
}

// keyCall sends a POST of body to path, from the page, and decodes a 200's
// answer into out; it gives the response.
func keyCall(t *testing.T, p *page, path, body string, out any) *http.Response {
	t.Helper()
	resp := p.send(http.MethodPost, path, body, nil)
	if resp.StatusCode == http.StatusOK && out != nil {
		if err := json.Unmarshal([]byte(text(resp)), out); err != nil {
			t.Fatalf("POST %s: %s %q: %v", path, resp.Status, text(resp), err)
		}
	}
	return resp
}

// keysNow is GET /api/keys's keys, by name.
func keysNow(t *testing.T, p *page) map[string]keyStatus {
	t.Helper()
	resp := p.send(http.MethodGet, "/api/keys", "", nil)
	var ans struct {
		Keys []keyStatus `json:"keys"`
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/keys: %s %q", resp.Status, text(resp))
	}
	if err := json.Unmarshal([]byte(text(resp)), &ans); err != nil {
		t.Fatalf("GET /api/keys: %q: %v", text(resp), err)
	}
	by := map[string]keyStatus{}
	for _, k := range ans.Keys {
		by[k.Name] = k
	}
	return by
}

// keyLoaded is the secrets file at path as the config's own loader reads
// it, as serve does; a test never reads its bytes (phase 3's rule).
func keyLoaded(t *testing.T, path string) config.Secrets {
	t.Helper()
	a, problems := config.Load(filepath.Join("..", "..", "apps", "travel-bar", "llm-bar.toml"), "", path)
	for _, p := range problems {
		if p.File == path {
			t.Fatalf("the secrets file: %s", p.What)
		}
	}
	return a.Secrets
}

// setTfLKey sets TfL's key in the secrets file at path, as `llm-bar key
// set tfl` does, through the same writer.
func setTfLKey(path, value string) error { return secrets.Set(path, secrets.TfL, value) }

// keyHidden fails the test if text holds the planted key or the mark of
// one (N7).
func keyHidden(t *testing.T, what, text, planted string) {
	t.Helper()
	for _, part := range []string{planted, "PLANTED"} {
		if strings.Contains(text, part) {
			t.Errorf("%s holds %q: %s", what, part, text)
		}
	}
}

// TestSetupKeySet (S2-2): POST /api/keys/set with TfL's key answers its
// state, set, where it's kept and when, never the key; and the config's
// loader reads the key back at [tfl] app_key, in a file at 0600 (D40,
// R6.2, R6.3).
func TestSetupKeySet(t *testing.T) {
	const planted = "tfl-PLANTED-2"
	p, secrets := keyPage(t, startFixtures(t))
	before := time.Now().Add(-time.Second)
	var got keyStatus
	resp := keyCall(t, p, "/api/keys/set", `{"name":"tfl","value":"`+planted+`"}`, &got)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/keys/set: %s %q; want 200", resp.Status, text(resp))
	}
	keyHidden(t, "the answer", text(resp), planted)
	if got.Name != "tfl" || got.State != "set" || !strings.Contains(got.Where, "[tfl] app_key") || !strings.Contains(got.Where, "secrets.toml") {
		t.Errorf("the answer is %+v; want tfl set, at [tfl] app_key in the secrets file", got)
	}
	if got.SetAt == nil || got.SetAt.Before(before) || got.SetAt.After(time.Now().Add(time.Second)) {
		t.Errorf("the answer's set_at is %v; want about now", got.SetAt)
	}
	if k := keyLoaded(t, secrets)["tfl"]["app_key"]; k != planted {
		t.Errorf("the loader's [tfl] app_key is %d characters; want the planted key", len(k))
	}
	if info, err := os.Stat(secrets); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the secrets file: %v; want mode 0600", err)
	}
	if k := keysNow(t, p)["tfl"]; k.State != "set" || k.SetAt == nil {
		t.Errorf("GET /api/keys's tfl is %+v; want set, with set_at", k)
	}
}

// TestSetupKeyTest (S2-2, fixturesrv): POST /api/keys/test with TfL's key
// makes one stop search, with the key. TfL's 200 answers works, its
// recorded 401 refused, with the status, and no server unreachable (R6.4).
func TestSetupKeyTest(t *testing.T) {
	const planted = "tfl-PLANTED-3"
	fx := startFixtures(t)
	search := "/StopPoint/Search/" + setup.TfLTestQuery
	p, _ := keyPage(t, fx)
	if resp := keyCall(t, p, "/api/keys/set", `{"name":"tfl","value":"`+planted+`"}`, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/keys/set: %s %q", resp.Status, text(resp))
	}
	searches := func() []fixturesrv.Request {
		var rs []fixturesrv.Request
		for _, r := range fx.Requests() {
			if strings.HasPrefix(r.Path, "/StopPoint/Search/") {
				rs = append(rs, r)
			}
		}
		return rs
	}
	test := func(want string, status int) {
		t.Helper()
		n := len(searches())
		var got struct {
			Result string `json:"result"`
			Status int    `json:"status"`
		}
		resp := keyCall(t, p, "/api/keys/test", `{"name":"tfl"}`, &got)
		if resp.StatusCode != http.StatusOK || got.Result != want || got.Status != status {
			t.Errorf("POST /api/keys/test: %s %q; want 200, %s, status %d", resp.Status, text(resp), want, status)
		}
		keyHidden(t, "the test's answer", text(resp), planted)
		rs := searches()
		if len(rs) != n+1 {
			t.Fatalf("the test made %d stop searches; want one", len(rs)-n)
		}
		if last := rs[len(rs)-1]; last.Path != search || !strings.Contains(last.Query, "app_key="+planted) {
			t.Errorf("the test's search was %s?%s; want %s, with the key set", last.Path, last.Query, search)
		}
		if k := keysNow(t, p)["tfl"]; k.Result != want || k.TestedAt == nil {
			t.Errorf("GET /api/keys's tfl after the test is %+v; want %s, with tested_at", k, want)
		}
	}
	fx.Script(search, fixturesrv.Reply{File: "tfl/stop_search_code.json"})
	test("works", 0)
	time.Sleep(time.Second) // TfL's two searches a second (phase 2's R13.4)
	fx.Script(search, fixturesrv.Reply{File: "tfl/stop_search_401.json", Status: http.StatusUnauthorized})
	test("refused", http.StatusUnauthorized)

	gone := startFixtures(t)
	p, _ = keyPage(t, gone)
	keyCall(t, p, "/api/keys/set", `{"name":"tfl","value":"`+planted+`"}`, nil)
	gone.Close()
	var got struct {
		Result string `json:"result"`
	}
	if resp := keyCall(t, p, "/api/keys/test", `{"name":"tfl"}`, &got); resp.StatusCode != http.StatusOK || got.Result != "unreachable" {
		t.Errorf("POST /api/keys/test with no TfL: %s %q; want 200, unreachable", resp.Status, text(resp))
	}
}

// TestSetupKeyTestSaysWhatTfLAnswered (S2-2, fixturesrv; the lane's review,
// after 3.5): TfL's 403 refuses the key too, with its status; a status that
// isn't about the key, such as a 500, is unreachable, never refused or
// works, with TfL's status (KeyTestAnswer's); and a third test within a
// second is refused by the page itself, 429 with Retry-After, without
// reaching TfL (phase 2's R13.4) (R6.4).
func TestSetupKeyTestSaysWhatTfLAnswered(t *testing.T) {
	const planted = "tfl-PLANTED-60"
	fx := startFixtures(t)
	search := "/StopPoint/Search/" + setup.TfLTestQuery
	p, _ := keyPage(t, fx)
	if resp := keyCall(t, p, "/api/keys/set", `{"name":"tfl","value":"`+planted+`"}`, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/keys/set: %s %q", resp.Status, text(resp))
	}
	test := func(status int) (*http.Response, setup.KeyTestAnswer) {
		t.Helper()
		var got setup.KeyTestAnswer
		resp := keyCall(t, p, "/api/keys/test", `{"name":"tfl"}`, &got)
		keyHidden(t, "the test's answer", text(resp), planted)
		return resp, got
	}
	for _, c := range []struct {
		status int
		want   string
	}{
		{http.StatusForbidden, "refused"},
		{http.StatusInternalServerError, "unreachable"},
	} {
		fx.Script(search, fixturesrv.Reply{Status: c.status})
		if resp, got := test(c.status); resp.StatusCode != http.StatusOK || got.Result != c.want || got.Status != c.status {
			t.Errorf("POST /api/keys/test over TfL's %d: %s %q; want 200, %s, status %d", c.status, resp.Status, text(resp), c.want, c.status)
		}
		time.Sleep(time.Second) // TfL's two searches a second (phase 2's R13.4)
	}

	fx.Script(search, fixturesrv.Reply{File: "tfl/stop_search_code.json"})
	n := len(fx.Requests())
	for i := range 2 {
		if resp, got := test(0); resp.StatusCode != http.StatusOK || got.Result != "works" {
			t.Fatalf("key test %d of 2 in a second: %s %q; want 200, works", i+1, resp.Status, text(resp))
		}
	}
	resp, _ := test(0)
	if resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Errorf("a third key test in a second: %s, Retry-After %q; want 429, with Retry-After", resp.Status, resp.Header.Get("Retry-After"))
	}
	if got := len(fx.Requests()) - n; got != 2 {
		t.Errorf("three key tests in a second sent TfL %d searches; want 2", got)
	}
}

// TestSetupKeyTestWithABrokenProfile (S2-2, fixturesrv; 3.5's review,
// finding 4): with a profile that doesn't load, a key's test still sends
// the key just set, not the one before it, nor none, which TfL answers too.
func TestSetupKeyTestWithABrokenProfile(t *testing.T) {
	fx := startFixtures(t)
	fx.Script("/StopPoint/Search/"+setup.TfLTestQuery, fixturesrv.Reply{File: "tfl/stop_search_code.json"})
	secrets := filepath.Join(t.TempDir(), "llm-bar", "secrets.toml")
	cfg := exampleConfig(t, fx, writeProfile(t, "timezone = \"Europe/London\"\n[places\n"), secrets)
	if _, problems := config.Load(cfg.App, cfg.Profile, ""); len(problems) == 0 || problems[0].File != cfg.Profile {
		t.Fatalf("the broken profile loads: %v", problems)
	}
	p := openPage(t, cfg)
	for _, key := range []string{"tfl-PLANTED-70", "tfl-PLANTED-71"} {
		if resp := keyCall(t, p, "/api/keys/set", `{"name":"tfl","value":"`+key+`"}`, nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /api/keys/set: %s %q", resp.Status, text(resp))
		}
		time.Sleep(time.Second) // TfL's two searches a second
		if resp := keyCall(t, p, "/api/keys/test", `{"name":"tfl"}`, nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("POST /api/keys/test: %s %q", resp.Status, text(resp))
		}
		rs := fx.Requests()
		if last := rs[len(rs)-1]; !strings.Contains(last.Query, "app_key="+key) {
			t.Errorf("the test after setting a key sent %s?%s; want the key just set", last.Path, last.Query)
		}
	}
}

// TestSetupKeysKeepTheirOwnTimes (S2-2; 3.5's review, findings 5 and 11):
// a key's set_at is its own, not moved by setting another; and a key's
// last test is forgotten once the key changes outside the page, as from
// the terminal, so the page never says works of a key it didn't test.
func TestSetupKeysKeepTheirOwnTimes(t *testing.T) {
	fx := startFixtures(t)
	fx.Script("/StopPoint/Search/"+setup.TfLTestQuery, fixturesrv.Reply{File: "tfl/stop_search_code.json"})
	p, path := keyPage(t, fx)
	keyCall(t, p, "/api/keys/set", `{"name":"tfl","value":"tfl-PLANTED-72"}`, nil)
	tflAt := keysNow(t, p)["tfl"].SetAt
	time.Sleep(1100 * time.Millisecond)
	keyCall(t, p, "/api/keys/set", `{"name":"claude","value":"sk-ant-PLANTED-73"}`, nil)
	keyCall(t, p, "/api/keys/test", `{"name":"tfl"}`, nil)
	keys := keysNow(t, p)
	if keys["tfl"].SetAt == nil || tflAt == nil || !keys["tfl"].SetAt.Equal(*tflAt) {
		t.Errorf("tfl's set_at moved from %v to %v when claude's key was set", tflAt, keys["tfl"].SetAt)
	}
	if keys["claude"].SetAt == nil || !keys["claude"].SetAt.After(tflAt.Add(time.Second)) {
		t.Errorf("claude's set_at is %v; want its own, a second after tfl's %v", keys["claude"].SetAt, tflAt)
	}
	if keys["tfl"].Result != "works" {
		t.Fatalf("tfl after its test: %+v; want works", keys["tfl"])
	}
	// The terminal's key set writes through the same writer.
	if err := setTfLKey(path, "tfl-PLANTED-74"); err != nil {
		t.Fatal(err)
	}
	if k := keysNow(t, p)["tfl"]; k.Result != "" || k.TestedAt != nil {
		t.Errorf("after the key changed outside the page, tfl is %+v; want no test result", k)
	}
}

// TestSetupKeyRemove (S2-2): POST /api/keys/remove removes the key, and
// GET /api/keys then says it isn't set; the loader no longer reads it
// (R6.6).
func TestSetupKeyRemove(t *testing.T) {
	const planted = "tfl-PLANTED-4"
	p, secrets := keyPage(t, startFixtures(t))
	keyCall(t, p, "/api/keys/set", `{"name":"tfl","value":"`+planted+`"}`, nil)
	if k := keysNow(t, p)["tfl"]; k.State != "set" {
		t.Fatalf("after the set, tfl is %+v; want set", k)
	}
	var got keyStatus
	resp := keyCall(t, p, "/api/keys/remove", `{"name":"tfl"}`, &got)
	if resp.StatusCode != http.StatusOK || got.State != "not_set" {
		t.Errorf("POST /api/keys/remove: %s %q; want 200, not_set", resp.Status, text(resp))
	}
	if k := keysNow(t, p)["tfl"]; k.State != "not_set" || k.SetAt != nil {
		t.Errorf("GET /api/keys's tfl after the remove is %+v; want not_set, with no set_at", k)
	}
	if k := keyLoaded(t, secrets)["tfl"]["app_key"]; k != "" {
		t.Errorf("after the remove, the loader still reads [tfl] app_key")
	}
}

// TestKeyRefusedOutsideABody (S2-2), R12.4: a key in a query string, in a
// form's body, or from another Origin, is refused, with no part of it in
// the answer, and the secrets file is as it was: the loader reads the key
// set before, and the file wasn't written.
func TestKeyRefusedOutsideABody(t *testing.T) {
	const before = "tfl-PLANTED-30"
	p, secrets := keyPage(t, startFixtures(t))
	if resp := keyCall(t, p, "/api/keys/set", `{"name":"tfl","value":"`+before+`"}`, nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/keys/set: %s %q", resp.Status, text(resp))
	}
	info, err := os.Stat(secrets)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) // so a write would show in the file's time
	send := func(path, contentType, origin, body string) *http.Response {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, p.origin+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.AddCookie(p.cookie)
		req.Header.Set(keyHeader, p.key)
		req.Header.Set("Origin", origin)
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	const json = "application/json"
	for _, c := range []struct {
		what, path, contentType, origin, body string
	}{
		{"a key in the query", "/api/keys/set?name=tfl&value=tfl-PLANTED-31", json, p.origin, `{"name":"tfl","value":"tfl-PLANTED-32"}`},
		{"a key in the query alone", "/api/keys/set?name=tfl&value=tfl-PLANTED-33", json, p.origin, `{}`},
		{"a form", "/api/keys/set", "application/x-www-form-urlencoded", p.origin, `name=tfl&value=tfl-PLANTED-34`},
		{"JSON sent as a form", "/api/keys/set", "application/x-www-form-urlencoded", p.origin, `{"name":"tfl","value":"tfl-PLANTED-35"}`},
		{"JSON sent as text", "/api/keys/set", "text/plain", p.origin, `{"name":"tfl","value":"tfl-PLANTED-36"}`},
		{"JSON with no type", "/api/keys/set", "", p.origin, `{"name":"tfl","value":"tfl-PLANTED-37"}`},
		{"another Origin", "/api/keys/set", json, "http://127.0.0.1:1", `{"name":"tfl","value":"tfl-PLANTED-38"}`},
		{"a remove with a query", "/api/keys/remove?value=tfl-PLANTED-39", json, p.origin, `{"name":"tfl"}`},
	} {
		resp := send(c.path, c.contentType, c.origin, c.body)
		got := text(resp)
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Errorf("%s: %s %q; want it refused", c.what, resp.Status, got)
		}
		for name, values := range resp.Header {
			got += "\n" + name + ": " + strings.Join(values, ", ")
		}
		for _, part := range []string{"PLANTED-3", "tfl-PLANT"} {
			if strings.Contains(got, part) {
				t.Errorf("%s: the refusal holds %q: %s", c.what, part, got)
			}
		}
	}
	if k := keyLoaded(t, secrets)["tfl"]["app_key"]; k != before {
		t.Errorf("after the refusals, the loader's [tfl] app_key isn't the key set before them")
	}
	if after, err := os.Stat(secrets); err != nil || !after.ModTime().Equal(info.ModTime()) {
		t.Errorf("the secrets file was written by a refused call (%v)", err)
	}
}

// TestSetupEnvKeyIsReadOnly (S2-2): a provider whose key the app takes
// from env:ANTHROPIC_API_KEY is listed as from the environment, set or
// not as the environment has it, and setting it from the page is refused,
// saying why; the secrets file isn't written (R6.5).
func TestSetupEnvKeyIsReadOnly(t *testing.T) {
	const planted = "sk-ant-PLANTED-5"
	t.Setenv("ANTHROPIC_API_KEY", planted)
	fx := startFixtures(t)
	app := writeApp(t, fx)
	b, err := os.ReadFile(app)
	if err != nil {
		t.Fatal(err)
	}
	envApp := strings.Replace(string(b), `key = "secret:anthropic_api_key"`, `key = "env:ANTHROPIC_API_KEY"`, 1)
	if envApp == string(b) {
		t.Fatal(`the example app has no key = "secret:anthropic_api_key" to make env:`)
	}
	if err := os.WriteFile(app, []byte(envApp), 0o600); err != nil {
		t.Fatal(err)
	}
	secrets := filepath.Join(t.TempDir(), "llm-bar", "secrets.toml")
	p := openPage(t, setup.Config{App: app, Profile: filepath.Join(t.TempDir(), "travel-bar.toml"), Secrets: secrets, Registry: registry()})

	resp := p.send(http.MethodGet, "/api/keys", "", nil)
	keyHidden(t, "GET /api/keys", text(resp), planted)
	k := keysNow(t, p)["claude"]
	if !k.FromEnv || k.State != "set" || !strings.Contains(k.Where, "ANTHROPIC_API_KEY") {
		t.Errorf("GET /api/keys's claude is %+v; want from the environment's ANTHROPIC_API_KEY, set", k)
	}

	resp = keyCall(t, p, "/api/keys/set", `{"name":"claude","value":"sk-ant-PLANTED-6"}`, nil)
	if resp.StatusCode == http.StatusOK || !strings.Contains(text(resp), "environment") {
		t.Errorf("POST /api/keys/set for an env: key: %s %q; want it refused, saying it's the environment's", resp.Status, text(resp))
	}
	keyHidden(t, "the refusal", text(resp), "sk-ant-PLANTED-6")
	if _, err := os.Stat(secrets); err == nil {
		t.Errorf("the refused set wrote the secrets file")
	}
	resp = keyCall(t, p, "/api/keys/remove", `{"name":"claude"}`, nil)
	if resp.StatusCode == http.StatusOK || !strings.Contains(text(resp), "environment") {
		t.Errorf("POST /api/keys/remove for an env: key: %s %q; want it refused, saying it's the environment's", resp.Status, text(resp))
	}
}
