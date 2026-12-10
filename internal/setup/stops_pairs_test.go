package setup_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// Lane stops's tests of the name search (phase 6's S6-1, D77, R1): a
// search by a stop's name finds stop pairs and clusters, which aren't stops,
// so the page offers their stops, from the batched details it already asks.

// The foundation's recordings of 2026-12-08's "Oxford Circus" search (task
// 0.2, testdata/README.md): five matches, four stop pairs and a stop
// cluster, and the details of all five, with their children.
const (
	pairsSearch  = "tfl/stop_search_pairs.json"
	pairsDetails = "tfl/stop_details_pairs.json"
)

// pairsCounted is the number of stops 0.2 counted in the recording, by
// hand and not by the code (RUNLOG.md, 0.2): the matches' distinct direct
// children of type NaptanPublicBusCoachTram with a letter or an indicator, a
// Towards, or both, and at least one line. Ten children, of which one has a
// letter but neither a Towards nor a line.
const pairsCounted = 9

// startPairs serves the recordings for the "Oxford Circus" search, and opens
// the page on the example app fetching from them.
func startPairs(t *testing.T) (*fixturesrv.Server, *page) {
	return startSearch(t, "Oxford Circus", pairsSearch, pairsDetails)
}

// startSearch serves the search file for a search of q, and the details file
// for /StopPoint/{its matches' ids}, and opens the page on the example app
// fetching from them.
func startSearch(t *testing.T, q, search, details string) (*fixturesrv.Server, *page) {
	t.Helper()
	fx := startFixtures(t)
	fx.Script("/StopPoint/Search/"+q, fixturesrv.Reply{File: search})
	fx.Script("/StopPoint/"+strings.Join(matchIDs(t, search), ","), fixturesrv.Reply{File: details})
	p := openPage(t, exampleConfig(t, fx, writeProfile(t, "timezone = \"Europe/London\"\n"), writeSecrets(t, "[tfl]\napp_key = \"k-71995\"\n")))
	return fx, p
}

// childIDs are the ids of the direct children of the stops in the details
// file, in its order. The repository names no stop but the example's
// outside testdata/ (internal/repocheck), so they're read from the file.
func childIDs(t *testing.T, details string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "testdata", details))
	if err != nil {
		t.Fatal(err)
	}
	var stops []struct {
		Children []struct {
			ID string `json:"naptanId"`
		} `json:"children"`
	}
	if err := json.Unmarshal(data, &stops); err != nil {
		t.Fatalf("%s: %v", details, err)
	}
	var ids []string
	for _, s := range stops {
		for _, c := range s.Children {
			ids = append(ids, c.ID)
		}
	}
	return ids
}

// The foundation's hand-made searches and details (task 0.2,
// testdata/README.md), for what the recording can't show.
const (
	dupSearch   = "tfl/stop_search_made_dup.json"
	dupDetails  = "tfl/stop_details_made_dup.json"
	manySearch  = "tfl/stop_search_made_many.json"
	manyDetails = "tfl/stop_details_made_many.json"
	badSearch   = "tfl/stop_search_made_bad.json"
	badDetails  = "tfl/stop_details_made_bad.json"
)

// TestStopsOfferEachOnce (S6-1, R1.3, D77): a stop that's a match and also
// a matched pair's child is offered once, in the match's place. In 0.2's
// made dup, the matches are the example's pair, Oxford Circus Station /
// Regent Street, then RD, then the example stop, RC, which is the pair's
// first child, with RG. Worked by hand from the files: the pair isn't a
// stop, so its stops come first, RG alone, as RC is a match later; then RD
// and RC, as matches, each from its own details.
func TestStopsOfferEachOnce(t *testing.T) {
	_, p := startSearch(t, "Oxford Circus", dupSearch, dupDetails)
	matches, kids := matchIDs(t, dupSearch), childIDs(t, dupDetails)
	if len(matches) != 3 || matches[2] != "490000173RC" || len(kids) != 2 || kids[0] != "490000173RC" {
		t.Fatalf("%s's matches %v and %s's children %v; want RC the third match and the pair's first child", dupSearch, matches, dupDetails, kids)
	}
	const regent, margaret = "Oxford Circus Station  / Regent Street", "Oxford Circus Station  / Margaret Street"
	want := []stop{
		{kids[1], regent, "RG", "Trafalgar Square Or Green Park", []string{"12", "139", "159", "22", "453", "88", "N109", "N118", "N136", "N15", "N18", "N22", "N3"}},
		{matches[1], margaret, "RD", "Camden Town Or Marylebone", []string{"453", "88", "N118", "N18"}},
		{"490000173RC", regent, "RC", "Baker Street Or Great Portand Street", []string{"12", "139", "22", "453", "88", "N118", "N15", "N18", "N22", "N3"}},
	}
	resp, got := search(t, p, "Oxford Circus")
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("/api/stops?q=Oxford Circus on the made dup: %s\ngot  %+v\nwant %+v", resp.Status, got, want)
	}
}

// maxOffered is the most stops a search offers (R1.4).
const maxOffered = 30

// TestStopsCapAt30 (S6-1, R1.4, D77): in 0.2's made many, 12 pairs of 3
// stops (36), the search offers 30, in TfL's order: the first ten pairs'
// stops. Worked by hand from the files: pair n's stops are Sample Road n's
// A towards Sample Park, B towards Sample Cross and C towards Sample Green,
// each on route 100+n alone.
func TestStopsCapAt30(t *testing.T) {
	_, p := startSearch(t, "Sample Road", manySearch, manyDetails)
	kids := childIDs(t, manyDetails)
	if len(kids) != 36 {
		t.Fatalf("%s has %d children; want 36", manyDetails, len(kids))
	}
	var want []stop
	for i, id := range kids[:maxOffered] {
		n, side := i/3+1, i%3
		want = append(want, stop{id, fmt.Sprintf("Sample Road %d", n), []string{"A", "B", "C"}[side],
			[]string{"Sample Park", "Sample Cross", "Sample Green"}[side], []string{fmt.Sprint(100 + n)}})
	}
	resp, got := search(t, p, "Sample Road")
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("/api/stops?q=Sample Road on the made many: %s, %d stops\ngot  %+v\nwant %d: %+v", resp.Status, len(got), got, len(want), want)
	}
}

// TestStopsChildrenCleaned (S6-1, R1.6, D77; phase 2's lane review's W1): a
// pair's stops are TfL's text too, and go through the page's cleaning as a
// match does. In 0.2's made bad, the pair Sample Lane's children are A,
// whose id is "bad id!", B, on 201 and "N 201", and C, towards "Sample
// Green", a line break, "Or Sample Park". Worked by hand: A isn't offered;
// B is, on 201 alone; C is, towards "Sample Green Or Sample Park".
func TestStopsChildrenCleaned(t *testing.T) {
	_, p := startSearch(t, "Sample Lane", badSearch, badDetails)
	kids := childIDs(t, badDetails)
	if len(kids) != 3 || kids[0] != "bad id!" {
		t.Fatalf("%s's children are %q; want 3, the first \"bad id!\"", badDetails, kids)
	}
	want := []stop{
		{kids[1], "Sample Lane", "B", "Sample Cross", []string{"201"}},
		{kids[2], "Sample Lane", "C", "Sample Green Or Sample Park", []string{"201"}},
	}
	resp, got := search(t, p, "Sample Lane")
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("/api/stops?q=Sample Lane on the made bad: %s\ngot  %q\nwant %q", resp.Status, got, want)
	}
}

// TestStopsOldAnswerStillServed (S6-1, R1.7; a guard): on 2026-10-31's
// recorded "Oxford Circus" search, stop_search.json, and the recorded
// stop_details.json, 1.0.0 offered the example stop alone, and so does the
// page now. Worked by hand from the files: of the search's eight matches,
// RC, RG and Z are stops, and the rest stop areas; the details hold RC (and
// Baker Street Station's B) but not RG, Z or the areas, and the search
// gives no lines, so RG has no routes and wasn't offered, nor was Z, with
// neither a letter nor a towards. RC is offered with its details' letter,
// towards and routes. With no area's details, no pair's stops are added.
func TestStopsOldAnswerStillServed(t *testing.T) {
	_, p := startSearch(t, "Oxford Circus", "tfl/stop_search.json", "tfl/stop_details.json")
	want := []stop{{"490000173RC", "Oxford Circus Station", "RC", "Marble Arch Or Great Portland Street",
		[]string{"12", "159", "22", "88", "94", "N15", "N22", "N3"}}}
	resp, got := search(t, p, "Oxford Circus")
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(got, want) {
		t.Errorf("/api/stops?q=Oxford Circus on 2026-10-31's recordings: %s\ngot  %+v\nwant 1.0.0's %+v", resp.Status, got, want)
	}
}

// TestStopsRequestCount (S6-1, R1.5, D77; a guard): the pairs' stops come
// from the details the search already asks for, so "Oxford Circus" asks TfL
// twice: one search, then one details request for its five matches.
func TestStopsRequestCount(t *testing.T) {
	fx, p := startPairs(t)
	before := len(fx.Requests())
	if resp, got := search(t, p, "Oxford Circus"); resp.StatusCode != http.StatusOK || len(got) != pairsCounted {
		t.Fatalf("/api/stops?q=Oxford Circus: %s, %d stops; want %d", resp.Status, len(got), pairsCounted)
	}
	var paths []string
	for _, r := range fx.Requests()[before:] {
		paths = append(paths, r.Method+" "+r.Path)
	}
	want := []string{"GET /StopPoint/Search/Oxford Circus", "GET /StopPoint/" + strings.Join(matchIDs(t, pairsSearch), ",")}
	if !reflect.DeepEqual(paths, want) {
		t.Errorf("TfL was asked %q; want %q", paths, want)
	}
}

// TestStopsNameSearchOffersPairStops (S6-1, R1.1, R1.2; the lane's tracer):
// the newcomer searches "Oxford Circus", and TfL's matches are all stop
// areas, which 1.0.0 didn't offer, so it offered none (F1). The page offers
// the stops 0.2 counted, each with a letter or a towards, and a route.
func TestStopsNameSearchOffersPairStops(t *testing.T) {
	_, p := startPairs(t)
	resp, got := search(t, p, "Oxford Circus")
	if resp.StatusCode != http.StatusOK || len(got) != pairsCounted {
		t.Fatalf("/api/stops?q=Oxford%%20Circus: %s, %d stops offered; want %d\n%+v", resp.Status, len(got), pairsCounted, got)
	}
	for _, s := range got {
		if s.Letter == "" && s.Towards == "" || len(s.Routes) == 0 {
			t.Errorf("offered %+v; want a letter or a towards, and at least one route", s)
		}
	}
}

// TestStopsPairStopsInTfLOrder (S6-1, R1.1, R1.6; added by the lane's
// review, as the tracer counts the stops but doesn't name them): on the
// recording, the page offers the very stops 0.2 counted, once each, in TfL's
// order of the matches and each match's children in TfL's order, and no
// match itself, as each is a stop pair or cluster. Worked by hand from the
// files with jq: the search's five matches are, in order, the pairs of
// Cavendish Place (CA) and Henrietta Place (HB, OT), the cluster of Great
// Titchfield Street (OP, OJ), and the pairs of Margaret Street (RE, RD, RF)
// and Regent Street (RC, RG); the details hold them in the same order. OT,
// the third child, has a letter but neither a towards nor a line, so it
// isn't offered.
func TestStopsPairStopsInTfLOrder(t *testing.T) {
	_, p := startPairs(t)
	kids := childIDs(t, pairsDetails)
	if len(kids) != 10 {
		t.Fatalf("%s has %d children; want 10", pairsDetails, len(kids))
	}
	wantIDs := slices.Concat(kids[:2], kids[3:])
	wantLetters := []string{"CA", "HB", "OP", "OJ", "RE", "RD", "RF", "RC", "RG"}
	resp, got := search(t, p, "Oxford Circus")
	var ids, letters []string
	for _, s := range got {
		ids, letters = append(ids, s.ID), append(letters, s.Letter)
	}
	if resp.StatusCode != http.StatusOK || !reflect.DeepEqual(ids, wantIDs) || !reflect.DeepEqual(letters, wantLetters) {
		t.Errorf("/api/stops?q=Oxford Circus: %s\ngot  %v, letters %v\nwant %v, letters %v", resp.Status, ids, letters, wantIDs, wantLetters)
	}
}
