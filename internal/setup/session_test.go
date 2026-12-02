package setup_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/ctl"
)

// TestSetupStartsAndEndsSession checks the page's session box (S2-2, phase
// 2's R12.10): POST /api/session {"on": 60} reaches serve's control socket
// as on {for: 1h}, as llm-bar on --for 1h does, and {"off": true} as off,
// as llm-bar off does. A body that's neither is refused and reaches
// nothing.
func TestSetupStartsAndEndsSession(t *testing.T) {
	serve := startFakeServe(t)
	cfg := exampleConfig(t, startFixtures(t), writeProfile(t, handWritten), "")
	cfg.Ctl = serve.path
	p := openPage(t, cfg)

	// Neither on nor off, both, or a length that isn't whole minutes over
	// 0: refused, and serve is asked nothing.
	for _, body := range []string{
		`{}`, `{"on": 0}`, `{"on": -30}`, `{"on": 1.5}`, `{"on": "60"}`,
		`{"off": false}`, `{"on": 60, "off": true}`, `{"for": "1h"}`, `not json`,
	} {
		if resp := p.send(http.MethodPost, "/api/session", body, nil); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("POST /api/session %s: %s %q; want 400", body, resp.Status, text(resp))
		}
	}
	if got := serve.got(); len(got) != 0 {
		t.Fatalf("refused bodies asked serve for %+v; want nothing", got)
	}

	// The page's lengths, in minutes, go as [session] writes them.
	calls := []struct {
		body string
		want ctl.Request
	}{
		{`{"on": 60}`, ctl.Request{T: ctl.TypeOn, For: "1h"}},
		{`{"off": true}`, ctl.Request{T: ctl.TypeOff}},
		{`{"on": 90}`, ctl.Request{T: ctl.TypeOn, For: "90m"}},
	}
	for i, c := range calls {
		resp := p.send(http.MethodPost, "/api/session", c.body, nil)
		var reply struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(text(resp)), &reply); err != nil || resp.StatusCode != http.StatusOK || !reply.OK {
			t.Errorf("POST /api/session %s: %s %q (%v); want 200 and ok", c.body, resp.Status, text(resp), err)
		}
		got := serve.got()
		if len(got) != i+1 {
			t.Fatalf("after POST /api/session %s, serve got %+v; want %d requests", c.body, got, i+1)
		}
		if !reflect.DeepEqual(got[i], c.want) {
			t.Errorf("POST /api/session %s reached serve as %+v; want %+v", c.body, got[i], c.want)
		}
	}

	// With no serve on the socket, the page is told so, as llm-bar on is,
	// in the same shape as a save's reload.
	cfg.Ctl = serve.path + ".none"
	none := openPage(t, cfg)
	resp := none.send(http.MethodPost, "/api/session", `{"on": 60}`, nil)
	var reply struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &reply); err != nil || resp.StatusCode != http.StatusOK || reply.OK || reply.Error != ctl.ErrNotRunning.Error() {
		t.Errorf("POST /api/session with no serve: %s %q (%v); want 200, not ok, and %q", resp.Status, text(resp), err, ctl.ErrNotRunning)
	}
}
