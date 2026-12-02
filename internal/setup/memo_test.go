package setup

import (
	"runtime"
	"testing"
	"time"
)

// TestKeyMemosGoWithTheirPage (S2-2; phase 4's code review, C11): what a
// page remembers of its keys (R6.5) lives as long as its server, and no
// longer. The memos were kept in a package map by server, never freed, so
// every server a process made was kept for the process's life. A server
// that remembered a key's test, once nothing refers to it, is collected.
func TestKeyMemosGoWithTheirPage(t *testing.T) {
	collected := make(chan struct{})
	func() {
		s := &Server{}
		s.remember("tfl", func(m *keyMemo) { m.result = "works" })
		if got := s.memo("tfl").result; got != "works" {
			t.Fatalf("the memo of tfl's test says %q; want works", got)
		}
		runtime.AddCleanup(s, func(c chan struct{}) { close(c) }, collected)
	}()
	for range 50 {
		runtime.GC()
		select {
		case <-collected:
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Fatal("a page's server is kept after nothing refers to it: its key memos hold it")
}
