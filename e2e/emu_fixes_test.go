package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/fixturesrv"
)

// The fix group's behaviours end to end (task 9d.2, S1-10; ADR 0021): the
// code review's C1, C2, C3 and C5 (docs/reviews/2026-11-14-code-review.md),
// each as the owner would meet it on the bar, through the real firmware in
// the kit's emulator, serve, fixturesrv and the fake LLM.

// tubeProfile is testProfile with the board's tube row (the profile's
// [display] tube_on_board; phase 2's R9.2): the board then holds two bus
// rows and, last, the tube row, which sums up the example's tube lines,
// victoria and central, whose status is in force.
//
// Worked by hand from testdata/tfl/tube_status.json at the emulator rig's
// 23:14 on Saturday 31 October: Victoria has Good Service, with no validity
// period, so it's in force; Central's one status, Minor Delays, holds
// only from 11:22 on 2 December, so it isn't, and the line has no signal
// (packs/tfl's status source, F30). The tube row is then Victoria's alone,
// and a line alone in the row has its name in full: "Victoria".
const tubeProfile = testProfile + "\n[display]\ntube_on_board = true\n"

// boardWithTube is pairedOffServing with tubeProfile and the arrivals polled
// every 2 s, then a one-hour session started with `llm-bar on`, once the
// board shows its three rows. Each edit, if set, changes the rig before
// serve starts.
//
// Worked by hand (host_rig_test.go's ltz1294, with emuShift): at 23:14:00,
// with the walk of 4 m and the margin of 1 m, the 453's row is LTZ1294's,
// expected at 23:22:30, leaving in 3; the 88's is BD65EWS's, at 23:22:58,
// leaving in 3 too, so on the tie the bus expected first is row 1. Then the
// tube row, last (order 9, ADR 0021's decision 3).
func boardWithTube(t *testing.T, edits ...func(*rig)) (*emu, *rig) {
	t.Helper()
	often := func(r *rig) {
		r.writeEmuApp(t, func(app string) string { return replaceOnce(t, app, `every  = "30s"`, `every  = "2s"`) })
	}
	e, r := pairedOffServing(t, func(r *rig) []string {
		return []string{"--profile", r.writeProfile(t, tubeProfile)}
	}, append([]func(*rig){often}, edits...)...)
	r.on(t, "--for", "1h")
	e.waitShown(t, 30*time.Second, "453", "Marylebone", "88", "Parliament", "Victoria")
	return e, r
}

// vehicleArrivals scripts fixturesrv's /Vehicle/<vehicle>/Arrivals with the
// recorded tfl/vehicle_arrivals.json made vehicle's, as
// TestReplayIsOfflineWithFollow does: the example stop is its 12th of 17
// predictions (testdata/README.md), so the follow card says "11 stops away"
// (TestFollowStopsAway's worked example).
func (r *rig) vehicleArrivals(t *testing.T, vehicle string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "testdata", "tfl", "vehicle_arrivals.json"))
	if err != nil {
		t.Fatal(err)
	}
	rel := "tfl/vehicle_" + strings.ToLower(vehicle) + ".json"
	r.fixture(t, rel, []byte(strings.ReplaceAll(string(b), "LK64EHD", vehicle)))
	r.fx.Script("/Vehicle/"+vehicle+"/Arrivals", fixturesrv.Reply{File: rel})
}

// withoutArrival scripts the arrivals with the rig's tfl/arrivals_1.json less
// vehicle's arrival: the vehicle has left the feed.
func (r *rig) withoutArrival(t *testing.T, vehicle string) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.root, "tfl", "arrivals_1.json"))
	if err != nil {
		t.Fatal(err)
	}
	var entries []map[string]any
	if err := json.Unmarshal(b, &entries); err != nil {
		t.Fatal(err)
	}
	n := len(entries)
	kept := slices.DeleteFunc(entries, func(e map[string]any) bool { return e["vehicleId"] == vehicle })
	if len(kept) == n {
		t.Fatalf("arrivals_1.json has no arrival of %s", vehicle)
	}
	out, err := json.Marshal(kept)
	if err != nil {
		t.Fatal(err)
	}
	rel := "tfl/arrivals_without_" + strings.ToLower(vehicle) + ".json"
	r.fixture(t, rel, out)
	r.fx.Script(arrivalsURL, fixturesrv.Reply{File: rel})
}

// rowsTopDown fails the test with the screen's dots unless each of texts
// shows once (dotScreen.once), each on the board row under the one before
// it, in that order from the top: the rows are 10 dots apart (the layout's
// ROW_PITCH, the mockup's), and a small cell's cap may sit a dot or two
// under its row's, so each text's top is 8 to 12 dots under the last one's.
func rowsTopDown(t *testing.T, s *dotScreen, texts ...string) {
	t.Helper()
	const rowPitch = 10
	var ys []string
	var prev spot
	for i, text := range texts {
		at := s.once(t, text)
		ys = append(ys, text+" at y "+strconv.Itoa(at.y))
		if d := at.y - prev.y; i > 0 && (d < rowPitch-2 || d > rowPitch+2) {
			t.Fatalf("the rows aren't one under the other, in this order: %s; the screen's dots:\n%s", strings.Join(ys, ", "), s)
		}
		prev = at
	}
}

// TestEmuFollowOnRowTwo (S1-10, C1; ADR 0021's decision 5; phase 2's R7.3,
// R11.3): the owner taps the board's second row, the 88 to Parliament Hill
// Fields, then I'm going. With BD65EWS's arrivals scripted, the follow card
// in row 2's place has its stops away, "11 stops away", and a track. Before
// the fix, a card with a track took three slots or none: the row vanished,
// and so did the tube row after it, leaving the board with row 1 alone. Now
// no row is dropped: the 453's row, the follow card's first row of cells in
// its one slot, and the tube row, one under the other.
func TestEmuFollowOnRowTwo(t *testing.T) {
	e, r := boardWithTube(t, func(r *rig) { r.vehicleArrivals(t, "BD65EWS") })

	e.tapText(t, "Parliament")
	e.waitShown(t, 5*time.Second, "I'm going", "×")
	e.tapText(t, "I'm going")
	s := e.waitShown(t, 30*time.Second, "11 stops away", "Marylebone", "Victoria")
	rowsTopDown(t, s, "Marylebone", "11 stops away", "Victoria")
	if !slices.ContainsFunc(r.fx.Requests(), func(q fixturesrv.Request) bool { return q.Path == "/Vehicle/BD65EWS/Arrivals" }) {
		t.Errorf("fixturesrv saw no GET /Vehicle/BD65EWS/Arrivals; want the vehicles source's (decision 10)")
	}
}

// TestEmuRowComesBackInPlace (S1-10, C5; ADR 0021's decision 3; phase 2's
// R9.2): the owner taps the board's first row, LTZ1294's 453, and holds BOOT
// for travel-bar's ack (setup's BOOT.hold), which dismisses the selected row
// (phase 1's R4.8; × only closes the row's actions, R7.3), and its row is
// cleared. Its slot stays empty while the vehicle is in the feed (MOVE.md's
// D3). Then LTZ1294 leaves the feed, and
// the next poll ranks the rows again, by hand: the 88's BD65EWS leaves in 3,
// and the 453's best is now LTZ1881, expected at 23:26:22, leaving in 6 or
// more. So tfl:row:1, sent again, is the 88's, and tfl:row:2 the 453's. Row
// 1's key comes back in its place, first, not after the tube row as it did
// in arrival order (the review's "second bus, tube row, soonest bus").
func TestEmuRowComesBackInPlace(t *testing.T) {
	e, r := boardWithTube(t)

	e.tapText(t, "Marylebone")
	e.waitShown(t, 5*time.Second, "I'm going", "×")
	e.press(t, "boot", 1200)
	e.waitGone(t, 10*time.Second, "Marylebone")
	r.withoutArrival(t, "LTZ1294")
	s := e.waitShown(t, 30*time.Second, "Parliament", "Marylebone", "Victoria")
	rowsTopDown(t, s, "Parliament", "Marylebone", "Victoria")
}

// TestEmuWarnOK (S1-10, C2; ADR 0021's decision 6; phase 2's R3.1, R7.9): a
// session started for 5 minutes has 10 minutes or less left at once, so the
// ends-soon warning comes at once (TestWarnFollowsTheProfile), an interrupt
// that holds the screen: "Ending at 23:19", the session's end on serve's
// clock (from 23:14 and some seconds), with +15, OK and End now. A tap on OK
// clears it, and the board is back: the 453's row and the session's strip.
// Before the fix, OK did nothing, and the warning hid the board to the end.
func TestEmuWarnOK(t *testing.T) {
	e, r := pairedOff(t, func(r *rig) { r.onlyArrival(t, "LTZ1294") })
	r.on(t, "--for", "5m")
	e.waitShown(t, 30*time.Second, "Ending at 23:19", "+15", "OK", "End now")

	e.tapText(t, "OK")
	e.waitShown(t, 10*time.Second, "453", "Marylebone", "on until 23:19")
	e.waitGone(t, time.Second, "Ending at 23:19")
}

// TestEmuEndQuestionStaysBright (S1-10, C3; ADR 0021's decision 7; phase 2's
// R3.2, R5.1): in a session, a tap on the strip's End asks "End travel-bar
// now?", with No and Yes, end. Nothing answers it for 70 s on the emulator's
// own clock, past the 60 s with no input after which an off bar dims. The
// strip card stays held while the question asks, so the session still
// counts as running: the bar stays bright, and the question still has its
// buttons. Before the fix, the strip was cleared while asking, the bar dimmed
// at 60 s, and a dimmed card screen has no buttons.
func TestEmuEndQuestionStaysBright(t *testing.T) {
	e, r := pairedWithBoard(t)

	e.tapText(t, "End")
	e.waitShown(t, 10*time.Second, "End travel-bar now?", "No", "Yes, end")
	time.Sleep(70 * time.Second)
	e.waitShown(t, time.Second, "End travel-bar now?", "No", "Yes, end")
	if s := statusSession(t, r); s == nil || s.On == nil || !*s.On {
		t.Errorf("after 70 s with the question unanswered, status's session is %+v; want on", s)
	}
}
