package setup

import (
	"net/http"

	"github.com/MaverickHQ/llm-bar/internal/link/provision"
)

// The Wi-Fi near-miss check (R4.1): lane pair's (phase 3, design §Lanes;
// task 4.5). The foundation's stub answers 501 until then.

// savedNetworks are the Wi-Fi networks this Mac has saved: networksetup's
// list, a fixed argument vector (provision.KnownNetworks). Tests fake it.
var savedNetworks = provision.KnownNetworks

// wifiCheck answers POST /api/wifi/check, a WifiCheckRequest of names only,
// with a WifiCheckAnswer: each name the Mac hasn't saved, but has saved one
// that differs only in its apostrophes, quotes, dashes, case or spaces
// (provision.NearMisses), with the Mac's spelling. The bar joins only the
// exact name (R4.3). A body with anything but names, a password above all,
// is refused, without echoing it.
func (s *Server) wifiCheck(w http.ResponseWriter, r *http.Request) {
	var req WifiCheckRequest
	if err := readPairBody(w, r, &req, `{"ssids": ["<name>", …]}: names only, never a password`); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	answer := WifiCheckAnswer{NearMisses: []NearMiss{}}
	if len(req.SSIDs) == 0 {
		// Nothing to compare: the Mac isn't asked.
		writeJSON(w, http.StatusOK, answer)
		return
	}
	for _, m := range provision.NearMisses(req.SSIDs, savedNetworks()) {
		answer.NearMisses = append(answer.NearMisses, NearMiss{Given: m.Given, Known: m.Known})
	}
	writeJSON(w, http.StatusOK, answer)
}
