package e2e

import (
	"testing"
	"time"
)

// TestEmuLogsStatus (S1-10, N4): paired and connected, the firmware sends
// its status line 60 s after connecting, and the glue logs each one it
// sends as `status {...}`, so task 16.4 can read the heap from the serial
// log. The line has status.ndjson's shape; the emulator reports a heap of
// 0, as it has no board heap to measure.
func TestEmuLogsStatus(t *testing.T) {
	e, _ := pairedWithBoard(t)
	e.waitLog(t, `exec: status \{"t":"status","heap":[0-9]+,"rssi":-?[0-9]+,"offline":false\}$`, 0, 75*time.Second)
}
