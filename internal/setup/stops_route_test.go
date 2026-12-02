package setup_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// Lane page's tests of the search by route (phase 4's task 4.2, S2-2; R14,
// D67), against the foundation's recording of route 453's stops,
// testdata/tfl/line_stoppoints.json (task 1.6).

// routeStop is one of a route search's answers: a stop, with the code on
// its sign.
type routeStop struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Letter  string   `json:"letter"`
	Towards string   `json:"towards"`
	Routes  []string `json:"routes"`
	Code    string   `json:"code"`
}

// routeSearch asks the page's server for the stops matching q, and gives
// the response, its stops, with their codes, and its hint.
func routeSearch(t *testing.T, p *page, q string) (*http.Response, []routeStop, string) {
	t.Helper()
	resp := p.send(http.MethodGet, "/api/stops?q="+q, "", nil)
	var got struct {
		Stops []routeStop `json:"stops"`
		Hint  string      `json:"hint"`
	}
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal([]byte(text(resp)), &got); err != nil {
			t.Fatalf("/api/stops?q=%s: %q: %v", q, text(resp), err)
		}
	}
	return resp, got.Stops, got.Hint
}

// lineStopID is the id of the stop of line_stoppoints.json with name and
// letter, read from the recording: repocheck keeps every stop id but the
// example's out of the code (R13.3).
func lineStopID(t *testing.T, name, letter string) string {
	t.Helper()
	var stops []struct {
		NaptanID   string `json:"naptanId"`
		StopType   string `json:"stopType"`
		CommonName string `json:"commonName"`
		StopLetter string `json:"stopLetter"`
	}
	if err := json.Unmarshal(tflFile(t, "line_stoppoints.json"), &stops); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, s := range stops {
		if s.StopType == "NaptanPublicBusCoachTram" && s.CommonName == name && s.StopLetter == letter {
			ids = append(ids, s.NaptanID)
		}
	}
	if len(ids) != 1 {
		t.Fatalf("line_stoppoints.json has %d stops named %q, letter %q: %v; want one", len(ids), name, letter, ids)
	}
	return ids[0]
}

// homeAtTheExample is a profile whose one place, home, is the example stop,
// RC, at its position in the recordings (51.51462, -0.14194: the pair's,
// RC's in stoppoint_single.json and RC's in line_stoppoints.json), as lat
// and lon of its own.
const homeAtTheExample = `timezone = "Europe/London"

[places.home]
tfl_stop = "490000173RC"
walk     = "4m"
routes   = ["453"]
lat      = 51.51462
lon      = -0.14194
`

// TestStopSearchByRoute (S2-2 with fixturesrv; R14.1, R14.2, D67): with a
// home place at the example stop's position, /api/stops?q=453 answers route
// 453's stops within 1 km of home, through the tfl pack's line_stops, nearest
// first, each with its name, letter, towards, routes and code.
//
// Worked out from line_stoppoints.json's positions (an equirectangular
// distance from 51.51462, -0.14194; the nearest stop left out is Regent's
// Park Station B, at 1052 m, and the farthest kept is Great Portland Street
// Station E, at 939 m, so the cut is clear): its 79 stops (the 34 pairs and
// 4 clusters aren't stops) hold 16 within 1 km, below, in metres. TfL's
// answer has no stop's code (smsCode is null in each), so each code is "".
// The names keep TfL's own spacing, and a towards longer than 40 characters
// is cut with "…", as the name search's are (TestSetupStopSearchCleansTfLText).
//
// Home's own lat and lon are its position. A profile whose home has none,
// as a page-made one, is at its stop's position, which TfL's stop_info
// gives: the same 16.
func TestStopSearchByRoute(t *testing.T) {
	const (
		oxReg   = "Oxford Circus Station  / Regent Street"
		conduit = "Conduit Street / Hamleys Toy Store"
		picc    = "Piccadilly Circus"
		gps     = "Great Portland Street Station"
	)
	all := []string{"12", "139", "159", "453", "88", "N109", "N118", "N136", "N15", "N18", "N3"}
	north := []string{"453", "88", "N118", "N18"}
	// at is the stop of line_stoppoints.json named name, with letter, as the
	// search answers it, with no code.
	at := func(name, letter, towards string, routes []string) routeStop {
		return routeStop{lineStopID(t, name, letter), name, letter, towards, routes, ""}
	}
	// Nearest first, each after its distance from home, in metres.
	want := []routeStop{
		// 0: the example stop, home's own.
		at(oxReg, "RC", "Baker Street Or Great Portand Street", []string{"12", "139", "22", "453", "88", "N118", "N15", "N18", "N22", "N3"}),
		// 19
		at(oxReg, "RG", "Trafalgar Square Or Green Park", []string{"12", "139", "159", "22", "453", "88", "N109", "N118", "N136", "N15", "N18", "N22", "N3"}),
		// 148
		at("Oxford Circus Stn  / Margaret Street", "RF", "Trafalgar Square Or Green Park", []string{"12", "139", "22", "453", "88", "N109", "N118", "N136", "N15", "N18", "N22", "N3"}),
		// 264
		at("Oxford Circus Station  / Margaret Street", "RD", "Camden Town Or Marylebone", north),
		// 279, 292
		at(conduit, "M", "Great Portland St Or Marble Arch", all),
		at(conduit, "T", "Parliament Square", all),
		// 420, 433
		at("Beak Street", "L", "Baker Street Or Great Portland Street", all),
		at("Beak Street", "V", "Aldwych", all),
		// 600
		at("New Cavendish Street", "->W", "Piccadilly Circus", north),
		// 615: TfL's "Baker Street, Great Portland Street Or Marble Arch", cut to 40 (MaxText)
		at(picc, "E", "Baker Street, Great Portland Street Or …", all),
		// 625
		at(picc, "F", "Aldwych Or Parliament Square", all),
		// 702
		at("Portland Place", "K", "Camden Or Marylebone", north),
		// 827
		at("Regent Street / St James's", "Y", "Hyde Park Corner Or Oxford Circus", []string{"12", "139", "159", "453", "88", "N109", "N136", "N15", "N3"}),
		// 926
		at("Haymarket / Charles Il Street", "P", "Parliament Square", []string{"12", "159", "453", "88", "N109", "N118", "N136", "N18", "N3", "N97"}),
		// 927, 939
		at(gps, "F", "Camden Or Marylebone", north),
		at(gps, "E", "Oxford Circus", north),
	}
	if want[0].ID != "490000173RC" {
		t.Fatalf("line_stoppoints.json's RC is %s; want the example stop", want[0].ID)
	}

	// The GETs each search makes of TfL: line_stops; and, for a home with no
	// position of its own, stop_info.
	for _, c := range []struct {
		name, profile string
		tfl           int
	}{
		{"home with its own position", homeAtTheExample, 1},
		{"home at its stop's position", strings.Replace(homeAtTheExample, "lat      = 51.51462\nlon      = -0.14194\n", "", 1), 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			fx := startFixtures(t)
			fx.Script("/Line/453/StopPoints", fixturesrv.Reply{File: "tfl/line_stoppoints.json"})
			fx.Script("/StopPoint/490000173RC", fixturesrv.Reply{File: "tfl/stoppoint_single.json"})
			p := openPage(t, exampleConfig(t, fx, writeProfile(t, c.profile), ""))
			resp, got, _ := routeSearch(t, p, "453")
			if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, want) {
				t.Errorf("/api/stops?q=453: %s\ngot  %+v\nwant %+v", resp.Status, got, want)
			}
			if n := len(fx.Requests()); n != c.tfl {
				t.Errorf("the search made %d requests of TfL, %+v; want %d", n, fx.Requests(), c.tfl)
			}
		})
	}
}

// TestStopSearchByRouteWithoutHome (S2-2 with fixturesrv; R14.3, D67): with
// no home place (the profile has no places of its own: the app's example
// place isn't the owner's, O-33), /api/stops?q=453 has nothing to look
// near, so it answers no stops and "Search for your stop by name or code
// first", and calls TfL no more than once.
func TestStopSearchByRouteWithoutHome(t *testing.T) {
	fx := startFixtures(t)
	fx.Script("/Line/453/StopPoints", fixturesrv.Reply{File: "tfl/line_stoppoints.json"})
	fx.Script("/StopPoint/490000173RC", fixturesrv.Reply{File: "tfl/stoppoint_single.json"})
	p := openPage(t, exampleConfig(t, fx, writeProfile(t, "timezone = \"Europe/London\"\n"), ""))
	resp, got, hint := routeSearch(t, p, "453")
	if resp.StatusCode != http.StatusOK || len(got) != 0 || hint != "Search for your stop by name or code first" {
		t.Errorf("/api/stops?q=453 with no home: %s %q; want 200, no stops and the hint %q", resp.Status, text(resp), "Search for your stop by name or code first")
	}
	if n := len(fx.Requests()); n > 1 {
		t.Errorf("the search made %d requests of TfL, %+v; want at most 1", n, fx.Requests())
	}
}
