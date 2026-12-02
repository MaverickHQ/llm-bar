package setup_test

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/core/router"
	"github.com/MaverickHQ/llm-bar/internal/ctl"
	"github.com/MaverickHQ/llm-bar/internal/setup"
)

// A fakeServe is serve's side of the control socket (S2-2's fake at serve's
// boundary): it records each request and answers it ok.
type fakeServe struct {
	path string
	mu   sync.Mutex
	reqs []ctl.Request
}

// startFakeServe listens on a control socket in a new short directory
// (macOS's socket paths are at most 104 bytes) until the test ends.
func startFakeServe(t *testing.T) *fakeServe {
	t.Helper()
	dir, err := os.MkdirTemp("", "lbctl")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &fakeServe{path: filepath.Join(dir, "ctl.sock")}
	record := func(_ context.Context, req ctl.Request) ctl.Reply {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.reqs = append(f.reqs, req)
		return ctl.Reply{OK: true}
	}
	srv, err := ctl.Listen(f.path, map[string]ctl.Handler{ctl.TypeReload: record, ctl.TypeOn: record, ctl.TypeOff: record})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { srv.Serve(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	return f
}

// got are the requests so far, oldest first.
func (f *fakeServe) got() []ctl.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]ctl.Request(nil), f.reqs...)
}

// handWritten is an owner's hand-written profile, with a comment the page
// can't keep.
const handWritten = `# my profile, by hand
timezone = "Europe/London"

[places.home]
tfl_stop  = "490000173RC"
walk      = "4m"
direction = "towards Marylebone"
routes    = ["453", "88"]
`

// stateHash is the profile's hash, as /api/state gives it.
func stateHash(t *testing.T, p *page) string {
	t.Helper()
	resp := p.send(http.MethodGet, "/api/state", "", nil)
	var state struct {
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &state); err != nil || resp.StatusCode != http.StatusOK || state.Hash == "" {
		t.Fatalf("GET /api/state: %s %q (%v); want its hash", resp.Status, text(resp), err)
	}
	return state.Hash
}

// saveBody is /api/save's body: draft, on base.
func saveBody(t *testing.T, draft map[string]any, base string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"draft": draft, "base": base})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// goodDraft is a whole profile the page could send: the example's stop as
// home, and Baker Street's B (read from the recording) as a second place,
// with every section the page sets (design §The profile, after the page).
func goodDraft(t *testing.T) map[string]any {
	return map[string]any{
		"timezone":     "Europe/London",
		"quiet_hours":  "22:30-06:45",
		"tube_lines":   []any{"victoria", "central"},
		"tube_station": "Oxford Circus",
		"places": []any{
			map[string]any{"name": "home", "tfl_stop": "490000173RC", "walk": "4m", "direction": "towards Marylebone", "routes": []any{"453", "88"}},
			map[string]any{"name": "work", "tfl_stop": matchIDs(t, bakerSearch)[1], "walk": "6m", "direction": "towards Oxford Circus", "routes": []any{"139"}},
		},
		"session":  map[string]any{"default": "1h", "warn": false},
		"sessions": []any{map[string]any{"days": "Tue,Thu", "at": "07:30", "for": "90m"}},
		"display":  map[string]any{"theme": "tracker", "bright": 70, "dim": 5, "tones_per_hour": 2, "tube_on_board": true},
		"llm":      map[string]any{"provider": "claude", "daily_usd": 0.5, "brief_at": "07:40"},
	}
}

// phaseOne is the owner's kind of profile, phase 1's form: the lines at the
// top, a tube line among them, and a place with no routes of its own.
const phaseOne = `timezone = "Europe/London"
lines = ["139", "victoria", "274"]

[places.home]
tfl_stop  = "490000173RC"
walk      = "4m"
direction = "towards Marylebone"
`

// TestSetupFirstSaveOfAPhaseOneProfileKeepsItsLines checks that the page's
// draft of a phase-1-form profile gives home the profile's lines as its
// routes, never the app's example routes, and that saving the draft as it
// stands keeps them (S2-3's save handler; checkpoint 11.2's F12).
func TestSetupFirstSaveOfAPhaseOneProfileKeepsItsLines(t *testing.T) {
	fx := startFixtures(t)
	profile := writeProfile(t, phaseOne)
	cfg := exampleConfig(t, fx, profile, "")
	p := openPage(t, cfg)

	resp := p.send(http.MethodGet, "/api/state", "", nil)
	var state struct {
		Hash    string         `json:"hash"`
		Profile map[string]any `json:"profile"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &state); err != nil {
		t.Fatalf("GET /api/state: %s %q: %v", resp.Status, text(resp), err)
	}
	resp = p.send(http.MethodPost, "/api/save", saveBody(t, state.Profile, state.Hash), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("saving the draft as read: %s %q; want 200", resp.Status, text(resp))
	}
	a, problems := config.Load(cfg.App, profile, "", config.WithRegistry(registry()))
	if len(problems) > 0 {
		t.Fatalf("the saved profile doesn't load: %v", problems)
	}
	if got := a.Profile.Places[0].Routes; !reflect.DeepEqual(got, []string{"139", "274"}) {
		t.Errorf("home's routes after the first save are %q; want the routes among the profile's lines, [139 274]", got)
	}
}

// TestSetupSaveRefusesNoPlaces checks that a draft with no places is
// refused, by check and by a save (S2-2; the pre-board review's W3): with no
// [places.*] in the file, the app's example place, and its weather, came
// back as the owner's. The problem names places, and nothing is written.
func TestSetupSaveRefusesNoPlaces(t *testing.T) {
	fx := startFixtures(t)
	serve := startFakeServe(t)
	profile := writeProfile(t, handWritten)
	cfg := exampleConfig(t, fx, profile, "")
	cfg.Ctl = serve.path
	p := openPage(t, cfg)
	base := stateHash(t, p)
	none := goodDraft(t)
	none["places"] = []any{}
	before := stat(t, profile)
	for _, path := range []string{"/api/check", "/api/save"} {
		resp := p.send(http.MethodPost, path, saveBody(t, none, base), nil)
		var res struct {
			Problems []string `json:"problems"`
		}
		json.Unmarshal([]byte(text(resp)), &res)
		want := http.StatusUnprocessableEntity
		if path == "/api/check" {
			want = http.StatusOK
		}
		found := false
		for _, pr := range res.Problems {
			found = found || strings.Contains(pr, "places") && strings.Contains(pr, "at least one")
		}
		if resp.StatusCode != want || !found {
			t.Errorf("%s with no places: %s %q; want %d and a problem naming places, at least one", path, resp.Status, text(resp), want)
		}
	}
	if after := stat(t, profile); after != before {
		t.Errorf("a draft with no places changed the profile: %+v, then %+v", before, after)
	}
	if got := serve.got(); len(got) != 0 {
		t.Errorf("a draft with no places asked serve for %+v; want nothing", got)
	}
}

// TestSetupSaveChecksThenWrites checks a save (S2-2, phase 2's R12.9,
// R13.5): a draft check refuses isn't written; a good one is written with
// mode 0600 and loads to its values; the hand-written file is kept once as
// travel-bar.toml.bak; and serve is asked to reload.
func TestSetupSaveChecksThenWrites(t *testing.T) {
	fx := startFixtures(t)
	serve := startFakeServe(t)
	profile := writeProfile(t, handWritten)
	cfg := exampleConfig(t, fx, profile, "")
	cfg.Ctl = serve.path
	p := openPage(t, cfg)
	base := stateHash(t, p)

	// A fourth place: check's problem names it (R10.1), and nothing changes.
	ids := matchIDs(t, bakerSearch)
	four := goodDraft(t)
	four["places"] = []any{
		map[string]any{"name": "home", "tfl_stop": "490000173RC", "walk": "4m", "routes": []any{"453"}},
		map[string]any{"name": "gym", "tfl_stop": ids[0], "walk": "5m", "routes": []any{"13"}},
		map[string]any{"name": "work", "tfl_stop": ids[1], "walk": "6m", "routes": []any{"139"}},
		map[string]any{"name": "pool", "tfl_stop": ids[2], "walk": "7m", "routes": []any{"274"}},
	}
	before := stat(t, profile)
	for _, path := range []string{"/api/check", "/api/save"} {
		resp := p.send(http.MethodPost, path, saveBody(t, four, base), nil)
		var res struct {
			Problems []string `json:"problems"`
		}
		json.Unmarshal([]byte(text(resp)), &res)
		want := http.StatusUnprocessableEntity
		if path == "/api/check" {
			want = http.StatusOK
		}
		found := false
		for _, pr := range res.Problems {
			found = found || strings.Contains(pr, "places.pool") && strings.Contains(pr, "a fourth place")
		}
		if resp.StatusCode != want || !found {
			t.Errorf("%s with a fourth place: %s %q; want %d and check's problem for places.pool", path, resp.Status, text(resp), want)
		}
	}
	if after := stat(t, profile); after != before {
		t.Errorf("a refused draft changed the profile: %+v, then %+v", before, after)
	}
	if _, err := os.Stat(profile + ".bak"); !os.IsNotExist(err) {
		t.Errorf("a refused draft made the .bak (%v)", err)
	}
	if got := serve.got(); len(got) != 0 {
		t.Errorf("a refused draft asked serve for %+v; want nothing", got)
	}

	// A good draft: check passes, and the save writes it.
	resp := p.send(http.MethodPost, "/api/check", saveBody(t, goodDraft(t), base), nil)
	var checked struct {
		Problems []string `json:"problems"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &checked); err != nil || resp.StatusCode != http.StatusOK || len(checked.Problems) != 0 {
		t.Errorf("/api/check with a good draft: %s %q; want 200 and no problems", resp.Status, text(resp))
	}
	resp = p.send(http.MethodPost, "/api/save", saveBody(t, goodDraft(t), base), nil)
	var saved struct {
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &saved); err != nil || resp.StatusCode != http.StatusOK || saved.Hash == "" || saved.Hash == base {
		t.Fatalf("/api/save with a good draft: %s %q; want 200 and the new hash", resp.Status, text(resp))
	}
	if h := stateHash(t, p); h != saved.Hash {
		t.Errorf("after the save, /api/state's hash is %s; the save gave %s", h, saved.Hash)
	}
	if mode := stat(t, profile).mode.Perm(); mode != 0o600 {
		t.Errorf("the saved profile's mode is %04o; want 0600", mode)
	}
	a, problems := config.Load(cfg.App, profile, "", config.WithRegistry(registry()))
	if len(problems) > 0 {
		t.Fatalf("the saved profile doesn't load: %v", problems)
	}
	// Phase 1's parsed profile (F20): the app's timezone, its commute window
	// and quiet hours, which the page keeps as the draft carried them.
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	commute, err := router.ParseWindow("Mon-Fri", "07:30-09:00")
	if err != nil {
		t.Fatal(err)
	}
	quiet, err := router.ParseWindow("", "22:30-06:45")
	if err != nil {
		t.Fatal(err)
	}
	want := config.Profile{
		Timezone: "Europe/London", Location: london,
		Windows:     map[string]router.Window{"commute": commute},
		WindowText:  map[string]string{"commute": "Mon-Fri 07:30-09:00"},
		QuietHours:  quiet,
		TubeLines:   []string{"victoria", "central"},
		TubeStation: "Oxford Circus",
		Lines:       []string{"453", "88", "139"},
		Places: []config.Place{
			{Name: "home", Stop: "490000173RC", Walk: 4 * time.Minute, Direction: "towards Marylebone", Routes: []string{"453", "88"}},
			{Name: "work", Stop: ids[1], Walk: 6 * time.Minute, Direction: "towards Oxford Circus", Routes: []string{"139"}},
		},
		Display: config.Display{Theme: "tracker", Bright: 70, Dim: 5, TonesPerHour: 2, TubeOnBoard: true},
		Session: config.ProfileSession{Default: time.Hour, Warn: false},
		LLM:     config.ProfileLLM{Provider: "claude", DailyUSD: 0.5, BriefAt: "07:40"},
	}
	if !reflect.DeepEqual(a.Profile, want) {
		t.Errorf("the saved profile loads as\n%+v\nwant\n%+v", a.Profile, want)
	}
	if a.Session == nil || len(a.Session.Schedule) != 1 || a.Session.Default != time.Hour {
		t.Errorf("the saved profile's session is %+v; want default 1h and one planned session", a.Session)
	}

	// The hand-written file is kept, once, and serve reloads each save.
	bak := profile + ".bak"
	if st := stat(t, bak); st.content != handWritten || st.mode.Perm() != 0o600 {
		t.Errorf("the .bak holds %q, mode %04o; want the hand-written profile, 0600", st.content, st.mode.Perm())
	}
	second := goodDraft(t)
	second["display"].(map[string]any)["theme"] = "map"
	resp = p.send(http.MethodPost, "/api/save", saveBody(t, second, saved.Hash), nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a second save: %s %q; want 200", resp.Status, text(resp))
	}
	if st := stat(t, bak); st.content != handWritten {
		t.Errorf("after a second save, the .bak holds %q; want the hand-written profile still", st.content)
	}
	if a, _ := config.Load(cfg.App, profile, ""); a.Profile.Display.Theme != "map" {
		t.Errorf("after a second save, the theme is %q; want map", a.Profile.Display.Theme)
	}
	got := serve.got()
	if len(got) != 2 || got[0].T != ctl.TypeReload || got[1].T != ctl.TypeReload {
		t.Errorf("serve was asked for %+v; want reload, once for each save", got)
	}
}

// TestSetupSaveRefusesFourTubeLines checks the tube lines' cap at the page's
// save (S2-2, R4.1; the owner's choice for the pre-board review's P2,
// 2026-11-16): a draft with four tube lines is refused with
// check's problem at tube_lines, saying at most three, both by /api/check
// and by /api/save (422), and the profile on disk is unchanged: no write, no
// .bak, and serve isn't asked to reload. Three save.
func TestSetupSaveRefusesFourTubeLines(t *testing.T) {
	fx := startFixtures(t)
	serve := startFakeServe(t)
	profile := writeProfile(t, handWritten)
	cfg := exampleConfig(t, fx, profile, "")
	cfg.Ctl = serve.path
	p := openPage(t, cfg)
	base := stateHash(t, p)

	four := goodDraft(t)
	four["tube_lines"] = []any{"victoria", "central", "bakerloo", "circle"}
	before := stat(t, profile)
	for _, path := range []string{"/api/check", "/api/save"} {
		resp := p.send(http.MethodPost, path, saveBody(t, four, base), nil)
		var res struct {
			Problems []string `json:"problems"`
		}
		json.Unmarshal([]byte(text(resp)), &res)
		want := http.StatusUnprocessableEntity
		if path == "/api/check" {
			want = http.StatusOK
		}
		if resp.StatusCode != want || len(res.Problems) != 1 || !strings.Contains(res.Problems[0], "tube_lines") ||
			!strings.Contains(res.Problems[0], "at most three") {
			t.Errorf("%s with four tube lines: %s %q; want %d and check's one problem at tube_lines, at most three", path, resp.Status, text(resp), want)
		}
	}
	if after := stat(t, profile); after != before {
		t.Errorf("a refused draft changed the profile: %+v, then %+v", before, after)
	}
	if _, err := os.Stat(profile + ".bak"); !os.IsNotExist(err) {
		t.Errorf("a refused draft made the .bak (%v)", err)
	}
	if got := serve.got(); len(got) != 0 {
		t.Errorf("a refused draft asked serve for %+v; want nothing", got)
	}

	three := goodDraft(t)
	three["tube_lines"] = []any{"victoria", "central", "bakerloo"}
	if resp := p.send(http.MethodPost, "/api/save", saveBody(t, three, base), nil); resp.StatusCode != http.StatusOK {
		t.Errorf("a save with three tube lines: %s %q; want 200", resp.Status, text(resp))
	}
}

// TestSetupSaveRefusesStaleBase checks that a save on a profile that has
// changed on disk since the page read it is refused with 409, and the other
// change stays (S2-2, phase 2's R12.9): the page writes only over the file
// it showed.
func TestSetupSaveRefusesStaleBase(t *testing.T) {
	fx := startFixtures(t)
	serve := startFakeServe(t)
	profile := writeProfile(t, handWritten)
	cfg := exampleConfig(t, fx, profile, "")
	cfg.Ctl = serve.path
	p := openPage(t, cfg)
	base := stateHash(t, p)

	other := strings.Replace(handWritten, `walk      = "4m"`, `walk      = "9m"`, 1)
	if err := os.WriteFile(profile, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	resp := p.send(http.MethodPost, "/api/save", saveBody(t, goodDraft(t), base), nil)
	if resp.StatusCode != http.StatusConflict {
		t.Errorf("a save on the stale base: %s %q; want 409", resp.Status, text(resp))
	}
	if st := stat(t, profile); st.content != other {
		t.Errorf("after a stale save, the profile holds %q; want the other change kept", st.content)
	}
	if _, err := os.Stat(profile + ".bak"); !os.IsNotExist(err) {
		t.Errorf("a stale save made the .bak (%v)", err)
	}
	if got := serve.got(); len(got) != 0 {
		t.Errorf("a stale save asked serve for %+v; want nothing", got)
	}
	// On the base the page reads again, it saves.
	if resp := p.send(http.MethodPost, "/api/save", saveBody(t, goodDraft(t), stateHash(t, p)), nil); resp.StatusCode != http.StatusOK {
		t.Errorf("a save on the new base: %s %q; want 200", resp.Status, text(resp))
	}
}

// TestPhaseOneProfileKeepsItsTubeLines (S2-2; O-33, D39): a phase-1-form
// profile, with no tube_lines and no tube_station, opened on the page and
// saved, as a whole draft, then as the Stops and the Sessions and look
// stations' saves, writes no tube line or station as its own: the app's
// example lines aren't the owner's, and the page's draft doesn't show them
// as theirs.
func TestPhaseOneProfileKeepsItsTubeLines(t *testing.T) {
	profile := writeProfile(t, phaseOne)
	p := openPage(t, exampleConfig(t, startFixtures(t), profile, ""))
	draft, _ := pageDraft(t, p)
	for _, k := range []string{"tube_lines", "tube_station"} {
		if v, ok := draft[k]; ok {
			t.Errorf("the page's draft of a phase-1 profile has %s %v; want none: it's the app's example, not the owner's", k, v)
		}
	}
	for _, station := range []string{"", "stops", "look"} {
		draft, base := pageDraft(t, p)
		if resp := p.send(http.MethodPost, "/api/save", stationSave(t, station, draft, base), nil); resp.StatusCode != http.StatusOK {
			t.Fatalf("saving the phase-1 profile (station %q): %s %s", station, resp.Status, text(resp))
		}
		saved, err := os.ReadFile(profile)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := toml.Unmarshal(saved, &m); err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"tube_lines", "tube_station"} {
			if v, ok := m[k]; ok {
				t.Errorf("after a save (station %q), the profile has %s = %v of its own; want none (O-33)", station, k, v)
			}
		}
	}
}

// pageDraft is /api/state's draft, the profile as the page edits it, and
// its hash.
func pageDraft(t *testing.T, p *page) (map[string]any, string) {
	t.Helper()
	resp := p.send(http.MethodGet, "/api/state", "", nil)
	var state struct {
		Hash    string         `json:"hash"`
		Profile map[string]any `json:"profile"`
	}
	if err := json.Unmarshal([]byte(text(resp)), &state); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/state: %s %q (%v)", resp.Status, text(resp), err)
	}
	return state.Profile, state.Hash
}

// stationSave is /api/save's body for one station's save (R1.8): the page's
// whole draft, on base, and the station it's for.
func stationSave(t *testing.T, station string, draft map[string]any, base string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"draft": draft, "base": base, "station": station})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestStationSavesWithOthersMissing (S2-2; R1.8, D52): on an empty HOME, the
// Stops station saves the page's draft, as /api/state gives it, with a stop
// added, though the AI, Tube lines and Sessions and look aren't set and no
// key is: what's missing doesn't stop a station's save. It writes the
// profile, which the config's loader loads with that stop; it writes the
// Stops station's part alone, none of the app's example tube lines,
// [session], [display] or AI, so GET /api/setup lists those stations as to
// do, and so does the save's answer. A draft with a fourth place is wrong,
// so it's refused, with check's problem, and the file is as it was.
func TestStationSavesWithOthersMissing(t *testing.T) {
	cfg, _ := newcomerConfig(t)
	macProbes(t, firewallOff, false)
	p := openPage(t, cfg)
	draft, base := pageDraft(t, p)
	if places, _ := draft["places"].([]any); len(places) != 0 {
		t.Errorf("the page's draft on an empty HOME has places %v; want none: the app's example stop isn't the newcomer's (O-33)", places)
	}
	home := map[string]any{"name": "home", "tfl_stop": "490000173RC", "walk": "4m", "direction": "towards Marylebone", "routes": []any{"453", "88"}}
	draft["places"] = []any{home}
	resp := p.send(http.MethodPost, "/api/save", stationSave(t, "stops", draft, base), nil)
	var saved struct {
		Missing []string `json:"missing"`
	}
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(text(resp)), &saved) != nil {
		t.Fatalf("POST /api/save of the Stops station on an empty HOME: %s %q; want 200: what's missing doesn't stop it (D52)", resp.Status, text(resp))
	}
	if want := []string{"ai", "lines", "look"}; !reflect.DeepEqual(saved.Missing, want) {
		t.Errorf("the save's missing stations: %q; want %q, still to do", saved.Missing, want)
	}
	a, _ := config.Load(cfg.App, cfg.Profile, cfg.Secrets, config.WithRegistry(registry()))
	if len(a.Profile.Places) != 1 || a.Profile.Places[0].Stop != "490000173RC" {
		t.Errorf("the saved profile's places: %+v; want home, at the stop saved", a.Profile.Places)
	}
	got, _ := getSetup(t, p)
	want := map[string]string{"stops": setup.StationDone, "ai": setup.StationToDo, "lines": setup.StationToDo, "look": setup.StationToDo}
	for _, st := range got.Stations {
		if w, ok := want[st.ID]; ok && st.State != w {
			t.Errorf("after the Stops station's save, %s: %q; want %q", st.ID, st.State, w)
		}
	}

	before := stat(t, cfg.Profile)
	draft, base = pageDraft(t, p)
	places := []any{home}
	for i, name := range []string{"work", "gym", "pub"} {
		places = append(places, map[string]any{"name": name, "tfl_stop": matchIDs(t, bakerSearch)[i], "walk": "5m", "direction": "", "routes": []any{"13"}})
	}
	draft["places"] = places
	resp = p.send(http.MethodPost, "/api/save", stationSave(t, "stops", draft, base), nil)
	if resp.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(text(resp), "a fourth place") {
		t.Errorf("POST /api/save with a fourth place: %s %q; want 422 and check's problem, a fourth place (D52: wrong)", resp.Status, text(resp))
	}
	if after := stat(t, cfg.Profile); after != before {
		t.Errorf("a refused save changed the profile: %+v, then %+v", before, after)
	}
}
