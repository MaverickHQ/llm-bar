package setup

import (
	"net"
	"net/http/httptest"
	"time"

	"github.com/MaverickHQ/llm-bar/internal/doctor"
)

// RouteOf is the pattern of the route s's server would answer method and
// path with, or "" if it has none (a 404 or a 405 of its own): for
// TestSetupRoutesAreGuarded, which checks that every route in design §The
// page's API is one, whatever its handler answers.
func (s *Server) RouteOf(method, path string) string {
	_, pattern := s.mux.Handler(httptest.NewRequest(method, path, nil))
	return pattern
}

// SetFirstBoardClock fakes the clock First board counts its 60 s on (R9.2),
// until restore.
func SetFirstBoardClock(now func() time.Time) (restore func()) {
	was := boardNow
	boardNow = now
	return func() { boardNow = was }
}

// PageFiles are the page's files the server serves from web/, by path.
func PageFiles() []string { return append([]string(nil), pageFiles...) }

// SetDoctorProbes fakes the page's doctor's probes of the Mac, probe, and
// its dials, dial, until restore (S3-1's boundary): for GET /api/doctor and
// GET /api/setup's This Mac, Firewall and Run at login.
func SetDoctorProbes(probe doctor.Probe, dial func(network, address string) (net.Conn, error)) (restore func()) {
	wasProbe, wasDial := doctorProbe, doctorDial
	doctorProbe, doctorDial = probe, dial
	return func() { doctorProbe, doctorDial = wasProbe, wasDial }
}
