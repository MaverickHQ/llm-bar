package tfl_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
)

// The descriptions in fixtures/line_disruption_453_88.json, copied by hand.
var disruptionTexts = []string{
	"PEMBRIDGE ROAD, W8: From Monday 26 October until 18:00 Friday 06 November, ROUTE 453 towards White City is on diversion via Notting Hill Gate, Palace Gardens Terrace,  Kensington Mall and Notting Hill Gate due to works taking place.  No bus stops will be missed.",
	"NOTTINGHAM ROAD, SOUTH CROYDON: Route 88 is not serving stop 'Swan & Sugar Loaf (G)' due to emergency works.",
	"LONSDALE AVENUE: ROUTES 88 and 453 are on a minor diversion due to a breakdown. Buses are serving all stops.",
	"MAIN ROAD, Knockholt: Buses are disrupted and not running the full route, due to urgent Thames Water works on Main Road. Buses are curtailing at the Three Horseshoes pub. No service on the Hail & Ride section between Old Hill Playground and Coolings Green & Pleasant.",
}

// packFixtures starts fixturesrv on the pack's own fixtures/.
func packFixtures(t *testing.T) *fixturesrv.Server {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	srv, err := fixturesrv.Start("fixtures")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Close)
	return srv
}

// TestDisruptionsQueryOnlyProfileLines (S1-2): the disruptions source asks
// for the profile's lines and nothing else, in one request (R3.4), and reads
// each disruption into a signal whose text is its description.
func TestDisruptionsQueryOnlyProfileLines(t *testing.T) {
	srv := packFixtures(t)
	srv.Script("/Line/453,88/Disruption", fixturesrv.Reply{File: "line_disruption_453_88.json"})
	at := time.Date(2026, 11, 2, 7, 40, 0, 0, time.UTC)

	// lines as the config loader gives "${profile.lines}": a TOML array.
	sigs := poll(t, "tfl.disruptions", kit.Params{"lines": []any{"453", "88"}, "base_url": srv.URL}, nil, at)

	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Method != "GET" || reqs[0].Path != "/Line/453,88/Disruption" || reqs[0].Query != "" {
		t.Fatalf("fixturesrv saw %+v; want only GET /Line/453,88/Disruption", reqs)
	}
	if len(sigs) != len(disruptionTexts) {
		t.Fatalf("%d signals; want %d, one per disruption", len(sigs), len(disruptionTexts))
	}
	keys := map[string]bool{}
	for i, s := range sigs {
		if s.Text != disruptionTexts[i] {
			t.Errorf("signal %d: text %q; want %q", i, s.Text, disruptionTexts[i])
		}
		if s.Kind != "tfl.disruptions" || !s.At.Equal(at) || s.Sensitivity != kit.Public || !strings.HasPrefix(s.Key, "tfl:dis:") || keys[s.Key] {
			t.Errorf("signal %d: kind %q at %v, %q, key %q; want tfl.disruptions at %v, public, a new tfl:dis: key", i, s.Kind, s.At, s.Sensitivity, s.Key, at)
		}
		keys[s.Key] = true
		if q, _ := s.Facts["queried"].([]string); !slices.Equal(q, []string{"453", "88"}) {
			t.Errorf("signal %d: queried %v; want [453 88]", i, s.Facts["queried"])
		}
	}
	if s := sigs[0]; s.Facts["lastUpdate"] != "2026-10-27T02:40:00Z" || s.Facts["created"] != "2026-10-27T02:39:00Z" || s.Facts["category"] != "RealTime" {
		t.Errorf("signal 0: facts %v; want lastUpdate 2026-10-27T02:40:00Z, created 2026-10-27T02:39:00Z, category RealTime", s.Facts)
	}

	// The real recording of the same request is [], and gives no signals.
	def, _ := registry(t).Source("tfl.disruptions")
	src, err := def.Poll(kit.Params{"lines": []any{"453", "88"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile("../../testdata/tfl/line_disruption.json")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := src.Decode(body, at); err != nil || len(got) != 0 {
		t.Errorf("the recorded []: %v, %v; want no signals", got, err)
	}
}

// disruptionSignals decodes the pack's hand-made line_disruption_453_88.json
// as the disruptions source for lines 453 and 88 gives it, from source
// "disruptions".
func disruptionSignals(t *testing.T, body []byte) []kit.Signal {
	t.Helper()
	def, ok := registry(t).Source("tfl.disruptions")
	if !ok {
		t.Fatal("no source tfl.disruptions registered")
	}
	src, err := def.Poll(kit.Params{"lines": []any{"453", "88"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if body == nil {
		if body, err = os.ReadFile("fixtures/line_disruption_453_88.json"); err != nil {
			t.Fatal(err)
		}
	}
	sigs, err := src.Decode(body, time.Date(2026, 11, 2, 7, 40, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	for i := range sigs {
		sigs[i].Source = "disruptions"
	}
	return sigs
}

// TestContentKeyIgnoresMetadata (S1-3): a disruption's key, which triage's
// cache is keyed on (R5.2), is the same when TfL only touched it (a new
// lastUpdate), and new when a time inside its text changes.
func TestContentKeyIgnoresMetadata(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := processor(t, "tfl.affects", kit.Params{"use": "tfl.affects", "from": "disruptions"})
	body, err := os.ReadFile("fixtures/line_disruption_453_88.json")
	if err != nil {
		t.Fatal(err)
	}
	edit := func(old, new string) []byte {
		t.Helper()
		if strings.Count(string(body), old) != 1 {
			t.Fatalf("the fixture has %q %d times; want once", old, strings.Count(string(body), old))
		}
		return []byte(strings.Replace(string(body), old, new, 1))
	}
	keys := func(body []byte) []string {
		t.Helper()
		sigs := disruptionSignals(t, body)
		st := newState(time.Date(2026, 11, 2, 7, 40, 0, 0, time.UTC), sigs...)
		var out []string
		for _, s := range sigs {
			_, cands, err := p.Process(context.Background(), s, st)
			if err != nil || len(cands) != 1 {
				t.Fatalf("%s: %d candidates, %v; want one", s.Key, len(cands), err)
			}
			out = append(out, cands[0].Key)
		}
		return out
	}

	orig := keys(body)
	touched := keys(edit(`"lastUpdate":"2026-10-27T02:40:00Z"`, `"lastUpdate":"2026-11-02T07:38:00Z"`))
	retimed := keys(edit("until 18:00 Friday", "until 18:30 Friday"))

	if !slices.Equal(touched, orig) {
		t.Errorf("only lastUpdate changed, and the keys went from %v to %v; want them the same", orig, touched)
	}
	if retimed[0] == orig[0] {
		t.Errorf("18:00 became 18:30 in the first text, and its key stayed %s; want a new one", orig[0])
	}
	if !slices.Equal(retimed[1:], orig[1:]) {
		t.Errorf("only the first text changed, and the others' keys went from %v to %v", orig[1:], retimed[1:])
	}
}

// TestAffectsTagsLine (S1-3): affects tags each disruption with the line it
// was queried for (R3.4). The query asked for 453 and 88 together, so the tag
// is the queried lines the text names, in the profile's order; a text that
// names neither was still TfL's answer for them, so it gets both. Each
// becomes a candidate for triage, which judges the stop and direction.
func TestAffectsTagsLine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := processor(t, "tfl.affects", kit.Params{"use": "tfl.affects", "from": "disruptions"})
	sigs := disruptionSignals(t, nil)
	st := newState(time.Date(2026, 11, 2, 7, 40, 0, 0, time.UTC), sigs...)

	want := []struct {
		line  string
		lines []string
	}{
		{"453", []string{"453"}},          // ROUTE 453
		{"88", []string{"88"}},            // Route 88
		{"453/88", []string{"453", "88"}}, // ROUTES 88 and 453
		{"453/88", []string{"453", "88"}}, // Buses: neither named
	}
	for i, s := range sigs {
		derived, cands, err := p.Process(context.Background(), s, st)
		if err != nil {
			t.Fatalf("disruption %d: %v", i, err)
		}
		if len(derived) != 0 || len(cands) != 1 {
			t.Fatalf("disruption %d: %d signals and %d candidates; want one candidate", i, len(derived), len(cands))
		}
		c := cands[0]
		if lines, _ := c.Facts["lines"].([]string); c.Facts["line"] != want[i].line || !slices.Equal(lines, want[i].lines) {
			t.Errorf("disruption %d (%.30s…): line %v, lines %v; want %s, %v", i, s.Text, c.Facts["line"], c.Facts["lines"], want[i].line, want[i].lines)
		}
		if c.Key != s.Key || c.Source != "disruptions" || c.Template != "tfl.disruption" || c.Class != kit.Show || c.Op != "triage" || c.Text != s.Text {
			t.Errorf("disruption %d: candidate %q from %q, template %q, class %v, op %q; want %q from disruptions, tfl.disruption, show, op triage, and its text",
				i, c.Key, c.Source, c.Template, c.Class, c.Op, s.Key)
		}
		if c.Facts["lastUpdate"] != s.Facts["lastUpdate"] {
			t.Errorf("disruption %d: lastUpdate %v; want the signal's %v", i, c.Facts["lastUpdate"], s.Facts["lastUpdate"])
		}
	}
}
