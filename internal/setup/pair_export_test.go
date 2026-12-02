package setup

import "time"

// Lane pair's hooks for its tests (phase 3's 4.5–4.7): the Mac's boundaries
// the page's pairing reaches, faked.

// PairOpen reports whether s has a pairing open, or opening: from POST
// /api/pair until its confirm, a cancel or the page's stop ends it.
func PairOpen(s *Server) bool {
	v, ok := pairSlots.Load(s)
	return ok && v.(*pairSlot).isOpen()
}

// SetBarPorts fakes the pattern of the Mac's serial ports a bar can be on,
// which GET /api/ports lists, until restore.
func SetBarPorts(pattern string) (restore func()) {
	was := barPorts
	barPorts = pattern
	return func() { barPorts = was }
}

// SetJoinClock fakes the join watch's clock, for its waits, until restore.
func SetJoinClock(after func(time.Duration) <-chan time.Time) (restore func()) {
	was := joinAfter
	joinAfter = after
	return func() { joinAfter = was }
}

// SetSavedNetworks fakes the Wi-Fi networks this Mac has saved, which the
// near-miss check (POST /api/wifi/check) reads, until restore.
func SetSavedNetworks(f func() []string) (restore func()) {
	was := savedNetworks
	savedNetworks = f
	return func() { savedNetworks = was }
}

// WatchJoin is the join watch itself, on a port path, for a bar whose USB
// port goes away and comes back while it restarts (pair's review, finding 1).
var WatchJoin = watchJoin
