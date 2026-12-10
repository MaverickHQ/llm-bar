package setup

import (
	"fmt"
	"net"
	"net/http"
	"os"

	"github.com/MaverickHQ/llm-bar/internal/doctor"
	"github.com/MaverickHQ/llm-bar/internal/share"
)

// This Mac's checks on the page (R2.4): lane mac's (phase 3, design §Lanes;
// task 2.6). The page asks internal/doctor, as llm-bar doctor does, for its
// own app, profile, secrets and control socket, and makes no check of its
// own, so the terminal and the page give the same answer.

// doctor answers GET /api/doctor: doctor --json's report, as a DoctorReport.
// It makes no network call (R2.3).
func (s *Server) doctor(w http.ResponseWriter, r *http.Request) {
	s.doctorAnswer(w, false)
}

// doctorLive answers POST /api/doctor/live: --live's report, which calls
// each key's service once (R2.2).
func (s *Server) doctorLive(w http.ResponseWriter, r *http.Request) {
	s.doctorAnswer(w, true)
}

// doctorProbe and doctorDial are doctor's probes of the Mac and its dials,
// for the page's doctor; nil for the real ones. Tests fake them, at S3-1's
// boundary.
var (
	doctorProbe doctor.Probe
	doctorDial  func(network, address string) (net.Conn, error)
)

// doctorReport runs doctor's checks, with --live's calls if live, for the
// page's own app, profile, secrets and control socket, on this HOME, and
// for the llm-bar the page takes as its own (executable), so the page and
// doctor judge the same one (phase 6's D78).
func (s *Server) doctorReport(live bool) (doctor.Report, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return doctor.Report{}, err
	}
	env := doctor.Env{
		Home: home, App: s.cfg.App, Share: share.Dir(), Profile: s.cfg.Profile, Secrets: s.cfg.Secrets,
		Registry: s.cfg.Registry, Getenv: os.Getenv, Ctl: s.cfg.Ctl, Dial: doctorDial, Live: live,
		Executable: executable(),
	}
	if doctorProbe != nil {
		return doctor.RunWith(env, doctorProbe), nil
	}
	return doctor.Run(env), nil
}

// doctorAnswer runs doctor's checks, with --live's calls if live, and
// answers its report.
func (s *Server) doctorAnswer(w http.ResponseWriter, live bool) {
	rep, err := s.doctorReport(live)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	ans := DoctorReport{OK: rep.OK, Checks: make([]DoctorCheck, len(rep.Checks))}
	passed := 0
	for i, c := range rep.Checks {
		ans.Checks[i] = DoctorCheck(c)
		if c.OK {
			passed++
		}
	}
	how := "llm-bar doctor"
	if live {
		how += " --live"
	}
	s.say(chanSteps, fmt.Sprintf("Checked this Mac (%s): %d of %d checks pass.", how, passed, len(rep.Checks)))
	writeJSON(w, http.StatusOK, ans)
}
