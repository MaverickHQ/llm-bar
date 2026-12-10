package setup_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/config"
	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/internal/link/devsim"
	"github.com/MaverickHQ/llm-bar/internal/setup"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// The page itself (S2-2, phase 2's R12.1–R12.8, R13.2, R14.2, N10).

var (
	scriptTag   = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script\s*>`)
	srcAttr     = regexp.MustCompile(`(?i)\ssrc\s*=\s*"([^"]+)"`)
	styleAttr   = regexp.MustCompile(`(?i)<[^>]*\sstyle\s*=`)
	styleTag    = regexp.MustCompile(`(?i)<style\b`)
	handlerAttr = regexp.MustCompile(`(?i)<[^>]*\son[a-z]+\s*=`)
	stylesheet  = regexp.MustCompile(`(?i)<link\b[^>]*\brel\s*=\s*"stylesheet"[^>]*\bhref\s*=\s*"([^"]+)"`)
)

// TestPageHasNoInlineCode checks the served page (S2-2, R13.2, R12.2,
// R14.2; phase 3's 7.3): its HTML has no inline script body, no style
// attribute or element, and no on…= handler, so the policy needs no
// 'unsafe-inline'. Its scripts run in order, deferred: /painter.js;
// /steps.mjs, the Setup line's logic (S3-4), a module; ESP Web Tools'
// /esp-web-tools/10.4.0/install-button.js, a module (D45); then /app.js.
// Every asset it names, and every chunk of ESP Web Tools beside its button,
// is served with its type, and is one of pageFiles; steps.test.mjs isn't.
// It has the Setup and Manage views, the WebSerial and stopped notices, the
// Setup line's rail and legend, and the footer's credits, and neither it
// nor its script has the mockup's ribbon, Simulate menu or made-up data.
func TestPageHasNoInlineCode(t *testing.T) {
	p := openPage(t, exampleConfig(t, startFixtures(t), writeProfile(t, handWritten), ""))
	resp := p.send(http.MethodGet, "/", "", nil)
	html := text(resp)
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/html") {
		t.Fatalf("GET /: %s, %q", resp.Status, resp.Header.Get("Content-Type"))
	}
	const flasher = "/esp-web-tools/10.4.0/install-button.js"
	var scripts []string
	for _, m := range scriptTag.FindAllStringSubmatch(html, -1) {
		src := srcAttr.FindStringSubmatch(m[1])
		if src == nil || strings.TrimSpace(m[2]) != "" {
			t.Errorf("the page has an inline script: %.120q", m[0])
			continue
		}
		module := strings.Contains(m[1], `type="module"`)
		if module != (src[1] == "/steps.mjs" || src[1] == flasher) || (!module && !strings.Contains(m[1], " defer")) {
			t.Errorf("the page's script %s: %q; want the modules deferred as modules are, and the others with defer, so they run in order", src[1], m[1])
		}
		scripts = append(scripts, src[1])
	}
	if got, want := strings.Join(scripts, " "), "/painter.js /steps.mjs "+flasher+" /app.js"; got != want {
		t.Errorf("the page's scripts are %q; want %q", got, want)
	}
	files := setup.PageFiles()
	named := append([]string(nil), scripts...)
	for _, m := range regexp.MustCompile(`(?i)\s(?:src|href)\s*=\s*"(/[^"]*)"`).FindAllStringSubmatch(html, -1) {
		named = append(named, m[1])
	}
	chunks, err := filepath.Glob(filepath.Join("web", "esp-web-tools", "10.4.0", "*.js"))
	if err != nil || len(chunks) < 20 {
		t.Fatalf("ESP Web Tools' scripts: %d, %v", len(chunks), err)
	}
	for _, c := range chunks {
		named = append(named, "/"+filepath.ToSlash(strings.TrimPrefix(c, "web"+string(filepath.Separator))))
	}
	for _, path := range named {
		kind := map[string]string{".js": "text/javascript", ".mjs": "text/javascript", ".css": "text/css"}[filepath.Ext(path)]
		if kind == "" {
			continue
		}
		resp := p.send(http.MethodGet, path, "", nil)
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), kind) {
			t.Errorf("GET %s: %s, %q; want 200 and %s", path, resp.Status, resp.Header.Get("Content-Type"), kind)
		}
		if !slices.Contains(files, path) {
			t.Errorf("the page names %s, which isn't one of pageFiles %q", path, files)
		}
	}
	for _, path := range []string{"/steps.test.mjs", "/esp-web-tools/10.4.0/SOURCE.md", "/esp-web-tools/10.4.0/package.json"} {
		if resp := p.send(http.MethodGet, path, "", nil); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s: %s; want 404: it isn't the page's", path, resp.Status)
		}
	}
	for _, re := range []*regexp.Regexp{styleAttr, styleTag, handlerAttr} {
		if m := re.FindString(html); m != "" {
			t.Errorf("the page has inline code: %.120q", m)
		}
	}
	sheets := stylesheet.FindAllStringSubmatch(html, -1)
	if len(sheets) != 1 || sheets[0][1] != "/style.css" {
		t.Errorf("the page's stylesheets are %q; want /style.css alone", sheets)
	}
	bodies := map[string]string{}
	for path, kind := range map[string]string{
		"/painter.js": "text/javascript", "/app.js": "text/javascript", "/style.css": "text/css", "/dotfont.json": "application/json",
	} {
		resp := p.send(http.MethodGet, path, "", nil)
		if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), kind) {
			t.Errorf("GET %s: %s, %q; want 200 and %s", path, resp.Status, resp.Header.Get("Content-Type"), kind)
		}
		bodies[path] = text(resp)
	}
	if resp := p.send(http.MethodGet, "/parity.mjs", "", nil); resp.StatusCode != http.StatusNotFound {
		t.Errorf("GET /parity.mjs: %s; want 404: it's the parity test's, not the page's", resp.Status)
	}
	for _, part := range []string{`id="tab-setup"`, `id="tab-manage"`, `id="no-serial"`, `id="stopped"`, `id="metro"`, `id="legend"`, `id="pv-cap"`} {
		if !strings.Contains(html, part) {
			t.Errorf("the page has no %s: the Setup and Manage views, the notices and the line, per the mockup", part)
		}
	}
	lower := strings.ToLower(html)
	for _, credit := range []string{"powered by tfl open data", "open-meteo", "cc by 4.0", "not affiliated with or endorsed by"} {
		if !strings.Contains(lower, credit) {
			t.Errorf("the page's footer doesn't say %q (R14.2)", credit)
		}
	}
	for name, body := range map[string]string{"/": html, "/app.js": bodies["/app.js"]} {
		for _, mock := range []string{"ribbon", "simulate", "made up", "made-up", "mockup"} {
			if strings.Contains(strings.ToLower(body), mock) {
				t.Errorf("%s holds the mockup's %q", name, mock)
			}
		}
	}
}

// TestPageScriptsParse checks that the page's scripts are JavaScript Node
// can parse, as the browser must.
func TestPageScriptsParse(t *testing.T) {
	for _, script := range []string{"app.js", "painter.js"} {
		cmd := exec.Command("node", "--check", script)
		cmd.Dir = "web"
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("node --check %s: %v\n%s", script, err, out)
		}
	}
}

// boardPreview is a preview of testdata/screens/board.ndjson's setup and
// cards, at its morning, for the page to paint: what the CLI's builder
// gives is tested through the CLI (TestPreviewCardsFromDraft).
func boardPreview(t *testing.T) setup.PreviewFunc {
	b, err := os.ReadFile(filepath.Join(repoRoot, "testdata", "screens", "board.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	var p setup.Preview
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var m struct {
			T    string         `json:"t"`
			Card *protocol.Card `json:"card"`
		}
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		switch {
		case m.T == "setup":
			if err := json.Unmarshal([]byte(line), &p.Setup); err != nil {
				t.Fatal(err)
			}
		case m.T == "card":
			p.Cards = append(p.Cards, *m.Card)
		}
	}
	p.At = 1793605320
	return func(context.Context, string) (setup.Preview, error) { return p, nil }
}

// A smokeRun is what testdata/smoke.mjs printed: what the page drew.
type smokeRun struct {
	Errors []string `json:"errors"`
	// Opened is the view the page opened on: setup or manage (D38).
	Opened struct {
		View string `json:"view"`
	} `json:"opened"`
	// Drawn is how many parts each panel drew: each station by its id, and
	// each of Manage's sections as manage:<id>.
	Drawn map[string]int `json:"drawn"`
	// Dock is the live output at the run's end: the last step it shows, and
	// how many lines its open tab, steps, has.
	Dock struct {
		Last  string `json:"last"`
		Lines int    `json:"lines"`
	} `json:"dock"`
	Painted int    `json:"painted"`
	Note    string `json:"note"`
	Tabs    int    `json:"tabs"`
	Save    string `json:"save"`
	Badge   string `json:"badge"`
	// Tube is the tube section after the first four lines were clicked in
	// turn: each line's button, its name, pressed and disabled, and the
	// panel's text.
	Tube struct {
		Names    []string `json:"names"`
		Pressed  []bool   `json:"pressed"`
		Disabled []bool   `json:"disabled"`
		Text     string   `json:"text"`
	} `json:"tube"`
	// Stops is the stops flow's (LLMBAR_FLOW=stops): the places' names in
	// the draft the page sent to check after the stop was added; the save
	// box at once after its routes were unticked, and once check answered;
	// the save's status, after a route was ticked again; and the names
	// after the stop was removed.
	Stops struct {
		Added    []string `json:"added"`
		Unticked saveBox  `json:"unticked"`
		Checked  saveBox  `json:"checked"`
		Saved    int      `json:"saved"`
		Removed  []string `json:"removed"`
	} `json:"stops"`
	// Search is the tflfail flow's (LLMBAR_FLOW=tflfail): the search's results
	// box after TfL failed it, and whether a stop was offered.
	Search struct {
		Results string `json:"results"`
		Adds    int    `json:"adds"`
	} `json:"search"`
	// Markup is the markup flow's: the results box's text, and the tags of
	// the elements it holds.
	Markup struct {
		Text string   `json:"text"`
		Tags []string `json:"tags"`
	} `json:"markup"`
	// NoKey is the nokey flow's (phase 3's 1.3a): the page opened with the
	// cookie and no key. What its panel says, how many fields it drew to
	// type into, and how many /api/ calls it made.
	NoKey struct {
		Text   string `json:"text"`
		Inputs int    `json:"inputs"`
		API    int    `json:"api"`
	} `json:"nokey"`
	// Flashing is the flashing flow's (phase 4's code review, C24): the Flash
	// panel's text while ESP Web Tools' dialog was open, and once it closed.
	Flashing struct {
		During string `json:"during"`
		After  string `json:"after"`
	} `json:"flashing"`
	// Reconnect is the reconnect flow's (C23): the live output's lines before
	// its stream broke, and once it was open again; and how many times the
	// stream was opened.
	Reconnect struct {
		Before int `json:"before"`
		After  int `json:"after"`
		Opened int `json:"opened"`
	} `json:"reconnect"`
	// Home is the home flow's (W3): home, as the draft the page sent to
	// check had it, after the example stop and Baker Street's B were added; with
	// the first removed; with a second, none left; and with a stop added
	// again.
	Home struct {
		Before, Second, Again *homeDraft
		Empty                 struct {
			Places int `json:"places"`
			saveBox
		}
	} `json:"home"`
	// PairHost is the pairhost flow's (phase 6's R4.1, R4.4, R4.7): the Pair
	// panel's text on a Mac whose name the bar refuses, whether it drew the
	// host field, whether Start pairing was enabled before anything was
	// typed in it, and, for each host typed, whether it was then, and
	// whether the line about an address showed.
	PairHost struct {
		Text   string `json:"text"`
		Field  bool   `json:"field"`
		Before *bool  `json:"before"`
		Typed  map[string]struct {
			Start  bool `json:"start"`
			IPLine bool `json:"ipLine"`
		} `json:"typed"`
	} `json:"pairhost"`
	// ConfirmTwice is the confirmtwice flow's (phase 6's R5.1, D82): the other
	// tab's confirm's status and result, the page's own confirm's status, the
	// Pair panel's text after it, whether it drew Next, and how many join
	// watches the page asked for.
	ConfirmTwice struct {
		Other struct {
			Status int    `json:"status"`
			Result string `json:"result"`
		} `json:"other"`
		Page  int    `json:"page"`
		Text  string `json:"text"`
		Next  bool   `json:"next"`
		Joins int    `json:"joins"`
	} `json:"confirmtwice"`
	// StartServe is the startserve flow's (phase 6's R2.1, R2.10, D78): Run
	// at login's panel before Start serve now was clicked, whether it drew
	// the button, the panel after, and the status of each POST
	// /api/login/brew the page sent.
	StartServe struct {
		Before string `json:"before"`
		Drawn  bool   `json:"drawn"`
		After  string `json:"after"`
		Posts  []int  `json:"posts"`
	} `json:"startserve"`
}

// A homeDraft is the first place of a draft the page sent to check.
type homeDraft struct {
	Name string   `json:"name"`
	Stop string   `json:"stop"`
	Lat  *float64 `json:"lat"`
	Lon  *float64 `json:"lon"`
}

// A saveBox is what the page's save box shows: its problems' text, and
// whether the save button is disabled.
type saveBox struct {
	Problems     string `json:"problems"`
	SaveDisabled bool   `json:"saveDisabled"`
}

// runSmoke runs the page's script (testdata/smoke.mjs: app.js and painter.js
// under Node, with a stub of the DOM) against a page on the hand-written
// profile, and gives what it drew. An error the script threw fails t.
func runSmoke(t *testing.T) smokeRun {
	t.Helper()
	got, _ := runFlow(t, "")
	return got
}

// runFlow runs testdata/smoke.mjs's flow ("" for the smoke run) as
// runSmoke does, and gives what it printed and the page's setup, whose
// Profile is the profile's path.
func runFlow(t *testing.T, flow string) (smokeRun, setup.Config) {
	t.Helper()
	return runFlowOn(t, flow, startFixtures(t))
}

// runFlowOn is runFlow with TfL as fx, which a test may have scripted.
func runFlowOn(t *testing.T, flow string, fx *fixturesrv.Server) (smokeRun, setup.Config) {
	t.Helper()
	return runFlowWith(t, flow, fx, nil)
}

// runFlowWith is runFlowOn with the page's setup changed by change, if
// given, before it opens.
func runFlowWith(t *testing.T, flow string, fx *fixturesrv.Server, change func(*setup.Config)) (smokeRun, setup.Config) {
	t.Helper()
	cfg := exampleConfig(t, fx, writeProfile(t, handWritten), "")
	cfg.Preview = boardPreview(t)
	if change != nil {
		change(&cfg)
	}
	p := openPage(t, cfg)
	cmd := exec.Command("node", "smoke.mjs")
	cmd.Dir = "testdata"
	key := p.key
	if flow == "nokey" {
		key = "" // the address it opens on has no #k=
	}
	cmd.Env = append(os.Environ(), "LLMBAR_PAGE="+p.origin, "LLMBAR_COOKIE="+p.cookie.Name+"="+p.cookie.Value, "LLMBAR_KEY="+key, "LLMBAR_FLOW="+flow)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node smoke.mjs: %v\n%s", err, out)
	}
	var got smokeRun
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("node smoke.mjs printed %q: %v", out, err)
	}
	for _, e := range got.Errors {
		t.Errorf("the page's script threw: %s", e)
	}
	return got, cfg
}

// TestPageWithoutTheKeySaysRunSetup checks a tab that has the cookie and no
// key (S2-2; phase 3's 1.3a, D53), as from a bookmark or a copied address:
// it gets the page, which says to run llm-bar setup again, draws no field
// to type the key into, and calls no /api/ route.
func TestPageWithoutTheKeySaysRunSetup(t *testing.T) {
	got, _ := runFlow(t, "nokey")
	if !strings.Contains(got.NoKey.Text, "Run llm-bar setup again") {
		t.Errorf("the page without its key says %q; want it to say to run llm-bar setup again", got.NoKey.Text)
	}
	if got.NoKey.Inputs != 0 {
		t.Errorf("the page without its key drew %d fields; want none: it never asks for the key", got.NoKey.Inputs)
	}
	if got.NoKey.API != 0 {
		t.Errorf("the page without its key made %d /api/ calls; want none", got.NoKey.API)
	}
}

// TestPageKeepsHomeName checks the first place keeps its name, home, as
// stops are added and removed (S2-2, R10.4; checkpoint 11.2's F8): the page
// renamed it stop1 whenever a stop was added or removed, so a saved profile
// had no [places.home], and the app's example place, [profile.places.home],
// came back as another place. In the stops flow, on the hand-written profile
// (home alone), the draft the page sends to check after Baker Street's B is
// added names its places home and stop2, and after B is removed, home. The
// save between them succeeds, and the saved profile has [places.home], and
// loads to two places: home, at the example stop, and stop2, at B (the
// recording's id), with no third from the app.
func TestPageKeepsHomeName(t *testing.T) {
	got, cfg := runFlow(t, "stops")
	if want := []string{"home", "stop2"}; !slices.Equal(got.Stops.Added, want) {
		t.Errorf("after a stop was added, the draft's places are %q; want %q", got.Stops.Added, want)
	}
	if want := []string{"home"}; !slices.Equal(got.Stops.Removed, want) {
		t.Errorf("after the added stop was removed, the draft's places are %q; want %q", got.Stops.Removed, want)
	}
	if got.Stops.Saved != http.StatusOK {
		t.Fatalf("the save with two places answered %d; want 200", got.Stops.Saved)
	}
	b, err := os.ReadFile(cfg.Profile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "\n[places.home]\n") {
		t.Errorf("the saved profile has no [places.home]:\n%s", b)
	}
	a, problems := config.Load(cfg.App, cfg.Profile, "", config.WithRegistry(registry()))
	if len(problems) > 0 {
		t.Fatalf("the saved profile doesn't load: %v", problems)
	}
	var places []string
	for _, pl := range a.Profile.Places {
		places = append(places, pl.Name+" "+pl.Stop)
	}
	if want := []string{"home 490000173RC", "stop2 " + matchIDs(t, bakerSearch)[1]}; !slices.Equal(places, want) {
		t.Errorf("the saved profile's places are %q; want %q", places, want)
	}
}

// TestPageSaysWhatIsMissing checks the page names a place with no route
// ticked before a save (S2-2, R12.9; checkpoint 11.2's F7): check refuses a
// place with no routes, and the owner met only its raw "places.stop2.routes:
// a place needs its routes". In the stops flow, Baker Street Station's B, the
// stop the recorded baker search offers, is added, then its routes are
// unticked. At once, before check answers, the save box names the stop, as
// the page shows it, and says a route is missing, and the save is disabled;
// once check answers, it still says so in the page's words, not check's.
func TestPageSaysWhatIsMissing(t *testing.T) {
	got, _ := runFlow(t, "stops")
	const raw = "a place needs its routes"
	for when, box := range map[string]saveBox{"at once": got.Stops.Unticked, "once check answered": got.Stops.Checked} {
		if !strings.Contains(box.Problems, "Baker Street Station") || !strings.Contains(box.Problems, "route") || strings.Contains(box.Problems, raw) || !box.SaveDisabled {
			t.Errorf("%s after the added stop's routes were unticked, the save box says %q, save disabled %v; want it to name Baker Street Station's missing route in the page's words, not check's %q, and the save disabled",
				when, box.Problems, box.SaveDisabled, raw)
		}
	}
}

// TestPageSaysTfLFailed checks what the page says when TfL fails a stop
// search's details (S2-2 with fixturesrv, then the page under Node; 11.2's F7,
// not fixed there): the search found stops but they'd have no routes, and the
// page said "No stop matches". It says the search couldn't reach TfL, in its
// words, and offers no stop.
func TestPageSaysTfLFailed(t *testing.T) {
	fx := startFixtures(t)
	fx.Script("/StopPoint/"+strings.Join(matchIDs(t, bakerSearch), ","), fixturesrv.Reply{Status: http.StatusInternalServerError})
	got, _ := runFlowOn(t, "tflfail", fx)
	if !strings.Contains(got.Search.Results, "The search couldn’t reach TfL") || strings.Contains(got.Search.Results, "No stop matches") || got.Search.Adds != 0 {
		t.Errorf("with TfL failing, the results box says %q and offers %d stops; want that the search couldn’t reach TfL, and none", got.Search.Results, got.Search.Adds)
	}
}

// TestPageShowsTfLTextAsText checks R13.6 at the DOM (S2-2, the page under
// Node; the pre-board review's W4): a stop whose name is
// "<img src=x onerror=alert(1)>Oxford Circus" and whose towards is
// "<b>Marble Arch</b>" (the hand-made stop_search_markup.json) is shown with
// those characters, as text. The results hold no element but div, span and
// button, and the page never sets innerHTML, outerHTML or inserts HTML (the
// stub of the DOM reports each as an error).
func TestPageShowsTfLTextAsText(t *testing.T) {
	fx := startFixtures(t)
	fx.Script("/StopPoint/Search/markup", fixturesrv.Reply{File: "tfl/stop_search_markup.json"})
	fx.Script("/StopPoint/490000173RC", fixturesrv.Reply{File: broadDetails}) // none of it is this stop's: the search's text stands
	got, _ := runFlowOn(t, "markup", fx)
	// The name is cut to MaxText, 40 characters, with "…" (cleanStop).
	for _, want := range []string{"<img src=x onerror=alert(1)>Oxford Circ…", "<b>Marble Arch</b>"} {
		if !strings.Contains(got.Markup.Text, want) {
			t.Errorf("the results' text is %q; want it to hold %q as text", got.Markup.Text, want)
		}
	}
	for _, tag := range got.Markup.Tags {
		if !slices.Contains([]string{"div", "span", "button", "#text"}, tag) {
			t.Errorf("the results hold a %q element, made of TfL's text; want only div, span, button and text", tag)
		}
	}
}

// TestPageKeepsHomesWeather checks the weather's place stays the owner's as
// stops are replaced and removed (S2-2, the page under Node; the pre-board
// review's W3). The weather is home's lat and lon, 51.515 and -0.141, the
// example's, which the draft carries. Baker Street's B is added, then the
// example stop removed: B is home, with 51.515 and -0.141, not none (so the
// app's own, the example's, wouldn't come back in the file's place). With
// B removed too, no place is left: the save box asks for a stop, and the save
// is disabled; and a stop added again is home with the same lat and lon.
func TestPageKeepsHomesWeather(t *testing.T) {
	got, _ := runFlow(t, "home")
	baker := matchIDs(t, bakerSearch)[1]
	lat, lon := 51.515, -0.141
	for name, c := range map[string]struct {
		got  *homeDraft
		stop string
	}{
		"at first":                       {got.Home.Before, "490000173RC"},
		"after home was removed":         {got.Home.Second, baker},
		"after a stop was added to none": {got.Home.Again, baker},
	} {
		if c.got == nil || c.got.Name != "home" || c.got.Stop != c.stop || c.got.Lat == nil || *c.got.Lat != lat || c.got.Lon == nil || *c.got.Lon != lon {
			t.Errorf("%s, home in the draft is %+v; want home at %s with lat %v and lon %v", name, c.got, c.stop, lat, lon)
		}
	}
	if e := got.Home.Empty; e.Places != 0 || !e.SaveDisabled || !strings.Contains(e.Problems, "at least one stop") {
		t.Errorf("with no places, the draft has %d, the save box says %q, save disabled %v; want none, a stop asked for, and the save disabled", e.Places, e.Problems, e.SaveDisabled)
	}
}

// TestPageTubeListStopsAtThree checks the page's tube list (S2-2, R4.1; the
// owner's choice for the pre-board review's P2, 2026-11-16). The
// hand-written profile sets no tube lines, so the draft has none: the app's
// example lines aren't the owner's (phase 3's O-33). The first four of the
// 13 lines, Bakerloo, Central, Circle and District, clicked in turn: the
// first three are ticked, and District isn't. Once three are ticked, every
// other line's button is disabled, and the section says why: three at most,
// as the board's tube row shows three.
func TestPageTubeListStopsAtThree(t *testing.T) {
	tube := runSmoke(t).Tube
	if len(tube.Names) != 13 || len(tube.Pressed) != 13 || len(tube.Disabled) != 13 {
		t.Fatalf("the tube section has %d lines' buttons %q; want the 13", len(tube.Names), tube.Names)
	}
	if got := tube.Names[:4]; !slices.Equal(got, []string{"Bakerloo", "Central", "Circle", "District"}) {
		t.Fatalf("the first four lines are %q; want Bakerloo, Central, Circle and District", got)
	}
	ticked := map[string]bool{"Bakerloo": true, "Central": true, "Circle": true}
	for i, name := range tube.Names {
		if want := ticked[name]; tube.Pressed[i] != want {
			t.Errorf("%s's button is pressed: %v; want %v", name, tube.Pressed[i], want)
		}
		if want := !ticked[name]; tube.Disabled[i] != want {
			t.Errorf("%s's button is disabled: %v; want %v (three are ticked)", name, tube.Disabled[i], want)
		}
	}
	if !strings.Contains(tube.Text, "Three at most") || !strings.Contains(tube.Text, "tube row shows three") {
		t.Errorf("the tube section reads %q; want it to say why: three at most, as the board's tube row shows three", tube.Text)
	}
}

// TestPageRunsUnderNode runs the page's script (testdata/smoke.mjs:
// painter.js, steps.mjs and app.js under Node, with a stub of the DOM)
// against the server: on the hand-written profile, it opens on Manage (D38),
// draws each station of the Setup line (phase 2's sections among them,
// phase 3's 7.3) and each of Manage's four sections, paints the preview and
// counts the file's changes, with no error. The profile's whole place makes
// the Stops station done.
func TestPageRunsUnderNode(t *testing.T) {
	got := runSmoke(t)
	if got.Opened.View != "manage" {
		t.Errorf("the page opened on %q; want manage, as the profile is there (R1.1)", got.Opened.View)
	}
	for _, s := range []string{"mac", "tfl", "ai", "stops", "lines", "look", "flash", "wifi", "pair", "login", "board",
		"manage:bar", "manage:ai", "manage:travel", "manage:mac"} {
		if got.Drawn[s] < 3 {
			t.Errorf("the %s panel drew %d parts; want its heading and more", s, got.Drawn[s])
		}
	}
	if got.Painted < 160*43 || got.Tabs != 4 || !strings.Contains(got.Note, "sample morning") {
		t.Errorf("the preview: %d fills, %d screen tabs, note %q; want the dots painted, 4 tabs and the sample morning's note", got.Painted, got.Tabs, got.Note)
	}
	if !strings.Contains(got.Save, "to change") || got.Badge != "done" {
		t.Errorf("the save box says %q and the Stops station's badge %q; want the hand-written file's changes and done", got.Save, got.Badge)
	}
	// This Mac's station and Manage's ran doctor, which the live output's steps say (D49)
	if !strings.Contains(got.Dock.Last, "Checked this Mac") || got.Dock.Lines < 1 {
		t.Errorf("the live output's last step is %q, with %d lines; want doctor's check, said", got.Dock.Last, got.Dock.Lines)
	}
}

// TestSetupDraftHasNoLines checks the draft /api/state gives the page
// (R10.4, design §The profile, after the page): a hand-written lines is
// left out, so once the page saves, lines is every place's routes, and a
// stop the page adds brings its routes' disruptions.
func TestSetupDraftHasNoLines(t *testing.T) {
	p := openPage(t, exampleConfig(t, startFixtures(t), writeProfile(t, "lines = [\"453\"]\n"+handWritten), ""))
	var state struct {
		Profile map[string]any `json:"profile"`
	}
	resp := p.send(http.MethodGet, "/api/state", "", nil)
	if err := json.Unmarshal([]byte(text(resp)), &state); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/state: %s (%v)", resp.Status, err)
	}
	if lines, ok := state.Profile["lines"]; ok {
		t.Errorf("the draft has lines %v; want none, so lines is every place's routes", lines)
	}
	if places, _ := state.Profile["places"].([]any); len(places) != 1 {
		t.Errorf("the draft's places are %v; want home alone", state.Profile["places"])
	}
}

// A fakeClock is the stop timer's clock (S2-2's fake clock): each After
// is recorded, and fires only when the test fires it.
type fakeClock struct {
	mu     sync.Mutex
	timers []fakeTimer
}

type fakeTimer struct {
	d time.Duration
	c chan time.Time
}

func (f *fakeClock) After(d time.Duration) <-chan time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	c := make(chan time.Time, 1)
	f.timers = append(f.timers, fakeTimer{d, c})
	return c
}

// armed waits up to 2 s for the n-th timer (from 1), and gives it.
func (f *fakeClock) armed(t *testing.T, n int) fakeTimer {
	t.Helper()
	for end := time.Now().Add(2 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		f.mu.Lock()
		if len(f.timers) >= n {
			tm := f.timers[n-1]
			f.mu.Unlock()
			return tm
		}
		f.mu.Unlock()
	}
	t.Fatalf("no stop timer %d was set within 2 s", n)
	return fakeTimer{}
}

func (f *fakeClock) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.timers)
}

// openStream opens /api/events as the page does, reads its first event,
// and gives what closes it, as closing the page's tab would.
func openStream(t *testing.T, p *page) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, p.origin+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(p.cookie)
	req.Header.Set(keyHeader, p.key)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusOK || !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		cancel()
		t.Fatalf("GET /api/events: %s, %q; want 200 and an event stream", resp.Status, resp.Header.Get("Content-Type"))
	}
	line, err := bufio.NewReader(resp.Body).ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "data: {") {
		cancel()
		t.Fatalf("the event stream's first line is %q (%v); want data: {…}", line, err)
	}
	return func() {
		cancel()
		resp.Body.Close()
	}
}

// TestSetupStopsAfterLastPage checks that setup stops by itself (S2-2,
// fake clock, R12.1): no stop timer runs while a page is open, or before
// one has opened; 5 minutes after the last event stream closes, Serve
// returns nil, so setup exits 0, and the port is closed. A page opened
// within the 5 minutes keeps it serving.
func TestSetupStopsAfterLastPage(t *testing.T) {
	clock := &fakeClock{}
	cfg := exampleConfig(t, startFixtures(t), writeProfile(t, handWritten), "")
	cfg.Clock = clock
	p := openPage(t, cfg)
	closeFirst := openStream(t, p)
	closeSecond := openStream(t, p)
	time.Sleep(100 * time.Millisecond)
	if n := clock.count(); n != 0 {
		t.Fatalf("%d stop timers were set while pages were open; want none", n)
	}
	closeFirst()
	time.Sleep(200 * time.Millisecond)
	if n := clock.count(); n != 0 {
		t.Fatalf("a stop timer was set with a page still open")
	}
	closeSecond()
	first := clock.armed(t, 1)
	if first.d != 5*time.Minute {
		t.Errorf("the stop timer is %v; want 5m", first.d)
	}

	// A page opened within the 5 minutes: the old timer does nothing.
	closeThird := openStream(t, p)
	first.c <- time.Now()
	select {
	case <-p.stopped:
		t.Fatalf("setup stopped with a page open (Serve: %v)", p.served)
	case <-time.After(300 * time.Millisecond):
	}
	closeThird()
	second := clock.armed(t, 2)
	second.c <- time.Now()
	select {
	case <-p.stopped:
		if p.served != nil {
			t.Errorf("Serve gave %v; want nil, so setup exits 0", p.served)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("setup didn't stop within 2 s of the 5 minutes' end")
	}
	if c, err := net.DialTimeout("tcp", p.host, time.Second); err == nil {
		c.Close()
		t.Errorf("the page's port %s still answers after setup stopped", p.host)
	}
}

// TestSetupIsQuick checks N10 (S2-2, with fixturesrv; phase 3's N1): the
// page's first view within 1 s, the Setup line's answer among it, with
// doctor's checks once the Mac's key is there, and a stop search within 2 s.
func TestSetupIsQuick(t *testing.T) {
	cfg, home := newcomerConfig(t)
	cfg.Profile = writeProfile(t, handWritten)
	(&stationHome{cfg: cfg, home: home, dir: filepath.Join(home, ".config", "llm-bar")}).doctorRan(t, firewallOff)
	p := openPage(t, cfg)
	for _, c := range []struct {
		path   string
		within time.Duration
	}{{"/", time.Second}, {"/app.js", time.Second}, {"/steps.mjs", time.Second}, {"/api/state", time.Second}, {"/api/setup", time.Second}, {"/api/stops?q=baker", 2 * time.Second}} {
		start := time.Now()
		resp := p.send(http.MethodGet, c.path, "", nil)
		took := time.Since(start)
		if resp.StatusCode != http.StatusOK {
			t.Errorf("GET %s: %s %.200q; want 200", c.path, resp.Status, text(resp))
		}
		if took > c.within {
			t.Errorf("GET %s took %v; want at most %v (N10)", c.path, took, c.within)
		}
	}
}

// TestPagePairHostField (phase 6's R4.1, R4.4, R4.7, D81; a guard on app.js,
// beside steps.mjs's pairHostField and hostLooksAllowed): on a Mac whose name
// the bar refuses, with a network typed at Wi-Fi and a bar on USB, the Pair
// panel says why and draws the host field. Start pairing is disabled until
// what's typed there looks allowed, and an address gets the line about it
// changing.
func TestPagePairHostField(t *testing.T) {
	ports := t.TempDir()
	if err := os.WriteFile(filepath.Join(ports, "cu.usbmodem1101"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	defer setup.SetBarPorts(filepath.Join(ports, "cu.usbmodem*"))()
	got, _ := runFlowWith(t, "pairhost", startFixtures(t), func(cfg *setup.Config) {
		cfg.LocalHostName = func() (string, error) { return name59, nil }
	})
	h := got.PairHost
	if !strings.Contains(h.Text, "59 bytes") || !strings.Contains(h.Text, "System Settings › General › Sharing › Local hostname") {
		t.Errorf("the Pair panel says %q; want why the bar refuses a name of 59 bytes, and where to change it", h.Text)
	}
	if !h.Field || h.Before == nil || *h.Before {
		t.Fatalf("the host field drawn: %v; Start pairing enabled before a host was typed: %v; want the field, and Start pairing disabled", h.Field, h.Before)
	}
	want := map[string][2]bool{"192.168.1.20": {true, true}, "localhost": {false, false}, "mac-mini.local": {true, false}}
	for host, w := range want {
		if g := h.Typed[host]; g.Start != w[0] || g.IPLine != w[1] {
			t.Errorf("with %s typed: Start pairing enabled %v, the address line shown %v; want %v and %v", host, g.Start, g.IPLine, w[0], w[1])
		}
	}
}

// TestPageConfirmTwice (phase 6's R5.1, D82, C37; a guard on app.js, beside
// steps.mjs's afterConfirm): the page starts a pairing of devsim under the
// name it offers, the example app's [surface] device, pager-01; another
// tab's confirm pairs it, and the page's own confirm then gets 409. The page
// reads the line again, finds pager-01 among the Pair station's bars,
// and goes on to the bar joining, with Next, not back to the start; and it
// starts no join watch of its own.
func TestPageConfirmTwice(t *testing.T) {
	pairHome(t)
	bar := openBar(t, devsim.USBOptions{AutoBoot: true})
	defer setup.SetBarPorts(bar.Port)()
	got, _ := runFlowWith(t, "confirmtwice", startFixtures(t), func(cfg *setup.Config) {
		cfg.LocalHostName = func() (string, error) { return "studio-mac", nil }
	})
	c := got.ConfirmTwice
	if c.Other.Status != http.StatusOK || c.Other.Result != "ok" {
		t.Fatalf("the other tab's confirm: %d %q; want 200 and ok", c.Other.Status, c.Other.Result)
	}
	if c.Page != http.StatusConflict {
		t.Fatalf("the page's confirm, after the other tab's: %d; want 409", c.Page)
	}
	if !strings.Contains(c.Text, "pager-01 is paired") || !c.Next || strings.Contains(c.Text, "Start pairing") {
		t.Errorf("after the 409, the Pair panel says %q, with Next %v; want pager-01 paired and joining, with Next, not the start", c.Text, c.Next)
	}
	if c.Joins != 0 {
		t.Errorf("the page asked for %d join watches; want none: the other confirm's has the slot", c.Joins)
	}
}

// TestPageStartServeNow (phase 6's R2.1, R2.10, D78; a guard on app.js,
// beside steps.mjs's loginWait and brewStartText, added at the lane's
// review): on a Homebrew install in a temp prefix, with serve not
// answering, Run at login's panel shows brew services start llm-bar, says
// serve isn't running yet, and draws Start serve now. A click posts
// /api/login/brew once, which runs the page's runBrew (faked) once, and the
// panel then says Homebrew's service started.
func TestPageStartServeNow(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no agent of another test's: it would make two starters, and a 409
	prefix, _ := brewPrefix(t)
	if err := os.MkdirAll(filepath.Join(prefix, "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(prefix, "bin", "brew"), []byte(argsScript), 0o755); err != nil {
		t.Fatal(err)
	}
	f := fakeBrew(t, func(context.Context, string, []string) (int, []byte, error) { return 0, nil, nil })
	got, _ := runFlowWith(t, "startserve", startFixtures(t), nil)
	s := got.StartServe
	if !s.Drawn || !strings.Contains(s.Before, "brew services start llm-bar") || !strings.Contains(s.Before, "serve isn’t running yet") {
		t.Fatalf("Run at login on a Homebrew install, serve not answering, says %q, with Start serve now %v; want the command, serve not running yet, and the button", s.Before, s.Drawn)
	}
	if !slices.Equal(s.Posts, []int{http.StatusOK}) {
		t.Errorf("the page's POST /api/login/brew answers: %v; want one, 200", s.Posts)
	}
	if n := len(f.seen()); n != 1 {
		t.Errorf("runBrew was called %d times; want once", n)
	}
	if !strings.Contains(s.After, "Homebrew’s service started") {
		t.Errorf("after Start serve now, Run at login says %q; want that Homebrew's service started", s.After)
	}
}
