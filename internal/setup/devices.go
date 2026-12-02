package setup

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"

	"github.com/MaverickHQ/llm-bar/internal/link/devices"
)

// The paired bars in Manage (R10): lane pair's (phase 3, design §Lanes;
// task 4.8), on phase 1's devices.toml (internal/link/devices). A bar is
// paired again through POST /api/pair with again (pair.go), never here.

// devicesFile is devices.toml's path, in llm-bar's config folder.
func devicesFile() (string, error) {
	dir, err := pairConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, devices.File), nil
}

// devices answers GET /api/devices, as a DevicesAnswer: each bar in
// devices.toml, in its order, with its full fingerprint, and whether it's
// linked to serve now, with its firmware, from serve's status. Without
// serve, none is linked.
func (s *Server) devices(w http.ResponseWriter, r *http.Request) {
	answer, err := s.pairedBars(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, answer)
}

// pairedBars is GET /api/devices's answer.
func (s *Server) pairedBars(r *http.Request) (DevicesAnswer, error) {
	path, err := devicesFile()
	if err != nil {
		return DevicesAnswer{}, err
	}
	devs, err := devices.Load(path)
	if err != nil {
		return DevicesAnswer{}, err
	}
	answer := DevicesAnswer{Devices: []Device{}}
	if len(devs) == 0 {
		return answer, nil
	}
	linked := map[string]string{} // name → firmware, of each bar linked now
	if ev := s.serveStatus(r.Context()); ev.Status != nil {
		for _, d := range ev.Status.Devices {
			if d.Connected {
				linked[d.Name] = d.FW
			}
		}
	}
	for _, d := range devs {
		fw, ok := linked[d.Name]
		answer.Devices = append(answer.Devices, Device{Name: d.Name, Fingerprint: d.Fingerprint(), Linked: ok, FW: fw})
	}
	return answer, nil
}

// deviceRevoke answers POST /api/devices/revoke, a DeviceRequest: it removes
// the bar named from devices.toml, and a running serve closes its session
// (phase 1's R9.8). It answers the bars left, as GET /api/devices does; a
// name devices.toml hasn't is 404, and the file is as it was.
func (s *Server) deviceRevoke(w http.ResponseWriter, r *http.Request) {
	var req DeviceRequest
	if err := readPairBody(w, r, &req, `{"name"}`); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	path, err := devicesFile()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	devs, err := devices.Load(path)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if !slices.ContainsFunc(devs, func(d devices.Device) bool { return d.Name == req.Name }) {
		writeError(w, http.StatusNotFound, fmt.Errorf("no bar named %q is paired", req.Name))
		return
	}
	if err := devices.Revoke(path, req.Name); err != nil {
		writeError(w, http.StatusInternalServerError, errors.New("devices.toml couldn't be written: "+err.Error()))
		return
	}
	s.say(chanSteps, "Revoked "+req.Name+" in devices.toml: this Mac no longer accepts its key.")
	answer, err := s.pairedBars(r)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, answer)
}
