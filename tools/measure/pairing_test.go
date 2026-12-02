package measure

import (
	"strings"
	"testing"
	"time"
)

// boardRow is a render of the board with at least one row.
const boardRow = `@L \d+ screen board rows [1-9]\d* offline \d+$`

// PairAndServe boots the board unpaired, pairs it with llm-bar provision
// over USB in two steps (task 17.0h): provision --yes sends the prov_offer;
// once the board logs its confirm screen, "@T press BOOT 1500" holds BOOT,
// which confirms it; and provision sends the prov_set on the board's
// confirmed prov_hello. The Wi-Fi passwords go on provision's stdin only,
// and are masked in every log these checks write. It then starts the fixed
// serve on the rig at clock, and waits until the board has its setup.
// prepare, if set, readies the rig (its fixtures, its app) before serve
// starts.
func PairAndServe(t *testing.T, name, clock string, prepare func(*Rig)) (*Serial, *Rig) {
	t.Helper()
	port := Port(t)
	FlashTest(t, port)
	nets := Wifi(t)
	r := NewRig(t, nets)
	if prepare != nil {
		prepare(r)
	}
	s := Open(t, port, name)
	BootUnpaired(t, s)
	t.Logf("unpaired, before Wi-Fi: %s", Heap(t, s))
	pty := s.Proxy()
	err := r.Provision(pty, "pager-01", 3*time.Minute, func() {
		s.Wait(`@L \d+ screen pair_confirm `, 2*time.Minute)
		s.Send("@T press BOOT 1500")
	})
	if err != nil {
		t.Fatalf("provision: %v:\n%s", err, mask(r.Log.String(), secrets(nets)))
	}
	s.EndProxy()
	s.Wait(booted("paired"), 60*time.Second)
	r.StartServe(clock)
	s.Wait(`@L \d+ link connected$`, 2*time.Minute)
	s.Wait(`@L \d+ line setup$`, 30*time.Second)
	return s, r
}

// TestBoardPairsAndShowsBoardCard is task 16.2's done-when: llm-bar
// provision pairs the board over USB (R9.7, R9.8), and the fixed serve on
// :2278, with fixturesrv on 127.0.0.1, puts a board card on it. Since phase
// 2, serve polls nothing while the bar is off (phase 2's R1.1), so the board
// card comes with a session, `llm-bar on` (R1.3).
func TestBoardPairsAndShowsBoardCard(t *testing.T) {
	Require(t)
	s, r := PairAndServe(t, "pairs_and_shows", fixtureTime, nil)
	r.Session("on", "--for", "1h")
	row := s.Wait(boardRow, 60*time.Second)
	if !strings.Contains(r.Log.String(), "Paired pager-01.") {
		t.Errorf("provision didn't say it paired pager-01:\n%s", r.Log)
	}
	t.Logf("the board shows %q (the serial log is %s)", row.Text, s.LogPath())
}
