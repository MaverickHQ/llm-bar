package tfl_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit"
)

// TestAffectsNamesTubeLinesByName (S1-3; phase 2's R4.2; phase 4's review
// C29): a tube line's disruption names the line by its name, and two lines'
// ids aren't their names: hammersmith-city is "Hammersmith & City", or
// "Hammersmith and City", and waterloo-city "Waterloo & City". So each is
// tagged with its own line, not with every bus line, as a disruption that
// names no line is. The texts are written by hand in the form TfL's tube
// disruptions take ("<Line> Line: …").
func TestAffectsNamesTubeLinesByName(t *testing.T) {
	p := processor(t, "tfl.affects", kit.Params{"use": "tfl.affects", "from": "disruptions"})
	at := time.Date(2026, 11, 2, 7, 40, 0, 0, time.UTC)
	queried := []string{"453", "88", "hammersmith-city", "waterloo-city"}
	tube := []string{"hammersmith-city", "waterloo-city"}
	for _, tc := range []struct {
		text string
		want []string
	}{
		{"Hammersmith & City Line: Minor delays due to an earlier faulty train.", []string{"hammersmith-city"}},
		{"HAMMERSMITH AND CITY LINE: No service between Baker Street and Aldgate.", []string{"hammersmith-city"}},
		{"Waterloo & City Line: No service on Sunday.", []string{"waterloo-city"}},
		{"Waterloo and City line: Severe delays.", []string{"waterloo-city"}},
		{"Route 453: diverted at Marylebone.", []string{"453"}},
		{"Buses: diverted in central London.", []string{"453", "88"}},
	} {
		s := kit.Signal{
			Source: "disruptions", Kind: "tfl.disruptions", Key: "tfl:dis:test", At: at, Sensitivity: kit.Public,
			Facts: map[string]any{"queried": slices.Clone(queried), "tube_lines": slices.Clone(tube)},
			Text:  tc.text,
		}
		_, cands, err := p.Process(context.Background(), s, newState(at, s))
		if err != nil {
			t.Fatal(err)
		}
		if len(cands) != 1 {
			t.Fatalf("%q: %d candidates; want one", tc.text, len(cands))
		}
		if lines, _ := cands[0].Facts["lines"].([]string); !slices.Equal(lines, tc.want) {
			t.Errorf("%q: tagged %v; want %v", tc.text, lines, tc.want)
		}
	}
}
