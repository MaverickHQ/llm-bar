package tfl_test

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// arrival is an arrivals signal for vehicle on the 453 to Marylebone,
// expected at T, given as "15:04:05" on clock's day, as the arrivals source
// makes it.
func arrival(t *testing.T, vehicle, expected string, tts int64) kit.Signal {
	t.Helper()
	return kit.Signal{
		Source: "arrivals", Kind: "tfl.arrivals", Key: "tfl:arr:" + stop + ":" + vehicle,
		Sensitivity: kit.Public,
		Facts: map[string]any{
			"vehicleId": vehicle, "lineName": "453", "destinationName": "Marylebone",
			"expectedArrival": clock(t, expected).Format(time.RFC3339), "timeToStation": tts,
		},
	}
}

// TestLeaveByDerivesWalk (S1-3, R3.5): leave_by derives its walk and margin
// for the stop once a poll, as the signal follow reads (walkSignal, written by
// hand): at a poll's first arrival, and not at the next arrival of the same
// poll. The pipeline stores it; this test only reads what Process returns.
func TestLeaveByDerivesWalk(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "1m"})
	now := clock(t, "08:05:00")
	for i, tc := range []struct {
		vehicle string
		at      time.Time
		want    []kit.Signal
	}{
		{"LTZ1294", now, []kit.Signal{walkSignal(now)}},
		{"LTZ1849", now, nil}, // the same poll
		{"LTZ1294", now.Add(30 * time.Second), []kit.Signal{walkSignal(now.Add(30 * time.Second))}},
	} {
		s := arrival(t, tc.vehicle, "08:12:30", 450)
		s.At = tc.at
		derived, _, err := p.Process(context.Background(), s, newState(tc.at, s))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(derived, tc.want) {
			t.Errorf("arrival %d, %s at %s: derived %+v; want %+v", i+1, tc.vehicle, tc.at.Format(time.TimeOnly), derived, tc.want)
		}
	}
}

// TestArrivalsOnlyProfileLines (S1-3, R3.1, R4.1, task 15.16, review F6):
// leave_by with the profile's lines, 453 and 88, proposes board cards for
// those lines' arrivals only. In tfl/arrivals_1.json (read by hand) those are
// LTZ1292, LTZ1294, LTZ1849 and LTZ1881 on the 453, and BD65EWS, YX18KWZ and
// YY66OYJ on the 88; the 12s, 22s and 139s give no card.
func TestArrivalsOnlyProfileLines(t *testing.T) {
	p := processor(t, "tfl.leave_by", kit.Params{
		"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "1m", "lines": []any{"453", "88"},
	})
	poll := polls(t, "arrivals_1.json")[0]
	st := newState(pollTimes[0], poll...)
	var got []string
	for _, s := range poll {
		_, cands, err := p.Process(context.Background(), s, st)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range cands {
			got = append(got, strings.TrimPrefix(c.Key, "tfl:arr:"+stop+":"))
		}
	}
	slices.Sort(got)
	want := []string{"BD65EWS", "LTZ1292", "LTZ1294", "LTZ1849", "LTZ1881", "YX18KWZ", "YY66OYJ"}
	if !slices.Equal(got, want) {
		t.Errorf("board cards for %q; want only the 453s and 88s, %q", got, want)
	}
}

// TestProfileLinesMatchInAnyCase (S1-3, R3.1, task 18.1's review, P4): TfL's
// line ids are lower case ("n18", as in /Line/n18/Disruption) and its
// arrivals name them in upper case ("N18"), so a profile's line matches its
// arrivals in any case, as affects matches its notices.
func TestProfileLinesMatchInAnyCase(t *testing.T) {
	p := processor(t, "tfl.leave_by", kit.Params{
		"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "1m", "lines": []any{"n18"},
	})
	now := clock(t, "08:05:00")
	s := arrival(t, "LX11AAA", "08:20:00", 900)
	s.Facts["lineName"], s.At = "N18", now
	_, cands, err := p.Process(context.Background(), s, newState(now, s))
	if err != nil {
		t.Fatal(err)
	}
	if len(cands) != 1 {
		t.Errorf("an N18 arrival with the profile's line n18 gave %d cards; want its one", len(cands))
	}
}

// TestLeaveByWorkedExamples (S1-3): R3.2's leave-in = ⌊(T − now − W − M) / 1 min⌋,
// with now 08:05:00, W 4 m and M 1 m, worked by hand. Each case is the
// vehicle's first poll, on a fresh leave_by. Since ADR 0020 (task 17.4d), leave
// now is leave-in of 0 or less on a bus not missed, and missed is T − now <
// W, the walk alone.
func TestLeaveByWorkedExamples(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	now := clock(t, "08:05:00")

	for _, tc := range []struct {
		t       string
		leaveIn int64
		now     bool // "leave now"
		missed  bool
	}{
		{"08:12:30", 2, false, false}, // 7 m 30 s − 5 m = 2 m 30 s
		{"08:10:00", 0, true, false},  // exactly 5 m: leave now
		{"08:09:00", -1, true, false}, // 1 m short of the margin, and the walk of 4 m still fits: leave now
		{"08:10:59", 0, true, false},  // 59 s to spare is still 0
		{"08:09:30", -1, true, false}, // 30 s short floors to −1, not 0, and the walk fits: leave now
		{"08:14:00", 4, false, false}, // 9 m − 5 m
		{"08:05:00", -5, false, true}, // due now, and the walk is 4 m: missed
		{"08:11:00", 1, false, false}, // a minute to spare
	} {
		p := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "4m", "margin": "1m"})
		s := arrival(t, "LTZ1294", tc.t, 0)
		_, cands, err := p.Process(context.Background(), s, newState(now, s))
		if err != nil {
			t.Fatalf("T %s: %v", tc.t, err)
		}
		if len(cands) != 1 {
			t.Fatalf("T %s: %d candidates; want 1", tc.t, len(cands))
		}
		c := cands[0]
		f := c.Facts
		if f["leave_in"] != tc.leaveIn || f["leave_now"] != tc.now || f["missed"] != tc.missed {
			t.Errorf("T %s: leave_in %v, leave_now %v, missed %v; want %d, %v, %v",
				tc.t, f["leave_in"], f["leave_now"], f["missed"], tc.leaveIn, tc.now, tc.missed)
		}
		if c.Key != s.Key || c.Source != "arrivals" || c.Template != "tfl.board" || c.Class != kit.Show || c.Op != "" {
			t.Errorf("T %s: candidate %q from %q, template %q, class %v, op %q; want %q from arrivals, tfl.board, show, no op",
				tc.t, c.Key, c.Source, c.Template, c.Class, c.Op, s.Key)
		}
		for _, k := range []string{"vehicleId", "lineName", "destinationName", "expectedArrival", "timeToStation"} {
			if f[k] != s.Facts[k] {
				t.Errorf("T %s: fact %s is %v; want the signal's %v", tc.t, k, f[k], s.Facts[k])
			}
		}
	}
}

// TestLeaveNowOncePerBus (S1-3, R3.2 amended, ADR 0020's decision 4, task
// 17.4d): leave now turns on at the first poll where leave-in is 0 or less
// and the bus isn't missed, and stays on for that vehicle until it's missed,
// even when TfL's prediction moves later; missed is T − now < W, the walk
// alone. With W 5 min and M 1 min, polls 30 s apart, worked by hand
// (leave-in = ⌊(T − now − 6 min) / 1 min⌋):
//   - T − now 7:10: leave-in ⌊1:10⌋ = 1, due 7;
//   - 5:10: leave-in ⌊−0:50⌋ = −1, and 5:10 isn't under the 5 min walk, so
//     not missed: leave now, due 5 (as built, −1 was missed, and the bus
//     that went from "leave in 1" to "missed" at 17.5 never had leave now);
//   - 6:50: leave-in 0 again: still leave now, due 6;
//   - 7:40: leave-in 1, the prediction later: still leave now, due 7;
//   - 4:50: under the walk: missed, and leave now is off, due 4.
func TestLeaveNowOncePerBus(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	p := processor(t, "tfl.leave_by", kit.Params{"use": "tfl.leave_by", "from": "arrivals", "walk": "5m", "margin": "1m"})
	start := clock(t, "08:00:00")
	for i, tc := range []struct {
		ahead   time.Duration // T − now
		leaveIn int64
		now     bool
		missed  bool
		line    string
	}{
		{7*time.Minute + 10*time.Second, 1, false, false, "453 Marylebone  leave in 1  due 7"},
		{5*time.Minute + 10*time.Second, -1, true, false, "453 Marylebone  leave now  due 5"},
		{6*time.Minute + 50*time.Second, 0, true, false, "453 Marylebone  leave now  due 6"},
		{7*time.Minute + 40*time.Second, 1, true, false, "453 Marylebone  leave now  due 7"},
		{4*time.Minute + 50*time.Second, -2, false, true, "453 Marylebone  missed  due 4"},
	} {
		now := start.Add(time.Duration(i) * 30 * time.Second)
		s := arrival(t, "LTZ1294", now.Add(tc.ahead).Format(time.TimeOnly), int64(tc.ahead/time.Second))
		s.At = now
		_, cands, err := p.Process(context.Background(), s, newState(now, s))
		if err != nil || len(cands) != 1 {
			t.Fatalf("poll %d: %v, %v", i+1, cands, err)
		}
		f := cands[0].Facts
		if f["leave_in"] != tc.leaveIn || f["leave_now"] != tc.now || f["missed"] != tc.missed {
			t.Errorf("poll %d, T − now %v: leave_in %v, leave_now %v, missed %v; want %d, %v, %v",
				i+1, tc.ahead, f["leave_in"], f["leave_now"], f["missed"], tc.leaveIn, tc.now, tc.missed)
		}
		if got := render(t, "tfl.board", kit.CardBoard, cands[0], newState(now)); !slices.Equal(got, []string{tc.line}) {
			t.Errorf("poll %d, T − now %v: %q; want %q", i+1, tc.ahead, got, tc.line)
		}
	}
}
