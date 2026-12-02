package tfl_test

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"

	"github.com/MaverickHQ/llm-bar/core/router"
	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/llm/ops"
	"github.com/MaverickHQ/llm-bar/llm/ops/triage"
)

// appPolicy is the router's config from the shipped app's file
// (apps/travel-bar/llm-bar.toml): its [policy]'s interrupt rules, its
// ceilings, and the windows of its [profile], in its timezone. It's the
// default policy an owner gets.
func appPolicy(t *testing.T) router.Config {
	t.Helper()
	data, err := os.ReadFile("../../apps/travel-bar/llm-bar.toml")
	if err != nil {
		t.Fatal(err)
	}
	var app struct {
		Profile struct {
			Timezone string `toml:"timezone"`
			Windows  map[string]struct {
				Days string `toml:"days"`
				At   string `toml:"at"`
			} `toml:"windows"`
		} `toml:"profile"`
		Policy struct {
			Interrupt []string          `toml:"interrupt"`
			Ceilings  map[string]string `toml:"ceilings"`
		} `toml:"policy"`
	}
	if err := toml.Unmarshal(data, &app); err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(app.Profile.Timezone)
	if err != nil {
		t.Fatal(err)
	}
	cfg := router.Config{
		Policy:   map[kit.Class][]string{kit.Interrupt: app.Policy.Interrupt},
		Windows:  map[string]router.Window{},
		Location: loc,
		Ceilings: map[string]kit.Class{},
	}
	for name, w := range app.Profile.Windows {
		if cfg.Windows[name], err = router.ParseWindow(w.Days, w.At); err != nil {
			t.Fatal(err)
		}
	}
	for source, c := range app.Policy.Ceilings {
		if cfg.Ceilings[source], err = kit.ParseClass(c); err != nil {
			t.Fatal(err)
		}
	}
	return cfg
}

// disruptionRule is the shipped app's interrupt rule for disruptions, which
// TestTubeDisruptionTriaged was worked against.
const disruptionRule = `c.source == "disruptions" && c.op.affects_me && c.op.severity in ["major", "severe"] && in_window("commute")`

// TestTubeDisruptionTriaged (S1-3, fakellm; phase 2's R4.2, R4.3): the
// disruptions source asks for the profile's tube lines with its bus lines,
// in one request, and a tube disruption reaches triage as a bus one does,
// with the owner's tube_station among its facts. fakellm's affects_me true,
// severe, makes it an interrupt inside the commute window under the shipped
// app's policy, and only show outside it.
//
// testdata/tfl/tube_disruption.json holds the recorded Central Line
// disruption once, as TfL sent it on 2026-12-02. TfL has sent one disruption
// twice in one answer (phase 2's recording did), so the test also gives the
// source the recording's one entry twice: the same text has one content key.
func TestTubeDisruptionTriaged(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/Line/453,88,victoria,central/Disruption", fixturesrv.Reply{File: "tfl/tube_disruption.json"})
	at := time.Date(2026, 11, 2, 7, 40, 0, 0, time.UTC) // a Monday, in the commute window (07:30-09:00)

	sigs := poll(t, "tfl.disruptions", kit.Params{
		"lines": []any{"453", "88"}, "tube_lines": tubeLines, "tube_station": "Oxford Circus", "base_url": srv.URL,
	}, nil, at)
	if reqs := srv.Requests(); len(reqs) != 1 || reqs[0].Path != "/Line/453,88,victoria,central/Disruption" {
		t.Fatalf("fixturesrv saw %+v; want one GET /Line/453,88,victoria,central/Disruption", reqs)
	}
	if len(sigs) != 1 || !strings.HasPrefix(sigs[0].Text, "Central Line: Minor delays") {
		t.Fatalf("signals %q; want the Central disruption once", keysOf(sigs))
	}
	for i := range sigs {
		sigs[i].Source = "disruptions"
	}

	affects := processor(t, "tfl.affects", kit.Params{"use": "tfl.affects", "from": "disruptions"})
	_, cands, err := affects.Process(context.Background(), sigs[0], newState(at, sigs...))
	if err != nil || len(cands) != 1 {
		t.Fatalf("affects: %+v, %v; want one candidate", cands, err)
	}
	c := cands[0]
	if c.Op != "triage" || c.Facts["line"] != "central" || c.Facts["tube_station"] != "Oxford Circus" {
		t.Fatalf("candidate: op %q, facts %v; want triage, line central, tube_station Oxford Circus", c.Op, c.Facts)
	}

	fake, err := fakellm.Parse(strings.NewReader(
		`{"op":"triage","input_sha256":"*","output":{"affects_me":true,"severity":"severe","line":"Central line delayed"}}`))
	if err != nil {
		t.Fatal(err)
	}
	fake.Strict(t)
	op := triage.New(triage.Config{Client: fake, Model: "test-model", Profile: ops.Profile{
		Timezone: "Europe/London", Lines: []string{"453", "88"}, Stop: "490000173RC", Direction: "towards Marylebone",
	}})
	out, fb := op.Run(context.Background(), triage.Input{Key: c.Key, Facts: c.Facts, Text: c.Text, Now: at})
	if fb != nil || !out.AffectsMe || out.Severity != "severe" {
		t.Fatalf("triage: %+v, %v; want affects_me, severe", out, fb)
	}
	calls := fake.Calls()
	if len(calls) != 1 || len(calls[0].Request.Messages) != 1 ||
		!strings.Contains(calls[0].Request.Messages[0].Text, `"tube_station":"Oxford Circus"`) {
		t.Fatalf("fakellm saw %+v; want one triage call whose facts hold tube_station", calls)
	}

	def, _ := registry(t).Source("tfl.disruptions")
	src, err := def.Poll(kit.Params{"lines": []any{"453", "88"}, "tube_lines": tubeLines, "tube_station": "Oxford Circus"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// The recording's one entry, sent twice in one answer: two signals, one key.
	rec, err := os.ReadFile("../../testdata/tfl/tube_disruption.json")
	if err != nil {
		t.Fatal(err)
	}
	entry := strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(string(rec)), "["), "]")
	twice, err := src.Decode([]byte("["+entry+","+entry+"]"), at)
	if err != nil || len(twice) != 2 || twice[0].Key != twice[1].Key || twice[0].Key != sigs[0].Key {
		t.Errorf("the recorded disruption twice: %q, %v; want two signals with its one key %q", keysOf(twice), err, sigs[0].Key)
	}

	// A disruption that names no line was TfL's answer for all of them; it
	// stays tagged with the bus lines alone, as phase 1 tags it (R3.4): a
	// tube line's own disruptions name it. The pack's hand-made fixture's
	// fourth names neither 453 nor 88.
	body, err := os.ReadFile("fixtures/line_disruption_453_88.json")
	if err != nil {
		t.Fatal(err)
	}
	bus, err := src.Decode(body, at)
	if err != nil || len(bus) != 4 {
		t.Fatalf("the pack's fixture: %d signals, %v; want 4", len(bus), err)
	}
	if _, bc, err := affects.Process(context.Background(), bus[3], newState(at, bus...)); err != nil || len(bc) != 1 || bc[0].Facts["line"] != "453/88" {
		t.Errorf("a disruption naming no line: %+v, %v; want it tagged 453/88", bc, err)
	}

	c.OpOut = map[string]any{"affects_me": out.AffectsMe, "severity": out.Severity, "line": out.Line}
	cfg := appPolicy(t)
	if !slices.Contains(cfg.Policy[kit.Interrupt], disruptionRule) {
		t.Fatalf("the app's interrupt rules %q; want its disruption rule", cfg.Policy[kit.Interrupt])
	}
	for _, tc := range []struct {
		now  time.Time
		want kit.Class
	}{
		{at, kit.Interrupt},
		{time.Date(2026, 11, 2, 9, 30, 0, 0, time.UTC), kit.Show}, // after the window
		{time.Date(2026, 11, 1, 7, 40, 0, 0, time.UTC), kit.Show}, // a Sunday
	} {
		r, err := router.New(cfg, func() time.Time { return tc.now })
		if err != nil {
			t.Fatal(err)
		}
		if class, _ := r.RouteCard(c, kit.Card{ID: c.Key}); class != tc.want {
			t.Errorf("at %s: class %v; want %v", tc.now.Format(time.DateTime), class, tc.want)
		}
	}
}
