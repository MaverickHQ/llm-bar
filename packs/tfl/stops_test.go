package tfl_test

import (
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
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

// Phase 6's tests of stop_details's stops (S6-2, D77, R1.1), against the
// foundation's recording of the details of 2026-12-08's "Oxford Circus"
// search's five matches (task 0.2, testdata/README.md): four stop pairs and
// a stop cluster, with their children. The names, letters, towards and
// routes are read off the recording by hand (jq); the ids other than the
// example's are read from it, as repocheck keeps them out of the code.

// pairsDetails is 0.2's recording of the five matches' details.
const pairsDetails = "tfl/stop_details_pairs.json"

// clusterType is TfL's type of a stop cluster.
const clusterType = "NaptanOnstreetBusCoachStopCluster"

// A groupOut is a stop as stop_details gives it, with a pair's or a
// cluster's stops.
type groupOut struct {
	stopOut
	Stops []stopOut `json:"stops"`
}

// recordedGroup is the id of the first stop of type typ in 0.2's recording
// of the details that has holding among its children (any, if it's ""), and
// its children's ids, in the recording's order. Each child is a bus stop
// (publicStop), with no children of its own.
func recordedGroup(t *testing.T, typ, holding string) (string, []string) {
	t.Helper()
	var groups []struct {
		ID       string `json:"naptanId"`
		Type     string `json:"stopType"`
		Children []struct {
			ID       string            `json:"naptanId"`
			Type     string            `json:"stopType"`
			Children []json.RawMessage `json:"children"`
		} `json:"children"`
	}
	recorded(t, "stop_details_pairs.json", &groups)
	for _, g := range groups {
		if g.Type != typ {
			continue
		}
		var kids []string
		for _, c := range g.Children {
			if c.Type != publicStop || len(c.Children) > 0 {
				t.Fatalf("%s: %s's child %s is a %s with %d children; want a bus stop with none", pairsDetails, g.ID, c.ID, c.Type, len(c.Children))
			}
			kids = append(kids, c.ID)
		}
		if holding == "" || slices.Contains(kids, holding) {
			return g.ID, kids
		}
	}
	t.Fatalf("%s holds no %s with %q among its children", pairsDetails, typ, holding)
	return "", nil
}

// details calls stop_details for ids, served pairsDetails by srv, and gives
// its answer.
func details(t *testing.T, srv *fixturesrv.Server, ids ...string) []groupOut {
	t.Helper()
	srv.Script("/StopPoint/"+strings.Join(ids, ","), fixturesrv.Reply{File: pairsDetails})
	r := toolRegistry(t, srv, nil)
	in, _ := json.Marshal(map[string]any{"ids": ids})
	var got []groupOut
	out := call(t, r, "tfl.stop_details", string(in))
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("stop_details: %v, in %.300s", err, out)
	}
	return got
}

// TestStopDetailsClusterStops (S6-2, D77, R1.1): for the recording's stop
// cluster, Oxford Circus Station / Great Titchfield Street (TfL cuts its
// name), stop_details gives its stops: its two children, both bus stops, in
// TfL's order, OP towards Marble Arch and OJ towards Holborn Or King's
// Cross, each with the cluster's ten routes.
func TestStopDetailsClusterStops(t *testing.T) {
	srv := fixtures(t)
	id, kids := recordedGroup(t, clusterType, "")
	if len(kids) != 2 {
		t.Fatalf("%s: the cluster %s has %d children; want 2", pairsDetails, id, len(kids))
	}
	got := details(t, srv, id)
	const name = "Oxford Circus Station  / Great Titchfiel"
	routes := []string{"390", "55", "73", "98", "N207", "N25", "N55", "N73", "N8", "N98"}
	want := []stopOut{
		{kids[0], name, "OP", "Marble Arch", routes},
		{kids[1], name, "OJ", "Holborn Or King's Cross", routes},
	}
	if len(got) != 1 || got[0].ID != id || !reflect.DeepEqual(got[0].Stops, want) {
		t.Errorf("stop_details(%s): %+v\nwant the cluster with stops %+v", id, got, want)
	}
}

// TestStopDetailsPairStops (S6-2, D77, R1.1; a guard after 4.1): for the
// recording's pair that holds the example stop, Oxford Circus Station /
// Regent Street, stop_details gives its stops: its two children, both bus
// stops, in TfL's order, RC towards Baker Street (TfL spells Portland
// "Portand") and RG towards Trafalgar Square Or Green Park, each with its own
// routes.
func TestStopDetailsPairStops(t *testing.T) {
	srv := fixtures(t)
	id, kids := recordedGroup(t, stopPair, stop)
	if len(kids) != 2 || kids[0] != stop {
		t.Fatalf("%s: the pair %s has children %v; want 2, the example's first", pairsDetails, id, kids)
	}
	got := details(t, srv, id)
	want := []stopOut{
		{stop, pairName, "RC", "Baker Street Or Great Portand Street",
			[]string{"12", "139", "22", "453", "88", "N118", "N15", "N18", "N22", "N3"}},
		{kids[1], pairName, "RG", "Trafalgar Square Or Green Park",
			[]string{"12", "139", "159", "22", "453", "88", "N109", "N118", "N136", "N15", "N18", "N22", "N3"}},
	}
	if len(got) != 1 || got[0].ID != id || !reflect.DeepEqual(got[0].Stops, want) {
		t.Errorf("stop_details(%s): %+v\nwant the pair with stops %+v", id, got, want)
	}
}

// TestStopDetailsSingleStopUnchanged (S6-2, D77; a guard): a stop that's
// neither a pair nor a cluster is given as 1.0.0 gave it, with no stops.
// From the recorded stop_details.json, as TestStopDetails works it: the
// example stop, RC, and Baker Street Station's B, written out as 1.0.0's
// answer, field by field.
func TestStopDetailsSingleStopUnchanged(t *testing.T) {
	srv := fixtures(t)
	other := otherStop(t)
	srv.Script("/StopPoint/"+stop+","+other, fixturesrv.Reply{File: "tfl/stop_details.json"})
	r := toolRegistry(t, srv, nil)
	out := call(t, r, "tfl.stop_details", `{"ids":["`+stop+`","`+other+`"]}`)
	want := `[{"id":"` + stop + `","name":"Oxford Circus Station","letter":"RC","towards":"Marble Arch Or Great Portland Street",` +
		`"routes":["12","159","22","88","94","N15","N22","N3"]},` +
		`{"id":"` + other + `","name":"Baker Street Station","letter":"B","towards":"Marble Arch Or Oxford Circus",` +
		`"routes":["113","139","N113"]}]`
	if string(out) != want {
		t.Errorf("stop_details:\n%s\nwant 1.0.0's\n%s", out, want)
	}
}
