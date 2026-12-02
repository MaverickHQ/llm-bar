package setup_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// Lane page's tests of the setup page's stop save (phase 4's task 4.1, S2-2;
// R12.2, D65), against the foundation's recordings at the docs' example stop
// (testdata/tfl/, task 1.6). repocheck keeps every stop id but the example's
// out of the code (R13.3), so a test reads the others from the recordings.

// tflFile is the recording testdata/tfl/name.
func tflFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "testdata", "tfl", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A pairStop is one of a stop pair's stops, as the save's refusal names it.
type pairStop struct {
	ID      string `json:"id"`
	Letter  string `json:"letter"`
	Towards string `json:"towards"`
	Code    string `json:"code"`
}

// pairServer is TfL as fixturesrv, on a root of its own, answering the
// example's stop pair and each of its two stops by their ids, as TfL
// answers them (D65): the pair's own id with stoppoint_pair.json, which has
// no codes; the example stop, RC, with stoppoint_single.json, the pair with
// RC's code, 71995, on its top. No recording holds RG's answer, so it's
// RC's with the code made up, 00000, as lane host's check test makes it. It
// gives the pair's id and RG's, read from the recording.
func pairServer(t *testing.T) (fx *fixturesrv.Server, pair, rg string) {
	t.Helper()
	single := tflFile(t, "stoppoint_single.json")
	var s struct {
		NaptanID string `json:"naptanId"`
		Children []struct {
			NaptanID string `json:"naptanId"`
		} `json:"children"`
	}
	if err := json.Unmarshal(single, &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Children) != 2 || s.Children[0].NaptanID != "490000173RC" {
		t.Fatalf("stoppoint_single.json's children are %+v; want RC, the example's stop, then RG", s.Children)
	}
	pair, rg = s.NaptanID, s.Children[1].NaptanID
	var m map[string]any
	if err := json.Unmarshal(single, &m); err != nil {
		t.Fatal(err)
	}
	m["smsCode"] = "00000"
	rgAnswer, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	for name, b := range map[string][]byte{"pair.json": tflFile(t, "stoppoint_pair.json"), "rc.json": single, "rg.json": rgAnswer} {
		if err := os.WriteFile(filepath.Join(root, name), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fx, err = fixturesrv.Start(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fx.Close)
	fx.Script("/StopPoint/"+pair, fixturesrv.Reply{File: "pair.json"})
	fx.Script("/StopPoint/490000173RC", fixturesrv.Reply{File: "rc.json"})
	fx.Script("/StopPoint/"+rg, fixturesrv.Reply{File: "rg.json"})
	return fx, pair, rg
}

// homeAt is goodDraft with one place, home, at stop.
func homeAt(t *testing.T, stop string) map[string]any {
	d := goodDraft(t)
	d["places"] = []any{
		map[string]any{"name": "home", "tfl_stop": stop, "walk": "4m", "direction": "towards Marylebone", "routes": []any{"453"}},
	}
	return d
}

// TestStopSaveRefusesAStopPair (S2-2 with fixturesrv; R12.2, D65): a stop
// pair gives no arrivals of its own, so saving a place whose stop is the
// example's pair answers 422, with check's kind of problem at
// places.home.tfl_stop, and the pair's two stops, each with its id, letter,
// towards and the code on its sign, to choose from; and writes nothing: the
// profile is unchanged, no .bak, and serve isn't asked to reload. Expected,
// from the recordings: RC, towards Baker Street Or Great Portand Street
// (TfL's spelling), code 71995; RG, towards Trafalgar Square Or Green Park,
// code 00000 (made up, above). Saving the example stop itself, a single
// stop, still works.
func TestStopSaveRefusesAStopPair(t *testing.T) {
	fx, pair, rg := pairServer(t)
	serve := startFakeServe(t)
	profile := writeProfile(t, handWritten)
	cfg := exampleConfig(t, fx, profile, "")
	cfg.Ctl = serve.path
	p := openPage(t, cfg)
	base := stateHash(t, p)
	before := stat(t, profile)

	resp := p.send(http.MethodPost, "/api/save", saveBody(t, homeAt(t, pair), base), nil)
	var res struct {
		Problems []string `json:"problems"`
		Pairs    []struct {
			Place string     `json:"place"`
			ID    string     `json:"id"`
			Stops []pairStop `json:"stops"`
		} `json:"pairs"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &res); err != nil {
		t.Fatalf("/api/save with a stop pair: %s %q: %v", resp.Status, text(resp), err)
	}
	wantStops := []pairStop{
		{"490000173RC", "RC", "Baker Street Or Great Portand Street", "71995"},
		{rg, "RG", "Trafalgar Square Or Green Park", "00000"},
	}
	if resp.StatusCode != http.StatusUnprocessableEntity || len(res.Pairs) != 1 ||
		res.Pairs[0].Place != "home" || res.Pairs[0].ID != pair || !reflect.DeepEqual(res.Pairs[0].Stops, wantStops) {
		t.Errorf("/api/save with home at the stop pair %s: %s %q\nwant 422 and the pair at home, with its stops %+v", pair, resp.Status, text(resp), wantStops)
	}
	wantLine := profile + ": places.home.tfl_stop: a stop pair; choose one of its stops: " +
		"490000173RC (stop RC, towards Baker Street Or Great Portand Street, code 71995), " +
		rg + " (stop RG, towards Trafalgar Square Or Green Park, code 00000)"
	if !reflect.DeepEqual(res.Problems, []string{wantLine}) {
		t.Errorf("/api/save with a stop pair: problems %q\nwant [%q]", res.Problems, wantLine)
	}
	if after := stat(t, profile); after != before {
		t.Errorf("a refused stop pair changed the profile: %+v, then %+v", before, after)
	}
	if _, err := os.Stat(profile + ".bak"); !os.IsNotExist(err) {
		t.Errorf("a refused stop pair made the .bak (%v)", err)
	}
	if got := serve.got(); len(got) != 0 {
		t.Errorf("a refused stop pair asked serve for %+v; want nothing", got)
	}

	// The example stop, a single stop, saves.
	resp = p.send(http.MethodPost, "/api/save", saveBody(t, homeAt(t, "490000173RC"), base), nil)
	if resp.StatusCode != http.StatusOK {
		t.Errorf("/api/save with home at the example stop: %s %q; want 200", resp.Status, text(resp))
	}
	a, problems := config.Load(cfg.App, profile, "", config.WithRegistry(registry()))
	if len(problems) > 0 || len(a.Profile.Places) != 1 || a.Profile.Places[0].Stop != "490000173RC" {
		t.Errorf("after saving the example stop, the profile loads with places %+v and problems %v; want home at 490000173RC", a.Profile.Places, problems)
	}
	if got := serve.got(); len(got) != 1 || got[0].T != ctl.TypeReload {
		t.Errorf("serve was asked for %+v; want one reload, the single stop's save", got)
	}
}

// TestStopsStationSaveRefusesAStopPair (S2-2 with fixturesrv; R12.2, D65;
// lane page's review): the Setup line's stops station saves its part of the
// draft (station "stops", app.js's saveStation), not the whole draft as
// TestStopSaveRefusesAStopPair's saves do. That save is refused the same
// way: 422, with the pair at home and its two stops, and nothing written.
func TestStopsStationSaveRefusesAStopPair(t *testing.T) {
	fx, pair, _ := pairServer(t)
	serve := startFakeServe(t)
	profile := writeProfile(t, handWritten)
	cfg := exampleConfig(t, fx, profile, "")
	cfg.Ctl = serve.path
	p := openPage(t, cfg)
	before := stat(t, profile)

	body, err := json.Marshal(map[string]any{"draft": homeAt(t, pair), "base": stateHash(t, p), "station": "stops"})
	if err != nil {
		t.Fatal(err)
	}
	resp := p.send(http.MethodPost, "/api/save", string(body), nil)
	var res struct {
		Pairs []struct {
			Place string     `json:"place"`
			ID    string     `json:"id"`
			Stops []pairStop `json:"stops"`
		} `json:"pairs"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &res); err != nil {
		t.Fatalf("/api/save of the stops station with a stop pair: %s %q: %v", resp.Status, text(resp), err)
	}
	if resp.StatusCode != http.StatusUnprocessableEntity || len(res.Pairs) != 1 ||
		res.Pairs[0].Place != "home" || res.Pairs[0].ID != pair || len(res.Pairs[0].Stops) != 2 {
		t.Errorf("/api/save of the stops station with home at the stop pair %s: %s %q\nwant 422 and the pair at home, with its two stops", pair, resp.Status, text(resp))
	}
	if after := stat(t, profile); after != before {
		t.Errorf("a refused stop pair changed the profile: %+v, then %+v", before, after)
	}
	if _, err := os.Stat(profile + ".bak"); !os.IsNotExist(err) {
		t.Errorf("a refused stop pair made the .bak (%v)", err)
	}
	if got := serve.got(); len(got) != 0 {
		t.Errorf("a refused stop pair asked serve for %+v; want nothing", got)
	}
}
