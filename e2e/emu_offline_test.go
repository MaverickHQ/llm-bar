package e2e

import (
	"testing"
	"time"
)

// TestEmuOfflineFetchAfterLinkDown (S1-10, R9.6, 9.1's branch A: the device
// fetches over HTTP itself): paired and showing the board, serve stops.
// Within 90 s the board shows offline rows the device fetched from
// setup's offline URL, fixturesrv's copy of the Countdown feed; when serve
// is back, the device dials again and the rows go.
//
// The first row is worked by hand in test_fetch_countdown.c (lane ui's 9.2):
// 453 to Marylebone is due 12,927 ms after the feed's own time, so 0 min,
// which fetch_row_text writes "due now" (ADR 0020, task 17.4c). Phase 2
// draws an offline row as its text, in the big font, marked "offline" in
// the small one (the offline scene's golden,
// device/test_host/goldens/platform/offline.txt), on the canvas. With the
// marker on its right, the row has room for 21 glyphs and an ellipsis, so
// "453 Marylebone  due now" doesn't fit. Since ADR 0021's decision 19 (task
// 9c.6) the row's time is apart from its text, and stays whole: the line is
// cut at a whole glyph and the time follows it, "453 Marylebo…  due now",
// where phase 2 first cut the time, "453 Marylebone  due n…" (R7.6;
// MOVE.md's open items). The test reads the cut line, "453 Marylebo…", and
// the time after it, apart, since the time's place is its own cell's. The
// next row, "12 Oxford Circus  due 1", shows whole.
func TestEmuOfflineFetchAfterLinkDown(t *testing.T) {
	const line = "453 Marylebo…"
	e, r := pairedWithBoard(t)
	r.stop()
	s := e.waitShown(t, 90*time.Second, line, "due now", "12 Oxford Circus  due 1", "offline")
	if !timeBeforeMarker(t, s, line, "due now") {
		t.Errorf(`"due now" isn't whole on the 453's row, after %q and before its offline marker (decision 19); the screen's dots:`+"\n%s", line, s)
	}
	got := false
	for _, q := range r.fx.Requests() {
		got = got || q.Method == "GET" && q.Path == "/tfl/countdown.json"
	}
	if !got {
		t.Errorf("fixturesrv saw no GET of /tfl/countdown.json: %+v", r.fx.Requests())
	}

	// The device dials again within its backoff, at most 30 s, which can be
	// after serve's second poll: the card's minutes may have moved on. The
	// session serve saved is still on (task 4.5's persistence), so the row
	// is back on the board, and the offline rows have gone.
	r.serve(t, "--clock", fixtureTime)
	e.waitShown(t, 60*time.Second, "453", "Marylebone", "min")
	e.waitGone(t, 5*time.Second, "offline", "due now")
}

// timeBeforeMarker is whether an offline row shows its time whole: when, on
// the row that line starts, from the same top dot, after it, and before the
// row's offline marker, which is small and dim, its cap a dot under the
// row's (the offline scene's golden), so up to two dots lower.
func timeBeforeMarker(t *testing.T, s *dotScreen, line, when string) bool {
	t.Helper()
	for _, l := range s.find(t, line) {
		for _, m := range s.find(t, when) {
			if m.y != l.y || m.x <= l.x+l.w {
				continue
			}
			for _, o := range s.find(t, "offline") {
				if o.y >= l.y && o.y <= l.y+2 && o.x > m.x+m.w {
					return true
				}
			}
		}
	}
	return false
}
