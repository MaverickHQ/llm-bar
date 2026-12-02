package tfl_test

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// A stopOut is a stop as stop_search and stop_details give it.
type stopOut struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Letter  string   `json:"letter"`
	Towards string   `json:"towards"`
	Routes  []string `json:"routes"`
}

// otherStop is the recorded stop_details.json's other stop, besides the
// example's (Baker Street Station B, testdata/README.md). The repository
// names no stop but the example's outside testdata/ (internal/repocheck), so
// its id is read from the recording.
func otherStop(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile("../../testdata/tfl/stop_details.json")
	if err != nil {
		t.Fatal(err)
	}
	var stops []struct {
		NaptanID string `json:"naptanId"`
	}
	if err := json.Unmarshal(data, &stops); err != nil || len(stops) != 2 {
		t.Fatalf("stop_details.json: %d stops, %v; want 2", len(stops), err)
	}
	for _, s := range stops {
		if s.NaptanID != stop {
			return s.NaptanID
		}
	}
	t.Fatal("stop_details.json has no stop but the example's")
	return ""
}

// TestStopDetails (S1-3, phase 2's R12.3, D34): the new tool stop_details
// asks /StopPoint/{ids} for the stops it's given, and gives each one's id,
// name, letter, towards and routes, in the order asked. Worked by hand from
// the recorded stop_details.json (testdata/README.md): Oxford Circus Station
// RC, towards "Marble Arch Or Great Portland Street", with TfL's lines 12,
// 159, 22, 88, 94, N15, N22 and N3; Baker Street Station B, towards "Marble
// Arch Or Oxford Circus", with 113, 139 and N113.
func TestStopDetails(t *testing.T) {
	srv := fixtures(t)
	other := otherStop(t)
	srv.Script("/StopPoint/"+stop+","+other, fixturesrv.Reply{File: "tfl/stop_details.json"})
	r := toolRegistry(t, srv, nil)

	var got []stopOut
	out := call(t, r, "tfl.stop_details", `{"ids":["`+stop+`","`+other+`"]}`)
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("stop_details: %v, in %.300s", err, out)
	}
	want := []stopOut{
		{stop, "Oxford Circus Station", "RC", "Marble Arch Or Great Portland Street", []string{"12", "159", "22", "88", "94", "N15", "N22", "N3"}},
		{other, "Baker Street Station", "B", "Marble Arch Or Oxford Circus", []string{"113", "139", "N113"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stop_details: %+v; want %+v", got, want)
	}
	if reqs := srv.Requests(); len(reqs) != 1 || reqs[0].Method != "GET" || reqs[0].Path != "/StopPoint/"+stop+","+other {
		t.Errorf("fixturesrv saw %+v; want one GET /StopPoint/{the two ids}", reqs)
	}
}

// TestStopSearchByCode (S1-3, phase 2's R12.3, D34): stop_search with the
// example stop's 5-digit code (71995, its smsCode) finds it, from the
// recorded search: one stop, as stop_details gives a stop. Worked by hand
// from stop_search_code.json: Oxford Circus Station, RC, towards "Marble
// Arch Or Great Portland Street", and the lines the search lists.
func TestStopSearchByCode(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/StopPoint/Search/71995", fixturesrv.Reply{File: "tfl/stop_search_code.json"})
	r := toolRegistry(t, srv, nil)

	var got []stopOut
	out := call(t, r, "tfl.stop_search", `{"query":"71995"}`)
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("stop_search: %v, in %.300s", err, out)
	}
	if len(got) != 1 {
		t.Fatalf("stop_search: %+v; want one stop", got)
	}
	g := got[0]
	if g.ID != stop || g.Name != "Oxford Circus Station" || g.Letter != "RC" || g.Towards != "Marble Arch Or Great Portland Street" || len(g.Routes) == 0 {
		t.Errorf("stop_search: %+v; want %s, Oxford Circus Station, RC, towards Marble Arch Or Great Portland Street, with its routes", g, stop)
	}
}
