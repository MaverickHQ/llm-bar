package setup_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// codeHint is what R14.4 and D67 say an answer with no match says: where
// the 5-digit code is on a stop's sign.
const codeHint = "5-digit code is printed on the stop's sign, under its name"

// TestNoStopsMatchSaysWhereTheCodeIs (S2-2 with fixturesrv; R14.4, D67): a
// search the page answers with no stop carries the hint that the 5-digit
// code is printed on the stop's sign, under its name, which the page shows
// in place of its own "No stop matches" (app.js). Two answers have no stop:
// a name TfL's search finds nothing for (a hand-made answer with no
// matches), and route 453 from a home more than 1 km from each of its stops
// (51.6, -0.3, in north-west London, kilometres from the recording's
// stops, which are all in central London). An answer with stops has no
// hint.
func TestNoStopsMatchSaysWhereTheCodeIs(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "nothing.json"), []byte(`{"query":"nowhere","total":0,"matches":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "route.json"), tflFile(t, "line_stoppoints.json"), 0o600); err != nil {
		t.Fatal(err)
	}
	fx, err := fixturesrv.Start(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fx.Close)
	fx.Script("/StopPoint/Search/nowhere", fixturesrv.Reply{File: "nothing.json"})
	fx.Script("/Line/453/StopPoints", fixturesrv.Reply{File: "route.json"})

	far := strings.NewReplacer("51.51462", "51.6", "-0.14194", "-0.3").Replace(homeAtTheExample)
	p := openPage(t, exampleConfig(t, fx, writeProfile(t, far), ""))
	for _, q := range []string{"nowhere", "453"} {
		resp, got, hint := routeSearch(t, p, q)
		if resp.StatusCode != http.StatusOK || len(got) != 0 || !strings.Contains(hint, codeHint) {
			t.Errorf("/api/stops?q=%s with no stop to offer: %s %q; want 200, no stops, and a hint that the %s", q, resp.Status, text(resp), codeHint)
		}
	}

	near := openPage(t, exampleConfig(t, fx, writeProfile(t, homeAtTheExample), ""))
	if resp, got, hint := routeSearch(t, near, "453"); resp.StatusCode != http.StatusOK || len(got) == 0 || hint != "" {
		t.Errorf("/api/stops?q=453 near home: %s, %d stops, hint %q; want stops and no hint", resp.Status, len(got), hint)
	}
}
