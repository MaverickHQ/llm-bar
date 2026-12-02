package main

import (
	"context"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/router"
	"github.com/MaverickHQ/llm-bar/kit"
)

// TestBriefOnTheDaysTheClocksChange (the phase 4 code review's C13): the
// brief's times are the wall clock's, so on the days London's clocks change
// a brief at 07:45 still has its first try at 07:42 (briefLead before), its
// key names that day's 07:42, and with a morning window of 07:00 to 09:00 it
// lasts until 09:00 local (the window's end, later than 07:45 + 60 min). On
// 2027-03-28 the clocks go forward at 01:00, and on 2026-10-25 back at 02:00.
func TestBriefOnTheDaysTheClocksChange(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // R13.2
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	every := [7]bool{true, true, true, true, true, true, true}
	morning := router.Window{Days: every, From: 7 * time.Hour, To: 9 * time.Hour}
	at := 7*time.Hour + 45*time.Minute
	tries := map[string]briefTry{"07:42": {at: at, first: at - briefLead}}
	for _, day := range []time.Time{
		time.Date(2027, 3, 28, 0, 0, 0, 0, london),
		time.Date(2026, 10, 25, 0, 0, 0, 0, london),
	} {
		y, m, d := day.Date()
		fire := time.Date(y, m, d, 7, 42, 0, 0, london)
		proc := briefProc{template: briefSource, tries: tries, until: &morning, loc: london, sent: &briefSent{m: map[string]bool{}}}
		_, cs, err := proc.Process(context.Background(), kit.Signal{Source: briefSource, At: fire}, nil)
		if err != nil || len(cs) != 1 {
			t.Fatalf("%s: the 07:42 try gave %v, %v; want one brief", day.Format(time.DateOnly), cs, err)
		}
		if want := briefSource + ":" + day.Format(time.DateOnly) + "T07:42"; cs[0].Key != want {
			t.Errorf("%s: the brief's key is %q; want %q", day.Format(time.DateOnly), cs[0].Key, want)
		}
		if want := time.Date(y, m, d, 9, 0, 0, 0, london); !cs[0].Expires.Equal(want) {
			t.Errorf("%s: the brief lasts until %v; want %v, the window's end", day.Format(time.DateOnly), cs[0].Expires.In(london), want)
		}
	}
}
