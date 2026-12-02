package session_test

import (
	"testing"
	"time"

	core "github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/session"
)

// Added by lane review (9e.2): the off screen's next planned session.

// TestOffCardShowsNextSession (S1-3, R7.8): the off screen shows the clock,
// large, and the next planned session. With the profile's [[sessions]]
// planning Tuesdays at 07:30 for 90 minutes, the off card made on Monday 2
// November 2026 at 07:42, the approved mockup's morning, has the mockup's
// rows (testdata/screens/off.ndjson): the clock and "travel-bar is off",
// then "next: tue 07:30", dim and small, then "tap to start". With nothing
// planned, the next row isn't there.
func TestOffCardShowsNextSession(t *testing.T) {
	tue, err := core.ParseSlot(kit.Params{"days": "Tue", "at": "07:30", "for": "90m"})
	if err != nil {
		t.Fatal(err)
	}
	planned := example
	planned.Schedule, planned.Location = []core.Slot{tue}, time.UTC
	clk := &clock{at: nov2(7, 42)}
	c := &session.Controls{
		App: "travel-bar", Choices: example.Choices, Default: example.Default, Step: example.Step,
		Location: time.UTC, Session: core.New(planned, clk.Now),
	}
	want := mockupCard(t, "off", session.OffID)
	got := c.OffCard(clk.Now())
	if g, w := asJSON(t, got.Rows), asJSON(t, want.Rows); g != w {
		t.Errorf("the off card's rows, with Tuesday 07:30 planned, are\n%s\nwant the mockup's\n%s", g, w)
	}

	_, none := offControls(clk) // a session, with nothing planned
	got = none.OffCard(clk.Now())
	unplanned := append(want.Rows[:1:1], want.Rows[2:]...)
	if g, w := asJSON(t, got.Rows), asJSON(t, unplanned); g != w {
		t.Errorf("the off card's rows, with nothing planned, are\n%s\nwant the mockup's without its next session\n%s", g, w)
	}
}

// TestOffCardNextSessionInProfileTime (S1-3, R1.7, R7.8; added by lane
// review's merge review): the next planned session is read and shown in the
// profile's timezone, and the coming week takes in the same day next week.
// With the profile in Europe/London, in British Summer Time:
//   - planning Tuesdays at 07:30, the session's next start, made on Monday 6
//     July 2026 at 07:42, is Tuesday 7 July at 07:30 BST, and the off card
//     says "next: tue 07:30", not UTC's 06:30;
//   - made on Tuesday 7 July at 08:00, after that day's start, it's the next
//     Tuesday's, 14 July at 07:30, 7 days ahead, and the card says so still;
//   - planning Thursdays at 17:45 as well, made then, it's Thursday 9 July at
//     17:45, and the card says "next: thu 17:45".
func TestOffCardNextSessionInProfileTime(t *testing.T) {
	london, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	slot := func(days, at string) core.Slot {
		s, err := core.ParseSlot(kit.Params{"days": days, "at": at, "for": "90m"})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	day := func(d, hh, mm int) time.Time { return time.Date(2026, 7, d, hh, mm, 0, 0, london) }
	for _, tc := range []struct {
		name     string
		schedule []core.Slot
		now      time.Time
		next     time.Time
		row      string
	}{
		{"Monday, Tuesdays planned", []core.Slot{slot("Tue", "07:30")}, day(6, 7, 42), day(7, 7, 30), "next: tue 07:30"},
		{"Tuesday after its start", []core.Slot{slot("Tue", "07:30")}, day(7, 8, 0), day(14, 7, 30), "next: tue 07:30"},
		{"Tuesday after its start, Thursdays too", []core.Slot{slot("Tue", "07:30"), slot("Thu", "17:45")}, day(7, 8, 0), day(9, 17, 45), "next: thu 17:45"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := example
			cfg.Schedule, cfg.Location = tc.schedule, london
			clk := &clock{at: tc.now}
			c := &session.Controls{
				App: "travel-bar", Choices: example.Choices, Default: example.Default, Step: example.Step,
				Location: london, Session: core.New(cfg, clk.Now),
			}
			if got, ok := c.Session.Next(tc.now); !ok || !got.Equal(tc.next) {
				t.Errorf("the next start after %v is %v (planned %v); want %v", tc.now, got, ok, tc.next)
			}
			rows := c.OffCard(tc.now).Rows
			if len(rows) != 3 || len(rows[1].Cells) != 1 || rows[1].Cells[0].Text != tc.row {
				t.Errorf("the off card's rows are %s; want the clock's, %q, then \"tap to start\"", asJSON(t, rows), tc.row)
			}
		})
	}
}
