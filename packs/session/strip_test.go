package session_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/core/pipeline"
	core "github.com/MaverickHQ/llm-bar/core/session"
	"github.com/MaverickHQ/llm-bar/kit"
	"github.com/MaverickHQ/llm-bar/packs/session"
)

// A clock is the fake clock the session and the controls run on.
type clock struct{ at time.Time }

func (c *clock) Now() time.Time { return c.at }

// at is 3 November 2026, a Tuesday, at hh:mm in London, which is UTC in
// November.
func at(hh, mm int) time.Time { return time.Date(2026, 11, 3, hh, mm, 0, 0, time.UTC) }

// example is design §App config additions' [session]: default 90m, max 2h,
// step 15m, and the four choices.
var example = core.Config{Default: 90 * time.Minute, Max: 2 * time.Hour, Step: 15 * time.Minute, Choices: core.DefaultChoices}

// onAt is the real session on clk, with a session of d started at start,
// and the example's controls for it, as serve makes them.
func onAt(t *testing.T, clk *clock, start time.Time, d time.Duration) (*core.Session, *session.Controls) {
	t.Helper()
	clk.at = start
	sess := core.New(example, clk.Now)
	if err := sess.Start(d); err != nil {
		t.Fatal(err)
	}
	return sess, &session.Controls{App: "travel-bar", Choices: example.Choices, Step: example.Step, Location: time.UTC, Session: sess}
}

// asJSON is v as the protocol writes it, for comparing cards' rows by value.
func asJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TestSessionStrip (S1-3, R3.2, R9.4): while a session runs, the controls'
// card is the session strip, design §Cells and tracks' example: slot strip,
// "on until 08:45" in small type with the clock, a track from the session's
// start to its end with ends at 0 and 1, a tick every 15 minutes and a ring
// at now, and +15, Mute and End. Worked by hand on the fake clock: the
// session runs 07:15–08:45, 90 minutes, so the ticks are at 15/90 to 75/90,
// 0.1667, 0.3333, 0.5, 0.6667 and 0.8333, and at 07:42 the ring is at
// 27/90 = 0.3.
func TestSessionStrip(t *testing.T) {
	clk := &clock{}
	_, c := onAt(t, clk, at(7, 15), 90*time.Minute)
	clk.at = at(7, 42)
	cards := c.Cards(clk.Now())
	if len(cards) != 1 {
		t.Fatalf("while on, the controls' cards are %+v; want the strip alone", cards)
	}
	strip := cards[0]
	if strip.ID != "session:strip" || strip.Type != kit.CardBoard || strip.Class != kit.Show || strip.Slot != "strip" || strip.Tone != "" {
		t.Errorf("the strip is %s, a %s %s in slot %q with tone %q; want session:strip, a show board in slot strip with no tone", strip.ID, strip.Class, strip.Type, strip.Slot, strip.Tone)
	}
	if len(strip.Lines) != 1 || strip.Lines[0] != "On until 08:45" {
		t.Errorf("the strip's lines are %q; want [\"On until 08:45\"]", strip.Lines)
	}
	if !strip.Expires.Equal(at(8, 45)) {
		t.Errorf("the strip expires at %v; want the session's end, %v", strip.Expires, at(8, 45))
	}
	wantRows := `[{"cells":[{"style":"text","text":"on until 08:45","size":"small"},{"style":"clock","tone":"dim","size":"small"}]},` +
		`{"cells":[{"style":"track","track":{"segs":[{"to":0.3,"tone":"dim"},{"to":1,"tone":"accent"}],` +
		`"marks":[{"at":0,"kind":"end"},{"at":0.1667,"kind":"tick"},{"at":0.3333,"kind":"tick"},{"at":0.5,"kind":"tick"},` +
		`{"at":0.6667,"kind":"tick"},{"at":0.8333,"kind":"tick"},{"at":1,"kind":"end"},{"at":0.3,"kind":"ring"}]}}]}]`
	if got := asJSON(t, strip.Rows); got != wantRows {
		t.Errorf("the strip's rows are\n%s\nwant\n%s", got, wantRows)
	}
	wantActions := []kit.Action{
		{ID: "extend", Verb: kit.VerbAct, Label: "+15"},
		{ID: "mute", Verb: kit.VerbAct, Label: "Mute"},
		{ID: "end", Verb: kit.VerbAct, Label: "End"},
	}
	if got := asJSON(t, strip.Actions); got != asJSON(t, wantActions) {
		t.Errorf("the strip's actions are %s; want %s", got, asJSON(t, wantActions))
	}
}

// fed is the cards the pipeline gives for a tick at when, by ID, and the
// IDs it clears.
func fed(t *testing.T, p *pipeline.Pipeline, clk *clock, when time.Time) (map[string]kit.Card, []string) {
	t.Helper()
	clk.at = when
	return outs(t, p, pipeline.Event{Tick: true})
}

// outs is the cards the pipeline gives for e, by ID, and the IDs it clears.
func outs(t *testing.T, p *pipeline.Pipeline, e pipeline.Event) (map[string]kit.Card, []string) {
	t.Helper()
	got, err := p.Feed(context.Background(), e)
	if err != nil {
		t.Fatal(err)
	}
	cards := map[string]kit.Card{}
	var clears []string
	for _, o := range got {
		if o.Card != nil {
			cards[o.Card.ID] = *o.Card
		}
		if o.Clear != "" {
			clears = append(clears, o.Clear)
		}
	}
	return cards, clears
}

// pipelineFor is the pipeline serve runs for sess and c: the session gates
// it, and the controls give its off card, its session cards and the verbs
// on them.
func pipelineFor(t *testing.T, clk *clock, sess *core.Session, c *session.Controls) *pipeline.Pipeline {
	t.Helper()
	p, err := pipeline.New(pipeline.App{
		Registry: &kit.Registry{}, Session: sess,
		OffCard: c.OffCard, SessionCards: c.Cards, SessionVerb: c.Verb,
	}, clk)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// ringAt is where the strip's ring is.
func ringAt(t *testing.T, strip kit.Card) kit.Frac {
	t.Helper()
	for _, row := range strip.Rows {
		for _, cell := range row.Cells {
			if cell.Track == nil {
				continue
			}
			for _, m := range cell.Track.Marks {
				if m.Kind == "ring" {
					return m.At
				}
			}
		}
	}
	t.Fatalf("the strip %+v has no ring", strip.Rows)
	return 0
}

// TestStripRefreshedEachMinute (S1-3, R9.4, the fake clock): the pipeline
// sends the strip at 07:42, at 0.3, and again a minute later, at 07:43, with
// the ring moved to 28/90 = 0.3111, worked by hand. In between, at 07:42:40,
// it doesn't send it again.
func TestStripRefreshedEachMinute(t *testing.T) {
	clk := &clock{}
	sess, c := onAt(t, clk, at(7, 15), 90*time.Minute)
	p := pipelineFor(t, clk, sess, c)
	for _, step := range []struct {
		at   time.Time
		sent bool
		ring kit.Frac
	}{
		{at(7, 42), true, 0.3},
		{at(7, 42).Add(40 * time.Second), false, 0},
		{at(7, 43), true, 0.3111},
	} {
		cards, _ := fed(t, p, clk, step.at)
		strip, sent := cards["session:strip"]
		switch {
		case sent != step.sent:
			t.Errorf("at %s, the strip sent is %v; want %v", step.at.Format("15:04:05"), sent, step.sent)
		case sent && ringAt(t, strip) != step.ring:
			t.Errorf("at %s, the strip's ring is at %v; want %v", step.at.Format("15:04:05"), ringAt(t, strip), step.ring)
		}
	}
}
