package surface_test

import (
	"testing"
	"time"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// london is the docs' example app's timezone.
func london(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("Europe/London")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// TestTimeCarriesTheZonesOffset (the code review's C2): in British Summer
// Time a London app's time line carries its offset from UTC, so the bar's
// clocks read local time. The line is the fixture time-utc-offset.ndjson:
// 07:45 in London on 2027-07-01 is 06:45 UTC, 1814424300, worked by hand
// (2027-01-01 is 1798761600; 181 days and 6 h 45 min on).
func TestTimeCarriesTheZonesOffset(t *testing.T) {
	r := startIn(t, "bar-01", fixedClock{time.Unix(1814424300, 0)}, london(t))
	if err := r.srv.Setup(decoded(t, "to-device/valid/setup.ndjson").(protocol.Setup)); err != nil {
		t.Fatal(err)
	}
	d := r.dial(t)
	if err := d.Send(fixture(t, "to-host/valid/hello.ndjson")); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "setup", fixture(t, "to-device/valid/setup.ndjson"))
	expect(t, d, "the time in British Summer Time", fixture(t, "to-device/valid/time-utc-offset.ndjson"))
}

// TestTimeAgainAtAClockChange (the code review's C2): a bar connected
// across a change of the clocks gets the time, with the new offset, as the
// clocks change, not up to 10 min later. British Summer Time ends at
// 01:00 UTC on Sunday 2027-10-31, 1824944400, worked by hand (2027-01-01 is
// 1798761600; 303 days and 1 h on). The bar says hello at 00:55 UTC, gets
// nothing at 4 min 59 s, the time in GMT (no offset) at 5 min, and the next
// 10 min after that.
func TestTimeAgainAtAClockChange(t *testing.T) {
	clk := &movedClock{now: time.Unix(1824944100, 0)}
	r := startIn(t, "bar-01", clk, london(t))
	if err := r.srv.Setup(decoded(t, "to-device/valid/setup.ndjson").(protocol.Setup)); err != nil {
		t.Fatal(err)
	}
	d := r.dial(t)
	if err := d.Send(fixture(t, "to-host/valid/hello.ndjson")); err != nil {
		t.Fatal(err)
	}
	expect(t, d, "setup", fixture(t, "to-device/valid/setup.ndjson"))
	expect(t, d, "the time at 00:55 UTC, in British Summer Time", `{"t":"time","unix":1824944100,"utc_offset_s":3600}`)

	clk.Advance(5*time.Minute - time.Second)
	if got, err := d.Recv(200 * time.Millisecond); err == nil {
		t.Fatalf("at 00:59:59 UTC the device got %s; want nothing before the clocks change", got)
	}
	clk.Advance(time.Second)
	expect(t, d, "the time as the clocks go back", `{"t":"time","unix":1824944400}`)
	clk.Advance(10 * time.Minute)
	expect(t, d, "the time 10 min later", `{"t":"time","unix":1824945000}`)
}
