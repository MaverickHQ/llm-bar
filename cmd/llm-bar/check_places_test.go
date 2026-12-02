package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// Lane host's tests of check --live's places (phase 4's task 2.4, S1-1;
// R12.1, R12.3, D65), against the foundation's recordings at the docs'
// example stop (testdata/tfl/, task 1.6). repocheck keeps every stop id but
// the example's out of the code (R13.3), so a test reads the others from the
// recordings.

// tflRecording is the recording testdata/tfl/name.
func tflRecording(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "tfl", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// editRecording is the recording name, decoded, changed by edit, and
// encoded again: a hand-made answer, for what no recording holds.
func editRecording(t *testing.T, name string, edit func(map[string]any)) []byte {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(tflRecording(t, name), &m); err != nil {
		t.Fatal(err)
	}
	edit(m)
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// placesServer is fixturesrv on a root holding files, with each of
// scripts' paths answered by its file there.
func placesServer(t *testing.T, files map[string][]byte, scripts map[string]string) *fixturesrv.Server {
	t.Helper()
	root := t.TempDir()
	for name, b := range files {
		if err := os.WriteFile(filepath.Join(root, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	srv, err := fixturesrv.Start(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	for path, file := range scripts {
		srv.Script(path, fixturesrv.Reply{File: file})
	}
	return srv
}

// placesApp is an app whose [profile] has one place, home, at stop with
// route, and whose one source, the place's arrivals, fetches from base, so
// the tfl pack's tools do too.
func placesApp(t *testing.T, base, stop, route string) string {
	return writeApp(t, fmt.Sprintf(`[app]
name = "demo"

[profile.places.home]
tfl_stop = %q
walk     = "4m"
routes   = [%q]

[sources.arrivals]
pack     = "tfl.arrivals"
base_url = %q
places   = "${profile.places}"
every    = "30s"
`, stop, route, base))
}

// TestCheckLiveRefusesAStopPair (S1-1; R12.1, D65): a place whose stop is
// the example's pair (stoppoint_single.json's naptanId, answered with
// stoppoint_pair.json) gives no arrivals of its own, so check --live exits 1
// with D65's line, naming each of the pair's stops with its direction and
// the code on its sign. TfL's answer for the pair has no codes; a stop asked
// for by its own id has its code on the answer's top. RC's answer is
// stoppoint_single.json, code 71995; no recording holds RG's, so its answer
// here is RC's with the code made up, 00000.
func TestCheckLiveRefusesAStopPair(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	var single struct {
		NaptanID string `json:"naptanId"`
		Children []struct {
			NaptanID string `json:"naptanId"`
		} `json:"children"`
	}
	if err := json.Unmarshal(tflRecording(t, "stoppoint_single.json"), &single); err != nil {
		t.Fatal(err)
	}
	if len(single.Children) != 2 || single.Children[0].NaptanID != "490000173RC" {
		t.Fatalf("stoppoint_single.json's children are %+v; want RC, the example's stop, then RG", single.Children)
	}
	pair, rg := single.NaptanID, single.Children[1].NaptanID
	srv := placesServer(t, map[string][]byte{
		"pair.json":  tflRecording(t, "stoppoint_pair.json"),
		"rc.json":    tflRecording(t, "stoppoint_single.json"),
		"rg.json":    editRecording(t, "stoppoint_single.json", func(m map[string]any) { m["smsCode"] = "00000" }),
		"empty.json": []byte("[]"),
	}, map[string]string{
		"/StopPoint/" + pair:               "pair.json",
		"/StopPoint/490000173RC":           "rc.json",
		"/StopPoint/" + rg:                 "rg.json",
		"/StopPoint/" + pair + "/Arrivals": "empty.json", // a pair's arrivals: none
	})
	app := placesApp(t, srv.URL, pair, "453")

	stdout, stderr, code := llmBar(t, "check", "--live", "-c", app)
	t.Logf("check --live:\n%s", stdout)
	want := "places.home.tfl_stop: a stop pair; choose one of its stops: " +
		"490000173RC (->N, towards Baker Street Or Great Portand Street, code 71995), " +
		rg + " (->S, towards Trafalgar Square Or Green Park, code 00000)"
	if code != 1 || !strings.Contains(stdout, "  "+want+"\n") {
		t.Errorf("check --live with a stop pair: exit %d, stdout:\n%s\nstderr %q; want exit 1 and the line\n  %s", code, stdout, stderr, want)
	}
	if strings.Contains(stdout, "warning") {
		t.Errorf("check --live with a stop pair warned of its routes:\n%s\nwant only the pair refused", stdout)
	}
}

// TestCheckLiveRefusesAStopTflCantGive (S1-1; R12, D65): a place whose stop
// TfL doesn't know (fixturesrv answers 404 to its StopPoint, and an empty
// list to its arrivals, so the poll source itself passes) is refused by
// check --live with a line at places.home.tfl_stop naming the stop, and
// exit 1, as a stop that can't give arrivals. Added by the lane's review,
// for behaviour 2.4 already had: it was green when written.
func TestCheckLiveRefusesAStopTflCantGive(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	srv := placesServer(t, map[string][]byte{"empty.json": []byte("[]")},
		map[string]string{"/StopPoint/STOPNONE/Arrivals": "empty.json"})
	app := placesApp(t, srv.URL, "STOPNONE", "453")

	stdout, stderr, code := llmBar(t, "check", "--live", "-c", app)
	t.Logf("check --live:\n%s", stdout)
	if code != 1 || !strings.Contains(stdout, "\n  places.home.tfl_stop: STOPNONE: ") || strings.Contains(stdout, "warning") {
		t.Errorf("check --live with a stop TfL doesn't know: exit %d, stdout:\n%s\nstderr %q; want exit 1, the line places.home.tfl_stop: STOPNONE: <TfL's error>, and no warning", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "arrivals  200") {
		t.Errorf("check --live's poll source: stdout:\n%s\nwant arrivals fetched with 200, so the exit is the place's refusal alone", stdout)
	}
}

// near453 are the stops of the 453 (line_stoppoints.json) within 1 km of the
// example stop, RC, nearest first, less RC itself, by name (its spaces
// collapsed) and letter: worked out with jq from the recording's positions
// (haversine, a 6371 km Earth), from RG at 18 m to Great Portland Street
// Station E at 938 m. Regent's Park Station B, at 1051 m, is the nearest
// beyond.
var near453 = [][2]string{
	{"Oxford Circus Station / Regent Street", "RG"},
	{"Oxford Circus Stn / Margaret Street", "RF"},
	{"Oxford Circus Station / Margaret Street", "RD"},
	{"Conduit Street / Hamleys Toy Store", "M"},
	{"Conduit Street / Hamleys Toy Store", "T"},
	{"Beak Street", "L"},
	{"Beak Street", "V"},
	{"New Cavendish Street", "->W"},
	{"Piccadilly Circus", "E"},
	{"Piccadilly Circus", "F"},
	{"Portland Place", "K"},
	{"Regent Street / St James's", "Y"},
	{"Haymarket / Charles Il Street", "P"},
	{"Great Portland Street Station", "F"},
	{"Great Portland Street Station", "E"},
}

// TestCheckLiveWarnsOnARouteThatDoesntCall (S1-1; R12.3, D65): a place's
// route that isn't among its stop's routes gives a warning naming the stops
// within 1 km of it that have the route (line_stops, from
// line_stoppoints.json), one a line, nearest first, and check --live still
// exits 0, as nothing else is wrong. The stop's answer is
// stoppoint_single.json with the 453 taken from RC's routes, as phase 2's
// recording of RC had them (stop_details.json, 2026-11-01). With the answer
// as recorded, the 453 calls there, and there's no warning.
func TestCheckLiveWarnsOnARouteThatDoesntCall(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	no453 := editRecording(t, "stoppoint_single.json", func(m map[string]any) {
		for _, c := range m["children"].([]any) {
			c := c.(map[string]any)
			if c["naptanId"] != "490000173RC" {
				continue
			}
			c["lines"] = slices.DeleteFunc(c["lines"].([]any), func(l any) bool { return l.(map[string]any)["name"] == "453" })
		}
	})
	srv := placesServer(t, map[string][]byte{
		"rc_no453.json": no453,
		"rc.json":       tflRecording(t, "stoppoint_single.json"),
		"line453.json":  tflRecording(t, "line_stoppoints.json"),
		"arrivals.json": tflRecording(t, "arrivals_1.json"),
	}, map[string]string{
		"/StopPoint/490000173RC":          "rc_no453.json",
		"/Line/453/StopPoints":            "line453.json",
		"/StopPoint/490000173RC/Arrivals": "arrivals.json",
	})
	app := placesApp(t, srv.URL, "490000173RC", "453")

	// The ids of near453, from the recording.
	type routeStop struct {
		NaptanID   string `json:"naptanId"`
		StopType   string `json:"stopType"`
		CommonName string `json:"commonName"`
		StopLetter string `json:"stopLetter"`
	}
	var route []routeStop
	if err := json.Unmarshal(tflRecording(t, "line_stoppoints.json"), &route); err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, n := range near453 {
		i := slices.IndexFunc(route, func(s routeStop) bool {
			return s.StopType == "NaptanPublicBusCoachTram" && strings.Join(strings.Fields(s.CommonName), " ") == n[0] && s.StopLetter == n[1]
		})
		if i < 0 {
			t.Fatalf("line_stoppoints.json has no stop %s %s", n[0], n[1])
		}
		want = append(want, route[i].NaptanID)
	}

	stdout, stderr, code := llmBar(t, "check", "--live", "-c", app)
	t.Logf("check --live:\n%s", stdout)
	lines := strings.Split(stdout, "\n")
	head := slices.IndexFunc(lines, func(l string) bool {
		return strings.HasPrefix(l, "  places.home.routes: warning: 453 doesn't call at 490000173RC")
	})
	var named []string
	for i := head + 1; head >= 0 && i < len(lines) && strings.HasPrefix(lines[i], "    "); i++ {
		named = append(named, strings.Fields(lines[i])[0])
	}
	if code != 0 || head < 0 || !slices.Equal(named, want) {
		t.Errorf("check --live with the 453 not calling at the place's stop: exit %d, stdout:\n%s\nstderr %q\nnamed %q; want exit 0 and a warning naming, nearest first, %q", code, stdout, stderr, named, want)
	}

	srv.Script("/StopPoint/490000173RC", fixturesrv.Reply{File: "rc.json"})
	if stdout, stderr, code := llmBar(t, "check", "--live", "-c", app); code != 0 || strings.Contains(stdout, "warning") {
		t.Errorf("check --live with the 453 calling at the place's stop: exit %d, stdout:\n%s\nstderr %q; want exit 0 and no warning", code, stdout, stderr)
	}
}
