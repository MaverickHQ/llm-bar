package brief_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fakellm"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/kit/llm"
	"github.com/MaverickHQ/llm-bar/kit/protocol"
	"github.com/MaverickHQ/llm-bar/llm/ops"
	"github.com/MaverickHQ/llm-bar/llm/ops/brief"
)

// arrival is one entry of a recorded arrivals fixture (task 1.3), with the
// fields a pack makes facts of. The fixture's path names its pack, so it's
// found by pattern: the llm tree never names a domain (R10.1).
type arrival struct {
	VehicleID       string  `json:"vehicleId"`
	LineName        string  `json:"lineName"`
	DestinationName string  `json:"destinationName"`
	TimeToStation   float64 `json:"timeToStation"`
	ExpectedArrival string  `json:"expectedArrival"`
}

// recordedArrivals are arrivals_<n>.json's entries on lines, as the signals
// a pack would make of them, observed at the recording's time and expiring
// after expires.
func recordedArrivals(t *testing.T, n int, expires time.Duration, lines ...string) []kit.Signal {
	t.Helper()
	paths, err := filepath.Glob("../../../testdata/*/arrivals_" + string(rune('0'+n)) + ".json")
	if err != nil || len(paths) != 1 {
		t.Fatalf("recorded arrivals %d: %v, %v; want one file", n, paths, err)
	}
	data, err := os.ReadFile(paths[0])
	if err != nil {
		t.Fatal(err)
	}
	var all []arrival
	if err := json.Unmarshal(data, &all); err != nil {
		t.Fatal(err)
	}
	var out []kit.Signal
	for _, a := range all {
		for _, l := range lines {
			if a.LineName != l {
				continue
			}
			out = append(out, kit.Signal{
				ID: "arr:" + a.VehicleID, Source: "arrivals", Kind: "pack.arrivals", Key: "arr:" + a.VehicleID,
				At: at, Expires: at.Add(expires), Sensitivity: kit.Public,
				Facts: map[string]any{
					"vehicleId": a.VehicleID, "lineName": a.LineName, "destinationName": a.DestinationName,
					"timeToStation": a.TimeToStation, "expectedArrival": a.ExpectedArrival,
				},
			})
		}
	}
	return out
}

// at is the recording's time, 2026-10-31 23:14:01 UTC.
var at = time.Date(2026, 10, 31, 23, 14, 1, 0, time.UTC)

func script(t *testing.T, lines string) *fakellm.Fake {
	t.Helper()
	f, err := fakellm.Parse(strings.NewReader(lines))
	if err != nil {
		t.Fatal(err)
	}
	f.Strict(t)
	return f
}

func newOp(fake *fakellm.Fake) *brief.Op {
	return brief.New(brief.Config{
		Client: fake,
		Model:  "claude-opus-5-5",
		Effort: "low",
		Profile: ops.Profile{
			Timezone:  "Europe/London",
			Lines:     []string{"453", "88"},
			Stop:      "Oxford Circus Stn / Regent St",
			Direction: "towards Marylebone",
		},
	})
}

// TestLongLineFallsBack checks the fit guard on brief (R8.2, R6.2, S1-5):
// with caps of [38,38,38], a brief whose third line has 38 characters is
// shown, and one whose third line has 39 falls back. Every number and time
// in them is in the recorded signals.
func TestLongLineFallsBack(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	signals := recordedArrivals(t, 1, time.Hour, "453", "88")
	for _, c := range []struct {
		third string
		fits  bool
	}{
		{"Next 453 23:25, 23:33; 88 23:31, 23:39", true},   // 38 characters
		{"Next 453 23:25, 23:33; 88 23:31, 23:39.", false}, // 39
	} {
		lines := []string{"453 Marylebone 23:15, 23:22", "88 Parliament Hill 23:22", c.third}
		output, _ := json.Marshal(map[string]any{"lines": lines})
		fake := script(t, `{"op":"brief","input_sha256":"*","output":`+string(output)+`}`)

		out, fb := newOp(fake).Run(context.Background(), brief.Input{Signals: signals, Caps: protocol.Caps{Chars: []int{38, 38, 38}}, Now: at})

		switch {
		case c.fits && (fb != nil || len(out.Lines) != 3 || out.Lines[2] != c.third):
			t.Errorf("%q: gave %q, fallback %v; want it shown", c.third, out.Lines, fb)
		case !c.fits && (fb == nil || fb.Reason != ops.ReasonFit):
			t.Errorf("%q: gave %q, fallback %v; want a fit fallback", c.third, out.Lines, fb)
		}
	}
}

// TestSchemaInvalidFallsBack checks the schema guard on brief (R8.3,
// S1-5): brief's schema (design §Op schemas) wants 1 to 3 lines, each a
// string, and nothing else.
func TestSchemaInvalidFallsBack(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	signals := recordedArrivals(t, 1, time.Hour, "453", "88")
	for _, output := range []string{
		`{"lines":[]}`,
		`{"lines":["453 23:15","453 23:22","453 23:25","453 23:33"]}`,
		`{"lines":[453]}`,
		`{"lines":"453 23:15"}`,
		`{}`,
		`{"lines":["453 23:15"],"understood":"453"}`,
	} {
		fake := script(t, `{"op":"brief","input_sha256":"*","output":`+output+`}`)

		out, fb := newOp(fake).Run(context.Background(), brief.Input{Signals: signals, Now: at})

		if fb == nil || fb.Reason != ops.ReasonSchema {
			t.Errorf("%s: gave %q, fallback %v; want a schema fallback", output, out.Lines, fb)
		}
	}
}

// TestRefusalFallsBack checks that a refused brief falls back (R8.3, R6.3,
// S1-5).
func TestRefusalFallsBack(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	signals := recordedArrivals(t, 1, time.Hour, "453", "88")
	fake := script(t, `{"op":"brief","input_sha256":"*","refusal":true}`)

	out, fb := newOp(fake).Run(context.Background(), brief.Input{Signals: signals, Now: at})

	if fb == nil || fb.Reason != ops.ReasonRefusal || len(out.Lines) != 0 {
		t.Errorf("gave %q, fallback %v; want no lines and a refusal fallback", out.Lines, fb)
	}
}

// TestBriefUsesOnlyUnexpiredSignals checks R6.1 (S1-5): a brief is composed
// from signals that haven't expired. Of the recorded arrivals, the 453s are
// live and the 88s expired a minute ago: the request holds the 453s'
// vehicles and none of the 88s', and an expired signal grounds nothing, so
// "88 at 23:31" (an 88's time, in no 453's facts) falls back.
func TestBriefUsesOnlyUnexpiredSignals(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	live := recordedArrivals(t, 1, time.Hour, "453")
	expired := recordedArrivals(t, 1, -time.Minute, "88")
	signals := append(append([]kit.Signal(nil), expired[:2]...), live...)
	signals = append(signals, expired[2:]...)

	fake := script(t, `{"op":"brief","input_sha256":"*","output":{"lines":["453 Marylebone 23:15, 23:22"]}}`)
	out, fb := newOp(fake).Run(context.Background(), brief.Input{Signals: signals, Now: at})
	if fb != nil || len(out.Lines) != 1 {
		t.Fatalf("gave %q, fallback %v; want the brief", out.Lines, fb)
	}
	msg := fake.Calls()[0].Request.Messages[0].Text
	for _, v := range []string{"LTZ1292", "LTZ1294", "LTZ1849", "LTZ1881"} {
		if !strings.Contains(msg, v) {
			t.Errorf("the request doesn't hold the live 453 %s", v)
		}
	}
	for _, v := range []string{"BD65EWS", "YX18KWZ", "YY66OYJ", "Parliament Hill"} {
		if strings.Contains(msg, v) {
			t.Errorf("the request holds the expired 88s' %s", v)
		}
	}

	fake = script(t, `{"op":"brief","input_sha256":"*","output":{"lines":["453 Marylebone 23:15","88 at 23:31"]}}`)
	out, fb = newOp(fake).Run(context.Background(), brief.Input{Signals: signals, Now: at})
	if fb == nil || fb.Reason != ops.ReasonGrounding {
		t.Errorf("a brief naming an expired 88: gave %q, fallback %v; want a grounding fallback", out.Lines, fb)
	}
}

// slow is fakellm answering late, as a stuck API call would: it waits out
// delay whatever ctx says, then answers.
type slow struct {
	delay time.Duration
	fake  *fakellm.Fake
}

func (s slow) Do(ctx context.Context, req llm.Request) (llm.Response, error) {
	time.Sleep(s.delay)
	return s.fake.Do(ctx, req)
}

// TestBriefFailsOverToTemplate checks R6.3 and R8.3 (S1-5): when the brief
// can't be used, Run gives a fallback, so the caller sends the pack's
// template brief instead, still on time. Each of the client's error classes
// falls back. A call still unanswered when the brief is due (ctx's
// deadline, here 100 ms away) falls back by then, within R8.3's 1 s, even
// though the client ignores ctx and answers only after 3 s.
func TestBriefFailsOverToTemplate(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	signals := recordedArrivals(t, 1, time.Hour, "453", "88")
	in := brief.Input{Signals: signals, Now: at}

	for _, class := range []string{"rate_limited", "overloaded", "bad_request", "unavailable"} {
		fake := script(t, `{"op":"brief","input_sha256":"*","error":"`+class+`"}`)
		out, fb := newOp(fake).Run(context.Background(), in)
		if fb == nil || fb.Reason != ops.ReasonError || len(out.Lines) != 0 {
			t.Errorf("%s: gave %q, fallback %v; want an error fallback", class, out.Lines, fb)
		}
	}

	fake := script(t, `{"op":"brief","input_sha256":"*","output":{"lines":["453 Marylebone 23:15, 23:22"]}}`)
	op := brief.New(brief.Config{Client: slow{3 * time.Second, fake}, Model: "claude-opus-5-5", Effort: "low", Profile: ops.Profile{Timezone: "Europe/London"}})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	out, fb := op.Run(ctx, in)
	took := time.Since(start)
	if fb == nil || !errors.Is(fb, context.DeadlineExceeded) || len(out.Lines) != 0 {
		t.Errorf("a call unanswered when due: gave %q, fallback %v; want a fallback for the deadline", out.Lines, fb)
	}
	if took > time.Second {
		t.Errorf("a call unanswered when due: Run took %v; want at most 1 s", took)
	}
}

// TestBriefRejectsUnseenTime checks grounding on brief (R8.1, R6.3, S1-5): a
// brief with a time that's in none of its signals falls back. The recorded
// 453s are due at 23:15:58, 23:22:05, 23:25:57 and 23:33:10, and the 88s at
// 23:22:33, 23:31:36 and 23:39:29 (UTC, which is London's time on
// 2026-10-31); nothing is due at 23:40.
func TestBriefRejectsUnseenTime(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	signals := recordedArrivals(t, 1, time.Hour, "453", "88")
	fake := script(t, `{"op":"brief","input_sha256":"*","output":{"lines":["453 Marylebone 23:15, 23:22","88 Parliament Hill 23:22","Last 453 at 23:40"]}}`)

	out, fb := newOp(fake).Run(context.Background(), brief.Input{Signals: signals, Now: at})

	if fb == nil || fb.Reason != ops.ReasonGrounding {
		t.Fatalf("Run gave %+v, fallback %v; want a grounding fallback", out, fb)
	}
	if !strings.Contains(fb.Error(), "23:40") {
		t.Errorf("the fallback %q doesn't name the unseen 23:40", fb.Error())
	}
	if len(out.Lines) != 0 {
		t.Errorf("Run gave %q with its fallback; want no lines", out.Lines)
	}
	if calls := fake.Calls(); len(calls) != 1 || calls[0].Request.Op != "brief" {
		t.Errorf("fakellm recorded %+v; want one brief call", calls)
	}
}
