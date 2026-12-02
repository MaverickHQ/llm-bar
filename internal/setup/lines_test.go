package setup_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// A line is one of /api/lines's answers.
type line struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Colour string `json:"colour"`
	Status string `json:"status"`
	Good   bool   `json:"good"`
}

// pageLines are the lines the page offers (R12.4), from
// testdata/line-colours.tsv (design §Line colours): every line in it but the
// buses, in its order, with its name and colour, and no status yet.
func pageLines(t *testing.T) []line {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(repoRoot, "testdata", "line-colours.tsv"))
	if err != nil {
		t.Fatal(err)
	}
	var out []line
	for i, row := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		f := strings.Split(row, "\t")
		if i == 0 || f[0] == "bus" {
			continue
		}
		out = append(out, line{ID: f[0], Name: f[1], Colour: f[2]})
	}
	return out
}

// getLines asks the page's server for its lines.
func getLines(t *testing.T, p *page) (*http.Response, []line, string) {
	t.Helper()
	resp := p.send(http.MethodGet, "/api/lines", "", nil)
	var got struct {
		Lines []line `json:"lines"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &got); err != nil {
		t.Fatalf("GET /api/lines: %s %q: %v", resp.Status, text(resp), err)
	}
	return resp, got.Lines, got.Error
}

// TestSetupLines checks the page's tube lines (S2-2 with fixturesrv, phase
// 2's R12.4, R13.6): TfL's tube lines, the Elizabeth line and the DLR, in
// the colour table's order, each with its colour, and TfL's status now
// through the tfl pack, which holds the key. When TfL doesn't answer, the
// lines still come, without a status, and the page is told why.
func TestSetupLines(t *testing.T) {
	want := pageLines(t)
	if len(want) != 13 {
		t.Fatalf("testdata/line-colours.tsv has %d lines but the buses; want 13", len(want))
	}
	ids := make([]string, len(want))
	for i, l := range want {
		ids[i] = l.ID
	}
	statusPath := "/Line/" + strings.Join(ids, ",") + "/Status"

	// tube_status.json (testdata/README.md): Victoria had Good Service alone,
	// and Central Minor Delays, in force. TfL said nothing of the rest.
	fx := startFixtures(t)
	fx.Script(statusPath, fixturesrv.Reply{File: "tfl/tube_status.json"})
	p := openPage(t, exampleConfig(t, fx, writeProfile(t, handWritten), writeSecrets(t, "[tfl]\napp_key = \"k-lines\"\n")))
	withStatus := append([]line(nil), want...)
	for i := range withStatus {
		switch withStatus[i].ID {
		case "victoria":
			withStatus[i].Status, withStatus[i].Good = "Good Service", true
		case "central":
			withStatus[i].Status = "Minor Delays"
		}
	}
	resp, got, errText := getLines(t, p)
	if resp.StatusCode != http.StatusOK || errText != "" || !reflect.DeepEqual(got, withStatus) {
		t.Errorf("GET /api/lines: %s, error %q\ngot  %+v\nwant %+v", resp.Status, errText, got, withStatus)
	}
	var asked int
	for _, r := range fx.Requests() {
		if r.Path == statusPath {
			asked++
			if !strings.Contains(r.Query, "app_key=k-lines") {
				t.Errorf("TfL got %s?%s without the key", r.Path, r.Query)
			}
		}
	}
	if asked != 1 {
		t.Errorf("TfL got %d status requests; want 1, for every line at once", asked)
	}

	// TfL fails: the lines and their colours, no status, and why.
	failing := startFixtures(t)
	failing.Script(statusPath, fixturesrv.Reply{Status: http.StatusInternalServerError})
	p = openPage(t, exampleConfig(t, failing, writeProfile(t, handWritten), ""))
	resp, got, errText = getLines(t, p)
	if resp.StatusCode != http.StatusOK || errText == "" || !reflect.DeepEqual(got, want) {
		t.Errorf("GET /api/lines with TfL failing: %s, error %q\ngot  %+v\nwant %+v and why", resp.Status, errText, got, want)
	}
}
