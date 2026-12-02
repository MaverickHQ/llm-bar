package setup_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/doctor"
	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/internal/setup"
	"github.com/MaverickHQ/llm-bar/internal/share"
)

// TestSetupDoctor (S2-2; phase 3's 2.6, R2.4): GET /api/doctor answers
// doctor --json's report, internal/doctor's, for the page's own app,
// profile, secrets and control socket, on the same HOME: the page makes no
// check of its own. POST /api/doctor/live answers --live's, which makes the
// one stop search with TfL's key; GET reaches no service.
func TestSetupDoctor(t *testing.T) {
	const planted = "tfl-PLANTED-11"
	t.Setenv("HOME", t.TempDir())
	fx := startFixtures(t)
	search := "/StopPoint/Search/" + setup.TfLTestQuery
	fx.Script(search, fixturesrv.Reply{File: "tfl/stop_search_code.json"})
	secrets := writeSecrets(t, "[tfl]\napp_key = \""+planted+"\"\n")
	cfg := exampleConfig(t, fx, filepath.Join(t.TempDir(), "travel-bar.toml"), secrets)
	cfg.Ctl = "/nonexistent-llm-bar-setup/ctl.sock"
	p := openPage(t, cfg)

	home, _ := os.UserHomeDir()
	env := doctor.Env{Home: home, App: cfg.App, Share: share.Dir(), Profile: cfg.Profile, Secrets: secrets,
		Registry: registry(), Getenv: os.Getenv, Ctl: cfg.Ctl}
	doctor.Run(env) // makes the Mac's key, so no report below says "made now"

	report := func(method, path string) (string, setup.DoctorReport) {
		t.Helper()
		body := ""
		if method == http.MethodPost {
			body = "{}" // every POST takes JSON only (design §The page's API)
		}
		resp := p.send(method, path, body, nil)
		var r setup.DoctorReport
		if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(text(resp)), &r) != nil {
			t.Fatalf("%s %s: %s %q; want 200 and a report", method, path, resp.Status, text(resp))
		}
		if strings.Contains(text(resp), planted) {
			t.Errorf("%s %s holds the TfL key: %s", method, path, text(resp))
		}
		return text(resp), r
	}

	_, got := report(http.MethodGet, "/api/doctor")
	gotJSON, _ := json.Marshal(got)
	wantJSON, _ := json.Marshal(doctor.Run(env))
	if string(gotJSON) != string(wantJSON) {
		t.Errorf("GET /api/doctor:\n%s\nwant doctor --json's report:\n%s", gotJSON, wantJSON)
	}
	if n := len(fx.Requests()); n != 0 {
		t.Errorf("GET /api/doctor made %d requests to TfL; want none", n)
	}

	_, live := report(http.MethodPost, "/api/doctor/live")
	reqs := fx.Requests()
	if len(reqs) != 1 || reqs[0].Path != search {
		t.Errorf("POST /api/doctor/live: TfL saw %+v; want one stop search, %s", reqs, search)
	}
	i := slices.IndexFunc(live.Checks, func(c setup.DoctorCheck) bool { return c.ID == "key:tfl" })
	if i < 0 {
		t.Fatalf("POST /api/doctor/live's report has no key:tfl: %+v", live.Checks)
	}
	if c := live.Checks[i]; !c.OK || !strings.Contains(c.Detail, "works") {
		t.Errorf("POST /api/doctor/live's key:tfl: %+v; want ok, works", c)
	}
}
