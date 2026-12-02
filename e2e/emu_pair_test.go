package e2e

import (
	"encoding/json"
	"testing"
	"time"
)

// TestEmuPairsAndShowsBoard (S1-10, R9.2, R9.7): the firmware, unpaired, is
// paired by `llm-bar provision` over its virtual serial port, with BOOT held
// through lcd349. It restarts paired, joins the network, dials serve, says
// hello (status shows pager-01 connected, which serve counts only after a
// hello it accepted), shows the off screen (phase 2: the example app is off
// until a session runs), and once `llm-bar on` starts one, the board row
// from fixturesrv's arrivals.
//
// The row is TestServeSendsBoardCardFromFixture's: with the arrivals moved
// by emuShift, LTZ1294 is due in 8 min and the owner leaves in 3 for the
// first 30 s of serve's clock (worked by hand at emuShift). The arrivals are
// cut to LTZ1294's, so the board holds that row alone, and serve starts once
// the device is paired. pairedWithBoard is these steps, which the other
// emulator tests start from. The leave-in, beside the walk icon, is a lone
// digit, as the clock's are, so it's looked for on the row: between the
// destination and the minutes it's due.
func TestEmuPairsAndShowsBoard(t *testing.T) {
	e, r := pairedWithBoard(t)
	if s := e.waitShown(t, 5*time.Second, "Marylebone", "8 min"); !s.between(t, "Marylebone", "3", "8 min") {
		t.Errorf("the 453's row doesn't show 3, the minutes to leave, between Marylebone and 8 min; the screen's dots:\n%s", s)
	}

	stdout, stderr, code := r.llmBarCLI(t, "status", "--json")
	if code != 0 {
		t.Fatalf("status --json: exit %d, stderr %q", code, stderr)
	}
	var st struct {
		Devices []struct {
			Name      string `json:"name"`
			Connected bool   `json:"connected"`
		} `json:"devices"`
	}
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("status --json: %v\n%s", err, stdout)
	}
	if len(st.Devices) != 1 || st.Devices[0].Name != "pager-01" || !st.Devices[0].Connected {
		t.Errorf("status's devices are %+v; want pager-01, connected", st.Devices)
	}
}
