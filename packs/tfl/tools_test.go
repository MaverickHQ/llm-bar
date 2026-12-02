package tfl_test

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
)

// toolRegistry is the tfl pack's registry once the runtime has made one of
// its sources with base_url at srv and secrets: a pack's tools reach the API
// that its sources are given (R2.9), with the same secrets (R2.10).
func toolRegistry(t *testing.T, srv *fixturesrv.Server, secrets map[string]string) *kit.Registry {
	t.Helper()
	r := registry(t)
	def, _ := r.Source("tfl.arrivals")
	if _, err := def.Poll(kit.Params{"stop": stop, "base_url": srv.URL}, secrets); err != nil {
		t.Fatal(err)
	}
	return r
}

// call calls the registered tool name with in, and gives its JSON result.
func call(t *testing.T, r *kit.Registry, name, in string) json.RawMessage {
	t.Helper()
	tool, ok := r.Tool(name)
	if !ok {
		t.Fatalf("no tool %s registered", name)
	}
	out, err := tool.Call(context.Background(), json.RawMessage(in))
	if err != nil {
		t.Fatalf("%s(%s): %v", name, in, err)
	}
	if !json.Valid(out) {
		t.Fatalf("%s(%s): not JSON: %s", name, in, out)
	}
	return out
}

// TestToolsRefuseDotSegments (S1-3, R7.4, task 18.1's review, P8): an ask
// tool's input is the model's, and a stop, a query, a line or a place of "."
// or ".." would move its GET up TfL's paths (/StopPoint/../Arrivals is
// /Arrivals), so each is refused, and nothing is fetched.
func TestToolsRefuseDotSegments(t *testing.T) {
	srv := fixtures(t)
	r := toolRegistry(t, srv, nil)
	for _, tc := range []struct{ name, in string }{
		{"tfl.arrivals", `{"stop":".."}`},
		{"tfl.stop_search", `{"query":"."}`},
		{"tfl.status", `{"lines":[".."]}`},
		{"tfl.journey", `{"from":"..","to":"940GZZLUKSX"}`},
	} {
		tool, ok := r.Tool(tc.name)
		if !ok {
			t.Fatalf("no tool %s registered", tc.name)
		}
		if out, err := tool.Call(context.Background(), json.RawMessage(tc.in)); err == nil {
			t.Errorf("%s(%s) gave %s; want an error", tc.name, tc.in, out)
		}
	}
	if reqs := srv.Requests(); len(reqs) != 0 {
		t.Errorf("the tools fetched %v; want nothing", reqs)
	}
}

// TestJourneyToolSummarisesLegs (S1-3): journey gives each option's times
// and legs, and nothing else of TfL's 24 KB answer. Written by hand from
// testdata/tfl/journey.json: three options, each one Victoria line leg.
func TestJourneyToolSummarisesLegs(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/Journey/JourneyResults/"+stop+"/to/940GZZLUKSX", fixturesrv.Reply{File: "tfl/journey.json"})
	r := toolRegistry(t, srv, nil)

	type leg struct {
		Mode      string `json:"mode"`
		Summary   string `json:"summary"`
		From      string `json:"from"`
		To        string `json:"to"`
		Departure string `json:"departure"`
		Arrival   string `json:"arrival"`
		Duration  int    `json:"duration"`
	}
	type journey struct {
		Start    string `json:"start"`
		Arrive   string `json:"arrive"`
		Duration int    `json:"duration"`
		Legs     []leg  `json:"legs"`
	}
	victoria := func(dep, arr string, mins int) journey {
		return journey{dep, arr, mins, []leg{{
			"tube", "Victoria line to King's Cross St.Pancras",
			"Oxford Circus Underground Station", "King's Cross St. Pancras Underground Station",
			dep, arr, mins,
		}}}
	}
	want := []journey{
		victoria("2026-10-31T23:15:00", "2026-10-31T23:19:00", 4),
		victoria("2026-10-31T23:18:00", "2026-10-31T23:22:00", 4),
		victoria("2026-10-31T23:20:00", "2026-10-31T23:25:00", 5),
	}

	out := call(t, r, "tfl.journey", `{"from":"`+stop+`","to":"940GZZLUKSX"}`)
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.DisallowUnknownFields()
	var got []journey
	if err := dec.Decode(&got); err != nil {
		t.Fatalf("journey: %v, in %.300s", err, out)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("journey: %+v; want %+v", got, want)
	}
}

// TestStopSearchAndStatusToolsTrim (S1-3, F16): stop_search and status give
// ask only the fields it needs, and nothing else of TfL's answers. Written
// by hand from testdata/tfl/stop_search.json (8 matches) and
// line_status.json (453 and 88, each one status). Since phase 2 (R12.3,
// D34), a stop's letter and routes are among them, for the setup page's
// search too; this fixture's matches have neither.
func TestStopSearchAndStatusToolsTrim(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/StopPoint/Search/Oxford Circus", fixturesrv.Reply{File: "tfl/stop_search.json"})
	srv.Script("/Line/453,88/Status", fixturesrv.Reply{File: "tfl/line_status.json"})
	r := toolRegistry(t, srv, nil)

	type match struct {
		ID      string   `json:"id"`
		Name    string   `json:"name"`
		Letter  string   `json:"letter"`
		Towards string   `json:"towards,omitempty"`
		Routes  []string `json:"routes"`
	}
	// The example's stop in full; repocheck lets no other stop id be named
	// here, so the rest are checked by their names and headings, and an id.
	first := match{stop, "Oxford Circus Station", "", "Marble Arch Or Great Portland Street", []string{}}
	wantNames := []string{
		"Oxford Circus Station", "Oxford Circus Station", "Oxford Circus Station",
		"Oxford Circus Station  / John Lewis", "Great Titchfield St / Oxford Circus Stn",
		"John Prince's Street / Oxford Circus", "Margaret Street / Oxford Circus",
		"Oxford Circus Stn  / Margaret Street",
	}
	wantTowards := []string{"Marble Arch Or Great Portland Street", "Trafalgar Square Or Green Park", "", "", "", "", "", ""}
	var gotStops []match
	strict(t, call(t, r, "tfl.stop_search", `{"query":"Oxford Circus"}`), &gotStops)
	if len(gotStops) != len(wantNames) || !reflect.DeepEqual(gotStops[0], first) {
		t.Fatalf("stop_search: %+v\nwant 8 matches, the first %+v", gotStops, first)
	}
	for i, m := range gotStops {
		if m.Name != wantNames[i] || m.Towards != wantTowards[i] || !strings.HasPrefix(m.ID, "490") {
			t.Errorf("stop_search match %d is %+v; want an id, %q, towards %q", i, m, wantNames[i], wantTowards[i])
		}
	}

	type period struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	type status struct {
		Line   string   `json:"line"`
		Status string   `json:"status"`
		Reason string   `json:"reason,omitempty"`
		Valid  []period `json:"valid,omitempty"`
	}
	const lights = "REGENT STREET CHRISTMAS  LIGHT SWITCH ON  W1  Routes 12 22 88 139 159 453  N3 N15 N18 N22 N109 N118  N136: On Thursday 05 November, the annual Christmas Light Switch on will take place in Regent Street and Regent Street will be closed from Piccadilly Circus to Oxford Street from 11:00 until 23:59. "
	wantStatus := []status{
		{"453", "Special Service", lights + "139 453 will be diverted and will not serve stops between Oxford Circus Station and Piccadilly Circus.",
			[]period{{"2026-10-31T15:54:00Z", "2026-11-05T23:59:00Z"}}},
		{"88", "Special Service", "REGENT STREET CHRISTMAS  LIGHT SWITCH ON  W1  Routes 12 22 88 139 159 453  N3 N15 EP26/87093 B  " + lights + "88 will be diverted and will not serve stops between Cavendish Street and Piccadilly Circus.",
			[]period{{"2026-10-31T15:52:00Z", "2026-11-05T23:59:00Z"}}},
	}
	var gotStatus []status
	strict(t, call(t, r, "tfl.status", `{"lines":["453","88"]}`), &gotStatus)
	if !reflect.DeepEqual(gotStatus, wantStatus) {
		t.Errorf("status: %+v\nwant %+v", gotStatus, wantStatus)
	}
}

// strict decodes out into v, refusing any field v doesn't have.
func strict(t *testing.T, out json.RawMessage, v any) {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(out))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Errorf("%v, in %.300s", err, out)
	}
}

// TestToolsAreReadOnlyGETs (S1-3): each of ask's four tools (R7.1) reads
// its pack's API with GETs only (R7.4), at the request its input names.
func TestToolsAreReadOnlyGETs(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/StopPoint/"+stop+"/Arrivals", fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	srv.Script("/StopPoint/Search/Oxford Circus", fixturesrv.Reply{File: "tfl/stop_search.json"})
	srv.Script("/Line/453,88/Status", fixturesrv.Reply{File: "tfl/line_status.json"})
	srv.Script("/Journey/JourneyResults/"+stop+"/to/940GZZLUKSX", fixturesrv.Reply{File: "tfl/journey.json"})
	r := toolRegistry(t, srv, nil)

	for _, tc := range []struct {
		name, model, in, path, query string
	}{
		{"tfl.arrivals", "arrivals", `{"stop":"` + stop + `"}`, "/StopPoint/" + stop + "/Arrivals", ""},
		{"tfl.stop_search", "stop_search", `{"query":"Oxford Circus"}`, "/StopPoint/Search/Oxford Circus", "modes=bus"},
		{"tfl.status", "status", `{"lines":["453","88"]}`, "/Line/453,88/Status", ""},
		{"tfl.journey", "journey", `{"from":"` + stop + `","to":"940GZZLUKSX"}`, "/Journey/JourneyResults/" + stop + "/to/940GZZLUKSX", ""},
	} {
		before := len(srv.Requests())
		tool, _ := r.Tool(tc.name)
		if tool == nil {
			t.Errorf("no tool %s registered", tc.name)
			continue
		}
		var schema struct {
			Type string `json:"type"`
		}
		if tool.Name() != tc.model || json.Unmarshal(tool.Schema(), &schema) != nil || schema.Type != "object" {
			t.Errorf("%s: name %q, schema %s; want %q and an object schema", tc.name, tool.Name(), tool.Schema(), tc.model)
		}
		call(t, r, tc.name, tc.in)
		reqs := srv.Requests()[before:]
		if len(reqs) != 1 || reqs[0].Method != "GET" || reqs[0].Path != tc.path || reqs[0].Query != tc.query {
			t.Errorf("%s: fixturesrv saw %+v; want one GET %s?%s", tc.name, reqs, tc.path, tc.query)
		}
	}
	for _, req := range srv.Requests() {
		if req.Method != "GET" {
			t.Errorf("a tool sent %s %s; want only GETs", req.Method, req.Path)
		}
	}

	// What arrivals gives back holds the facts an answer is grounded on: the
	// soonest is LTZ1849's 453 to Marylebone, 117 s away at 23:15:58.
	var got []map[string]any
	if err := json.Unmarshal(call(t, r, "tfl.arrivals", `{"stop":"`+stop+`"}`), &got); err != nil || len(got) != 16 {
		t.Fatalf("arrivals: %d entries, %v; want 16", len(got), err)
	}
	if got[0]["lineName"] != "453" || got[0]["destinationName"] != "Marylebone" || got[0]["expectedArrival"] != "2026-10-31T23:15:58Z" || got[0]["timeToStation"] != 117.0 {
		t.Errorf("arrivals: the first is %v; want 453 to Marylebone at 2026-10-31T23:15:58Z, 117 s", got[0])
	}
}

// TestToolsSendTheirUserAgent (S1-3, 17.2a, R2.10): TfL answers Go's default
// User-Agent with 403, so each of ask's four tools sends llm-bar's own. Every
// request fixturesrv records starts "llm-bar/", has a version after the
// slash, and never names Go-http-client.
func TestToolsSendTheirUserAgent(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/StopPoint/"+stop+"/Arrivals", fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	srv.Script("/StopPoint/Search/Oxford Circus", fixturesrv.Reply{File: "tfl/stop_search.json"})
	srv.Script("/Line/453,88/Status", fixturesrv.Reply{File: "tfl/line_status.json"})
	srv.Script("/Journey/JourneyResults/"+stop+"/to/940GZZLUKSX", fixturesrv.Reply{File: "tfl/journey.json"})
	r := toolRegistry(t, srv, nil)

	for name, in := range map[string]string{
		"tfl.arrivals":    `{"stop":"` + stop + `"}`,
		"tfl.stop_search": `{"query":"Oxford Circus"}`,
		"tfl.status":      `{"lines":["453","88"]}`,
		"tfl.journey":     `{"from":"` + stop + `","to":"940GZZLUKSX"}`,
	} {
		before := len(srv.Requests())
		call(t, r, name, in)
		reqs := srv.Requests()[before:]
		if len(reqs) != 1 {
			t.Errorf("%s: fixturesrv saw %d requests; want 1", name, len(reqs))
			continue
		}
		ua := reqs[0].Header.Get("User-Agent")
		version, ok := strings.CutPrefix(ua, "llm-bar/")
		if !ok || version == "" || strings.ContainsAny(version, " \t/") || strings.Contains(ua, "Go-http-client") {
			t.Errorf("%s sent User-Agent %q; want llm-bar/<version>, never Go-http-client", name, ua)
		}
	}
}

// TestToolTimesOutIn4s (S1-3, task 17.2h, ADR 0018 §After the fourth run):
// a TfL tool waits at most 4 s for TfL, so one stalled call can't hold a
// question past N3's 10 s. Against fixturesrv answering each of the four
// tools' requests only after 30 s, each tool gives an error within 4.5 s,
// which ask gives the model as unavailable (17.2d). None gives up before
// 3.5 s, so TfL has its 4 s.
func TestToolTimesOutIn4s(t *testing.T) {
	const stall = 30 * time.Second
	srv := fixtures(t)
	srv.Script("/StopPoint/"+stop+"/Arrivals", fixturesrv.Reply{File: "tfl/arrivals_1.json", Delay: stall})
	srv.Script("/StopPoint/Search/Oxford Circus", fixturesrv.Reply{File: "tfl/stop_search.json", Delay: stall})
	srv.Script("/Line/453,88/Status", fixturesrv.Reply{File: "tfl/line_status.json", Delay: stall})
	srv.Script("/Journey/JourneyResults/"+stop+"/to/940GZZLUKSX", fixturesrv.Reply{File: "tfl/journey.json", Delay: stall})
	r := toolRegistry(t, srv, nil)

	type result struct {
		name string
		took time.Duration
		err  error
	}
	ins := map[string]string{
		"tfl.arrivals":    `{"stop":"` + stop + `"}`,
		"tfl.stop_search": `{"query":"Oxford Circus"}`,
		"tfl.status":      `{"lines":["453","88"]}`,
		"tfl.journey":     `{"from":"` + stop + `","to":"940GZZLUKSX"}`,
	}
	results := make(chan result, len(ins))
	for name, in := range ins {
		tool, ok := r.Tool(name)
		if !ok {
			t.Fatalf("no tool %s registered", name)
		}
		go func() {
			start := time.Now()
			_, err := tool.Call(context.Background(), json.RawMessage(in))
			results <- result{name, time.Since(start), err}
		}()
	}
	for range ins {
		res := <-results
		t.Logf("%s: %v after %v", res.name, res.err, res.took.Round(time.Millisecond))
		if res.err == nil || res.took > 4500*time.Millisecond || res.took < 3500*time.Millisecond {
			t.Errorf("%s, against TfL stalling %v, gave error %v after %v; want an error after 4s, within 4.5s", res.name, stall, res.err, res.took.Round(time.Millisecond))
		}
	}
}
