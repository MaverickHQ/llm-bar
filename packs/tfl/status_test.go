package tfl_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
	pollsource "github.com/MaverickHQ/llm-bar/source/poll"
	"github.com/MaverickHQ/llm-bar/source/sourcetest"
)

// TestTubeStatusPollsAtMostOncePerMinute (S1-2, phase 2's R4.4): the
// runtime fetches every `every`, and a response can only make it wait longer
// (R2.4); with no `every` it fetches every 30 s (serve's default). So the
// status source refuses an `every` under a minute, or none, naming the
// field; with 60s, on the fake clock, fixturesrv sees one fetch a minute.
func TestTubeStatusPollsAtMostOncePerMinute(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/Line/victoria,central/Status", fixturesrv.Reply{File: "tfl/tube_status.json"})
	def, _ := registry(t).Source("tfl.status")
	params := func(every ...string) kit.Params {
		p := kit.Params{"lines": tubeLines, "base_url": srv.URL}
		for _, e := range every {
			p["every"] = e
		}
		return p
	}

	for _, p := range []kit.Params{params("59s"), params("30s"), params()} {
		var fe *kit.FieldError
		if _, err := def.Poll(p, nil); !errors.As(err, &fe) || fe.Field != "every" {
			t.Errorf("every %v: %v; want a problem with every", p["every"], err)
		}
	}
	for _, every := range []string{"60s", "5m"} {
		if _, err := def.Poll(params(every), nil); err != nil {
			t.Errorf("every %s: %v; want it taken", every, err)
		}
	}

	p := params("60s")
	src, err := def.Poll(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	every, err := p.Duration("every") // as serve reads it
	if err != nil {
		t.Fatal(err)
	}
	clk := sourcetest.NewClock(tubeAt)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- pollsource.New(pollsource.Config{Name: "status", Poll: src, Every: every, Clock: clk}).Run(ctx, func(kit.Signal) {})
	}()
	defer func() { cancel(); <-done }()

	clk.Wait(t) // the first fetch is done
	//              0 s 30 s 60 s 90 s 120 s 150 s 180 s
	for step, want := range []int{1, 1, 2, 2, 3, 3, 4} {
		if step > 0 {
			for range clk.Advance(30 * time.Second) {
				clk.Wait(t)
			}
		}
		if n := len(srv.Requests()); n != want {
			t.Fatalf("at %d s, fixturesrv saw %d fetches; want %d, one a minute", step*30, n, want)
		}
	}
}

// TestLineStatusSourceEmitsSignals (S1-2): the status source asks for the
// profile's lines' status and reads each line's status into a signal: the
// status as facts, TfL's reason as untrusted text. From
// testdata/tfl/line_status.json, by hand: both lines are "Special Service",
// severity 0, for the Regent Street lights.
func TestLineStatusSourceEmitsSignals(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/Line/453,88/Status", fixturesrv.Reply{File: "tfl/line_status.json"})
	at := time.Date(2026, 10, 31, 23, 15, 0, 0, time.UTC)

	sigs := poll(t, "tfl.status", kit.Params{"lines": []any{"453", "88"}, "base_url": srv.URL, "every": "60s"}, nil, at)

	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Method != "GET" || reqs[0].Path != "/Line/453,88/Status" {
		t.Fatalf("fixturesrv saw %+v; want one GET /Line/453,88/Status", reqs)
	}
	if len(sigs) != 2 {
		t.Fatalf("%d signals; want 2, one per line", len(sigs))
	}
	for i, line := range []string{"453", "88"} {
		s := sigs[i]
		if s.Key != "tfl:status:"+line || s.Kind != "tfl.status" || !s.At.Equal(at) || s.Sensitivity != kit.Public {
			t.Errorf("%s: key %q, kind %q at %v, %q; want tfl:status:%s, tfl.status at %v, public", line, s.Key, s.Kind, s.At, s.Sensitivity, line, at)
		}
		if s.Facts["line"] != line || s.Facts["status"] != "Special Service" || s.Facts["severity"] != int64(0) {
			t.Errorf("%s: facts %v; want line %s, status Special Service, severity 0", line, s.Facts, line)
		}
		if !strings.HasPrefix(s.Text, "REGENT STREET CHRISTMAS  LIGHT SWITCH ON  W1") {
			t.Errorf("%s: text %.60q…; want TfL's reason", line, s.Text)
		}
	}
}

// TestLineStatusHoldsForItsPeriod (S1-2, F30): a status holds only within
// its validity period, and its signal expires when the period ends. From
// line_status.json, by hand: the 453's period is 2026-10-31T15:54:00Z to
// 2026-11-05T23:59:00Z, the 88's 15:52:00Z to the same end. At 23:15 on the
// 31st both hold, expiring at the end; at 15:53 only the 88's has begun; on
// the 6th neither holds.
func TestLineStatusHoldsForItsPeriod(t *testing.T) {
	end := time.Date(2026, 11, 5, 23, 59, 0, 0, time.UTC)
	for _, c := range []struct {
		at    time.Time
		lines []string
	}{
		{time.Date(2026, 10, 31, 23, 15, 0, 0, time.UTC), []string{"453", "88"}},
		{time.Date(2026, 10, 31, 15, 53, 0, 0, time.UTC), []string{"88"}},
		{time.Date(2026, 11, 6, 0, 0, 0, 0, time.UTC), nil},
	} {
		srv := fixtures(t)
		srv.Script("/Line/453,88/Status", fixturesrv.Reply{File: "tfl/line_status.json"})
		sigs := poll(t, "tfl.status", kit.Params{"lines": []any{"453", "88"}, "every": "60s", "base_url": srv.URL}, nil, c.at) // every: phase 2's R4.4
		var got []string
		for _, s := range sigs {
			got = append(got, s.Facts["line"].(string))
			if !s.Expires.Equal(end) {
				t.Errorf("at %v, %s's status expires %v; want the period's end, %v", c.at, s.Facts["line"], s.Expires, end)
			}
		}
		if strings.Join(got, ",") != strings.Join(c.lines, ",") {
			t.Errorf("at %v, statuses for %v; want %v", c.at, got, c.lines)
		}
	}
}

// TestLineStatusWithNoLinesFetchesNothing (S1-2; phase 4's review C1): no
// tube lines is the setup page's "None, thanks". The status source takes an
// empty list, and has nothing to fetch (kit.ErrNoFetch), so fixturesrv sees
// no request.
func TestLineStatusWithNoLinesFetchesNothing(t *testing.T) {
	srv := fixtures(t)
	def, _ := registry(t).Source("tfl.status")
	src, err := def.Poll(kit.Params{"lines": []any{}, "every": "60s", "base_url": srv.URL}, nil)
	if err != nil {
		t.Fatalf("lines = []: %v; want it taken", err)
	}
	if req, err := src.Request(context.Background()); !errors.Is(err, kit.ErrNoFetch) {
		t.Errorf("Request with no lines: %v, %v; want kit.ErrNoFetch", req, err)
	}
	if n := len(srv.Requests()); n != 0 {
		t.Errorf("fixturesrv saw %d requests; want none", n)
	}
}
