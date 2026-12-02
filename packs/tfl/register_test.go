package tfl_test

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
)

// TestTflSendsAppKeyWhenSet (S1-2): with an app_key in the pack's secrets,
// fixturesrv sees it on every request the pack's sources and tools make;
// without one, on none (R2.10). The key is never in a tool's error.
func TestTflSendsAppKeyWhenSet(t *testing.T) {
	const key = "made-up-key-0123"
	at := time.Date(2026, 10, 31, 23, 15, 0, 0, time.UTC)

	run := func(secrets map[string]string) (*fixturesrv.Server, *kit.Registry) {
		t.Helper()
		srv := fixtures(t)
		srv.Script("/StopPoint/"+stop+"/Arrivals", fixturesrv.Reply{File: "tfl/arrivals_1.json"})
		srv.Script("/Line/453,88/Disruption", fixturesrv.Reply{File: "tfl/line_disruption.json"})
		srv.Script("/Line/453,88/Status", fixturesrv.Reply{File: "tfl/line_status.json"})
		srv.Script("/StopPoint/Search/Oxford Circus", fixturesrv.Reply{File: "tfl/stop_search.json"})
		srv.Script("/Journey/JourneyResults/"+stop+"/to/940GZZLUKSX", fixturesrv.Reply{File: "tfl/journey.json"})
		r := registry(t)
		lines := []any{"453", "88"}
		for name, p := range map[string]kit.Params{
			"tfl.arrivals":    {"stop": stop},
			"tfl.disruptions": {"lines": lines},
			"tfl.status":      {"lines": lines, "every": "60s"},
		} {
			p["base_url"] = srv.URL
			def, _ := r.Source(name)
			src, err := def.Poll(p, secrets)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			fetch(t, src, at)
		}
		for name, in := range map[string]string{
			"tfl.arrivals":    `{"stop":"` + stop + `"}`,
			"tfl.stop_search": `{"query":"Oxford Circus"}`,
			"tfl.status":      `{"lines":["453","88"]}`,
			"tfl.journey":     `{"from":"` + stop + `","to":"940GZZLUKSX"}`,
		} {
			call(t, r, name, in)
		}
		if n := len(srv.Requests()); n != 7 {
			t.Fatalf("fixturesrv saw %d requests; want 7, three sources and four tools", n)
		}
		return srv, r
	}

	srv, r := run(map[string]string{"app_key": key})
	for _, req := range srv.Requests() {
		q, err := url.ParseQuery(req.Query)
		if err != nil || q.Get("app_key") != key {
			t.Errorf("with the key, %s %s?%s; want app_key=%s", req.Method, req.Path, req.Query, key)
		}
		if req.Path == "/StopPoint/Search/Oxford Circus" && q.Get("modes") != "bus" {
			t.Errorf("with the key, stop_search lost its own query: %s", req.Query)
		}
	}

	// A tool's errors never hold the key: a 500, and the server gone.
	tool, _ := r.Tool("tfl.arrivals")
	srv.Script("/StopPoint/"+stop+"/Arrivals", fixturesrv.Reply{Status: 500})
	_, err500 := tool.Call(context.Background(), json.RawMessage(`{"stop":"`+stop+`"}`))
	srv.Close()
	_, errGone := tool.Call(context.Background(), json.RawMessage(`{"stop":"`+stop+`"}`))
	for _, err := range []error{err500, errGone} {
		if err == nil || strings.Contains(err.Error(), key) {
			t.Errorf("a failing tool: %v; want an error without the key", err)
		}
	}

	srv, _ = run(nil)
	for _, req := range srv.Requests() {
		if strings.Contains(req.Query, "app_key") || strings.Contains(req.Query, key) {
			t.Errorf("without a key, %s %s?%s; want no app_key", req.Method, req.Path, req.Query)
		}
	}
}

// TestTflRegisterNamesEverything (S1-3): one Register call (R10.4) holds the
// pack's sources (with the followed vehicles', ADR 0021's decision 10), its
// processors (phase 1's four, R3.1, and phase 2's tube),
// its templates, its tools (ask's four, R7.1, phase 2's stop_details, D34,
// and phase 4's stop_info and line_stops, D65) and TfL's required credit
// (R9.10).
func TestTflRegisterNamesEverything(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	r := registry(t)

	for _, tc := range []struct {
		what      string
		got, want []string
	}{
		{"sources", r.Sources(), []string{"tfl.arrivals", "tfl.disruptions", "tfl.status", "tfl.vehicles"}},
		{"processors", r.Processors(), []string{"tfl.affects", "tfl.follow", "tfl.ghost", "tfl.leave_by", "tfl.tube"}},
		{"templates", r.Templates(), []string{"tfl.board", "tfl.brief", "tfl.disruption", "tfl.follow", "tfl.status", "tfl.tube", "tfl.tube_line"}},
		{"tools", r.Tools(), []string{"tfl.arrivals", "tfl.journey", "tfl.line_stops", "tfl.status", "tfl.stop_details", "tfl.stop_info", "tfl.stop_search"}},
		{"credits", r.Credits(), []string{"tfl"}},
	} {
		if !slices.Equal(tc.got, tc.want) {
			t.Errorf("%s: %q; want %q", tc.what, tc.got, tc.want)
		}
	}
	if c, _ := r.Credit("tfl"); c != "Powered by TfL Open Data" {
		t.Errorf("credit %q; want \"Powered by TfL Open Data\"", c)
	}

	// The sources' defaults: every one public, may go to the API (R2.8), and
	// a ceiling the router can clamp to (R4.2).
	for name, ceiling := range map[string]kit.Class{"tfl.arrivals": kit.Interrupt, "tfl.disruptions": kit.Interrupt, "tfl.status": kit.Show} {
		d, _ := r.Source(name)
		if d.Kind != kit.KindPoll || d.Ceiling != ceiling || d.Sensitivity != kit.Public || d.LLM != kit.LLMAllow {
			t.Errorf("%s: %+v; want poll, ceiling %v, public, llm allow", name, d, ceiling)
		}
	}
	// Each tool's name is what the model sees, its registry name less the
	// pack (the API allows no dot in a tool name).
	for _, name := range r.Tools() {
		if tool, _ := r.Tool(name); "tfl."+tool.Name() != name {
			t.Errorf("tool %s is named %q", name, tool.Name())
		}
	}
}
