package setup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/MaverickHQ/llm-bar/kit/protocol"
)

// A Preview is what the bar would get for a profile (phase 2's R12.2,
// D33): the setup serve would send, and the cards the packs would send on
// a sample morning.
type Preview struct {
	Setup protocol.Setup  `json:"setup"`
	Cards []protocol.Card `json:"cards"`
	// At is the sample morning, Unix seconds: the time line the page's
	// painter is given, so the cards are live and a clock reads it.
	At int64 `json:"at"`
}

// A PreviewFunc builds the preview of the app with the profile file at
// profile, which may be "", with the packs' own builders. llm-bar setup
// gives serve's own assembly of the app, which is in its package.
type PreviewFunc func(ctx context.Context, profile string) (Preview, error)

// preview answers GET /api/preview?screen=<name>[&draft=<json>] (R12.2,
// D33): the preview's setup, and its cards on that screen, one of the
// setup's screens. The draft is /api/check's, as JSON in the address; with
// none, it's the profile as saved. A draft check refuses has no preview:
// 422 with check's problems, as a save gets.
func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	if s.cfg.Preview == nil {
		writeError(w, http.StatusNotImplemented, errors.New("this server has no preview"))
		return
	}
	q := r.URL.Query()
	profile := s.cfg.Profile
	if q.Has("draft") {
		content, err := profileFile(s.cfg.Profile, json.RawMessage(q.Get("draft")))
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
		path, remove, err := s.draftFile(content)
		if err != nil {
			writeError(w, http.StatusInternalServerError, err)
			return
		}
		defer remove()
		profile = path
	} else if _, err := os.Stat(profile); errors.Is(err, fs.ErrNotExist) {
		profile = "" // no file yet: the app's own [profile]
	}
	if problems := s.problemsAt(profile); len(problems) > 0 {
		writeProblems(w, problems)
		return
	}
	p, err := s.cfg.Preview(r.Context(), profile)
	if err != nil {
		writeError(w, http.StatusInternalServerError, fmt.Errorf("the preview: %w", err))
		return
	}
	screen := q.Get("screen")
	if !slices.Contains(p.Setup.Screens, screen) {
		writeError(w, http.StatusBadRequest, fmt.Errorf("screen: want one of %s, got %q", strings.Join(p.Setup.Screens, ", "), screen))
		return
	}
	cards := []protocol.Card{}
	for _, c := range p.Cards {
		if c.Screen == screen || c.Screen == "" && c.Type == screen {
			cards = append(cards, c)
		}
	}
	p.Cards = cards
	writeJSON(w, http.StatusOK, p)
}
