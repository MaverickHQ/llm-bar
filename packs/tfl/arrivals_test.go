package tfl_test

import (
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
	"github.com/MaverickHQ/llm-bar/kit"
)

// The example app's stop (R13.3).
const stop = "490000173RC"

// TestArrivalsSourceEmitsSignals (S1-2): the arrivals source, pointed at
// fixturesrv by base_url, reads a recorded /StopPoint/{stop}/Arrivals into
// one signal per prediction.
func TestArrivalsSourceEmitsSignals(t *testing.T) {
	srv := fixtures(t)
	srv.Script("/StopPoint/"+stop+"/Arrivals", fixturesrv.Reply{File: "tfl/arrivals_1.json"})
	at := time.Date(2026, 10, 31, 23, 14, 2, 0, time.UTC)

	sigs := poll(t, "tfl.arrivals", kit.Params{"stop": stop, "base_url": srv.URL}, nil, at)

	reqs := srv.Requests()
	if len(reqs) != 1 || reqs[0].Method != "GET" || reqs[0].Path != "/StopPoint/"+stop+"/Arrivals" {
		t.Fatalf("fixturesrv saw %+v; want one GET /StopPoint/%s/Arrivals", reqs, stop)
	}
	// arrivals_1.json holds 16 predictions (testdata/README.md).
	if len(sigs) != 16 {
		t.Fatalf("%d signals; want 16, one per entry", len(sigs))
	}
	keys := map[string]bool{}
	for _, s := range sigs {
		if keys[s.Key] {
			t.Errorf("key %q twice", s.Key)
		}
		keys[s.Key] = true
		if s.Kind != "tfl.arrivals" || !s.At.Equal(at) {
			t.Errorf("%s: kind %q at %v; want tfl.arrivals at %v", s.Key, s.Kind, s.At, at)
		}
		for _, f := range []string{"lineName", "destinationName", "expectedArrival", "timeToStation", "vehicleId"} {
			if _, ok := s.Facts[f]; !ok {
				t.Errorf("%s: no fact %s", s.Key, f)
			}
		}
	}

	// Three entries, copied by hand from testdata/tfl/arrivals_1.json.
	want := []struct {
		key, vehicle, line, dest, expected string
		tts                                int64
	}{
		{"tfl:arr:490000173RC:LTZ1294", "LTZ1294", "453", "Marylebone", "2026-10-31T23:22:05Z", 484},
		{"tfl:arr:490000173RC:LTZ1849", "LTZ1849", "453", "Marylebone", "2026-10-31T23:15:58Z", 117},
		{"tfl:arr:490000173RC:BD65EWS", "BD65EWS", "88", "Parliament Hill Fields", "2026-10-31T23:22:33Z", 512},
	}
	for _, w := range want {
		s, ok := byKey(sigs, w.key)
		if !ok {
			t.Errorf("no signal %s; keys are %v", w.key, keysOf(sigs))
			continue
		}
		got := s.Facts
		if got["vehicleId"] != w.vehicle || got["lineName"] != w.line || got["destinationName"] != w.dest ||
			got["expectedArrival"] != w.expected || got["timeToStation"] != w.tts {
			t.Errorf("%s: facts %v; want vehicleId %s, lineName %s, destinationName %s, expectedArrival %s, timeToStation %d",
				w.key, got, w.vehicle, w.line, w.dest, w.expected, w.tts)
		}
	}
}

// TestArrivalsSkipsAPredictionWithNoVehicle (S1-2, F30): a prediction with
// no vehicleId can't be keyed, so it's left out, and the rest of the poll
// stands; it doesn't fail the poll. Written by hand: two predictions, the
// first with no vehicleId.
func TestArrivalsSkipsAPredictionWithNoVehicle(t *testing.T) {
	def, _ := registry(t).Source("tfl.arrivals")
	src, err := def.Poll(kit.Params{"stop": stop, "base_url": "http://127.0.0.1:9"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	body := `[{"vehicleId":"","lineName":"453","destinationName":"Marylebone","expectedArrival":"2026-10-31T23:20:00Z","timeToStation":359},` +
		`{"vehicleId":"LTZ1294","lineName":"453","destinationName":"Marylebone","expectedArrival":"2026-10-31T23:22:05Z","timeToStation":484}]`
	sigs, err := src.Decode([]byte(body), time.Date(2026, 10, 31, 23, 14, 1, 0, time.UTC))
	if err != nil || len(sigs) != 1 || sigs[0].Key != "tfl:arr:"+stop+":LTZ1294" {
		t.Errorf("Decode gave %d signals, %v; want LTZ1294's alone and no error", len(sigs), err)
	}
}
