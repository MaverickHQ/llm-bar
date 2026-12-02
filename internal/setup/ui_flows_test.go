package setup_test

import (
	"strings"
	"testing"
)

// TestPageFlashPanelLetsThePortGo checks Flash's panel once ESP Web Tools'
// dialog closes (S2-2, the page under Node; phase 4's code review, C24):
// while the dialog is open, the panel says ESP Web Tools has the bar's port;
// once it's closed, which closes the port, the panel no longer says so, so
// the page can open the port to pair.
func TestPageFlashPanelLetsThePortGo(t *testing.T) {
	got, _ := runFlow(t, "flashing")
	const holds = "ESP Web Tools has the bar’s port"
	if !strings.Contains(got.Flashing.During, holds) {
		t.Fatalf("while ESP Web Tools' dialog was open, the Flash panel says %q; want it to say %q", got.Flashing.During, holds)
	}
	if strings.Contains(got.Flashing.After, holds) {
		t.Errorf("after ESP Web Tools' dialog closed, the Flash panel still says %q; want it gone: the port is free", holds)
	}
}

// TestPageLiveOutputAfterReconnect checks the live output once its stream
// is open again (S2-2, the page under Node; C23). The server sends a new
// stream the lines it kept, so the page showed each line it had twice. With
// This Mac's doctor's steps in the live output, the stream breaks, and the
// page opens it again 3 s later: it shows the same lines, each once.
func TestPageLiveOutputAfterReconnect(t *testing.T) {
	got, _ := runFlow(t, "reconnect")
	r := got.Reconnect
	if r.Opened < 2 {
		t.Fatalf("the live output's stream was opened %d times; want it opened again after it broke", r.Opened)
	}
	if r.Before < 1 || r.After != r.Before {
		t.Errorf("the live output showed %d lines before its stream broke, and %d once it was open again; want the same lines, each once", r.Before, r.After)
	}
}
