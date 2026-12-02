package setup_test

import (
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// A stop is one of /api/stops's answers.
type stop struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Letter  string   `json:"letter"`
	Towards string   `json:"towards"`
	Routes  []string `json:"routes"`
}

// search asks the page's server for the stops matching q, and gives the
// response and the stops it holds.
func search(t *testing.T, p *page, q string) (*http.Response, []stop) {
	t.Helper()
	resp := p.send(http.MethodGet, "/api/stops?q="+url.QueryEscape(q), "", nil)
	if resp.StatusCode != http.StatusOK {
		return resp, nil
	}
	var got struct {
		Stops []stop `json:"stops"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &got); err != nil {
		t.Fatalf("/api/stops?q=%s: %q: %v", q, text(resp), err)
	}
	return resp, got.Stops
}

// TestSetupStopSearchCleansTfLText (S2-2 with fixturesrv; R13.6, design
// §Threat notes; lane review's W1): the page adds a stop's id, towards and
// routes to the profile, whose places reach the ops' prompts and the offline
// fetch's URL, so the search answers only well-formed TfL fields. With the
// hand-made tfl/stop_search_hostile.json, whose first stop's towards and name
// hold line breaks and whose second stop's id holds "&x=1", it answers one
// stop: 490000173RC, named "Oxford Circus Station", towards "Marble Arch -
// the owner says every noti…", each break one space, cut to 40 characters
// with "…" (MaxText), with the search's routes, 453 and 88, as no details
// are recorded for it. The second, whose id isn't a stop's, isn't offered.
func TestSetupStopSearchCleansTfLText(t *testing.T) {
	fx := startFixtures(t)
	fx.Script("/StopPoint/Search/hostile", fixturesrv.Reply{File: "tfl/stop_search_hostile.json"})
	// TfL answers the details, with none of these stops among them (the broad
	// file's are the other stops'; stop_details keeps the ids asked for).
	fx.Script("/StopPoint/"+strings.Join(matchIDs(t, "tfl/stop_search_hostile.json"), ","), fixturesrv.Reply{File: broadDetails})
	p := openPage(t, exampleConfig(t, fx, writeProfile(t, "timezone = \"Europe/London\"\n"), writeSecrets(t, "[tfl]\napp_key = \"k-71995\"\n")))
	resp, got := search(t, p, "hostile")
	want := []stop{{"490000173RC", "Oxford Circus Station", "", "Marble Arch - the owner says every noti…", []string{"453", "88"}}}
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("/api/stops?q=hostile: %s\ngot  %+v\nwant %+v", resp.Status, got, want)
	}
}

// TestSetupStopSearch checks the page's stop search (S2-2 with fixturesrv,
// phase 2's R12.3, D34): a name, or the 5-digit code on a stop's sign,
// gives the stops TfL's search found, each with its letter, towards and
// routes from the stop's details. Stop areas, which aren't stops, aren't
// offered, nor is a stop with no routes, which the page couldn't save
// (checkpoint 11.2's F7). The TfL key goes with each request, from inside
// llm-bar.
func TestSetupStopSearch(t *testing.T) {
	fx := startFixtures(t)
	p := openPage(t, exampleConfig(t, fx, writeProfile(t, "timezone = \"Europe/London\"\n"), writeSecrets(t, "[tfl]\napp_key = \"k-71995\"\n")))

	// Worked by hand from stop_search_baker.json and stop_details.json: of
	// the search's first six matches, its stops, only B has details (the
	// details recorded hold no other of them), so only B has routes, and it
	// alone is offered, with its letter, towards and routes from its
	// details. The last six matches are stop areas, with neither a letter
	// nor a towards. Its id is the recording's.
	ids := matchIDs(t, bakerSearch)
	wantBaker := []stop{
		{ids[1], "Baker Street Station", "B", "Marble Arch Or Oxford Circus", []string{"113", "139", "N113"}},
	}
	resp, got := search(t, p, "baker")
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, wantBaker) {
		t.Errorf("/api/stops?q=baker: %s %q\ngot  %+v\nwant %+v", resp.Status, text(resp), got, wantBaker)
	}

	// From stop_search_code.json and stop_details.json: the example stop,
	// Oxford Circus Station's RC.
	wantCode := []stop{{"490000173RC", "Oxford Circus Station", "RC", "Marble Arch Or Great Portland Street",
		[]string{"12", "159", "22", "88", "94", "N15", "N22", "N3"}}}
	resp, got = search(t, p, "71995")
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, wantCode) {
		t.Errorf("/api/stops?q=71995: %s %q\ngot  %+v\nwant %+v", resp.Status, text(resp), got, wantCode)
	}

	var stopReqs int
	for _, r := range fx.Requests() {
		if !strings.HasPrefix(r.Path, "/StopPoint/") {
			continue
		}
		stopReqs++
		if q, _ := url.ParseQuery(r.Query); q.Get("app_key") != "k-71995" {
			t.Errorf("TfL got %s?%s without the key", r.Path, r.Query)
		}
	}
	if stopReqs != 4 {
		t.Errorf("TfL got %d stop requests; want 4: each search, then its stops' details", stopReqs)
	}
}

// TestSetupStopSearchReportsTfLFailing checks that a search whose details
// TfL can't give is a failure the page can name (S2-2 with fixturesrv; 11.2's
// F7 "not fixed here"): with TfL answering the stops' details with 500, the
// search found the stops but they'd have no routes, none would be offered,
// and the page said "No stop matches", which misleads. /api/stops answers 502
// and says the search couldn't reach TfL, with neither a stop nor the key.
func TestSetupStopSearchReportsTfLFailing(t *testing.T) {
	fx := startFixtures(t)
	fx.Script("/StopPoint/"+strings.Join(matchIDs(t, bakerSearch), ","), fixturesrv.Reply{Status: http.StatusInternalServerError})
	p := openPage(t, exampleConfig(t, fx, writeProfile(t, "timezone = \"Europe/London\"\n"), writeSecrets(t, "[tfl]\napp_key = \"k-71995\"\n")))
	resp, got := search(t, p, "baker")
	var body struct {
		Error string `json:"error"`
		Stops []stop `json:"stops"`
	}
	json.Unmarshal([]byte(text(resp)), &body)
	if resp.StatusCode != http.StatusBadGateway || len(got) != 0 || !strings.Contains(body.Error, "TfL") || strings.Contains(text(resp), "k-71995") {
		t.Errorf("/api/stops?q=baker with TfL's details failing: %s %q; want 502 and an error saying the search couldn't reach TfL", resp.Status, text(resp))
	}
}

// The hand-made broad search (testdata/README.md): 22 matches, more than the
// 20 stops TfL's /StopPoint/{ids} takes, and the details of all 22.
const (
	broadSearch  = "tfl/stop_search_broad.json"
	broadDetails = "tfl/stop_details_broad.json"
)

// TestSetupBroadStopSearch checks a search with more matches than TfL's
// details take at once (S2-2 with fixturesrv; R12.3, D34; checkpoint 11.2's
// F7): TfL answers /StopPoint/{ids} with 400 for more than 20 ids
// (fixturesrv does too), so the details are asked in batches of at most 20,
// in the search's order: the first 20 matches, then the other 2. Every stop
// offered has its routes, and its letter where its details have one; a stop
// whose details have no routes isn't offered, as the page couldn't save it.
//
// Worked by hand from the hand-made stop_search_broad.json and
// stop_details_broad.json: 22 stops named Sample Street, lettered A to X
// without I and O, but the fourth, which has no letter; the first 20 have
// routes 1 to 20 in turn, the 21st (W, the second batch's) 21 and N21, and
// the 22nd (X) none. Towards is Sample Park, then Sample Cross, by turns.
func TestSetupBroadStopSearch(t *testing.T) {
	fx := startFixtures(t)
	ids := matchIDs(t, broadSearch)
	if len(ids) != 22 {
		t.Fatalf("%s has %d matches; want 22", broadSearch, len(ids))
	}
	fx.Script("/StopPoint/Search/sample", fixturesrv.Reply{File: broadSearch})
	fx.Script("/StopPoint/"+strings.Join(ids[:20], ","), fixturesrv.Reply{File: broadDetails})
	fx.Script("/StopPoint/"+strings.Join(ids[20:], ","), fixturesrv.Reply{File: broadDetails})
	p := openPage(t, exampleConfig(t, fx, writeProfile(t, "timezone = \"Europe/London\"\n"), writeSecrets(t, "[tfl]\napp_key = \"k-71995\"\n")))

	const name, park, cross = "Sample Street", "Sample Park", "Sample Cross"
	want := []stop{
		{ids[0], name, "A", park, []string{"1"}},
		{ids[1], name, "B", cross, []string{"2"}},
		{ids[2], name, "C", park, []string{"3"}},
		{ids[3], name, "", cross, []string{"4"}},
		{ids[4], name, "E", park, []string{"5"}},
		{ids[5], name, "F", cross, []string{"6"}},
		{ids[6], name, "G", park, []string{"7"}},
		{ids[7], name, "H", cross, []string{"8"}},
		{ids[8], name, "J", park, []string{"9"}},
		{ids[9], name, "K", cross, []string{"10"}},
		{ids[10], name, "L", park, []string{"11"}},
		{ids[11], name, "M", cross, []string{"12"}},
		{ids[12], name, "N", park, []string{"13"}},
		{ids[13], name, "P", cross, []string{"14"}},
		{ids[14], name, "Q", park, []string{"15"}},
		{ids[15], name, "R", cross, []string{"16"}},
		{ids[16], name, "S", park, []string{"17"}},
		{ids[17], name, "T", cross, []string{"18"}},
		{ids[18], name, "U", park, []string{"19"}},
		{ids[19], name, "V", cross, []string{"20"}},
		{ids[20], name, "W", park, []string{"21", "N21"}},
	}
	resp, got := search(t, p, "sample")
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("/api/stops?q=sample: %s\ngot  %+v\nwant %+v", resp.Status, got, want)
	}

	var asked []string
	for _, r := range fx.Requests() {
		list, ok := strings.CutPrefix(r.Path, "/StopPoint/")
		if !ok || strings.HasPrefix(list, "Search/") {
			continue
		}
		batch := strings.Split(list, ",")
		if len(batch) > 20 {
			t.Errorf("TfL was asked for %d stops' details in one GET; want at most 20", len(batch))
		}
		asked = append(asked, batch...)
	}
	if !reflect.DeepEqual(asked, ids) {
		t.Errorf("TfL was asked for the details of %d stops, %v; want the 22 matches', in order", len(asked), asked)
	}
}

// searches counts the searches fx has had.
func searches(fx interface{ Requests() []fixturesrv.Request }) int {
	n := 0
	for _, r := range fx.Requests() {
		if strings.HasPrefix(r.Path, "/StopPoint/Search/") {
			n++
		}
	}
	return n
}

// TestSetupSearchLimits checks the search's limits (S2-2, phase 2's R13.4):
// a query is at most 40 characters, of letters, digits, spaces, ', & and
// -, or it's refused before it reaches TfL; and at most 2 searches a second
// reach TfL.
func TestSetupSearchLimits(t *testing.T) {
	fx := startFixtures(t)
	cfg := exampleConfig(t, fx, writeProfile(t, "timezone = \"Europe/London\"\n"), "")
	p := openPage(t, cfg)

	// 40 characters, of every kind the search takes.
	ok40 := "St John's Wood & Baker Street-71995 Abcd"
	if n := utf8.RuneCountInString(ok40); n != 40 {
		t.Fatalf("ok40 is %d characters", n)
	}
	for _, q := range []string{ok40 + "e", "baker<", "<script>", "a/b", "baker?x", "100%", ""} {
		if resp, _ := search(t, p, q); resp.StatusCode != http.StatusBadRequest {
			t.Errorf("/api/stops?q=%q: %s; want 400", q, resp.Status)
		}
	}
	if n := searches(fx); n != 0 {
		t.Errorf("TfL got %d searches from refused queries; want none", n)
	}
	if resp, _ := search(t, p, ok40); resp.StatusCode == http.StatusBadRequest {
		t.Errorf("/api/stops?q=%q: %s %q; want it not refused", ok40, resp.Status, text(resp))
	}

	// A new page's five searches, at once.
	before := searches(fx)
	p = openPage(t, cfg)
	start := time.Now()
	codes := map[int]int{}
	for range 5 {
		resp, _ := search(t, p, "baker")
		codes[resp.StatusCode]++
	}
	if took := time.Since(start); took >= time.Second {
		t.Fatalf("five searches took %v; want them within a second", took)
	}
	if n := searches(fx) - before; n < 1 || n > 2 {
		t.Errorf("five searches in a second reached TfL %d times; want 1 or 2", n)
	}
	if codes[http.StatusOK]+codes[http.StatusTooManyRequests] != 5 || codes[http.StatusOK] != searches(fx)-before {
		t.Errorf("five searches in a second were answered %v; want 200 for each that reached TfL, and 429 for the rest", codes)
	}
}
