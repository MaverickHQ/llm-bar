package tfl_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
)

// Lane host's tests of the pack's stop_info and line_stops tools (phase 4's
// task 2.3, S1-12, D65), against the foundation's recordings at the docs'
// example stop (testdata/tfl/, task 1.6). Their values are read off the
// recordings by hand (jq), except the stop ids other than the example's:
// repocheck keeps those out of the code (R13.3), so a test reads them from
// the recording itself.

// stopJSON is a stop as the two tools give it.
type stopJSON struct {
	ID       string     `json:"id"`
	Type     string     `json:"type"`
	Name     string     `json:"name"`
	Letter   string     `json:"letter"`
	Towards  string     `json:"towards"`
	Compass  string     `json:"compass"`
	Code     string     `json:"code"`
	Routes   []string   `json:"routes"`
	Lat      float64    `json:"lat"`
	Lon      float64    `json:"lon"`
	Children []stopJSON `json:"children"`
}

// recorded decodes the recording testdata/tfl/name into v.
func recorded(t *testing.T, name string, v any) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "tfl", name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

// The recordings' text for the example's stop pair, Oxford Circus Station /
// Regent Street (TfL writes two spaces before the slash).
const (
	pairName   = "Oxford Circus Station  / Regent Street"
	stopPair   = "NaptanOnstreetBusCoachStopPair"
	publicStop = "NaptanPublicBusCoachTram"
)

// exampleRC is the example's stop, RC, as the pair's answer and the route's
// give it: northbound, towards Baker Street (TfL's spelling of Portland).
// Neither answer has a code for it.
var exampleRC = stopJSON{
	ID: stop, Type: publicStop, Name: pairName, Letter: "RC",
	Towards: "Baker Street Or Great Portand Street", Compass: "N",
	Routes: []string{"12", "139", "22", "453", "88", "N118", "N15", "N18", "N22", "N3"},
	Lat:    51.51462, Lon: -0.14194,
}

// callErr calls the registered tool name with in, and gives its error.
func callErr(t *testing.T, r *kit.Registry, name, in string) error {
	t.Helper()
	tool, ok := r.Tool(name)
	if !ok {
		t.Fatalf("no tool %s registered", name)
	}
	out, err := tool.Call(context.Background(), json.RawMessage(in))
	if err == nil {
		t.Errorf("%s(%s) gave %s; want an error", name, in, out)
	}
	return err
}

// TestStopInfoReadsAPair (S1-12, D65): asked for the pair's own id (the
// naptanId TfL answers the example stop with, stoppoint_single.json), TfL
// answers with the pair (stoppoint_pair.json). stop_info gives it as type
// NaptanOnstreetBusCoachStopPair with its two children, RC and RG, each
// with its id, letter, towards, compass point, code (none: the pair's
// answer has no smsCode) and routes, as in the recording. It asks TfL once.
func TestStopInfoReadsAPair(t *testing.T) {
	srv := fixtures(t)
	var single struct {
		NaptanID string `json:"naptanId"`
	}
	recorded(t, "stoppoint_single.json", &single)
	var pairAnswer struct {
		Children []struct {
			NaptanID string `json:"naptanId"`
		} `json:"children"`
	}
	recorded(t, "stoppoint_pair.json", &pairAnswer)
	if len(pairAnswer.Children) != 2 || pairAnswer.Children[0].NaptanID != stop {
		t.Fatalf("stoppoint_pair.json's children are %+v; want RC, the example's stop, then RG", pairAnswer.Children)
	}
	pair := single.NaptanID
	srv.Script("/StopPoint/"+pair, fixturesrv.Reply{File: "tfl/stoppoint_pair.json"})
	r := toolRegistry(t, srv, nil)

	var got stopJSON
	if err := json.Unmarshal(call(t, r, "tfl.stop_info", `{"id":"`+pair+`"}`), &got); err != nil {
		t.Fatal(err)
	}
	want := stopJSON{
		ID: pair, Type: stopPair, Name: pairName,
		Routes: []string{"12", "139", "159", "22", "453", "88", "N109", "N118", "N136", "N15", "N18", "N22", "N3"},
		Lat:    51.51462, Lon: -0.14194,
		Children: []stopJSON{exampleRC, {
			ID: pairAnswer.Children[1].NaptanID, Type: publicStop, Name: pairName, Letter: "RG",
			Towards: "Trafalgar Square Or Green Park", Compass: "S",
			Routes: []string{"12", "139", "159", "22", "453", "88", "N109", "N118", "N136", "N15", "N18", "N22", "N3"},
			Lat:    51.51459, Lon: -0.14167,
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stop_info of the pair:\n  %s\nwant\n  %s", jsonText(got), jsonText(want))
	}
	if reqs := srv.Requests(); len(reqs) != 1 || reqs[0].Path != "/StopPoint/"+pair {
		t.Errorf("stop_info fetched %+v; want one GET /StopPoint/<the pair>", reqs)
	}
}

// TestStopInfoReadsAStop (S1-12, D65): asked for the example stop,
// 490000173RC, TfL answers with its parent pair (stoppoint_single.json), the
// stop among the children. stop_info gives that one child, not the pair: RC,
// with the code TfL puts on the answer's top, 71995, the asked stop's. An
// unknown id gives an error naming it.
func TestStopInfoReadsAStop(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/StopPoint/"+stop, fixturesrv.Reply{File: "tfl/stoppoint_single.json"})
	r := toolRegistry(t, srv, nil)

	var got stopJSON
	if err := json.Unmarshal(call(t, r, "tfl.stop_info", `{"id":"`+stop+`"}`), &got); err != nil {
		t.Fatal(err)
	}
	want := exampleRC
	want.Code = "71995"
	if !reflect.DeepEqual(got, want) {
		t.Errorf("stop_info of %s:\n  %s\nwant\n  %s", stop, jsonText(got), jsonText(want))
	}

	if err := callErr(t, r, "tfl.stop_info", `{"id":"STOPNONE"}`); err != nil && !strings.Contains(err.Error(), "STOPNONE") {
		t.Errorf("stop_info of an unknown stop: %v; want an error naming STOPNONE", err)
	}
}

// TestLineStopsReadsARoute (S1-12, D65): /Line/453/StopPoints
// (line_stoppoints.json) holds 117 entries: 79 stops, then 34 stop pairs and
// 4 clusters, which only group stops (each pair's children are among the 79
// or don't have the 453; counted with jq). line_stops gives the 79, in the
// recording's order, each with its id, name, letter, towards, compass point,
// code (none: the answer has no smsCode) and position. An unknown route
// gives an error naming it.
func TestLineStopsReadsARoute(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/Line/453/StopPoints", fixturesrv.Reply{File: "tfl/line_stoppoints.json"})
	r := toolRegistry(t, srv, nil)

	var got []stopJSON
	if err := json.Unmarshal(call(t, r, "tfl.line_stops", `{"route":"453"}`), &got); err != nil {
		t.Fatal(err)
	}
	var answer []struct {
		NaptanID string `json:"naptanId"`
		StopType string `json:"stopType"`
	}
	recorded(t, "line_stoppoints.json", &answer)
	var ids, gotIDs []string
	for _, a := range answer {
		if a.StopType == publicStop {
			ids = append(ids, a.NaptanID)
		}
	}
	for _, s := range got {
		gotIDs = append(gotIDs, s.ID)
	}
	if len(got) != 79 || !reflect.DeepEqual(gotIDs, ids) {
		t.Fatalf("line_stops of 453 gave %d stops, %q; want the recording's 79 stops, in its order, %q", len(got), gotIDs, ids)
	}
	for _, tc := range []struct {
		i    int
		want stopJSON
	}{
		{0, stopJSON{ID: ids[0], Type: publicStop, Name: "Baker Street Station", Letter: "D",
			Towards: "Camden Town, Euston Or Oxford Circus", Compass: "E",
			Routes: []string{"18", "205", "27", "453", "74", "N118", "N18", "N205", "N27", "N74"},
			Lat:    51.52242, Lon: -0.15628}},
		{12, exampleRC},
		{78, stopJSON{ID: ids[78], Type: publicStop, Name: "Whitehall / Horseguards Avenue", Letter: "P",
			Towards: "Kennington Or Elephant & Castle", Compass: "S",
			Routes: []string{"12", "159", "453", "N109", "N155", "N3", "N381", "N53"},
			Lat:    51.50529, Lon: -0.12646}},
	} {
		if !reflect.DeepEqual(got[tc.i], tc.want) {
			t.Errorf("line_stops of 453's stop %d:\n  %s\nwant\n  %s", tc.i, jsonText(got[tc.i]), jsonText(tc.want))
		}
	}
	for _, s := range got {
		if s.Type != publicStop || len(s.Children) > 0 || s.Code != "" || s.Lat == 0 || s.Lon == 0 {
			t.Errorf("line_stops of 453 gave %s; want a stop with its position, no children and no code", jsonText(s))
		}
	}

	if err := callErr(t, r, "tfl.line_stops", `{"route":"999"}`); err != nil && !strings.Contains(err.Error(), "999") {
		t.Errorf("line_stops of an unknown route: %v; want an error naming 999", err)
	}
}

// TestStopInfoAndLineStopsRefuseOtherShapes (S1-12, D65; R7.4's rule, as
// TestToolsRefuseDotSegments): the two tools' input may be the page's, or
// the model's, so a stop id that isn't 4 to 20 letters and digits, or a
// route that isn't letters, digits and hyphens, is refused before any GET,
// and the error names it (an empty one is refused as missing, naming the
// field). Added by the lane's review, for behaviour 2.3 already had: it was
// green when written.
func TestStopInfoAndLineStopsRefuseOtherShapes(t *testing.T) {
	srv := fixtures(t)
	r := toolRegistry(t, srv, nil)
	for _, tc := range []struct{ name, in, named string }{
		{"tfl.stop_info", `{"id":".."}`, ".."},
		{"tfl.stop_info", `{"id":"490000173RC/Arrivals"}`, "490000173RC/Arrivals"},
		{"tfl.stop_info", `{"id":"RC1"}`, "RC1"},
		{"tfl.stop_info", `{"id":""}`, `"id" is required`},
		{"tfl.line_stops", `{"route":".."}`, ".."},
		{"tfl.line_stops", `{"route":"453/Arrivals"}`, "453/Arrivals"},
		{"tfl.line_stops", `{"route":"-453"}`, "-453"},
		{"tfl.line_stops", `{"route":""}`, `"route" is required`},
	} {
		if err := callErr(t, r, tc.name, tc.in); err != nil && !strings.Contains(err.Error(), tc.named) {
			t.Errorf("%s(%s): %v; want an error naming %s", tc.name, tc.in, err, tc.named)
		}
	}
	if reqs := srv.Requests(); len(reqs) != 0 {
		t.Errorf("the tools fetched %v; want nothing", reqs)
	}
}

// jsonText is v as JSON, for a message.
func jsonText(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
