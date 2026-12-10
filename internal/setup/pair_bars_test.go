package setup_test

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
)

// A confirm after the bar paired (S6-4; phase 6's R5.1, D82): a second click,
// or a second tab, sends the confirm again once the first has paired the bar,
// and gets 409, since no pairing waits for it. The line's Pair station names
// the paired bars, from devices.toml, so the page can tell that 409 from one
// whose pairing ended. pairFactNow (pair_host_test.go) reads the fact.

// TestPairFactsNameTheBars (S6-4; R5.1, D82): before a pairing, the Pair
// station names no bars. Once devsim has paired as bar-01, GET /api/setup's
// pair facts hold bars: ["bar-01"]; the same confirm sent again answers 409,
// and the line still names bar-01.
func TestPairFactsNameTheBars(t *testing.T) {
	cfg, _ := newcomerConfig(t)
	cfg.LocalHostName = func() (string, error) { return "studio-mac", nil } // a name the bar takes
	p := openPage(t, cfg)
	bar := openBar(t, devsim.USBOptions{AutoBoot: true})

	if got := pairFactNow(t, p, "bars"); got != "" {
		t.Errorf("before a pairing, the pair facts' bars are %s; want none", got)
	}
	answer := pairWith(t, p, bar)
	resp := p.send(http.MethodPost, "/api/pair/confirm", confirmBody(answer, "wifi-PLANTED-12"), &extras{within: 30 * time.Second})
	if resp.StatusCode != http.StatusOK || !containsResult(text(resp), "ok") {
		t.Fatalf("POST /api/pair/confirm: %s %s; want 200 and ok", resp.Status, text(resp))
	}
	if got := pairFactNow(t, p, "bars"); got != `["bar-01"]` {
		t.Errorf("after bar-01 paired, the pair facts' bars are %q; want [\"bar-01\"]", got)
	}
	resp = p.send(http.MethodPost, "/api/pair/confirm", confirmBody(answer, "wifi-PLANTED-12"), nil)
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("the confirm sent again: %s %s; want 409", resp.Status, text(resp))
	}
	if got := pairFactNow(t, p, "bars"); got != `["bar-01"]` {
		t.Errorf("after the confirm's 409, the pair facts' bars are %q; want [\"bar-01\"]", got)
	}
}

// containsResult is whether body, a PairResult, has result r.
func containsResult(body, r string) bool {
	var out struct {
		Result string `json:"result"`
	}
	return json.Unmarshal([]byte(body), &out) == nil && out.Result == r
}
