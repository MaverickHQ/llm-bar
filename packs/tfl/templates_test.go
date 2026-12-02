package tfl_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
)

// render renders c with the registered template name, which must make cards
// of type typ.
func render(t *testing.T, name, typ string, c kit.Candidate, st kit.State) []string {
	t.Helper()
	tmpl, ok := registry(t).Template(name)
	if !ok {
		t.Fatalf("no template %s registered", name)
	}
	if tmpl.Type() != typ {
		t.Errorf("%s makes %q cards; want %q", name, tmpl.Type(), typ)
	}
	lines, err := tmpl.Render(c, st)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return lines
}

// TestDisruptionTemplate (S1-3): a disruption's notice, when triage can't
// word it (R8), names the lines affects tagged and the place TfL's text
// gives before its first colon, and nothing else of the text.
func TestDisruptionTemplate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	affects := processor(t, "tfl.affects", kit.Params{"use": "tfl.affects", "from": "disruptions"})
	sigs := disruptionSignals(t, nil)
	st := newState(clock(t, "07:40:00"), sigs...)

	want := [][]string{
		{"453: disruption", "PEMBRIDGE ROAD, W8"},
		{"88: disruption", "NOTTINGHAM ROAD, SOUTH CROYDON"},
		{"453/88: disruption", "LONSDALE AVENUE"},
		{"453/88: disruption", "MAIN ROAD, Knockholt"},
	}
	for i, s := range sigs {
		_, cands, err := affects.Process(context.Background(), s, st)
		if err != nil || len(cands) != 1 {
			t.Fatalf("disruption %d: %v, %v", i, cands, err)
		}
		if got := render(t, "tfl.disruption", kit.CardNotice, cands[0], st); !slices.Equal(got, want[i]) {
			t.Errorf("disruption %d: %q; want %q", i, got, want[i])
		}
	}

	// A text with no colon names no place.
	c := kit.Candidate{Source: "disruptions", Template: "tfl.disruption", Facts: map[string]any{"line": "88"}, Text: "Buses are on diversion due to roadworks."}
	if got := render(t, "tfl.disruption", kit.CardNotice, c, st); !slices.Equal(got, []string{"88: disruption"}) {
		t.Errorf("no colon: %q; want [\"88: disruption\"]", got)
	}
}

// TestStatusTemplate (S1-3, 17.0e; lane agents' review): a line's status, as
// the tfl.status source gives it, is a notice of one line: "<line>: <status>".
// From line_status.json, by hand: the 453 is "Special Service".
func TestStatusTemplate(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/Line/453,88/Status", fixturesrv.Reply{File: "tfl/line_status.json"})
	sigs := poll(t, "tfl.status", kit.Params{"lines": []any{"453", "88"}, "every": "60s", "base_url": srv.URL}, nil, time.Date(2026, 10, 31, 23, 15, 0, 0, time.UTC)) // every: phase 2's R4.4
	if len(sigs) == 0 {
		t.Fatal("no status signals")
	}
	c := kit.Candidate{Key: sigs[0].Key, Source: "status", Template: "tfl.status", Facts: sigs[0].Facts, Text: sigs[0].Text}
	if got := render(t, "tfl.status", kit.CardNotice, c, newState(time.Time{})); !slices.Equal(got, []string{"453: Special Service"}) {
		t.Errorf("tfl.status: %q; want [\"453: Special Service\"]", got)
	}
}

// TestBriefTemplate (S1-3): the template brief (R6.3) from the live tfl
// signals: the next bus of each line still to come, soonest first, at most
// three, then the disruptions and the lines they name.
func TestBriefTemplate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	arrivals := polls(t, "arrivals_1.json")[0] // fetched at 23:14:01.91
	disruptions := disruptionSignals(t, nil)
	brief := kit.Candidate{Template: "tfl.brief"}

	for _, tc := range []struct {
		what string
		now  time.Time
		sigs []kit.Signal
		want []string
	}{
		// Worked by hand from arrivals_1.json at 23:14:02: 453 at 23:15:58
		// (1 m 56 s), 12 at 23:19:07, 139 at 23:22:17; then 88 at 23:22:33
		// and 22 at 23:23:36 don't fit in three.
		{"arrivals_1 and four disruptions", time.Date(2026, 10, 31, 23, 14, 2, 0, time.UTC),
			append(slices.Clone(arrivals), disruptions...),
			[]string{"453 due 1, 12 due 5, 139 due 8", "4 disruptions: 453/88"}},
		// At 23:16:00, LTZ1849 (23:15:58) has gone; the next 453 is LTZ1294
		// at 23:22:05.
		{"after the first 453 has gone", time.Date(2026, 10, 31, 23, 16, 0, 0, time.UTC),
			arrivals, []string{"12 due 3, 453 due 6, 139 due 6", "No disruptions"}},
		{"one disruption", time.Date(2026, 10, 31, 23, 14, 2, 0, time.UTC),
			disruptions[1:2], []string{"No buses due", "1 disruption: 88"}},
		{"nothing live", time.Date(2026, 10, 31, 23, 14, 2, 0, time.UTC),
			nil, []string{"No buses due", "No disruptions"}},
	} {
		st := newState(tc.now, tc.sigs...)
		if got := render(t, "tfl.brief", kit.CardBrief, brief, st); !slices.Equal(got, tc.want) {
			t.Errorf("%s: %q; want %q", tc.what, got, tc.want)
		}
	}
}

// TestTemplatesTidyTheDestination (S1-3, R3.2, ADR 0020's decisions 10 and
// 4, task 17.4c): TfL names some destinations with a comma, "Victoria, Bus
// Station", and every template that words a destination gives ", " as " ".
// A due of 0 minutes or less reads "due now", never "due -1". By hand:
//   - tfl.board, the 453 to "Victoria, Bus Station" due 9 with leave-in 3:
//     "453 Victoria Bus Station  leave in 3  due 9"; due −1 and missed:
//     "453 Victoria Bus Station  missed  due now";
//   - tfl.follow, walking with it due 9, hurrying with it due 0, and missed;
//   - tfl.brief words no destination, only its "due": from arrivals_1.json
//     at 23:15:00, the 453 at 23:15:58 is 58 s away, so "due now"; the 12 at
//     23:19:07 is due 4 and the 139 at 23:22:17 due 7.
func TestTemplatesTidyTheDestination(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	st := newState(time.Time{})
	arrival := func(more map[string]any) kit.Candidate {
		facts := map[string]any{"lineName": "453", "destinationName": "Victoria, Bus Station", "leave_now": false, "missed": false}
		for k, v := range more {
			facts[k] = v
		}
		return kit.Candidate{Source: "arrivals", Facts: facts}
	}
	for _, c := range []struct {
		template string
		c        kit.Candidate
		want     string
	}{
		{"tfl.board", arrival(map[string]any{"leave_in": int64(3), "due": int64(9)}), "453 Victoria Bus Station  leave in 3  due 9"},
		{"tfl.board", arrival(map[string]any{"leave_in": int64(-6), "due": int64(-1), "missed": true}), "453 Victoria Bus Station  missed  due now"},
		{"tfl.follow", arrival(map[string]any{"phase": "walk", "leave_in": int64(3), "due": int64(9)}), "453 Victoria Bus Station  walk  due 9"},
		{"tfl.follow", arrival(map[string]any{"phase": "hurry", "leave_in": int64(-5), "due": int64(0)}), "453 Victoria Bus Station  hurry  due now"},
		{"tfl.follow", arrival(map[string]any{"phase": "missed", "leave_in": int64(-6), "due": int64(-1)}), "453 Victoria Bus Station  missed"},
	} {
		if got := render(t, c.template, kit.CardBoard, c.c, st); !slices.Equal(got, []string{c.want}) {
			t.Errorf("%s with %v: %q; want %q", c.template, c.c.Facts, got, c.want)
		}
	}

	arrivals := polls(t, "arrivals_1.json")[0]
	st = newState(time.Date(2026, 10, 31, 23, 15, 0, 0, time.UTC), arrivals...)
	if got, want := render(t, "tfl.brief", kit.CardBrief, kit.Candidate{Template: "tfl.brief"}, st), []string{"453 due now, 12 due 4, 139 due 7", "No disruptions"}; !slices.Equal(got, want) {
		t.Errorf("tfl.brief at 23:15:00: %q; want %q", got, want)
	}
}

// TestBoardTemplateLine (S1-3): the board card for the worked example of
// task 5.2 (T 08:12:30, now 08:05:00, W 4 m, M 1 m) reads
// "453 Marylebone  leave in 2  due 7". At leave-in 0 it reads as the
// protocol's example card, "leave now", and with the bus due sooner than the
// walk, "missed" (ADR 0020: T − now < W, here 3 m 30 s). Follow's card
// is a board card too, and reads its phase.
func TestBoardTemplateLine(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	follow := newFollow(t)
	leaveBy := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "1m"})
	now := clock(t, "08:05:00")

	for _, tc := range []struct{ t, want string }{
		{"08:12:30", "453 Marylebone  leave in 2  due 7"}, // task 5.6
		{"08:10:00", "453 Marylebone  leave now  due 5"},  // design §Protocol's card
		{"08:08:30", "453 Marylebone  missed  due 3"},
	} {
		bus := arrival(t, "LTZ1294", tc.t, 0)
		st := newState(now, bus)
		_, cands, err := leaveBy.Process(context.Background(), bus, st)
		if err != nil || len(cands) != 1 {
			t.Fatalf("T %s: %v, %v", tc.t, cands, err)
		}
		if got := render(t, "tfl.board", kit.CardBoard, cands[0], st); !slices.Equal(got, []string{tc.want}) {
			t.Errorf("T %s: %q; want %q", tc.t, got, tc.want)
		}
	}

	// Follow, as in TestFollowCountsDown: due 08:12:30, going at 08:05:00.
	bus := arrival(t, "LTZ1294", "08:12:30", 450)
	st := followState(now)
	feed(t, st, now, follow, bus)
	cands, err := follow.OnVerb(context.Background(), kit.Verb{Verb: kit.VerbAct, Card: bus.Key, Action: "going"}, st)
	if err != nil || len(cands) != 1 {
		t.Fatalf("act going: %v, %v", cands, err)
	}
	for _, tc := range []struct{ at, want string }{
		{"", "453 Marylebone  walk  due 7"},
		{"08:08:00", "453 Marylebone  leave now  due 4"}, // 4m30s to go, over the walk of 4: leave now, as leave_by's (11.2's F5)
		{"08:12:30", "453 Marylebone  missed"},
	} {
		if tc.at != "" {
			cands = feed(t, st, clock(t, tc.at), follow, bus)
		}
		if len(cands) != 1 {
			t.Fatalf("%s: %d follow candidates; want 1", tc.at, len(cands))
		}
		if got := render(t, "tfl.follow", kit.CardBoard, cands[0], st); !slices.Equal(got, []string{tc.want}) {
			t.Errorf("follow at %s: %q; want %q", tc.at, got, tc.want)
		}
	}
}
