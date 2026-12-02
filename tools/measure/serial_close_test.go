package measure

import (
	"testing"
	"time"

	"github.com/creack/pty"
)

// TestSerialCloseEndsItsRead: Close ends the reader's pending read, so a
// closed Serial takes nothing more from the port. With the port's file
// blocking, Close waited for that read, which took the next chunk the board
// sent: the runner's finish gate on 2026-11-29 lost a boot's "pump: boot:
// unpaired" and "@L … boot unpaired" lines to a closed Serial of an earlier
// leg, and TestBoardJoinWatch failed (lane board's 9.4 review, left item 3).
// A pty stands in for the board's port.
func TestSerialCloseEndsItsRead(t *testing.T) {
	t.Setenv("LLMBAR_MEASURE_OUT", t.TempDir())
	board, port, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { board.Close(); port.Close() })

	first := Open(t, port.Name(), "close_first")
	time.Sleep(200 * time.Millisecond) // its reader is waiting in a read
	first.Close()
	select {
	case <-closedLines(first):
	case <-time.After(2 * time.Second):
		t.Errorf("2 s after Close, the closed Serial's reader is still reading the port")
	}

	second := Open(t, port.Name(), "close_second")
	time.Sleep(200 * time.Millisecond)
	for _, line := range []string{"one after the close", "two after the close", "three after the close"} {
		if _, err := board.Write([]byte(line + "\r\n")); err != nil {
			t.Fatal(err)
		}
		if _, ok := second.WaitFor("^"+line+"$", 2*time.Second); !ok {
			t.Errorf("the open Serial never read %q: the closed one took it", line)
		}
	}
}

// closedLines is closed once s's reader has stopped and closed its lines.
func closedLines(s *Serial) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		for range s.lines {
		}
		close(done)
	}()
	return done
}
